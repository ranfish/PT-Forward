package publish

import (
	"context"
	"strings"

	"github.com/ranfish/pt-forward/internal/fingerprint"
	"github.com/ranfish/pt-forward/internal/metadata"
	"github.com/ranfish/pt-forward/internal/model"
	"github.com/ranfish/pt-forward/internal/ptgen"
	"github.com/ranfish/pt-forward/internal/titleparser"
	"github.com/ranfish/pt-forward/internal/util"
	"go.uber.org/zap"
)

// §59.653 刀2：标题重组「单点填表人」——生产侧全列刷新的共享单点。
//
// 制度（用户七轮设计讨论定案·生产→消费单向流）：
//   · 计算型派生列的唯一生产者（一个填表人）
//   · 四路统一调用：fetch（seed_fetch）/recompute/编辑（seed_detail）/
//     BDI 扫描回调（onBDInfoScanDone）——一次事件全列一致落库
//   · 消费侧（发布/展示）纯读列（刀3 退役现算）
//
// 输入链（统一）：TechTextOf（BDInfo > MediaInfo > SourceMediaInfo）+
// 标题 + DOM 四源。产出（计算型派生列全集）：
//   技术列 9：resolution/video_codec/audio_codec/audio_channels/
//     audio_tech/audio_tracks/hdr/bit_depth/source_type/specification
//   派生列：reassembled_title/reassembled_notes/category/edition_info/
//     region_code/source_platform/english_title（D2 二连归位）
//
// 复制型字段（chinese_title/genre/poster 等）不在此域（纯复制无
// 计算无分叉面——保持原写点）。
//
// E1a 读时最新守卫：调用方传入的 meta 可能是计算前的旧快照
// （fetch 慢链与 BDI 回调交叠场景——旧输入晚落笔覆盖新值）——
// 本函数计算前重读最新 meta（竞态窗从秒级压到毫秒级）。

// DerivedColumnUpdates 单点产出：计算型派生列的 updates map
// （调用方 merge 进自己的 Update——源列〔bd_info 等〕由调用方
// 自带职责写入）。
type DerivedColumnUpdates map[string]interface{}

// RefreshDerivedColumns 单点填表人：计算全派生列（不落库——
// 落库由调用方 merge 后统一 Update·保证源列+派生列单语句原子）。
//
// torrentData 尽力语义：仲裁（arbitrateWithTorrent）需要种子
// 数据解析 name/文件树——调用方尽力拉取传入（nil=跳过仲裁·
// 无证据不干预的现有语义）。
func (e *PublishExecutor) RefreshDerivedColumns(ctx context.Context, meta *model.TorrentMetadata, torrentData []byte) (DerivedColumnUpdates, *titleparser.TechProfile) {
	if meta == nil || meta.InfoHash == "" {
		return nil, nil
	}
	// E1a 读时最新守卫：计算前重读（调用方快照可能是 BDI 就绪前的
	// 旧态——重读拿最新列值·输入收敛防倒序覆盖）。
	// §fix: 补 site_name 条件——info_hash+site_name 才是唯一键（uniqueIndex
	// idx_hash_site），单键 First() 多站点同 hash 时读到别站行（War Machine
	// 65 实证：不可羊行无组名覆盖不可说行→重组标题缺 CMCTV）
	var fresh model.TorrentMetadata
	if err := e.db.WithContext(ctx).Where("info_hash = ? AND site_name = ?",
		meta.InfoHash, meta.SiteName).First(&fresh).Error; err == nil {
		// 重读成功——用最新（保留调用方可能带的未落库字段语义：
		// 仅覆盖「输入素材列」〔bd_info/media_info/title/detail_source〕
		// ——计算输入以最新为准；调用方编辑中的内存修改已落库则天然一致）
		if fresh.BDInfo != "" {
			meta.BDInfo = fresh.BDInfo
		}
		if fresh.MediaInfo != "" {
			meta.MediaInfo = fresh.MediaInfo
		}
		if fresh.SourceMediaInfo != "" {
			meta.SourceMediaInfo = fresh.SourceMediaInfo
		}
		if fresh.Title != "" {
			meta.Title = fresh.Title
		}
		if fresh.DetailSourceJSON != "" {
			meta.DetailSourceJSON = fresh.DetailSourceJSON
		}
		if fresh.PTGenSourceJSON != "" {
			meta.PTGenSourceJSON = fresh.PTGenSourceJSON
		}
		if meta.EnglishTitle == "" {
			meta.EnglishTitle = fresh.EnglishTitle
		}
		if meta.Subtitle == "" {
			meta.Subtitle = fresh.Subtitle
		}
		if meta.SourceCategory == "" {
			meta.SourceCategory = fresh.SourceCategory
		}
	}

	// ② 统一输入链（§59.653：BDInfo > MediaInfo > SourceMediaInfo——
	// 修 recompute 缺 BDInfo+seed_detail 缺 BDInfo 的两处碎片）
	miForProfile := TechTextOf(meta)

	// ③ profile 构造（三源合并+DOM）
	domMedium, domRes, domVideo, domAudio := titleparser.DOMFieldsFromDetailSource(meta.DetailSourceJSON)
	profile := titleparser.BuildTechProfile(meta.Title, miForProfile, domMedium, domRes, domVideo, domAudio)
	profile.AudioTracks = titleparser.AdjustCommentaryTracks(profile.AudioTracks, meta.Subtitle, miForProfile)

	// ④ FinalizeTitle 完整逻辑（仲裁/PTGen 合并/季包归一/重组——
	// §59.653 一轮回归：不完整迁入=换位分叉）
	finalTitle, notes := e.FinalizeTitle(ctx, meta, &profile, torrentData)

	// ⑤ english_title 产出（D2 归位：aka 启发式+IMDb 二连——生产时
	// 计算产出·随 updates 落库〔替换发布侧落列形态〕）
	englishTitle := e.deriveEnglishTitle(ctx, meta, &profile)

	// ⑥ category 推断（components 驱动）
	components := titleparser.TechProfileToComponents(profile)
	ptgGenre, ptgEpi := "", ""
	if src, pErr := metadata.UnmarshalPTGenSource(meta.PTGenSourceJSON); pErr == nil && src != nil {
		ptgGenre = strings.Join(src.Genre, " ")
		ptgEpi = src.Episodes
	}
	// §59.757 附二: isMusicAudio 主通道——发布链 torrentData 现解析
	// （fingerprint.ComputeFromTorrent 基建复用·文件树物理事实）。
	// 无树〔空/解析失败〕→ false 降级 genre 门〔v0.0.1972 现状〕——
	// 回归审核补：解析失败可见（Debug 级——降级是设计选择但非零信息）。
	isMusicAudio := false
	if len(torrentData) > 0 {
		if tm, err := fingerprint.ComputeFromTorrent(torrentData); err == nil && tm != nil {
			isMusicAudio = util.DetectContentType(tm.FileTree) == "music"
		} else if e.logger != nil {
			e.logger.Debug("isMusicAudio: torrent parse failed, fallback genre gate",
				zap.String("info_hash", meta.InfoHash), zap.Error(err))
		}
	}
	category := titleparser.InferCategory(components, meta.SourceCategory, ptgGenre, ptgEpi, isMusicAudio)

	// ⑦ 全产出（计算型派生列全集——一次事件全列一致）
	updates := DerivedColumnUpdates{
		"reassembled_title": finalTitle,
		"reassembled_notes": strings.Join(notes, "；"),
		"category":          category,
		"resolution":        profile.Resolution,
		"video_codec":       profile.VideoCodec,
		"audio_codec":       profile.AudioCodec,
		"audio_channels":    profile.AudioChannels,
		"audio_tech":        profile.AudioTechnology,
		"audio_tracks":      profile.AudioTracks,
		"hdr":               profile.HDR,
		"bit_depth":         profile.BitDepth,
		"source_type":       profile.SourceType,
		"specification":     profile.Specification,
		"source_platform":   profile.SourcePlatform,
		"edition_info":      profile.EditionInfo,
		"region_code":       profile.RegionCode,
	}
	if englishTitle != "" {
		updates["english_title"] = englishTitle
	}
	return updates, &profile
}

// deriveEnglishTitle english_title 派生（D2 归位——原发布侧
// mergePTGenSource 内的落列逻辑抽出为产出形态）：
// PTGen aka 启发式（零请求）→ NeedsIMDbFallback 时二连（网络
// 查询·罕见路径）→ 返回值随 updates 落库。
func (e *PublishExecutor) deriveEnglishTitle(ctx context.Context, meta *model.TorrentMetadata, tp *titleparser.TechProfile) string {
	if meta == nil {
		return ""
	}
	src, err := metadata.UnmarshalPTGenSource(meta.PTGenSourceJSON)
	if err != nil || src == nil {
		return ""
	}
	englishName := ptgen.ExtractEnglishName(&src.PTGenResult, src.Source)
	if ptgen.NeedsIMDbFallback(tp.MainTitle, englishName) && e.pipe != nil && e.pipe.ptgen != nil && meta.DoubanURL != "" {
		if en, _ := e.pipe.ptgen.QueryIMDbForEnglish(ctx, meta.DoubanURL); en != "" {
			return en // 二连权威值
		}
	}
	if englishName != "" {
		return englishName
	}
	return "" // 列已有值时调用方不覆盖（updates 条件加入）
}

// MergeInto 将单点产出合并进调用方 updates map（覆盖式——
// 计算列是唯一权威·源列由调用方自带职责写入）。
func (u DerivedColumnUpdates) MergeInto(target map[string]interface{}) {
	for k, v := range u {
		target[k] = v
	}
}

// OverrideProfileFromColumns 列值覆盖 profile 技术字段（§59.653 刀3
// 消费形态）：列=单点终态（刀2 后恒新鲜）——BuildTechProfile 现算值
// 仅作 transient 字段源（季集/年份/主标——§59.103 不落列），技术字段
// 以列覆盖（消费=读列·粗版现算值退位）。列空字段保留现算值（防御
// ——列意外缺失时不断链）。
func OverrideProfileFromColumns(tp *titleparser.TechProfile, m *model.TorrentMetadata) {
	if tp == nil || m == nil {
		return
	}
	override := func(dst *string, col string) {
		if col != "" {
			*dst = col
		}
	}
	override(&tp.Resolution, m.Resolution)
	override(&tp.VideoCodec, m.VideoCodec)
	override(&tp.AudioCodec, m.AudioCodec)
	override(&tp.AudioChannels, m.AudioChannels)
	override(&tp.AudioTechnology, m.AudioTech)
	if m.AudioTracks > 0 {
		tp.AudioTracks = m.AudioTracks
	}
	override(&tp.HDR, m.HDR)
	override(&tp.BitDepth, m.BitDepth)
	override(&tp.SourceType, m.SourceType)
	override(&tp.Specification, m.Specification)
	override(&tp.SourcePlatform, m.SourcePlatform)
	override(&tp.EditionInfo, m.EditionInfo)
	override(&tp.RegionCode, m.RegionCode) // 联合回归补齐：TechProfile 有此字段（发布链现无消费·防御性完整）
}

// ArbNotesFromColumn 列 notes 拆分（§59.653 刀3：DryRun 仲裁备注透出
// 改读列——仲裁轨迹在生产时已落 reassembled_notes 列〔单点产出〕·
// 消费=读列）。
func ArbNotesFromColumn(m *model.TorrentMetadata) []string {
	if m == nil || m.ReassembledNotes == "" {
		return nil
	}
	parts := strings.Split(m.ReassembledNotes, "；")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// titleForRecord 发布记录的 Title 值（§59.653 刀3：记实投值——列=实投
// 〔发布纯读列后两者恒等〕·列空回源名〔拒发/拦截场景的上下文名〕）。
// 「日志=发出的」——用户在发布日志页看到的标题=实际投递给站方的标题。
func titleForRecord(meta *model.TorrentMetadata) string {
	if meta.ReassembledTitle != "" {
		return meta.ReassembledTitle
	}
	return meta.Title
}

// isDiscResource §59.653 追记四（案 B'）：原盘资源判定（发布门用）。
// 双源 OR：bd_info（本地铁证）非空 OR DetailSourceJSON.bdinfo（源站
// 快照）非空——形态判定不看来源（源站贴了 BDI=站方判定的原盘）。
// isLocal 维度由调用方（in.ClientUID>0）外判——远程放行。
func isDiscResource(meta *model.TorrentMetadata) bool {
	if meta == nil {
		return false
	}
	if meta.BDInfo != "" {
		return true
	}
	return sourceBDInfoOf(meta) != ""
}
