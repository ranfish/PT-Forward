package metadata

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/ranfish/pt-forward/internal/fingerprint"
	"github.com/ranfish/pt-forward/internal/imagehost"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ranfish/pt-forward/internal/metadata/extract"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/reseed"
	"github.com/ranfish/pt-forward/internal/setting"
	"github.com/ranfish/pt-forward/internal/site"
	"github.com/ranfish/pt-forward/internal/titleparser"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type SiteAdapterProvider interface {
	GetAdapter(ctx context.Context, siteName string) (model.SiteAdapter, error)
	GetSiteConfig(ctx context.Context, siteName string) (*model.SiteConfig, error)
}

type Fetcher struct {
	db           *gorm.DB
	logger       *zap.Logger
	siteProvider SiteAdapterProvider
	settingsRepo *setting.Repository

	// §59.746: 副标题过滤（NewFetcher 内部构造——零签名变化·调用方零
	// 改动；repo 为 nil〔测试构造〕时 Filter 跳过保持旧行为）。
	subtitleFilter *SubtitleFilter

	// §59.330 P4 补丁：IYUU 兜底最后候选错误（瞬态分类穿透链尾）
	mu          sync.Mutex
	lastIYUUErr error

	// §59.341 ②（方案 a）: PTGen 可行性回调——IYUU 候选循环内
	// "获取成功但 PTGen 不可行"换下一候选（与 handler 簇循环同判定）。
	// nil 时不过滤（未装配）。
	PTGenViable func(ctx context.Context, meta *model.TorrentMetadata) bool

	// §59.542 刀3 补: 声明过滤回调——获取链（FetchAndStore 直落库路径·
	// 批量/簇自动获取）的 statement 回流剥除挂点。此链不经发布 handler
	// （3105 的 Filter）·Pope 案实证回流声明从该路径落库（#0000ff 原文
	// 295 颗）。nil 时不过滤（未装配——测试/离线驱动场景）。
	DeclFilter func(ctx context.Context, statement string) string

	// §59.485: 音乐封面转存图床（唯一白名单 pixhost·其余全转存——
	// 系统资产单一化；nil=未注入跳过）
	imageHostMgr *imagehost.Manager
}

// SetImageHostManager §59.485: 音乐封面转存图床注入（pipeline 同款
// Setter 模式——main 组装处调用）。
// filterDecl §59.542 刀3 补: 获取链声明过滤（DeclFilter 回调包装——
// nil 未装配时原样返回·测试/离线驱动场景零行为）。
func (f *Fetcher) filterDecl(ctx context.Context, statement string) string {
	if f.DeclFilter == nil || statement == "" {
		return statement
	}
	return f.DeclFilter(ctx, statement)
}

func (f *Fetcher) SetImageHostManager(mgr *imagehost.Manager) {
	f.imageHostMgr = mgr
}

func NewFetcher(db *gorm.DB, logger *zap.Logger, siteProvider SiteAdapterProvider, settingsRepo *setting.Repository) *Fetcher {
	return &Fetcher{
		db:             db,
		logger:         logger.With(zap.String("component", "metadata")),
		siteProvider:   siteProvider,
		settingsRepo:   settingsRepo,
		subtitleFilter: NewSubtitleFilter(settingsRepo, logger),
	}
}

// isSourceScreenshotExcluded §59.137: 源站截图不可信判定——朋友站详情图为
// "资源原图 vs 站点压制"对比图，非资源真实画面。特化站点采集层不落 screenshots 列
// （写侧单点丢弃，任何失败路径都不可能流到发布），截图只走本地 mpv/远程留空。
// settings 为 nil（测试构造）时返回 false 保持旧行为。
func (f *Fetcher) isSourceScreenshotExcluded(ctx context.Context, siteName string) bool {
	if f.settingsRepo == nil || siteName == "" {
		return false
	}
	raw, err := f.settingsRepo.Get(ctx, setting.KeyScreenshotSourceExcludedSites)
	if err != nil || raw == "" {
		return false
	}
	for _, s := range strings.Split(raw, ",") {
		if strings.TrimSpace(s) == siteName {
			return true
		}
	}
	return false
}

// SetEngine 已弃用（§56.13 方案 B：Engine 注入到 adapter.Factory，不再需要 fetcher 持有）。
// 保留为空操作避免破坏外部调用。
func (f *Fetcher) SetEngine(_ *extract.Engine) {}

// FetchAndStoreDirect §59.61: comment 直达入口——拉详情后 D3-C 标题轻校验
// （不过则报错，调用方降级下一 tid 来源/搜索）。sourceName = 本地种子名。
// §59.65: 内部改走 FetchFromSiteNoFallback——老 FetchAndStore 内嵌 IYUU 兜底
// 会抢跑调用方降级链（The.Boys 实锤: 朋友抖动 → 克隆 iyuu_cache 覆盖源站语义，
// 簇内 zmpt/青蛙等 comment 直达凭证全浪费）。直达失败必须原样报错。
func (f *Fetcher) FetchAndStoreDirect(ctx context.Context, infoHash, siteName, torrentID, sourceName string) (*model.TorrentMetadata, error) {
	// §59.476 先验后存：原路径 FetchFromSiteNoFallback 内嵌 store 在 D3
	// 之前——标题不相关拒绝时行已落库（12 环境 Tiesto 串种案：车站 tid
	// 跨站撞号·韩剧元数据污染音乐 hash 名下且残留）。重构=fetchFromSite
	// 裸取 → D3/hash 终审 → 通过才 store。FetchFromSiteNoFallback 保持
	// 原语义（其它调用方零变化）。
	meta, err := f.fetchFromSite(ctx, infoHash, siteName, torrentID, "rss_detail")
	if err != nil {
		return nil, err
	}
	// D3=C 轻校验：标题相关性（不校验 size/分辨率——元数据版本不敏感）
	if meta != nil && meta.Title != "" && sourceName != "" {
		if !reseed.TitleRelevant(sourceName, meta.Title) {
			// §59.252 A：hash 终审——站方标题字段可噪声（重命名/译名/标错），
			// .torrent 的 infohash 是数学权威（木星案 USA/CEE 实证）。下载比对：
			// 相等=铁证放行（fetch_source=hash_verified）；不等/失败=维持 D3 拒绝。
			if tm := f.hashVerifyDirect(ctx, siteName, torrentID, infoHash); tm != nil {
				f.logger.Info("direct fetch hash-verified (D3 override)",
					zap.String("site", siteName),
					zap.String("torrent_id", torrentID),
					zap.String("raw_name", tm.Name[:min(len(tm.Name), 60)]))
				meta.FetchSource = "hash_verified"
				meta.TorrentRawName = tm.Name // §59.252 C：原始名落库
			} else {
				f.logger.Warn("direct fetch title mismatch (D3 reject, row NOT stored)",
					zap.String("site", siteName),
					zap.String("torrent_id", torrentID),
					zap.String("source", sourceName[:min(len(sourceName), 50)]),
					zap.String("detail", meta.Title[:min(len(meta.Title), 50)]))
				return nil, fmt.Errorf("直达标题不相关（D3 拒绝, tid=%s）", torrentID)
			}
		}
	}
	if err := f.store(ctx, meta); err != nil {
		return nil, fmt.Errorf("store metadata: %w", err)
	}
	return meta, nil
}

// hashVerifyDirect §59.252 A：下载 tid 的 .torrent 解析 infohash 终审。
// 下载失败/解析失败/hash 不等 → nil（调用方维持 D3 拒绝）。
func (f *Fetcher) hashVerifyDirect(ctx context.Context, siteName, torrentID, wantHash string) *fingerprint.TorrentMeta {
	if f.siteProvider == nil || torrentID == "" || wantHash == "" {
		return nil
	}
	adapter, err := f.siteProvider.GetAdapter(ctx, siteName)
	if err != nil {
		return nil
	}
	config, err := f.siteProvider.GetSiteConfig(ctx, siteName)
	if err != nil || config == nil {
		return nil
	}
	dlCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	data, err := adapter.DownloadTorrent(dlCtx, config, torrentID)
	if err != nil || len(data) == 0 {
		f.logger.Debug("hash verify: download torrent failed",
			zap.String("site", siteName), zap.String("torrent_id", torrentID), zap.Error(err))
		return nil
	}
	tm, err := fingerprint.ComputeFromTorrent(data)
	if err != nil {
		return nil
	}
	if !strings.EqualFold(tm.InfoHash, wantHash) {
		f.logger.Info("hash verify: mismatch",
			zap.String("site", siteName), zap.String("torrent_id", torrentID),
			zap.String("want", wantHash), zap.String("got", tm.InfoHash))
		return nil
	}
	return tm
}

// FetchFromSiteNoFallback §59.65: 单站直取（fetch_source=rss_detail），失败报错
// ——不内嵌 IYUU 兜底。降级序由调用方编排（§59.61 七章 + 附6）。
func (f *Fetcher) FetchFromSiteNoFallback(ctx context.Context, infoHash, siteName, torrentID string) (*model.TorrentMetadata, error) {
	if infoHash == "" || siteName == "" || torrentID == "" {
		return nil, fmt.Errorf("info_hash, site_name, torrent_id are required")
	}
	meta, err := f.fetchFromSite(ctx, infoHash, siteName, torrentID, "rss_detail")
	if err != nil {
		return nil, err
	}
	if err := f.store(ctx, meta); err != nil {
		return nil, fmt.Errorf("store metadata: %w", err)
	}
	return meta, nil
}

// FetchAndStoreIYUU §59.65: IYUU coverage 兜底公开化——降级链最后一环
// （老 FetchAndStore 内嵌私有版抢跑问题已摘除直达链；本方法供调用方显式编排）。
// §59.337: excludeSites 变参化——排除"本次已试站全集"（层选源站+簇直达
// 试过的站），避免重复直达已失败站烧预算（原单站排除盲区）。
func (f *Fetcher) FetchAndStoreIYUU(ctx context.Context, infoHash string, excludeSites []string, sourceLocalMI ...string) (*model.TorrentMetadata, error) {
	meta := f.fetchWithIYUUFallback(ctx, infoHash, excludeSites, sourceLocalMI...)
	if meta == nil {
		// §59.330 P4 补丁：exhausted 携带最后候选错误链——批量瞬态分类
		// （isTransientFetchErr）依赖错误串判定，链尾裸 hash 丢失上游
		// 瞬态语义（243 实证：keepfrds 全断期 16 冻结零 deferred——
		// 瞬态被 exhausted 包装后分类 miss）。
		f.mu.Lock()
		last := f.lastIYUUErr
		f.lastIYUUErr = nil
		f.mu.Unlock()
		if last != nil {
			return nil, fmt.Errorf("iyuu fallback exhausted: %s; last: %w", infoHash, last)
		}
		return nil, fmt.Errorf("iyuu fallback exhausted: %s", infoHash)
	}
	if err := f.store(ctx, meta); err != nil {
		return nil, fmt.Errorf("store metadata: %w", err)
	}
	return meta, nil
}

// FetchAndStore 反查 tid 后从站点采集。
// sourceLocalMI §59.348 C 互斥门：非空=本地已判定非原盘（isLocal && !isDisc
// && MI 分析成功 三合一）——detail.BDInfo 拒收（infohash 同一性：本地文件
// 结构=种子结构，本地判定否决源站声明）。空=远程/未知，采集照收（§59.319
// 附四远程原盘场景零破坏）。
func (f *Fetcher) FetchAndStore(ctx context.Context, infoHash, siteName, torrentID string, sourceLocalMI ...string) (*model.TorrentMetadata, error) {
	if infoHash == "" || siteName == "" || torrentID == "" {
		return nil, fmt.Errorf("info_hash, site_name, torrent_id are required")
	}

	fetchLocalMI := ""
	if len(sourceLocalMI) > 0 {
		fetchLocalMI = sourceLocalMI[0]
	}
	meta, err := f.fetchFromSite(ctx, infoHash, siteName, torrentID, "rss_detail", fetchLocalMI)
	if err != nil {
		f.logger.Debug("primary site fetch failed, trying IYUU fallback",
			zap.String("site", siteName),
			zap.String("info_hash", infoHash),
			zap.Error(err))

		meta = f.fetchWithIYUUFallback(ctx, infoHash, []string{siteName}, sourceLocalMI...)
		if meta == nil {
			return nil, fmt.Errorf("all fetch attempts failed: primary=%w", err)
		}
	}

	if err := f.store(ctx, meta); err != nil {
		return nil, fmt.Errorf("store metadata: %w", err)
	}

	// §59.863: fetch 落库时刻锚（242 两案时间线起点）debug→info——低频
	// 单行（120 条/天·242 实测）·考古锚 info 级全保。
	f.logger.Info("metadata fetched and stored",
		zap.String("info_hash", infoHash),
		zap.String("site_name", siteName),
		zap.String("standard_type", meta.StandardType),
		zap.String("fetch_source", meta.FetchSource))

	return meta, nil
}

// FetchAndStoreBySearch 无 tid 时通过 L2 搜索反查 tid，再调 FetchAndStore。
// §56.33 决策 A（方案 A）：复用 reseed.SearchAndVerifyMatch（辅种 L2 搜索能力）。
// 调用时机（D1 tid 链的最后兜底）：前端传值 / coverage / torrent_metadata.TorrentID 都没拿到 tid 时。
//
// 参数：
//   - torrentName: 下载器种子名（用于提取搜索关键词 + 制作组）
//   - size: 种子大小（字节，用于 L2 搜索过滤，0 表示不按 size 过滤）
//   - sourceLocalMI: 源侧本地文件 MediaInfo（§59.36 修订，可选）——音频 token
//     冲突时做 MI 仲裁；空则降级 skipAudio 放行（v0.0.644 行为）。
//
// 返回：反查到 tid 并采集成功 → *TorrentMetadata；反查失败 → nil, error
func (f *Fetcher) FetchAndStoreBySearch(ctx context.Context, infoHash, siteName, torrentName string, size int64, sourceLocalMI ...string) (*model.TorrentMetadata, error) {
	localMI := ""
	if len(sourceLocalMI) > 0 {
		localMI = sourceLocalMI[0]
	}
	// §59.234 ①: 可选第二变参=关键词组名后缀——提取管道后追加
	// （直接附加到 torrentName 会被提取层剥除组名尾段——实测 kw 不变）。
	// 组映射确定源站场景：站方标题必含组名（强区分词精确锚定官组版）。
	keywordGroupSuffix := ""
	if len(sourceLocalMI) > 1 {
		keywordGroupSuffix = sourceLocalMI[1]
	}
	// §59.474: 可选第三变参=isMusicSeed（音乐链统一管道——keyword
	// 用 ExtractMusicSearchKeyword 替代影视提取·groupName 置空·
	// 两轮搜索：保年版主搜→0 结果→剥年版 fallback）
	// §59.477 P2: "music" 标志改 slices.Contains 位置无关——原读变参
	// 第三位 [2]（musicFetchArgs 两参调用形态 [localMI,"music"] 恒 miss·
	// ④直达分支同站搜索音乐管道静默失效）
	isMusicSeed := false
	for _, v := range sourceLocalMI {
		if v == "music" {
			isMusicSeed = true
			break
		}
	}
	if infoHash == "" || siteName == "" || torrentName == "" {
		return nil, fmt.Errorf("info_hash, site_name, torrent_name are required")
	}
	if f.siteProvider == nil {
		return nil, fmt.Errorf("site provider not configured")
	}

	config, err := f.siteProvider.GetSiteConfig(ctx, siteName)
	if err != nil || config == nil {
		return nil, fmt.Errorf("get site config for %s: %w", siteName, err)
	}
	adapter, err := f.siteProvider.GetAdapter(ctx, siteName)
	if err != nil || adapter == nil {
		return nil, fmt.Errorf("get adapter for %s: %w", siteName, err)
	}

	keyword := ""
	groupName := ""
	if isMusicSeed {
		// §59.474: 音乐统一管道 v2——groupName 置空（验证层 4 处
		// groupName!="" 前置已证安全·门2 跳过）；keyword 走保年版
		// 主搜·0 结果 fallback 剥年版（§59.474 两轮设计）
		groupName = ""
		keyword = reseed.ExtractMusicSearchKeyword(torrentName, false)
		if keyword == "" {
			keyword = reseed.ExtractSearchKeyword(torrentName)
		}
	} else {
		keyword = reseed.ExtractSearchKeyword(torrentName)
		groupName = reseed.ExtractGroupName(torrentName)
	}
	if keyword == "" {
		return nil, fmt.Errorf("cannot extract search keyword from title: %s", torrentName)
	}
	// §59.234 ①: 组名后缀追加（已含不重复·音乐链 groupNameSuffix 恒空）
	if !isMusicSeed && keywordGroupSuffix != "" && !strings.Contains(strings.ToUpper(keyword), strings.ToUpper(keywordGroupSuffix)) {
		keyword = keyword + " " + keywordGroupSuffix
	}

	match, allResults, err := reseed.SearchAndVerifyMatchWithResults(ctx, adapter, config, keyword, groupName, size, torrentName)
	if err != nil {
		return nil, fmt.Errorf("L2 search failed on %s: %w", siteName, err)
	}

	// §59.474: 音乐两轮——保年版 0 结果→剥年版 fallback 重搜
	if match == nil && isMusicSeed {
		if stripKW := reseed.ExtractMusicSearchKeyword(torrentName, true); stripKW != "" && stripKW != keyword {
			if m2, _, err2 := reseed.SearchAndVerifyMatchWithResults(ctx, adapter, config, stripKW, "", size, torrentName); err2 == nil && m2 != nil {
				match = m2
			}
		}
	}
	// §59.486: 音乐第三轮——size 降序重搜（大合集场景：单词/短关键词命中
	// 100+ 候选·同体积真身被默认时间序排到第一页 50 截断之外（Monstercat
	// 77.8GB 案：真身 tid=72218 排 ~100 位）——size 序把同体积候选冲到最前
	// （站方 order_by=size 实证 72218 升至第 4 位）。仅音乐链（影视搜索
	// 排序语义零触碰）。
	if match == nil && isMusicSeed {
		// §59.486: 大上限重搜（150）——皇后单页全量 61 条无分页（page=1
		// 实证空返回·order_by 排序实证无效）·但解析器默认 50 上限把
		// "同体积真身排 60+ 位"（Monstercat 77.8GB 案 tid=72218 位次 61）
		// 截断丢弃——MaxResults 提高解析上限一次拿全。仅音乐链（影视
		// 搜索零触碰）。
		if r3, err3 := adapter.SearchTorrents(ctx, config, keyword, &model.SearchOptions{MaxResults: 150}); err3 == nil && len(r3) > 0 {
			if m3, _ := reseed.VerifyMatchWithTruncationCheckAndSource(r3, "", size, torrentName); m3 != nil {
				match = m3
			}
		}
	}

	// §59.36 修订: 主轮 + loose 轮的音频冲突候选收集（组名/相关性/其余字段全过，
	// 仅音频 token 冲突）→ MI 仲裁（源 local MI 可得时）或降级放行。
	// 源 local MI 可得且仲裁返回 nil = 全员 MI 不一致确定性出局（站内真无此
	// 音频版本）——此时不进 loose 轮（loose 的 skipAudio 豁免会推翻确定性判定，
	// 拿错版本元数据），直接失败。
	arbitratedOut := false
	if match == nil {
		var ambiguous []*reseed.L2MatchResult
		ambiguous = append(ambiguous, reseed.AudioConflictCandidates(allResults, groupName, size, torrentName)...)
		if len(ambiguous) > 0 {
			m := f.resolveAudioConflict(ctx, adapter, config, siteName, ambiguous, localMI)
			if m != nil {
				match = m
				f.logger.Info("FetchAndStoreBySearch: audio conflict resolved",
					zap.String("site", siteName),
					zap.String("torrent_id", m.TorrentID),
					zap.String("matched_title", m.Title),
					zap.Bool("mi_arbitrated", localMI != ""))
			} else if localMI != "" {
				arbitratedOut = true
				f.logger.Info("FetchAndStoreBySearch: audio conflict arbitrated out (MI mismatch)",
					zap.String("site", siteName),
					zap.Int("candidates", len(ambiguous)))
			}
		}
	}

	// §59.30 元数据获取宽松降级：size 校验失败（站内 REPACK 重发替换原版等
	// 同资源不同版本场景）时，仅按 标题相关性+组名+TechProfile 验证重试一轮。
	// 元数据（海报/声明/简介）与版本无关，可安全获取；注入校验由
	// ValidateInjection 独立兜底（§59.25），不受此放宽影响。
	// §59.36 修订: 仲裁确定性出局（arbitratedOut）时跳过——loose 的 skipAudio
	// 豁免（降级②路径）只服务"源 MI 不可得"场景，不得推翻 MI 仲裁判定。
	// §59.477: 音乐走独立宽松轮（SearchAndVerifyMusicLoose）——视频的
	// size 全豁免对音乐是毒害（"元数据与版本无关"=视频假设·音乐跨专辑=
	// 不同内容：Prince 专辑匹配 "[The 100 Greatest...]"案/Vol.41 分卷匹配
	// 61GB 全集案——29 离线驱动实证）。音乐门=标题强匹配+size 带 [0.25x,4x]。
	if match == nil && size > 0 && !arbitratedOut {
		if isMusicSeed {
			if m := reseed.SearchAndVerifyMusicLoose(ctx, adapter, config, keyword, torrentName, size); m != nil {
				match = m
				f.logger.Info("FetchAndStoreBySearch: music loose match (strong title + size band)",
					zap.String("site", siteName),
					zap.String("torrent_id", m.TorrentID),
					zap.String("matched_title", m.Title))
			}
		} else if m := reseed.SearchAndVerifyLoose(ctx, adapter, config, keyword, groupName, torrentName); m != nil {
			match = m
			f.logger.Info("FetchAndStoreBySearch: loose match (size skipped)",
				zap.String("site", siteName),
				zap.String("torrent_id", m.TorrentID),
				zap.String("matched_title", m.Title))
		}
	}

	// §59.849 刀C: 在脚下 token 截断回退——定制架构站（非 NP）标题库含大量
	// 法语/德语/别名形态，英语关键词系统性 miss（AND 语义对连字符复合词
	// 不友好·Notre Dame 搜不到 Notre-Dame brûle）。门控三重：siteName ==
	// "在脚下" + 非音乐 + 组名非空（无组名过滤时结果太泛）。触发条件：
	// match == nil（含零结果和有结果但验证失败——Bone Lake 实测 L3 有结果
	// 但无目标组需继续截断）。回退链：剥组名 → 逐级去尾 token → 每轮翻页
	// 补拉（最多 3 页）→ 组名出现 → 验证层精筛。全级耗尽 → 原错误路径。
	// 7 颗实测命中率 6/7=86%（1 颗站上确实无该版本）。
	if match == nil && siteName == "在脚下" && !isMusicSeed && groupName != "" {
		fallbackMatch := f.hdrouteTokenFallback(ctx, adapter, config, keyword, groupName, size, torrentName)
		if fallbackMatch != nil {
			match = fallbackMatch
			f.logger.Info("FetchAndStoreBySearch: hdroute token fallback hit",
				zap.String("site", siteName),
				zap.String("torrent_id", match.TorrentID),
				zap.String("matched_title", match.Title),
				zap.String("source_keyword", keyword))
		}
	}

	if match == nil {
		// §59.59 审计: 附搜索结果统计（区分"站内无结果"与"结果被验证拒绝"）
		return nil, fmt.Errorf("L2 search no match on %s (keyword=%s group=%s results=%d)", siteName, keyword, groupName, len(allResults))
	}

	f.logger.Debug("FetchAndStoreBySearch: tid resolved",
		zap.String("site", siteName),
		zap.String("torrent_id", match.TorrentID),
		zap.String("matched_title", match.Title))

	// §59.348 C 互斥门透传：BySearch 的 localMI 信号续传直达链
	// （回归审核抓漏——单测直测 buildMetadata 未覆盖链路透传）。
	return f.FetchAndStore(ctx, infoHash, siteName, match.TorrentID, localMI)
}

// hdrouteTokenFallback §59.849 刀C: 在脚下 token 截断回退——逐级去尾
// 重搜+翻页补拉+组名检查。7 颗实测命中率 86%（Mona Lisa L3 命中 / Dolly
// L1 命中 / Bone Lake L2 命中〔L3 有结果但无目标组需继续截断〕/ Notre
// Dame L1 命中 44 条含 badboy / WWII L1 命中 13 条含 iFPD / Uprising L2
// 命中 / Naked Weapon 全级未命中——站上确实无 BLoz 版）。
//
// 回退链设计：
//   ① 剥组名后缀（主关键词可能是 "xxx yyy badboy"——组名 AND 是常见 miss 源）
//   ② 逐级去尾 token（"Notre Dame on Fire 2022" → "Notre Dame on Fire" → ... → "Notre"）
//   ③ 每轮搜索最多 3 页翻页补拉（页不满 20 提前终止——在脚下单页 20 条）
//   ④ 组名出现 → VerifyMatchWithStatsAndSource 精筛（复用现有验证防线）
//   ⑤ 组在但验证失败 → 继续截断（更泛化可能找到更多候选）
//
// 请求预算：最多 5 截断级 × 3 页 = 15 轮 + 主搜索 1 轮 = 16 轮（45s 预算内）。
func (f *Fetcher) hdrouteTokenFallback(ctx context.Context, adapter model.SiteAdapter, config *model.SiteConfig, baseKeyword, groupName string, size int64, sourceTitle string) *reseed.L2MatchResult {
	// 剥组名后缀（如果有）
	kw := strings.TrimSpace(baseKeyword)
	groupLower := strings.ToLower(strings.TrimSpace(groupName))
	if groupLower != "" && strings.HasSuffix(strings.ToLower(kw), groupLower) {
		kw = strings.TrimSpace(kw[:len(kw)-len(strings.TrimSpace(groupName))])
	}

	tokens := strings.Fields(kw)
	if len(tokens) == 0 {
		return nil
	}

	for level := len(tokens); level >= 1; level-- {
		retryKW := strings.Join(tokens[:level], " ")
		if retryKW == "" || retryKW == baseKeyword {
			continue // 与主关键词相同（已搜过）
		}

		// 搜索（含翻页补拉·最多 3 页）
		var allResults []*model.SeedingSearchResult
		for page := 0; page < 3; page++ {
			var opts *model.SearchOptions
			if page > 0 {
				opts = &model.SearchOptions{Page: page}
			}
			results, err := adapter.SearchTorrents(ctx, config, retryKW, opts)
			if err != nil || len(results) == 0 {
				break
			}
			allResults = append(allResults, results...)

			// 页不满 → 无更多页
			if len(results) < 20 {
				break
			}
		}

		if len(allResults) == 0 {
			continue // 本级零结果 → 下一级
		}

		// 检查是否有目标组
		hasGroup := false
		for _, r := range allResults {
			if strings.Contains(strings.ToLower(r.Title), groupLower) {
				hasGroup = true
				break
			}
		}
		if hasGroup {
			f.logger.Debug("hdroute fallback: group found at level",
				zap.Int("level", level),
				zap.String("keyword", retryKW),
				zap.Int("results", len(allResults)))
			// 组命中 → 验证层精筛（复用现有防线：组名/标题/size/TechProfile）
			if m, _ := reseed.VerifyMatchWithStatsAndSource(allResults, groupName, size, sourceTitle); m != nil {
				return m
			}
			// 组在但验证失败 → 继续截断（更泛化可能找到更多候选）
		}
		// 无目标组 → 继续截断
	}
	return nil
}

// resolveAudioConflict §59.36 修订: 音频冲突候选 MI 仲裁。
// 候选 MI 现场抓详情页（tid 已知 +1 请求，音频冲突低频触发）；
// 源 local MI 可得走①仲裁，否则②盲放行（ResolveAudioConflict 内部处理）。
func (f *Fetcher) resolveAudioConflict(ctx context.Context, adapter model.SiteAdapter, config *model.SiteConfig, siteName string, candidates []*reseed.L2MatchResult, sourceLocalMI string) *reseed.L2MatchResult {
	// 仅源 local MI 可得时才需要候选 MI（②盲放行不抓详情页，省请求）
	candidateMI := map[string]string{}
	if sourceLocalMI != "" {
		for _, c := range candidates {
			detail, err := adapter.GetTorrentDetail(ctx, config, c.TorrentID)
			if err != nil || detail == nil {
				continue
			}
			if detail.MediaInfo != "" {
				candidateMI[c.TorrentID] = detail.MediaInfo
			}
		}
	}
	return reseed.ResolveAudioConflict(candidates, sourceLocalMI, candidateMI)
}

// fetchLocalMI §59.348 C 互斥门信号（见 FetchAndStore 文档）。
func (f *Fetcher) fetchFromSite(ctx context.Context, infoHash, siteName, torrentID, fetchSource string, fetchLocalMI ...string) (*model.TorrentMetadata, error) {
	if f.siteProvider == nil {
		return nil, fmt.Errorf("site provider not configured")
	}

	siteCfg, err := f.siteProvider.GetSiteConfig(ctx, siteName)
	if err != nil || siteCfg == nil {
		return nil, fmt.Errorf("get site config for %s: %w", siteName, err)
	}

	adapter, err := f.siteProvider.GetAdapter(ctx, siteName)
	if err != nil || adapter == nil {
		return nil, fmt.Errorf("get adapter for %s: %w", siteName, err)
	}

	detail, err := adapter.GetTorrentDetail(ctx, siteCfg, torrentID)
	if err != nil {
		return nil, fmt.Errorf("get torrent detail from %s: %w", siteName, err)
	}
	if detail == nil {
		return nil, fmt.Errorf("nil detail returned from %s", siteName)
	}

	// §59.26 方案 A: keepfrds（朋友站）title/subtitle 互换
	// 朋友站部分种子 title=中文格式化标题，subtitle=英文 v1.05 发种名。
	// 副标题非空时无条件互换（PTNexus 同款逻辑）。
	if strings.Contains(siteCfg.Domain, "keepfrds") {
		if detail.Subtitle != "" {
			detail.Title, detail.Subtitle = detail.Subtitle, detail.Title
		}
		// §59.162 禁转两态判定收口（列表行标记+详情发布时间——用户站点经验：
		// [禁转]=永久 / [ 限时禁转 ]=24h 窗到期自动放行）
		if limited, permanent, until := ClassifyNoTransfer(detail.RawListRow, detail.AddedAtText, time.Now()); limited || permanent {
			if permanent {
				if !containsFlag(detail.Flags, "禁转") {
					detail.Flags = append(detail.Flags, "禁转")
				}
			} else {
				if !containsFlag(detail.Flags, "限时禁转") {
					detail.Flags = append(detail.Flags, "限时禁转")
				}
				detail.NoTransferUntil = &until
			}
		}
	}

	// §59.369 附二: 深度站限转标签语义（rules.php 权威："限转标签种子发布
	// 72h 内严禁转载任何站"）——NoTransferUntil=详情页发布绝对时间+72h；
	// 72h 后的定向三站永久禁由 pipeline 名单拦（消费层两态完整语义）。
	if strings.Contains(siteCfg.Domain, "dstudio") {
		if containsFlag(detail.Flags, "限转") && detail.PublishedAt != nil {
			until := detail.PublishedAt.Add(72 * time.Hour)
			detail.NoTransferUntil = &until
		}
	}

	// §56.13 方案 B: adapter 内部已用 Engine 提取（如 NexusPHPAdapter）。
	// fetcher 不再调 Engine，仅做 titleparser 补全（fallback，针对 Engine 没提取到的字段）。
	fillDetailFromTitle(detail)

	// engineMeta 用于诊断（detail_source_json.extractor_info）
	engineMeta := extract.Meta{ExtractorName: "adapter.GetTorrentDetail"}
	if detail.EngineExtractorName != "" {
		engineMeta.ExtractorName = detail.EngineExtractorName
	}

	buildLocalMI := ""
	if len(fetchLocalMI) > 0 {
		buildLocalMI = fetchLocalMI[0]
	}
	// §59.485: 音乐封面转存单点（三站统一——detail 完成后落库前；
	// 仅音乐种∧封面非空∧非 pixhost 域触发·失败降级保留原 URL）
	f.rehostMusicCover(ctx, detail, siteCfg)
	meta := f.buildMetadata(ctx, infoHash, siteName, torrentID, detail, engineMeta, buildLocalMI)
	meta.FetchSource = fetchSource
	return meta, nil
}

// fillDetailFromTitle 用 titleparser 从详情页标题解析基本字段，补全 detail 中的空字段。
// 仅补全空字段（不覆盖 Engine 已提取的）。所有补全的字段经 LookupStandardKey 标准化。
//
// 两层提取（v0.0.244 新增第二层）：
//  1. titleparser.ParseTitle: 严格 scene 命名解析（resolution/codec/...）
//  2. titleparser.ExtractXXX: 宽松正则匹配（移植 auto_feed_js，能从任意文本提取）
//
// 适用场景：
//   - PTer 详情页"基本信息"聚合文本不含 codec/resolution（只有 type/size）
//   - 但 h1 标题含完整 scene 命名（"Ride or Die S01 2026 1080p AMZN WEB-DL H.264 DDP 5.1 Atmos-CMCTV"）
//   - titleparser 能从标题解析出 resolution/video_codec/audio_codec/release_group
//
// 字段语义映射（注意 detail.Source 实际语义是"媒介"）：
//   - detail.Resolution ← titleparser components.Resolution / ExtractResolution
//   - detail.Codec ← components.VideoCodec / ExtractCodec
//   - detail.AudioCodec ← components.AudioCodec / ExtractAudioCodec
//   - detail.ReleaseGroup ← components.ReleaseGroup
//   - detail.Source ← components.Medium / ExtractMedium（detail.Source 在 model 中语义=媒介）
func fillDetailFromTitle(detail *model.TorrentDetail) {
	title := strings.TrimSpace(detail.Title)
	if title == "" {
		return
	}
	c := titleparser.ParseTitle(title)
	if detail.Resolution == "" && c.Resolution != "" {
		if std := extract.LookupStandardKey("resolution", c.Resolution); std != "" {
			detail.Resolution = std
		} else {
			detail.Resolution = c.Resolution
		}
	}
	if detail.Codec == "" && c.VideoCodec != "" {
		if std := extract.LookupStandardKey("video_codec", c.VideoCodec); std != "" {
			detail.Codec = std
		} else {
			detail.Codec = c.VideoCodec
		}
	}
	if detail.AudioCodec == "" && c.AudioCodec != "" {
		if std := extract.LookupStandardKey("audio_codec", c.AudioCodec); std != "" {
			detail.AudioCodec = std
		} else {
			detail.AudioCodec = c.AudioCodec
		}
	}
	if detail.ReleaseGroup == "" && c.ReleaseGroup != "" {
		if std := extract.LookupStandardKey("team", c.ReleaseGroup); std != "" {
			detail.ReleaseGroup = std
		} else {
			detail.ReleaseGroup = c.ReleaseGroup
		}
	}
	// detail.Source 语义=媒介，titleparser components.Medium 是媒介
	if detail.Source == "" && c.Medium != "" {
		if std := extract.LookupStandardKey("medium", c.Medium); std != "" {
			detail.Source = std
		} else {
			detail.Source = c.Medium
		}
	}

	// 第二层 fallback（v0.0.244）: titleparser.ExtractXXX 从 title 宽松正则匹配。
	// 仅当 ParseTitle 没提取到时尝试（互补关系）。
	// 这些正则来自 auto_feed_js 实战验证，与 ParseTitle 的严格解析互补。
	if detail.Resolution == "" {
		if v := titleparser.ExtractResolution(title); v != "" {
			if std := extract.LookupStandardKey("resolution", v); std != "" {
				detail.Resolution = std
			} else {
				detail.Resolution = v
			}
		}
	}
	if detail.Codec == "" {
		if v := titleparser.ExtractCodec(title); v != "" {
			if std := extract.LookupStandardKey("video_codec", v); std != "" {
				detail.Codec = std
			} else {
				detail.Codec = v
			}
		}
	}
	if detail.AudioCodec == "" {
		if v := titleparser.ExtractAudioCodec(title); v != "" {
			if std := extract.LookupStandardKey("audio_codec", v); std != "" {
				detail.AudioCodec = std
			} else {
				detail.AudioCodec = v
			}
		}
	}
	if detail.Source == "" {
		if v := titleparser.ExtractMedium(title, title); v != "" {
			if std := extract.LookupStandardKey("medium", v); std != "" {
				detail.Source = std
			} else {
				detail.Source = v
			}
		}
	}
}

// deriveSiteCode 从 site.Domain 推导 site_code（如 pterclub.net → "pterclub"）。
// Engine.specialByCode 用此 key 匹配站点特殊提取器。
// §56.13 方案 B: deriveSiteCode 和 mergeSeedIntoDetail 已移到 adapter 包
// （adapter 内部调 Engine 时用）。

// fetchWithIYUUFallback §59.337: excludeSites 变参——读本地 coverage 缓存
// （confirmed_has + tid 非空，confidence DESC，限 5 候选）逐站直达。
// localMIOpt §59.348 C 互斥门信号透传（见 FetchAndStore 文档）。
func (f *Fetcher) fetchWithIYUUFallback(ctx context.Context, infoHash string, excludeSites []string, localMIOpt ...string) *model.TorrentMetadata {
	localMI := ""
	if len(localMIOpt) > 0 {
		localMI = localMIOpt[0]
	}
	// §59.478: 音乐链 IYUU 兜底限定音乐源站——非音乐站的同内容种（红豆饭案）
	// 只产影视形态数据（无 music 字段·必然不完整）。标记位与 BySearch 同约定
	// （slices.Contains 位置无关）。
	isMusic := false
	for _, v := range localMIOpt {
		if v == "music" {
			isMusic = true
			break
		}
	}

	var caches []model.SiteCoverageCache
	q := f.db.WithContext(ctx).
		Where("info_hash = ? AND status = ? AND torrent_id != ''",
			infoHash, model.CoverageConfirmedHas)
	if len(excludeSites) > 0 {
		q = q.Where("site_name NOT IN ?", excludeSites)
	}
	if err := q.Order("confidence DESC").
		Limit(5).
		Find(&caches).Error; err != nil || len(caches) == 0 {
		return nil
	}
	// §59.478: 音乐链缓存候选限定音乐源站——非音乐站同内容种（红豆饭案）
	// 只产影视形态数据。§59.482 复核恢复：§59.480 实时段重构时此块被
	// 误删（isMusic 无消费暴露）——v0.0.1366/1367 两版静默回归。
	if isMusic {
		filtered := make([]model.SiteCoverageCache, 0, len(caches))
		for _, c := range caches {
			if site.IsMusicSourceSite(c.SiteName) {
				filtered = append(filtered, c)
			}
		}
		if len(filtered) == 0 {
			return nil
		}
		caches = filtered
	}
	return f.tryCoverageCandidates(ctx, infoHash, caches, localMI)
}

// tryCoverageCandidates 逐站直达候选（§59.65 原循环体抽取——缓存/实时
// 候选共用；失败续试·PTGen 不可行续试·首个可行返回）。
func (f *Fetcher) tryCoverageCandidates(ctx context.Context, infoHash string, caches []model.SiteCoverageCache, localMI string) *model.TorrentMetadata {
	var lastErr error
	for _, c := range caches {
		f.logger.Debug("trying IYUU fallback site",
			zap.String("fallback_site", c.SiteName),
			zap.String("torrent_id", c.TorrentID),
			zap.String("info_hash", infoHash))

		meta, err := f.fetchFromSite(ctx, infoHash, c.SiteName, c.TorrentID, "iyuu_cache", localMI)
		if err != nil {
			lastErr = err
			f.logger.Debug("IYUU fallback site failed",
				zap.String("site", c.SiteName),
				zap.Error(err))
			continue
		}
		// §59.341 ②（方案 a）: 获取成功但 PTGen 不可行（站方数据质量差）
		// → 行保留，换下一 IYUU 候选
		if f.PTGenViable != nil && !f.PTGenViable(ctx, meta) {
			f.logger.Info("IYUU fallback site hit but ptgen not viable, trying next",
				zap.String("site", c.SiteName))
			continue
		}
		return meta
	}
	_ = lastErr // §59.330 P4 补丁：供调用方分类（见 FetchAndStoreIYUU）
	f.lastIYUUErr = lastErr
	return nil
}

// persistCoverageHits §59.480→§59.482: 覆盖命中回写 coverage 缓存
// （source=iyuu·confirmed_has·24h TTL）。§59.482 实时段回退后由
// handler 簇兄弟标题桥成功路径消费（皇后 tid 直达缓存化）。
func (f *Fetcher) persistCoverageHits(ctx context.Context, infoHash string, hits []model.CoverageHit) {
	now := time.Now()
	ttl := now.Add(24 * time.Hour)
	for _, h := range hits {
		if h.SiteName == "" || h.TorrentID == "" {
			continue
		}
		row := model.SiteCoverageCache{
			InfoHash: infoHash, SiteName: h.SiteName,
			Status: model.CoverageConfirmedHas, Source: model.CoverageSourceIYUU,
			TorrentID: h.TorrentID, Confidence: 1.0,
			QueriedAt: now, ExpiresAt: ttl,
		}
		// 17 刀2（v0.0.1668）: V-02 根修——①同指针别名（同 V-01·§56.33
		// 值副本修复形态）；②原 `.Error` 完全丢弃（数据库报错无日志无
		// 返回——与同文件 store 的错误处理对齐：皇后 tid 缓存写失败应可见
		// 而非静默丢失〔簇兄弟标题桥缓存化目的落空〕）。
		attrs := row
		if err := f.db.WithContext(ctx).
			Where("info_hash = ? AND site_name = ?", infoHash, h.SiteName).
			Assign(&attrs).
			FirstOrCreate(&row).Error; err != nil {
			f.logger.Warn("persistCoverageHits upsert failed",
				zap.String("info_hash", infoHash),
				zap.String("site", h.SiteName),
				zap.Error(err))
		}
	}
}

// localMI §59.348 C 互斥门：非空=本地已判定非原盘——detail.BDInfo 拒收。
func (f *Fetcher) buildMetadata(ctx context.Context, infoHash, siteName, torrentID string, detail *model.TorrentDetail, engineMeta extract.Meta, localMI string) *model.TorrentMetadata {
	now := time.Now()
	meta := &model.TorrentMetadata{
		InfoHash:  infoHash,
		SiteName:  siteName,
		TorrentID: torrentID,
		Title:     util.StripSiteOperationMarkers(detail.Title),
		// §59.746: 副标题双层过滤（Sanitizer 剥运营标记后串联——干净文本
		// 做尾段锚更准；RSS 自动链+手动链全覆盖·落库前单点生效）。
		Subtitle:          f.filterSubtitle(ctx, util.StripSiteOperationMarkers(detail.Subtitle)),
		SourceCategory:    detail.Category,
		SourceDescription: detail.Description,
		// §59.236 ③: desc 站方原文不保存——Description 只由主链
		// runMainlinePTGen 写 RawBBCode（我们的查询结果或空）
		Description: "",
		// §59.542 刀3 补: 获取链声明过滤——回流声明（我方发布产物被
		// 采集回来）在此剥除·与发布 handler 3105 同源词表。
		Statement:       f.filterDecl(ctx, detail.Statement),
		NoTransferUntil: detail.NoTransferUntil, // §59.162 限时禁转让渡截止
		Poster:          detail.PosterURL,
		IMDbURL:         detail.IMDbURL,
		DoubanURL:       detail.DoubanURL,
		TMDbURL:         detail.TMDbURL,
		FetchSource:     "rss_detail",
		FetchedAt:       now,
	}

	meta.StandardType = f.normalizeCategory(detail.Category)

	if len(detail.Tags) > 0 {
		// §59.73: 直采标签归一——DOM 显示名("特效"/"国语")→canonical，与推断产物
		// （InferFull 标准键）统一形态；miss 保留原文（自定义标签）。原样落库会与
		// 推断键混存（"特效"+"special_effects_subs" 双份同语义）。
		for i, t := range detail.Tags {
			detail.Tags[i] = titleparser.NormalizeTagDisplay(t)
		}
		if data, err := json.Marshal(detail.Tags); err == nil {
			meta.Tags = string(data)
		}
	}

	if len(detail.Flags) > 0 {
		if data, err := json.Marshal(detail.Flags); err == nil {
			meta.Flags = string(data)
		}
	}

	// §59.137: 特化站点（源截图不可信）写侧丢弃——对比图从不入库
	if excluded := f.isSourceScreenshotExcluded(context.Background(), siteName); excluded && len(detail.Screenshots) > 0 {
		f.logger.Info("source screenshots excluded (site policy)",
			zap.String("site", siteName),
			zap.Int("dropped", len(detail.Screenshots)))
	} else if len(detail.Screenshots) > 0 {
		if data, err := json.Marshal(detail.Screenshots); err == nil {
			meta.Screenshots = string(data)
		}
	}

	// §59.319 附四：源站 BDInfo 归位——站方原盘常把 BDInfo 贴 mediainfo
	// 字段/描述（列名 MI 内容 BDInfo，243 Mercy 馒头行 13841 字节实证）。
	// ①detail.BDInfo（extract 分流产物）此前只进 detail_source_json 侧账本，
	//   bd_info 列 fetch 恒不写——补写归位
	// ②detail.MediaInfo 实为 BDInfo 文本时（IsLikelyBDInfoText）转投 bd_info
	//   列，不落 SourceMediaInfo（否则同文本双列冗余）
	// 统一过 FormatBDInfoReport（源站形态带 [code]——与本地扫描同形态）。
	// 远程原盘经此 is_disc=true（前端 BDInfo 框/文案/发布链全对齐）。
	// §59.653 追记四（案 B'）：源站 BDI 不进 bd_info 列——列语义收紧
	// 为「本地铁证唯一存储」（onBDInfoScanDone 唯一写入者）。源站 BDI
	// 已在 DetailSourceJSON.BDInfo 持久化（JSON=纯源站快照）·TechTextOf
	// 的 L3 回退从 JSON 提取（§59.348 C 互斥门随之退役——列纯后源站
	// 想进也进不来）。原 :826-836 的 detail.BDInfo→meta.BDInfo 写入
	// 与 :838-842 的 BDI 形态转投全部删除。
	if detail.MediaInfo != "" && !extract.IsLikelyBDInfoText(detail.MediaInfo) {
		meta.SourceMediaInfo = detail.MediaInfo
		meta.MediaInfoSource = "source_site"
	}

	// §56.13 + §56.14 方案 B: 构建 detail_source_json。
	// detail 已经是 adapter 内部 Engine 提取的结果（含 SourceRegion 等），
	// DetailToSeed 会自动处理 detail.SourceRegion → seed.Source 的映射。
	seed := extract.DetailToSeed(detail)
	detailSource := SeedToDetailSource(seed, now, engineMeta)
	if data, err := json.Marshal(detailSource); err == nil {
		meta.DetailSourceJSON = string(data)
		// §59.577 刀1: Ⅰ级升列——站方发布页组名选择（标准键 team.xxx/
		// team.other/NOGROUP）同步写独立列（backfill migration184 覆盖存量）
		meta.ReleaseGroup = detailSource.ReleaseGroup
	}

	return meta
}

func (f *Fetcher) normalizeCategory(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(lower, "movie") || strings.Contains(raw, "电影"):
		return "category.movie"
	case strings.Contains(lower, "tv") || strings.Contains(lower, "series") || strings.Contains(raw, "电视剧") || strings.Contains(raw, "剧集"):
		return "category.tv_series"
	case strings.Contains(lower, "anim") || strings.Contains(raw, "动漫") || strings.Contains(raw, "动画"):
		return "category.animation"
	case strings.Contains(lower, "doc") || strings.Contains(raw, "纪录"):
		return "category.documentaries"
	case strings.Contains(lower, "variety") || strings.Contains(lower, "show") || strings.Contains(raw, "综艺"):
		return "category.tv_shows"
	case strings.Contains(lower, "music") || strings.Contains(raw, "音乐"):
		return "category.music"
	case strings.Contains(lower, "sport") || strings.Contains(raw, "体育"):
		return "category.sports"
	default:
		if strings.HasPrefix(raw, "category.") {
			return raw
		}
		return ""
	}
}

func (f *Fetcher) store(ctx context.Context, meta *model.TorrentMetadata) error {
	// §56.33: 分离 attrs 和 dest。
	// 原 Assign(meta).FirstOrCreate(meta) 对已存在记录失效：FirstOrCreate 读 DB 旧值
	// 到 dest（meta）时，Assign 的 attrs（同一 meta 指针）也被旧值覆盖，导致用旧值
	// 更新=无效。修复：attrs 用 meta 的值副本，FirstOrCreate 的 dest 用 meta 本体。
	attrs := *meta
	return f.db.WithContext(ctx).
		Where("info_hash = ? AND site_name = ?", meta.InfoHash, meta.SiteName).
		Assign(&attrs).
		FirstOrCreate(meta).Error
}

func (f *Fetcher) GetMetadata(ctx context.Context, infoHash, siteName string) (*model.TorrentMetadata, bool) {
	var meta model.TorrentMetadata
	if err := f.db.WithContext(ctx).
		Where("info_hash = ? AND site_name = ?", infoHash, siteName).
		First(&meta).Error; err != nil {
		return nil, false
	}
	return &meta, true
}

func (f *Fetcher) GetMetadataByHash(ctx context.Context, infoHash string) (*model.TorrentMetadata, bool) {
	var meta model.TorrentMetadata
	if err := f.db.WithContext(ctx).
		Where("info_hash = ?", infoHash).
		Order("updated_at DESC").
		First(&meta).Error; err != nil {
		return nil, false
	}
	return &meta, true
}

func containsFlag(flags []string, f string) bool {
	for _, x := range flags {
		if x == f {
			return true
		}
	}
	return false
}

// PersistCoverageHit §59.482 刀7: 单命中回写（handler 簇兄弟标题桥成功
// 路径消费——皇后 tid 缓存化·未来重获直达）。
func (f *Fetcher) PersistCoverageHit(ctx context.Context, infoHash, siteName, torrentID string) {
	if infoHash == "" || siteName == "" || torrentID == "" {
		return
	}
	f.persistCoverageHits(ctx, infoHash, []model.CoverageHit{
		{SiteName: siteName, TorrentID: torrentID, Source: model.CoverageSourceIYUU},
	})
}

// rehostMusicCover §59.485: 音乐封面转存 pixhost（系统资产固化）。
// 唯一白名单=pixhost 系（用户定案：资产单一化——不依赖任何站点图床
// 寿命·跨站通用·与影视截图"上传图床→URL 落库"同构）：
//
//	已在 pixhost → 跳过（幂等·皇后新版面原生 pixhost 零成本）
//	相对路径（皇后 attachments/ 站内附件）→ 绝对化后转存
//	其余一切外域（musopia/picgo/免费床）→ 转存
//
// 失败降级：保留原 URL+Warn（发布链消费时发现非 pixhost 再试——刀 2）。
// 影视种零触碰（Music 在场门控——发布现场下载零持久化铁律不变）。
func (f *Fetcher) rehostMusicCover(ctx context.Context, detail *model.TorrentDetail, siteCfg *model.SiteConfig) {
	if f.imageHostMgr == nil || detail == nil || detail.Music == nil || detail.PosterURL == "" {
		return
	}
	if isPixhostURL(detail.PosterURL) {
		return
	}
	sourceURL := detail.PosterURL
	if !strings.Contains(sourceURL, "://") {
		// 相对路径绝对化（attachments/... → https://domain/attachments/...）
		scheme := "https"
		domain := siteCfg.Domain
		if domain == "" {
			domain = siteCfg.BaseURL
		}
		sourceURL = strings.TrimSuffix(scheme+"://"+strings.TrimPrefix(domain, "https://"), "/") + "/" + strings.TrimPrefix(sourceURL, "/")
	}
	result, err := f.imageHostMgr.RehostWithFallback(ctx, sourceURL)
	if err != nil || result == nil || result.URL == "" {
		if f.logger != nil {
			f.logger.Warn("§59.485 音乐封面转存失败·保留原 URL（发布链可重试）",
				zap.String("source", sourceURL), zap.Error(err))
		}
		return
	}
	detail.PosterURL = result.URL
}

// isPixhostURL §59.485: pixhost 系判定（pixhost.to 及子域）。
func isPixhostURL(u string) bool {
	m := regexp.MustCompile(`^https?://([^/]+)`).FindStringSubmatch(u)
	if len(m) < 2 {
		return false
	}
	host := strings.ToLower(m[1])
	return host == "pixhost.to" || strings.HasSuffix(host, ".pixhost.to")
}
