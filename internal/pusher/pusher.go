package pusher

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/fingerprint"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type PushRequest struct {
	ClientUID       uint
	SiteName        string
	TorrentID       string
	InfoHash        string
	Title           string
	HasHR           bool
	Discount        model.DiscountLevel
	IsFree          bool
	FreeEndAt       *time.Time
	SavePath        string
	Category        string
	Tags            string
	AddPaused       bool
	AutoTMM         bool
	UploadLimitKB   int64
	DownloadLimitKB int64
	// §59.515 刀4 D2: 站方回传终版种子（好大 return_torrent_base64——
	// 上传响应自带·重算 InfoHash+注入 Passkey）。非空=跳过
	// DownloadTorrent（省一次站方调用）；空=所有其他站/DryRun/
	// 超时复查/站方未回的旧行为。与 model.PublishRequest.TorrentData
	// （上传方向我方原种）同名不同义。
	TorrentData []byte
	// §59.727: feed enclosure 直链（hdsky per-torrent sign 形态——
	// fetcher 提取的完整签名下载 URL）。非空=优先直下（零模板拼接）；
	// 空=走 adapter 模板旧链。与 TorrentData 互斥（数据在手优先）。
	DownloadURL string
}

type PushResult struct {
	Success      bool
	InfoHash     string
	AlreadyExist bool
	Error        error
	SkipReason   string
	// Retryable §59.321：SkipReason 因网络/检测不可得（复检失败≠不免费）——
	// 消费方标 blocked 走 retryBlocked 自动重推；确认性跳过（free 过期/
	// HR 保护）为终态，不重试。
	Retryable bool
}

type PushedEvent struct {
	ClientUID          uint
	SiteName           string
	TorrentID          string
	InfoHash           string
	Title              string
	Size               int64
	Role               string
	Discount           model.DiscountLevel
	HasHR              bool
	IsFree             bool
	FreeEndAt          *time.Time
	SubscriptionID     string
	AutoTransfer       bool
	TransferClientUIDs []uint
	PushedAt           time.Time
	// §59.727: feed enclosure 直链（per-torrent sign）——透传给 PushRequest
	// 优先直下（hdsky 等站模板拼 URL 缺 sign 恒 404 的根修）。
	DownloadURL string
	// §55.19 根本修复：携带 detect 阶段提取的 SL，评分时直接用，避免二次抓详情页。
	Seeders  int
	Leechers int
}

// URLDownloader §59.727: 可选直链下载能力（feed enclosure 带 per-torrent
// sign 的站——hdsky 形态）。pusher 接口断言探测——adapter 未实现自动走
// DownloadTorrent 模板旧链（零波及其它框架）。
type URLDownloader interface {
	DownloadTorrentByURL(ctx context.Context, config *model.SiteConfig, downloadURL string) ([]byte, error)
}

type SiteProvider interface {
	GetSiteConfig(ctx context.Context, siteName string) (*model.SiteConfig, error)
	GetAdapter(ctx context.Context, siteName string) (model.SiteAdapter, error)
}

type ClientProvider interface {
	Get(clientUID uint) (model.DownloaderClient, error)
}

type Pusher struct {
	db             *gorm.DB
	logger         *zap.Logger
	siteProvider   SiteProvider
	clientProvider ClientProvider
}

func NewPusher(db *gorm.DB, logger *zap.Logger) *Pusher {
	return &Pusher{
		db:     db,
		logger: logger.With(zap.String("component", "pusher")),
	}
}

func (p *Pusher) SetSiteProvider(sp SiteProvider) {
	p.siteProvider = sp
}

func (p *Pusher) SetClientProvider(cp ClientProvider) {
	p.clientProvider = cp
}

func (p *Pusher) Push(ctx context.Context, req *PushRequest) *PushResult {
	if req == nil {
		return &PushResult{Error: fmt.Errorf("nil push request")}
	}

	result := &PushResult{InfoHash: req.InfoHash}

	if p.clientProvider == nil {
		result.Error = fmt.Errorf("client provider not configured")
		return result
	}
	if p.siteProvider == nil {
		result.Error = fmt.Errorf("site provider not configured")
		return result
	}

	dlClient, err := p.clientProvider.Get(req.ClientUID)
	if err != nil {
		result.Error = fmt.Errorf("get downloader client: %w", err)
		return result
	}

	// §59.159 五轮修正（用户实战：53511-53516 六种全部误判"已做种"未推送）：
	// CheckExists(req.InfoHash) 查的是**源种 hash**——源种本来就在下载器（发布
	// 起点即它导出）→ 必然命中 → 误跳过推送。改种站新种 hash ≠ 源 hash，源在
	// 不代表新种在。快路径废除：无条件下载新种 + AddTorrent——下载器是去重

	siteCfg, err := p.siteProvider.GetSiteConfig(ctx, req.SiteName)
	if err != nil || siteCfg == nil {
		result.Error = fmt.Errorf("get site config for %s: %w", req.SiteName, err)
		return result
	}

	adapter, err := p.siteProvider.GetAdapter(ctx, req.SiteName)
	if err != nil || adapter == nil {
		result.Error = fmt.Errorf("get adapter for %s: %w", req.SiteName, err)
		return result
	}

	if req.IsFree && req.FreeEndAt != nil && req.FreeEndAt.Before(time.Now()) {
		result.SkipReason = "free period expired"
		return result
	}

	if req.IsFree && req.FreeEndAt == nil && req.Discount != model.DiscountAssumeFree {
		recheckCtx, recheckCancel := context.WithTimeout(ctx, 10*time.Second)
		discResult, discErr := adapter.DetectDiscount(recheckCtx, siteCfg, req.TorrentID)
		recheckCancel()
		if discErr != nil {
			// §59.732: 复检 404 → Error 路径〔触发 §59.731 consumer 的
			// expired 终态〕——同 tid 永久终局不回锅〔天空 646888 复检
			// 循环实证〕。
			if IsNotFoundDownloadErr(discErr) {
				result.Error = fmt.Errorf("discount recheck: %w", discErr)
				return result
			}
			// §59.321: 复检失败≠不免费（网络错家族）——Retryable 让消费方
			// 标 blocked 重推，杜绝"网络坏→静默丢弃→seen 终态永不重试"
			// （243 keepfrds 十种滞留 seen 案根因）。
			result.SkipReason = "discount recheck failed"
			result.Retryable = true
			return result
		}
		if discResult == nil || !discResult.Level.IsFree() {
			result.SkipReason = "free status expired before push"
			return result
		}
	}

	if req.HasHR {
		hrStrategy := "protect"
		if siteCfg.HRStrategy == "skip" || siteCfg.HRStrategy == "ignore" {
			hrStrategy = siteCfg.HRStrategy
		}
		if hrStrategy == "protect" {
			result.SkipReason = "HR protected, skipping"
			return result
		}
	}

	// §59.374 B1: 下载 .torrent 自动重推 3 次（退避 2/5/10s 总 17s）——
	// 网络类瞬态超时自愈（243 龙之家直连慢 11% 间歇超时案）；幂等安全
	// （下载器自动校验）。Skip 类不进本段（语义不变）。
	var torrentData []byte
	err = nil
	if len(req.TorrentData) > 0 {
		// §59.515 刀4 D2: 站方回传终版种子直用（好大 return_torrent_base64
		// 通道）——跳过下载与退避重试（数据已在手·无需网络往返）。
		torrentData = req.TorrentData
	} else {
		dlBackoffs := []time.Duration{0, 2 * time.Second, 5 * time.Second, 10 * time.Second}
		for i, backoff := range dlBackoffs {
			if backoff > 0 {
				select {
				case <-time.After(backoff):
				case <-ctx.Done():
					result.Error = fmt.Errorf("download torrent (retry %d): ctx canceled: %w", i, ctx.Err())
					return result
				}
			}
			// §59.727: feed enclosure 直链优先（per-torrent sign——模板拼 URL
			// 缺 sign 恒 404 的根修）。adapter 实现可选能力即直下；miss 走
			// adapter 模板旧链（语义不变）。
			dlCtx, dlCancel := context.WithTimeout(ctx, 30*time.Second)
			if req.DownloadURL != "" {
				if ud, ok := adapter.(URLDownloader); ok {
					p.logger.Debug("push: downloading via feed enclosure URL",
						zap.String("site", req.SiteName),
						zap.String("torrent_id", req.TorrentID))
					torrentData, err = ud.DownloadTorrentByURL(dlCtx, siteCfg, req.DownloadURL)
				} else {
					p.logger.Debug("push: adapter lacks URLDownloader, fallback to template",
						zap.String("site", req.SiteName))
				}
			}
			dlCancel()
			if err == nil && len(torrentData) > 0 {
				break
			}
			// §59.752/V-1933-01: 直链 404 不再直接终局——签名过期/清理的
			// enclosure 404 模板路径仍可恢复（§59.727「直下失败走模板」
			// 语义——仅模板路 404 才终局：种子真删的权威判定）。
			// miss/失败走模板旧链（重试退避语义不变）
			dlCtx2, dlCancel2 := context.WithTimeout(ctx, 30*time.Second)
			torrentData, err = adapter.DownloadTorrent(dlCtx2, siteCfg, req.TorrentID)
			dlCancel2()
			if err == nil && len(torrentData) > 0 {
				break
			}
			// §59.730: 404 熔断（模板路——种子不存在权威判定）——同款
			// 直接终止不烧 2/5/10s 三轮。
			if IsNotFoundDownloadErr(err) {
				result.Error = fmt.Errorf("download torrent: %w", err)
				return result
			}
			if i == len(dlBackoffs)-1 {
				// §59.374 回归修复：err==nil 且空数据时 %w wrap nil 会产出
				// "%!w(<nil>)" 脏消息——synthetic error 兜底
				if err == nil {
					err = errors.New("empty torrent data")
				}
				result.Error = fmt.Errorf("download torrent: %w (已自动重推 3 次)", err)
				return result
			}
			p.logger.Warn("push: download torrent retry",
				zap.String("site", req.SiteName),
				zap.String("torrent_id", req.TorrentID),
				zap.Int("attempt", i+1), zap.Duration("next_backoff", dlBackoffs[i+1]),
				zap.Error(err))
		}
	}
	// §59.159 四轮定案（用户）：加种 id 唯一来源=发布成功页 302 权威——下载源
	// 正确即无需校验（body fallback 已删，52394 误推源头不存在了）。
	// 仅记录站方改写导致的 hash 变化（NP 转发改种常态——三例实证）。
	var newMeta *fingerprint.TorrentMeta
	if fm, ferr := fingerprint.ComputeFromTorrent(torrentData); ferr == nil && fm != nil {
		newMeta = fm
		if req.InfoHash != "" && fm.InfoHash != req.InfoHash {
			p.logger.Info("push: infohash changed by site (torrent rewritten)",
				zap.String("source", req.InfoHash), zap.String("actual", fm.InfoHash),
				zap.String("torrent_id", req.TorrentID))
			result.InfoHash = fm.InfoHash
		}
	}

	opts := model.AddTorrentOptions{
		SavePath: req.SavePath,
		Category: req.Category,
		Paused:   req.AddPaused,
		AutoTMM:  req.AutoTMM,
	}
	// §59.650: qb 跳过校验接线——开关（ClientConfig.SkipChecking）开 →
	// state 门判定（锚定种做种态=资源完整硬证据）→ 过则带 skip_checking；
	// 不过（非做种态/不存在/查询失败）安全降级（qb 自己校验=现状路径）。
	// 虚假做种防线：qb skip_checking→lt seed_mode（qb 源码「Skip checking
	// and directly start seeding」——无文件也做种）；state 门保证「资源
	// 完整已验证」前提下才 skip。tr 天然忽略（opts 零消费+4.x 内建嗅探）。
	// §59.798: 一级锚 miss 后二级锚（同 save_path 做种态候选逐颗导出比对
	// PiecesHash+FilesHash+Name——数据在场数学证明，源种在与不在无关）。
	opts.SkipChecking = p.resolveSkipChecking(ctx, req, dlClient, newMeta)
	if req.Tags != "" {
		opts.Tags = strings.Split(req.Tags, ",")
	}
	if req.UploadLimitKB > 0 {
		opts.UploadLimit = req.UploadLimitKB * 1024
	}
	if req.DownloadLimitKB > 0 {
		opts.DownloadLimit = req.DownloadLimitKB * 1024
	}

	// §59.374 B1: 加种自动重推 3 次（下载器瞬态错自愈——幂等：重复种
	// 下载器自动校验拒绝，无副作用）
	var addResult *model.AddResult
	err = nil
	addBackoffs := []time.Duration{0, 2 * time.Second, 5 * time.Second, 10 * time.Second}
	for i, backoff := range addBackoffs {
		if backoff > 0 {
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				result.Error = fmt.Errorf("add from file (retry %d): ctx canceled: %w", i, ctx.Err())
				return result
			}
		}
		addResult, err = dlClient.AddFromFile(ctx, torrentData, opts)
		if err == nil {
			break
		}
		if i == len(addBackoffs)-1 {
			result.Error = fmt.Errorf("add from file: %w (已自动重推 3 次)", err)
			return result
		}
		p.logger.Warn("push: add from file retry",
			zap.Uint("client_uid", req.ClientUID),
			zap.Int("attempt", i+1), zap.Duration("next_backoff", addBackoffs[i+1]),
			zap.Error(err))
	}

	if addResult != nil && addResult.InfoHash != "" && addResult.InfoHash != req.InfoHash {
		p.logger.Info("push: info_hash mismatch, using actual hash",
			zap.String("expected", req.InfoHash),
			zap.String("actual", addResult.InfoHash),
			zap.String("site", req.SiteName),
			zap.String("torrent_id", req.TorrentID))
		result.InfoHash = addResult.InfoHash
	} else if addResult != nil && addResult.InfoHash != "" {
		result.InfoHash = addResult.InfoHash
	}

	result.Success = true
	p.logger.Debug("push: torrent pushed successfully",
		zap.Uint("client_uid", req.ClientUID),
		zap.String("info_hash", result.InfoHash),
		zap.String("site", req.SiteName),
		zap.String("torrent_id", req.TorrentID))

	return result
}

func (p *Pusher) PushBatch(ctx context.Context, reqs []*PushRequest) []*PushResult {
	results := make([]*PushResult, 0, len(reqs))
	for _, req := range reqs {
		select {
		case <-ctx.Done():
			results = append(results, &PushResult{Error: ctx.Err()})
			return results
		default:
		}
		r := p.Push(ctx, req)
		results = append(results, r)
	}
	return results
}

func (p *Pusher) GetClientRole(ctx context.Context, clientID string) string {
	if idNum, idErr := parseUint(clientID); idErr == nil {
		var cfg model.ClientConfig
		if err := p.db.WithContext(ctx).Where("id = ?", idNum).First(&cfg).Error; err == nil {
			return cfg.Role
		}
	}
	return ""
}

// parseUint §59.552: 内部委托 util.ParseUint（手写逐字符版溢出静默回绕已
// 修正——现溢出报错）；错误文案保持原样（外部可观察行为不变）。
func parseUint(s string) (uint, error) {
	v, err := util.ParseUint(s)
	if err != nil {
		return 0, fmt.Errorf("not a number")
	}
	return v, nil
}

// resolveSkipChecking §59.650: 推种 skip_checking 决策（state 门防线）。
// 依据双柱：①锚定种（源种）做种态=qb 完整校验过的硬证据 ②piece 兼容
// （辅种 pieces_hash 匹配=piece 布局相同·发布站方种=改 announce 不改
// piece）。锚定种=源种 hash（发布/自动发布=req.InfoHash——发布前提=
// 源种在下载器；辅种链的 opts 由 inject 侧独立接线〔复用 :168 查询〕
// ——本函数覆盖 pusher 直连场景）。
// anchorQuerier §59.650: 锚定种查询最小接口（依赖收窄——测试 fake 零
// mock 负担〔Go 隐式接口〕）。
type anchorQuerier interface {
	GetTorrentByHash(ctx context.Context, hash string) (*model.TorrentInfo, error)
}

// IsNotFoundDownloadErr §59.730: 下载 404 判定（AppError 31006 notFound
// 家族 / 文本兜底）——用户机制「PT 站不在重发也是换 id」→ 404=同 tid
// 永久终局，B1 重试循环遇此直接终止（单次请求成本 4→1）。
// §59.731 导出：consumer〔blocked 回锅链〕复用——404 推送失败→seen 标
// expired 终态〔第三循环堵死〕。
func IsNotFoundDownloadErr(err error) bool {
	if err == nil {
		return false
	}
	var appErr *model.AppError
	if errors.As(err, &appErr) && appErr.Code == 31006 {
		return true
	}
	// §59.752/V-1933-02: 大小写不敏感（原 "Not Found" 对 404 not found/
	// 404 NOT FOUND 常见小写/大写文本漏判——熔断失效继续三轮重试）。
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "种子不存在") || strings.Contains(msg, "not found")
}

func (p *Pusher) resolveSkipChecking(ctx context.Context, req *PushRequest, dlClient anchorQuerier, newMeta *fingerprint.TorrentMeta) bool {
	// 开关层：ClientConfig.SkipChecking（§59.251 id 查询铁律）
	var cfg model.ClientConfig
	if p.db == nil || req.ClientUID == 0 {
		return false
	}
	if err := p.db.WithContext(ctx).First(&cfg, req.ClientUID).Error; err != nil {
		p.logger.Warn("skip_checking: read client config failed, fallback to verify",
			zap.Uint("client_uid", req.ClientUID), zap.Error(err))
		return false
	}
	if !cfg.SkipChecking {
		return false // 开关关——零影响（现状路径）
	}
	// 也不是 qb 时零操作（tr 天然忽略——防御双保险）
	if cfg.Type != "qbittorrent" {
		return false
	}
	// state 门：锚定种（源种）做种态判定
	if req.InfoHash == "" {
		p.logger.Warn("skip_checking: no anchor hash, fallback to verify",
			zap.Uint("client_uid", req.ClientUID))
		return false
	}
	anchor, err := dlClient.GetTorrentByHash(ctx, req.InfoHash)
	if err != nil || anchor == nil {
		p.logger.Info("skip_checking: anchor torrent not found, fallback to path anchor",
			zap.Uint("client_uid", req.ClientUID), zap.String("anchor", req.InfoHash))
		// §59.798: 一级锚 miss → 二级锚（同 save_path 做种态候选逐颗
		// 导出比对 PiecesHash+FilesHash+Name——数据在场数学证明）。
		return p.resolveSkipCheckingByPath(ctx, req, dlClient, newMeta)
	}
	if !model.SeedReadyState(anchor.State) {
		p.logger.Info("skip_checking: anchor not in seed-ready state, fallback to verify",
			zap.Uint("client_uid", req.ClientUID), zap.String("anchor", req.InfoHash),
			zap.String("state", anchor.State))
		return false
	}
	p.logger.Info("skip_checking applied (anchor seed-ready)",
		zap.Uint("client_uid", req.ClientUID), zap.String("anchor", req.InfoHash),
		zap.String("state", anchor.State))
	return true
}

// pathAnchorQuerier §59.798: 二级锚最小依赖（comma-ok 断言——TR 等不满足
// 即降级；cfg.Type==qbittorrent 前置已挡，防御双保险）。QBClient 现成实现。
type pathAnchorQuerier interface {
	GetTorrentsByPath(ctx context.Context, savePath string) ([]*model.TorrentInfo, error)
	ExportTorrent(ctx context.Context, hash string) ([]byte, error)
}

// resolveSkipCheckingByPath §59.798: 二级锚定——同 save_path 做种态候选
// 逐颗导出比对 PiecesHash（数据字节+piece size+文件顺序）+FilesHash
// （相对路径+大小）+Name（根目录面），全等=新种期望磁盘路径与锚种校验
// 过数据完全重合 → 数据在场数学证明 → skip。任一不等/无候选/失败 →
// 回退校验（虚假做种防线不放松）。
func (p *Pusher) resolveSkipCheckingByPath(ctx context.Context, req *PushRequest, dlClient anchorQuerier, newMeta *fingerprint.TorrentMeta) bool {
	// newMeta 非 nil ⟺ Push 链种子已下载且解析成功（:275 指纹）——
	// nil/无 pieces（v2-hybrid）直接回退。
	if req.SavePath == "" || newMeta == nil || newMeta.PiecesHash == "" {
		p.logger.Info("skip_checking: path anchor skipped (missing savepath/meta)",
			zap.Uint("client_uid", req.ClientUID))
		return false
	}
	pq, ok := dlClient.(pathAnchorQuerier)
	if !ok {
		p.logger.Info("skip_checking: client not path-anchor capable, fallback to verify",
			zap.Uint("client_uid", req.ClientUID))
		return false
	}
	cands, err := pq.GetTorrentsByPath(ctx, req.SavePath)
	if err != nil {
		p.logger.Warn("skip_checking: path anchor query failed, fallback to verify",
			zap.Uint("client_uid", req.ClientUID), zap.String("save_path", req.SavePath), zap.Error(err))
		return false
	}
	for _, c := range cands {
		if c == nil || !model.SeedReadyState(c.State) {
			continue
		}
		if c.Name != newMeta.Name {
			continue
		}
		anchorBytes, err := pq.ExportTorrent(ctx, c.Hash)
		if err != nil || len(anchorBytes) == 0 {
			p.logger.Warn("skip_checking: path anchor export failed",
				zap.Uint("client_uid", req.ClientUID), zap.String("anchor", c.Hash), zap.Error(err))
			continue
		}
		am, err := fingerprint.ComputeFromTorrent(anchorBytes)
		if err != nil || am == nil {
			// §59.798 顺刀: 解析失败可观测（原静默 continue——唯一盲点）。
			p.logger.Warn("skip_checking: path anchor fingerprint compute failed",
				zap.Uint("client_uid", req.ClientUID), zap.String("anchor", c.Hash), zap.Error(err))
			continue
		}
		if am.PiecesHash == newMeta.PiecesHash && am.FilesHash == newMeta.FilesHash && am.Name == newMeta.Name {
			p.logger.Info("skip_checking applied (path anchor: pieces+files+name match)",
				zap.Uint("client_uid", req.ClientUID), zap.String("anchor", c.Hash),
				zap.String("save_path", req.SavePath))
			return true
		}
		p.logger.Info("skip_checking: path anchor fingerprint mismatch",
			zap.Uint("client_uid", req.ClientUID), zap.String("anchor", c.Hash))
	}
	p.logger.Info("skip_checking: no path anchor matched, fallback to verify",
		zap.Uint("client_uid", req.ClientUID), zap.String("save_path", req.SavePath),
		zap.Int("candidates", len(cands)))
	return false
}
