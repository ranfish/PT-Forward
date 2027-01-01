package api

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/publish"
	"github.com/ranfish/pt-forward/internal/titleparser"
	"go.uber.org/zap"
)

// handleGetSeed §59.20: 读取单个种子 metadata（GET /publish/seeds/:info_hash）。
// 返回 DB 14 平铺字段 + ParseTitleTech 解析 5 字段 = 完整 18 TechProfile + 编辑字段。
// runMainlinePTGen §59.236 ①: 主链必经 PTGen 查询——豆瓣链接 → 端点查询 →
// ptgen_source_json（唯一账本）+ desc=RawBBCode。失败全空（incomplete 承接）。
// 站方原文不保存（desc=我们的 RawBBCode 或空——§59.236 定案）。
// force=true 绕缓存（单条重获 §59.173）/false 普通缓存（批量——§59.236 决策点①）。
func (h *PublishTorrentsHandler) runMainlinePTGen(ctx context.Context, meta *model.TorrentMetadata, force bool) bool {
	if meta == nil || h.ptgen == nil {
		return false
	}
	// §59.490: 音乐种跳过——PTGen 是影视元数据语义（title 兜底搜索碰巧
	// 命中影视/动漫/豆瓣音乐条目时 poster/description 被"成功即权威"
	// 无条件覆盖——School Rumble 案 86 行污染实证：封面=doubaninfo 海报·
	// desc=豆瓣剧情简介）。音乐链数据单源自足（§59.466）·音乐 poster/
	// desc 由 adapter 权威提供。影视链零触碰（music 不在场照走）。
	if metadata.HasMusic(meta.DetailSourceJSON) {
		h.logger.Info("mainline ptgen: music seed, skip",
			zap.String("hash", meta.InfoHash[:min(10, len(meta.InfoHash))]),
			zap.String("site", meta.SiteName))
		// §59.490 附: 幂等清理 PTGen 影视语义残留列——upsert 零值语义
		// （store 的 Assign 只写非零值字段）致重获不清理旧行：12 九簇
		// 重获后消费行 ptgen/description 仍豆瓣残留实证。音乐语义两列
		// 恒空——Updates map 显式写空串（map 可写零值）·每次获取都清
		// （不只 force·防御性幂等）。影视链零触碰（music 不在场不进）。
		if h.db != nil {
			if uErr := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
				Where("info_hash = ? AND site_name = ?", meta.InfoHash, meta.SiteName).
				Updates(map[string]interface{}{
					"ptgen_source_json": "",
					"description":       "",
				}).Error; uErr != nil {
				h.logger.Warn("mainline ptgen: music residue cleanup failed",
					zap.String("hash", meta.InfoHash[:min(10, len(meta.InfoHash))]),
					zap.Error(uErr))
			}
		}
		return false
	}
	// §59.286 终版: 三级顺序链——douban →（失败）→ imdb →（失败）→ title；
	// 空键跳过；成功（RawBBCode 非空）即短路；写穿缓存（Provider 天然）。
	// 原 mainlineQueryKey 单键选取在键失效（豆瓣页删除/API 抖动）时整链失败。
	keys := mainlineQueryKeys(meta.DoubanURL, meta.IMDbURL, meta.Title)
	if len(keys) == 0 {
		h.logger.Info("mainline ptgen: no query key, skip",
			zap.String("hash", meta.InfoHash[:min(10, len(meta.InfoHash))]),
			zap.String("site", meta.SiteName))
		return false
	}
	var result *model.PTGenResult
	for _, k := range keys {
		var (
			r   *model.PTGenResult
			err error
		)
		if force {
			r, err = h.ptgen.AnalyzePTGenForce(ctx, k)
		} else {
			r, err = h.ptgen.AnalyzePTGen(ctx, k)
		}
		if err == nil && r != nil && r.RawBBCode != "" {
			result = r
			break // 短路
		}
		h.logger.Info("mainline ptgen: level failed, trying next",
			zap.String("query", k[:min(50, len(k))]),
			zap.Bool("force", force),
			zap.Error(err))
	}
	if result == nil {
		h.logger.Warn("mainline ptgen: all levels failed",
			zap.String("hash", meta.InfoHash[:min(10, len(meta.InfoHash))]),
			zap.Int("levels", len(keys)))
		return false // 全空——incomplete 状态机承接（§59.236 遗漏①定案）
	}
	// 唯一账本（§59.286: canonical 包装——PTGenToSource 含 fetched_at，
	// 原 bare json.Marshal 与②路径同列两种编码分裂）+ desc + poster
	// 无条件同源覆盖（PTGen 成功即权威——空/野图源/任意均覆盖，与 desc
	// 同页同源；PosterURL 空不覆盖）
	raw, mErr := json.Marshal(metadata.PTGenToSource(*result, time.Now()))
	if mErr != nil {
		h.logger.Warn("mainline ptgen: marshal failed", zap.Error(mErr))
		return false
	}
	updates := map[string]interface{}{
		"ptgen_source_json": string(raw),
		"description":       result.RawBBCode,
	}
	if result.PosterURL != "" {
		updates["poster"] = result.PosterURL
	}
	// §59.638: ptgen 回填豆瓣链接（只填空列——对齐手动链 :236「非空不覆盖
	// 尊重源站/用户编辑」语义。主案 499080 形态：字段区+词条区提取均空但
	// ptgen 标题兜底查到 → result.DoubanURL 回填 → compliance 豆瓣判据可读）
	if result.DoubanURL != "" && meta.DoubanURL == "" {
		updates["douban_url"] = result.DoubanURL
	}
	// §59.642 件③: IMDb 同款回填补桥（§59.638 只覆盖豆瓣列——844102
	// 实证 ptgen_source_json imdb_url 在场〔tt4214862〕但列空无回填通道。
	// 同语义只填空列；列名 im_db_url 对齐 gorm column 定义）
	if result.IMDBURL != "" && meta.IMDbURL == "" {
		updates["im_db_url"] = result.IMDBURL
	}
	if uErr := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ? AND site_name = ?", meta.InfoHash, meta.SiteName).
		Updates(updates).Error; uErr != nil {
		h.logger.Warn("mainline ptgen: persist failed", zap.Error(uErr))
		return false
	}
	h.logger.Info("mainline ptgen: applied",
		zap.String("hash", meta.InfoHash[:min(10, len(meta.InfoHash))]),
		zap.String("site", meta.SiteName))
	return true
}

// §59.852: 在脚下地区码 → 中文简称翻译表（regionCodeSet 24 码全覆盖）。
var hdrouteRegionCodeCN = map[string]string{
	"HKG": "港版", "TWN": "台版", "USA": "美版", "JPN": "日版",
	"KOR": "韩版", "GBR": "英版", "UK": "英版", "FRA": "法版",
	"GER": "德版", "DEU": "德版", "CAN": "加版", "AUS": "澳版",
	"ESP": "西版", "NLD": "荷版", "SWE": "瑞典版", "NOR": "挪威版",
	"DEN": "丹麦版", "FIN": "芬兰版", "RUS": "俄版", "CHN": "国版",
	"IND": "印版", "THA": "泰版", "BRA": "巴西版", "MEX": "墨版",
	"ARG": "阿根廷版", "NZL": "新西兰版", "ITA": "意版",
}

// §59.852: 在脚下媒介 → 中文翻译表。
var hdrouteSourceTypeCN = map[string]string{
	// §59.856 v2: UHD 两形态补键（§59.852 遗留词典 miss·无连字符形态 22 实测
	// source_type="UHD BluRay"）+ UHD 值语义区分。键集同时作 v2 四分支守门
	// 的「原盘域」判定源（Blu 系）。
	"Blu-ray": "原盘", "BluRay": "原盘",
	"UHD Blu-ray": "UHD 原盘", "UHD BluRay": "UHD 原盘",
}

// hdrouteResolutionCN §59.856 v2 ⑨ 段: 分辨率映射（miss 省略段——
// 防御：原盘域断言无 720p/480p，未知值不硬拼）。
var hdrouteResolutionCN = map[string]string{
	"2160p": "4K", "1080p": "1080p",
}

// assembleHdrouteSubtitle §59.852: 在脚下副标题组装——从 PTGen/BI/tab1
// 数据组装六段格式副标题。挂载点=inferFinalTags 完整性闸门后（所有数据
// 源到位）。透传防覆盖：副标题含 / = 透传或已组装 → 跳过。
// 格式: 中文名/译名(港)/译名(台)/产地/类别：xx xx/x版原盘中字
func (h *PublishTorrentsHandler) assembleHdrouteSubtitle(ctx context.Context, m *model.TorrentMetadata) {
	// 透传/已组装防覆盖
	if strings.Contains(m.Subtitle, "/") {
		return
	}
	// PTGen 数据解析
	src, err := metadata.UnmarshalPTGenSource(m.PTGenSourceJSON)
	if err != nil || src == nil || src.ChineseTitle == "" {
		return // PTGen 未就绪
	}
	parts := make([]string, 0, 9)

	// ① 中文名（PTGen chinese_title）
	parts = append(parts, src.ChineseTitle)

	// ② 译名（translated_titles 过滤 CJK+(港)/(台)·无 CJK 取其它）
	cjkTitles := hdrouteFilterCJKTitles(src.TranslatedTitles)
	parts = append(parts, cjkTitles...)

	// ③ 产地（region 第一国·复合串 "法国 / 意大利" 取首段）
	if len(src.Region) > 0 {
		first := strings.TrimSpace(strings.Split(src.Region[0], "/")[0])
		if first != "" {
			parts = append(parts, first)
		}
	}

	// ④ 类别（genre join·全收录）
	if len(src.Genre) > 0 {
		parts = append(parts, "类别："+strings.Join(src.Genre, " "))
	}

	// ⑤ 区版（region_code 翻译·无码省略段——§59.856 v2 拆段）
	if rc := strings.TrimSpace(m.RegionCode); rc != "" {
		if cn, ok := hdrouteRegionCodeCN[rc]; ok {
			parts = append(parts, cn)
		}
	}

	// ⑥ 媒介（specification 直出含 Remux/UHD Remux——用户定案不组合；
	// 空→SourceType 词典〔UHD 原盘/原盘〕·词典 miss 原样——段名统一 Tab1
	// 「媒介」语义〔v1.05 第 8 槽·SourceType〕防术语分叉）
	if spec := strings.TrimSpace(m.Specification); spec != "" {
		parts = append(parts, spec)
	} else if st := strings.TrimSpace(m.SourceType); st != "" {
		if cn, ok := hdrouteSourceTypeCN[st]; ok {
			parts = append(parts, cn)
		} else {
			parts = append(parts, st)
		}
	}

	// ⑦⑧ 音频语言/字幕（§59.856 v2·四分支守门——方案 C 用户定案）
	audioLang, subLang, ok := h.hdrouteAudioSubtitle(m)
	if !ok {
		// 原盘 BDInfo 在途：严格等重算（防覆盖拦半成品→不产半成品是唯一正解；
		// onBDInfoScanDone→inferFinalTags 钩现成）
		return
	}
	if audioLang != "" {
		parts = append(parts, audioLang)
	}
	if subLang != "" {
		parts = append(parts, subLang)
	}

	// ⑨ 分辨率（映射·miss 省略段）
	if res := strings.TrimSpace(m.Resolution); res != "" {
		if cn, ok := hdrouteResolutionCN[res]; ok {
			parts = append(parts, cn)
		}
	}

	if len(parts) < 2 {
		return // 仅中文名·不够组装
	}
	newSubtitle := strings.Join(parts, "/")
	if newSubtitle == m.Subtitle {
		return // 幂等
	}

	// 写入 DB
	if uerr := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ? AND site_name = ?", m.InfoHash, m.SiteName).
		Update("subtitle", newSubtitle).Error; uerr != nil {
		h.logger.Warn("hdroute subtitle assembly persist failed",
			zap.String("hash", m.InfoHash[:min(10, len(m.InfoHash))]),
			zap.Error(uerr))
		return
	}
	m.Subtitle = newSubtitle
	h.logger.Info("hdroute subtitle assembled",
		zap.String("hash", m.InfoHash[:min(10, len(m.InfoHash))]),
		zap.String("subtitle", newSubtitle))

	// 簇传播（副本行同步——仅覆盖 fetch_source='cluster' 的传播行）
	h.propagateClusterSubtitle(ctx, m.InfoHash, m.SiteName, newSubtitle)
}

// hdrouteFilterCJKTitles §59.852: 从 translated_titles 中过滤 CJK 译名。
// PT-Gen translated_titles 是 "/" 分隔字符串（"Notre-Dame brûle / 巴黎圣母院：火海奇迹(港) / ..."）。
// 规则：优先取含 CJK 的项（(港)/(台) 标记）；无 CJK 项时取其它语言译名（降级）。
func hdrouteFilterCJKTitles(raw string) []string {
	if raw == "" {
		return nil
	}
	entries := strings.Split(raw, "/")
	var cjk, other []string
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" || len(e) < 2 {
			continue
		}
		if hasHdrouteCJK(e) {
			cjk = append(cjk, e)
		} else {
			other = append(other, e)
		}
	}
	if len(cjk) > 0 {
		return cjk
	}
	// 无 CJK → 取其它（用户定案：PT-Gen 无 CJK 的影片极少）
	if len(other) > 0 && len(other) <= 3 { // 限制最多 3 条防副标题过长
		return other
	}
	return nil
}

// hasHdrouteCJK §59.852: 检查字符串是否含 CJK 字符。
func hasHdrouteCJK(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) {
			return true
		}
	}
	return false
}

// hdrouteBuildVersionLabel §59.852: 版本标签——region_code 翻译 + 媒介翻译 + 中字。
// 产出形如 "港版原盘中字" 或 "美版Remux"（无中字省略字）。
// hdrouteAudioSubtitle §59.856 v2 ⑦⑧ 段四分支守门（方案 C·用户定案）：
//
//	① bd_info 音轨可解析      → ⑦⑧ from BI（原盘就绪）
//	② SourceType∈hdrouteSourceTypeCN 键集（原盘域）且 bd_scan_failed_at 空
//	                           → return ok=false（BDInfo 在途·严格等重算——
//	                             防覆盖拦半成品重算→不产半成品是唯一正解）
//	③ media_info 音轨可解析   → ⑦⑧ from MI（非原盘回落）
//	④ else                     → ⑦⑧ 省略段终态（原盘扫描失败〔bd_scan_failed_at
//	                             兜底〕or 非原盘 MI 简陋——无重算死循环）
//
// 返回 (音频语言, 字幕, ok)；ok=false=原盘在途（调用方 return 等重算）。
// 语言/字幕可能为空串（④分支或部分数据缺——段省略语义）。
func (h *PublishTorrentsHandler) hdrouteAudioSubtitle(m *model.TorrentMetadata) (audio, sub string, ok bool) {
	// ① BI 路径（原盘就绪——QUICK SUMMARY 行式+表段 fallback 双形态）
	if titleparser.ParseBDAudioTracks(m.BDInfo) != nil || titleparser.ParseBDSubtitleLangs(m.BDInfo) != nil {
		return titleparser.BestAudioLanguageBD(m.BDInfo), titleparser.FirstSubtitleLangBD(m.BDInfo), true
	}
	// ② 原盘在途判定（SourceType∈词典键集=Blu 系原盘域·未扫描失败）
	if _, isBD := hdrouteSourceTypeCN[strings.TrimSpace(m.SourceType)]; isBD && m.BDScanFailedAt == nil {
		return "", "", false
	}
	// ③ MI 路径（非原盘回落）
	if titleparser.ParseMISections(m.MediaInfo).Audios != nil {
		return titleparser.BestAudioLanguageMI(m.MediaInfo), titleparser.FirstSubtitleLangMI(m.MediaInfo), true
	}
	// ④ 终态省略（扫描失败/MI 简陋）
	return "", "", true
}

// hdrouteHasChineseSub §59.852: BDInfo/MI 文本中是否含 Chinese 字幕轨。
// BDInfo 格式: "Subtitle: Chinese / 20.777 kbps"
// MI 格式: Text 轨含 "Chinese"
func hdrouteHasChineseSub(text string) bool {
	if text == "" {
		return false
	}
	lower := strings.ToLower(text)
	return strings.Contains(lower, "chinese") &&
		(strings.Contains(lower, "subtitle") || strings.Contains(lower, "text"))
}

// propagateClusterSubtitle §59.852: 在脚下副标题簇传播——同族副本行
// 同步更新 subtitle（仅覆盖 fetch_source='cluster' 传播行·尊重独立行）。
func (h *PublishTorrentsHandler) propagateClusterSubtitle(ctx context.Context, infoHash, siteName, subtitle string) {
	if h.db == nil || infoHash == "" || subtitle == "" {
		return
	}
	var siblingHashes []string
	h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("hash != ? AND is_hidden = 0", infoHash).
		Where("client_uid = ? AND save_path = ? AND name = ?", func() uint {
		var snap model.TorrentSnapshot
		h.db.WithContext(ctx).Where("hash = ?", infoHash).First(&snap)
		return snap.ClientUID
	}(), func() string {
		var snap model.TorrentSnapshot
		h.db.WithContext(ctx).Where("hash = ?", infoHash).First(&snap)
		return snap.SavePath
	}(), func() string {
		var snap model.TorrentSnapshot
		h.db.WithContext(ctx).Where("hash = ?", infoHash).First(&snap)
		return snap.Name
	}()).Pluck("hash", &siblingHashes)
	if len(siblingHashes) == 0 {
		return
	}
	res := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash IN ? AND fetch_source = 'cluster'", siblingHashes).
		Update("subtitle", subtitle)
	if res.Error != nil {
		h.logger.Warn("hdroute subtitle cluster propagate failed",
			zap.String("hash", infoHash[:min(10, len(infoHash))]),
			zap.Error(res.Error))
	} else if res.RowsAffected > 0 {
		h.logger.Info("hdroute subtitle propagated to cluster",
			zap.String("hash", infoHash[:min(10, len(infoHash))]),
			zap.Int64("rows", res.RowsAffected))
	}
}

// runBangumiLookup §59.806: 动画类 Bangumi 条目链接自动搜索——馒头
// 动画发布投递的前置数据源。门=Category=="category.animation" ∧
// bangumi_url 列空（幂等·非空不搜）；键=标题主词优先（用户定案）：
// ParseTitleTech.MainTitle → 无结果 fallback ChineseTitle；年份=标题
// Year（air_date 过滤——v0 端内宽匹配回退）；首条命中条件写列（WHERE
// bangumi_url 空——空态三问显式 skip：并发双写不同值时后写方让位）；
// 失败/无结果日志可见不阻断获取链（列可后补·非发布硬门）。挂点=fetch
// 主链终态 finalizeFetchProfile 之后（§59.812 订正：先物化 Category 列再
// 过动画门；PTGen 已在 runFetchPostArtifacts 内先落库）——重读 DB 行取
// 键源（含本轮 PTGen 回填的 ChineseTitle 终态）。
func (h *PublishTorrentsHandler) runBangumiLookup(ctx context.Context, meta *model.TorrentMetadata) {
	h.runBangumiLookupWith(ctx, meta, metadata.SearchBangumiSubject)
}

// runBangumiLookupWith §59.806 测试注入形态（search 可 mock——决策层
// 门/键/写列纯逻辑可测；生产入口用 metadata.SearchBangumiSubject）。
func (h *PublishTorrentsHandler) runBangumiLookupWith(ctx context.Context, meta *model.TorrentMetadata, search metadata.BangumiSearchFunc) {
	if meta == nil || h.db == nil {
		return
	}
	// 重读 DB 终态（runMainlinePTGen updates map 不改内存副本——键源取最新）
	var m model.TorrentMetadata
	if err := h.db.WithContext(ctx).
		Where("info_hash = ? AND site_name = ?", meta.InfoHash, meta.SiteName).
		First(&m).Error; err != nil {
		return
	}
	if m.Category != "category.animation" || m.BangumiURL != "" {
		return
	}

	tp := titleparser.ParseTitleTech(m.Title)
	year := tp.Year
	var keys []string
	if tp.MainTitle != "" {
		keys = append(keys, tp.MainTitle)
	}
	if m.ChineseTitle != "" && (len(keys) == 0 || keys[0] != m.ChineseTitle) {
		keys = append(keys, m.ChineseTitle)
	}
	if len(keys) == 0 {
		h.logger.Debug("bangumi lookup: no keyword, skip",
			zap.String("hash", m.InfoHash[:min(10, len(m.InfoHash))]))
		return
	}

	for _, k := range keys {
		// §59.806（v0 修订）: keyword=纯主词·year 走 air_date 过滤
		// （「影片名+年份」语义正解——年份偏差 0 结果时端内回退宽匹配）
		subj, err := search(ctx, h.db, h.logger, k, year)
		if err != nil {
			h.logger.Warn("bangumi lookup: search failed",
				zap.String("hash", m.InfoHash[:min(10, len(m.InfoHash))]),
				zap.String("keyword", k),
				zap.Error(err))
			return // 失败不阻断——列空幂等门下轮重获再试
		}
		if subj == nil {
			continue // 该键无结果 → 试下一键
		}
		res := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
			Where("info_hash = ? AND site_name = ? AND (bangumi_url IS NULL OR bangumi_url = '')", m.InfoHash, m.SiteName).
			Update("bangumi_url", subj.URL)
		if res.Error != nil {
			h.logger.Warn("bangumi lookup: persist failed",
				zap.String("hash", m.InfoHash[:min(10, len(m.InfoHash))]),
				zap.Error(res.Error))
			return
		}
		h.logger.Info("bangumi lookup: applied",
			zap.String("hash", m.InfoHash[:min(10, len(m.InfoHash))]),
			zap.String("keyword", k),
			zap.String("bangumi_url", subj.URL),
			zap.String("name_cn", subj.NameCN),
			zap.Int64("rows", res.RowsAffected))
		return
	}
	h.logger.Info("bangumi lookup: no subject found",
		zap.String("hash", m.InfoHash[:min(10, len(m.InfoHash))]),
		zap.Strings("keywords", keys))
}

// persistPTGenSource §59.75: PTGen 源结构化持久化（ptgen_source_json）。
// Region/Genre（产地/类型）此前只在 querier 闭包里被取走 RawBBCode/PosterURL 后
// 丢弃——接入遗漏修复（列/Marshal/Unmarshal 机制 §56 时代已有）。
// Tab1 产地/类型展示与未来发布站点映射消费此列。
func (h *PublishTorrentsHandler) persistPTGenSource(ctx context.Context, infoHash, siteName string, r *model.PTGenResult) {
	if r == nil {
		return
	}
	data, err := json.Marshal(metadata.PTGenToSource(*r, time.Now()))
	if err != nil {
		return
	}
	if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ? AND site_name = ?", infoHash, siteName).
		Update("ptgen_source_json", string(data)).Error; err != nil {
		h.logger.Warn("ptgen source persist failed", zap.Error(err))
	}
}

// inferFinalTags §59.500 刀1: 终局推理单点——完整性闸门达标后单轮推理。
// 闸门=checkRequiredFields（形态条件化·与发布门同一语义：推理资格=发布
// 资格=完整性·三端统一·用户定案"数据不完整即不推理"）。截图/BDInfo 未
// 到或失败=missing=不可发布=不定型；幂等（推理纯函数+无变化不写）；
// 定型后簇回传（clusterInferredFields·§59.326 附四同款语义）。
func (h *PublishTorrentsHandler) inferFinalTags(ctx context.Context, clientUID uint, infoHash, siteName string) {
	// §59.605 刀3a: 终局推理出口统一挂物化重算（defer=全出口覆盖——含
	// gated incomplete 早退：推理未产出时完备度也可能已变（截图/MI/PTGen
	// 落地）·重算幂等读 DB 终态）。本函数是 fetch 主体/截图链（§59.500
	// 「完整性到达者」）的收尾——钩在此=所有到达者链自动获得重算。
	// 重算早退保护：行不存在时 reclassifyRows 自然空转。
	if h.db != nil && infoHash != "" {
		defer func() {
			if err := h.reclassifySnapshots(ctx, "hash = ?", infoHash); err != nil {
				h.logger.Warn("reclassify after infer-final failed",
					zap.String("hash", infoHash[:min(10, len(infoHash))]), zap.Error(err))
			}
		}()
	}
	var m model.TorrentMetadata
	if err := h.db.WithContext(ctx).
		Where("info_hash = ? AND site_name = ?", infoHash, siteName).
		First(&m).Error; err != nil {
		return
	}
	// 完整性闸门：missing 非空=数据不完整=不推理（等待后续数据源触发）
	if missing := h.checkRequiredFields(&m, detailSourceHasMusic(m.DetailSourceJSON)); len(missing) > 0 {
		// §59.863: 完整性门轨迹锚（65 案判定链证据）debug→info——低频单行
		// （7.6k 条/天·242 实测）·missing 字段携带门轨迹。
		h.logger.Info("infer final gated: incomplete",
			zap.String("hash", infoHash[:min(10, len(infoHash))]),
			zap.Strings("missing", missing))
		return
	}
	// §59.852: 在脚下副标题组装（完整性闸门后——PTGen+BDInfo+规格列全到位）。
	// 透传防覆盖：副标题含 / = 透传或已组装 → 组装函数内部跳过。
	if siteName == "在脚下" {
		h.assembleHdrouteSubtitle(ctx, &m)
	}
	var snapSize int64
	h.db.WithContext(ctx).Model(&model.TorrentSnapshot{}).
		Where("hash = ?", infoHash).Select("COALESCE(MAX(size),0)").Scan(&snapSize)
	// §59.500 刀3 MI 素材融合 a（用户定案）：local 优先→source 兜底——
	// source MI 亦采集素材（"标签=采集素材+推理融合产物"），任一含编码
	// 痕迹即铁证；远程下载器/本地分析未产出场景受同等版本族保护
	// （BDInfo 走 NFO 独立通道不进此链）
	miForInfer := m.MediaInfo
	if miForInfer == "" {
		miForInfer = m.SourceMediaInfo
	}
	inferred := publish.NewMediaTagInferer().InferFull(publish.TagInput{
		MediaInfo:   miForInfer,
		Title:       m.Title,
		Subtitle:    m.Subtitle,
		Description: m.Description,
		NFO:         m.BDInfo,
		Size:        snapSize,
		Region:      m.RegionCode,
		Statement:   m.Statement,
	})
	var existing []string
	if m.Tags != "" {
		if err := json.Unmarshal([]byte(m.Tags), &existing); err != nil {
			existing = nil
		}
	}
	// §59.496 附二 existing 铁证门（融合素材同源）+ §59.74 MergeTags 单点
	all := publish.MergeTags(publish.CleanExistingForMerge(existing, miForInfer), inferred)
	data, _ := json.Marshal(all)
	if string(data) == m.Tags {
		return
	}
	if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ? AND site_name = ?", infoHash, siteName).
		Update("tags", string(data)).Error; err != nil {
		h.logger.Warn("infer final tags persist failed", zap.Error(err))
		return
	}
	h.logger.Info("infer final tags applied",
		zap.String("hash", infoHash[:min(10, len(infoHash))]),
		zap.Int("tags_total", len(all)))
	// 簇回传（幂等）：定型产物同步副本行
	if clientUID != 0 {
		var snap model.TorrentSnapshot
		if err := h.db.WithContext(ctx).Where("hash = ?", infoHash).First(&snap).Error; err == nil {
			h.propagateClusterMetadata(ctx, clientUID, snap.SavePath, snap.Name, infoHash, siteName)
		}
	}
}

// purgeDeadScreenshots §59.49: 截图获取时探活——HEAD（含 1 次重试）逐张检查，
// 清死留活；全死全清（screenshots=[]）。只反映获取时点存活状态。
// §59.568 刀1: 本地任务类——探活 90s（单张 HEAD 含重试 × 截图数·上限覆盖）·
// 失败=探活失败不阻塞·清死留活语义由 §59.49 定义
func (h *PublishTorrentsHandler) purgeDeadScreenshots(infoHash, siteName string) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var meta model.TorrentMetadata
	if err := h.db.WithContext(ctx).
		Where("info_hash = ? AND site_name = ?", infoHash, siteName).
		First(&meta).Error; err != nil {
		return
	}
	urls := model.ParseScreenshotColumn(meta.Screenshots)
	if len(urls) == 0 {
		return
	}

	// 并发探活（每张 HEAD + 失败重试 1 次）
	type result struct {
		idx   int
		alive bool
	}
	ch := make(chan result, len(urls))
	sem := make(chan struct{}, 6) // 并发上限 6
	for i, u := range urls {
		go func(idx int, u string) {
			sem <- struct{}{}
			defer func() { <-sem }()
			ch <- result{idx, publish.CheckPosterAlive(ctx, u)}
		}(i, u)
	}
	alive := make([]bool, len(urls))
	for range urls {
		r := <-ch
		alive[r.idx] = r.alive
	}

	var kept []string
	var dead []string
	for i, u := range urls {
		if alive[i] {
			kept = append(kept, u)
		} else {
			dead = append(dead, u)
		}
	}
	if len(dead) == 0 {
		return // 全活，无需更新
	}
	for _, d := range dead {
		h.logger.Warn("screenshot dead link purged",
			zap.String("hash", infoHash[:10]),
			zap.String("dead_url", d[:min(80, len(d))]))
	}
	data, _ := json.Marshal(kept) // 全死时 kept=nil → "null" 需转 "[]"
	if kept == nil {
		data = []byte("[]")
	}
	h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ? AND site_name = ?", infoHash, siteName).
		Update("screenshots", string(data))
	h.logger.Info("screenshot purge completed",
		zap.String("hash", infoHash[:10]),
		zap.Int("total", len(urls)),
		zap.Int("kept", len(kept)),
		zap.Int("purged", len(dead)))
}

// §59.57 竞态修复: purgeDeadScreenshots 内联前序（串行）——原双 goroutine 并发时
// 本函数可能读到 purge 前的死链列表，rehost 失败保源后 final==source → same 早退
// → 永不触发 mpv 补图（243 实测 8 组 ptpimg.me 全死链复现）。探活先行，本函数
// 读到的必为活链集，再走策略（白名单/转存/差额补足/无图全量）→ 落库。
// §59.858 B: 截图链预算（命名常量·§59.403 纪律·替两处裸字面量）。
// 12→15/10→13：22 两周 354 链实测 max 615.4s（原盘 m2ts p90=544s·mpv 阶段
// 600.0s 擦 strategyCtx 边界+8 次 capture failed 疑似 ctx 死）+守门使截图链
// 变发布关键路径——余量 17%→43%（外层含探活/缓存余量 2min）。
const (
	screenshotChainTimeout    = 15 * time.Minute
	screenshotStrategyTimeout = 13 * time.Minute
)

// applyScreenshotStrategy §59.49/§59.57/§59.490: 截图策略执行（在途登记由
// spawn 点 screenshotFlight 承担·本函数自身不碰 registry）。返回值 §59.858 B:
// 产物全可信（AllScreenshotsTrusted——cache hit/early exit/persist 三路径
// 各自评估）——spawn 点 end(trusted) 消费（全可信归零/否则+1）。
func (h *PublishTorrentsHandler) applyScreenshotStrategy(clientUID uint, infoHash, siteName, name, savePath string, isLocal bool, skipCache ...bool) bool {
	noCache := len(skipCache) > 0 && skipCache[0]
	// §59.58: 并发额度闸门——批量链 N 路 fire-and-forget 无界并发挤爆 CPU/代理（243 实测
	// >20 路时 mpv 摊薄 15 倍 → 撞 4min ctx → 差额补足作废）。排队在闸门外等，不烧 ctx 预算
	// （ctx 在获得额度后才创建）。CPU 总量守恒：总时长不变，换来每单稳定完成。
	sem := h.strategySem
	if sem == nil {
		sem = make(chan struct{}, 5) // 兜底（零值 handler，如测试构造）
	}
	sem <- struct{}{}
	defer func() { <-sem }()

	ctx, cancel := context.WithTimeout(context.Background(), screenshotChainTimeout) // §59.858 B: 守门后链=发布关键路径（原 §59.300 附十八 12min）
	defer cancel()

	// §59.63: 截图链接缓存（观察期）——簇键命中且未过期直接复用，跳过探活/转存/
	// mpv/上传全链（Q3 缓存优先：本批源站截图不消费）。锚点=最近一次成功写穿，
	// 手动捕获结果也刷新锚点（Q4）。过期=miss 走既有策略（Q2=A：源站充足仍转存
	// 源站，不足才 mpv——与 §59.53 语义一致）。
	if !noCache {
		if cached, ok := h.lookupScreenshotCache(ctx, clientUID, savePath, name); ok {
			data, _ := json.Marshal(cached)
			if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
				Where("info_hash = ? AND site_name = ?", infoHash, siteName).
				Update("screenshots", string(data)).Error; err == nil {
				h.propagateClusterScreenshots(ctx, clientUID, savePath, name, infoHash, string(data))
				h.logger.Info("screenshot cache hit",
					zap.String("hash", infoHash[:min(10, len(infoHash))]),
					zap.Int("shots", len(cached)))
				// §59.500 刀1: 截图落地=完整性最后到达者之一→终局推理触发
				h.inferFinalTags(ctx, clientUID, infoHash, siteName)
			}
			return publish.AllScreenshotsTrusted(cached) // §59.858 B
		}
	}
	if noCache {
		h.logger.Info("screenshot cache skipped (single re-fetch)",
			zap.String("hash", infoHash[:min(10, len(infoHash))]))
	}

	// §59.57: 探活内联前序（自带 90s 独立 ctx，读自身快照；HEAD 秒级不占策略预算）
	// §59.319 附十二：探活按策略分流——local_upload/force 链无视源站图
	// （mpv 全新截传，源图仅作失败回退），探活→清除死链纯多余且有害
	// （mpv 失败回退源图时已被 purge 清空 → 行空图）；auto（源图参与
	// 决策）保持探活。用户定案：始终本地截图=无条件本地截，不走
	// 探活→清除 的 auto 兜底动作。
	if !noCache && h.screenshotStrategyFor(ctx) != "local_upload" {
		h.purgeDeadScreenshots(infoHash, siteName)
	}

	strategyCtx, scancel := context.WithTimeout(ctx, screenshotStrategyTimeout) // §59.858 B（原 §59.300 附十八 10min）
	defer scancel()

	var meta model.TorrentMetadata
	if err := h.db.WithContext(ctx).
		Where("info_hash = ? AND site_name = ?", infoHash, siteName).
		First(&meta).Error; err != nil {
		return false // §59.858 B: 行不可读=链失败（保守计数）
	}
	source := model.ParseScreenshotColumn(meta.Screenshots)
	// §59.858 C: 站模板图黑名单——策略入口过滤（发现一站收录一站·精确 URL
	// 零误杀）。实际剔除时写净列+簇传播（列权威视图干净——same 早退不写列，
	// 入口写补位防模板图残留；发布投递收口由刀二 B'' §59.859 接续）。
	if cleaned, dropped := publish.FilterTemplateScreenshots(source); dropped > 0 {
		h.logger.Info("template screenshots filtered",
			zap.String("hash", infoHash[:min(10, len(infoHash))]),
			zap.Int("dropped", dropped),
			zap.Int("kept", len(cleaned)))
		if data, merr := json.Marshal(cleaned); merr == nil {
			if uerr := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
				Where("info_hash = ? AND site_name = ?", infoHash, siteName).
				Update("screenshots", string(data)).Error; uerr != nil {
				h.logger.Warn("template filter persist failed", zap.Error(uerr))
			} else if noCache {
				h.overwriteClusterScreenshots(ctx, clientUID, savePath, name, infoHash, string(data))
			} else {
				h.propagateClusterScreenshots(ctx, clientUID, savePath, name, infoHash, string(data))
			}
		}
		source = cleaned
	}
	// §59.319 附六：force（单种获取/重获）传硬编码策略——无条件 mpv 全新
	// 截传（与 skipCache 同一 force 语义闭合 §59.299 意图）
	// §59.319 附十五：bdSid 注入退役——原盘选轨单点下沉 FindSubtitleStreamID
	// 的 CLPI 快速回退（毫秒级现场解析，不依赖 BDInfo 报告落库时序——
	// 附十四的 api 注入在"清除后重获"场景截图先于扫描落库而失效）；
	// 三链（fetch/手动/任意时刻）经同一函数统一。forcedSid 恒 0（自动）。
	final := h.shotStrategy.ApplyScreenshotStrategy(strategyCtx, name, savePath, source, isLocal, noCache, 0)
	if len(final) == len(source) {
		// 无变化（无图且截图失败/全白名单保留/远程无图）——不覆盖
		same := true
		for i := range final {
			if final[i] != source[i] {
				same = false
				break
			}
		}
		if same {
			// §59.61 附4: 全失败可见性——source=0 且 final=0 是捕获/上传全灭
			// （243 实测: pixhost 早高峰 16 簇三层重试全打穿后静默退出，行永久
			// 空 12.5h 无任何日志）。打点 warn 让停摆可观测，人工/下轮重取补。
			if len(source) == 0 && isLocal {
				h.logger.Warn("screenshot strategy total failure",
					zap.String("hash", infoHash[:10]),
					zap.String("name", name))
			}
			return publish.AllScreenshotsTrusted(final) // §59.858 B: 全保留早退（源图全可信=成功）
		}
	}
	data, _ := json.Marshal(final)
	if final == nil {
		data = []byte("[]")
	}
	if err := h.db.WithContext(ctx).Model(&model.TorrentMetadata{}).
		Where("info_hash = ? AND site_name = ?", infoHash, siteName).
		Update("screenshots", string(data)).Error; err != nil {
		h.logger.Error("screenshot strategy persist failed",
			zap.String("hash", infoHash[:10]), zap.Error(err))
		return false // §59.858 B: 落库失败=链失败（保守计数）
	}
	// §59.61 第 4 步: 截图二次传播——非 force：补簇内空行（元数据传播时未就绪）；
	// §59.605 刀2: force（noCache）=强制重截链——簇级覆盖（旧图作废·用户定案）
	if noCache {
		h.overwriteClusterScreenshots(ctx, clientUID, savePath, name, infoHash, string(data))
	} else {
		h.propagateClusterScreenshots(ctx, clientUID, savePath, name, infoHash, string(data))
	}
	// §59.500 刀1: 截图落地=完整性最后到达者之一→终局推理触发
	h.inferFinalTags(ctx, clientUID, infoHash, siteName)
	h.logger.Info("screenshot strategy applied",
		zap.String("hash", infoHash[:10]),
		zap.Bool("local", isLocal),
		zap.Int("source", len(source)),
		zap.Int("final", len(final)))

	// §59.63: 成功落库写穿缓存（final 非空才到达此处——same 早退/失败路径不写）
	upsertClusterScreenshotCache(h.db, h.logger, h.screenshotCacheDays, clientUID, savePath, name, final)
	return publish.AllScreenshotsTrusted(final) // §59.858 B
}
