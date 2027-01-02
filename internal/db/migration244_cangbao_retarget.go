package db

import (
	"gorm.io/gorm"
)

// migration244 §59.868: 藏宝阁（cangbao.ge）目标站重适配——
// framework nexusphp→cangbao + publish_form_config 重写（新 API 字符串值域）。
//
// 根因：站点从 NP 演化为自定义 SPA+JSON API 站——takeupload.php 收
// NP 格式 multipart 后静默 fallback SPA 壳 →「上传失败: 未知响应」。
// 新契约=POST /api/torrents（file+meta JSON·Bearer token）。
//
// form_config 新值域：API 字符串直传（非 NP 数字值）——
// medium=UHD/Remux/WEB-DL 等·codec=AVC/HEVC 等·standard=1080p 等。
// standard_keys 对齐 dict canonical（不变）。
func init() {
	RegisterMigration(244, "cangbao_retarget_json_api", func(gormDB *gorm.DB) error {
		// 幂等：未迁移（nexusphp）或已迁移但 auth_type 非 apikey
		// （v0.0.2126 首发笔误 api_key 下划线——前端 authType==='apikey'
		// 不命中·凭证弹窗无 API Key 输入）
		var count int64
		gormDB.Raw("SELECT COUNT(*) FROM sites WHERE domain = 'cangbao.ge' AND (framework = 'nexusphp' OR (framework = 'cangbao' AND auth_type != 'apikey'))").Scan(&count)
		if count == 0 {
			return nil
		}

		// 新 publish_form_config（API 字符串值域——migration95 的 NP 数字值
		// 域已不适用新 JSON API 的 meta 字段）
		formConfig := `{"anonymous": false, "enabled": true, "form_fields": {"type": "type", "medium": "medium", "codec": "codec", "audiocodec": "audiocodec", "standard": "standard", "team": "team", "tags": "tags[]", "small_descr": "small_descr", "description": "description", "pt_gen": "pt_gen"}, "framework": "cangbao", "value_mappings": {"type": [{"label": "电影", "value": "movie", "standard_keys": ["category.movie"]}, {"label": "剧集", "value": "tv", "standard_keys": ["category.tv_series"]}, {"label": "短剧", "value": "tv", "standard_keys": ["category.short_drama"]}, {"label": "动画", "value": "anime", "standard_keys": ["category.animation"]}, {"label": "动漫", "value": "anime", "standard_keys": ["category.animation"]}, {"label": "儿童", "value": "anime", "standard_keys": ["category.animation"]}, {"label": "综艺", "value": "tv", "standard_keys": ["category.tv_shows"]}, {"label": "纪录", "value": "docu", "standard_keys": ["category.documentary", "category.documentaries"]}, {"label": "音乐", "value": "music", "standard_keys": ["category.music", "category.lossless_music"]}], "medium": [{"label": "UHD", "value": "UHD", "standard_keys": ["medium.uhd_bluray"]}, {"label": "Remux", "value": "Remux", "standard_keys": ["medium.remux", "medium.uhd_remux"]}, {"label": "Blu-ray", "value": "Blu-ray", "standard_keys": ["medium.bluray"]}, {"label": "WEB-DL", "value": "WEB-DL", "standard_keys": ["medium.webdl", "medium.webrip"]}, {"label": "UHDTV", "value": "UHDTV", "standard_keys": ["medium.uhdtv"]}, {"label": "HDTV", "value": "HDTV", "standard_keys": ["medium.hdtv"]}, {"label": "Encode", "value": "Encode", "standard_keys": ["medium.encode"]}, {"label": "DVD", "value": "DVD", "standard_keys": ["medium.dvdr", "medium.dvd"]}], "codec": [{"label": "AV1", "value": "AV1", "standard_keys": ["video.av1"]}, {"label": "HEVC", "value": "HEVC", "standard_keys": ["video.h265"]}, {"label": "VP9", "value": "VP9", "standard_keys": ["video.vp9"]}, {"label": "AVC", "value": "AVC", "standard_keys": ["video.h264"]}, {"label": "VC-1", "value": "VC-1", "standard_keys": ["video.vc1"]}, {"label": "MPEG-4", "value": "MPEG-4", "standard_keys": ["video.mpeg4"]}, {"label": "MPEG-2", "value": "MPEG-2", "standard_keys": ["video.mpeg2"]}, {"label": "MPEG-1", "value": "MPEG-1", "standard_keys": ["video.mpeg1"]}], "audiocodec": [{"label": "PCM", "value": "PCM", "standard_keys": ["audio.lpcm"]}, {"label": "TrueHD", "value": "TrueHD", "standard_keys": ["audio.truehd", "audio.truehd_atmos"]}, {"label": "FLAC", "value": "FLAC", "standard_keys": ["audio.flac"]}, {"label": "Opus", "value": "Opus", "standard_keys": ["audio.opus"]}, {"label": "DDP", "value": "DDP", "standard_keys": ["audio.ddp"]}, {"label": "AAC", "value": "AAC", "standard_keys": ["audio.aac"]}, {"label": "DTS", "value": "DTS", "standard_keys": ["audio.dts", "audio.dts_hd_ma", "audio.dts_hd_hr", "audio.dtsx"]}, {"label": "AC3", "value": "AC3", "standard_keys": ["audio.ac3", "audio.dd"]}], "standard": [{"label": "4320p", "value": "4320p", "standard_keys": ["resolution.r4320p"]}, {"label": "2160p", "value": "2160p", "standard_keys": ["resolution.r2160p"]}, {"label": "1440p", "value": "1440p", "standard_keys": ["resolution.r1440p"]}, {"label": "1080p", "value": "1080p", "standard_keys": ["resolution.r1080p"]}, {"label": "720p", "value": "720p", "standard_keys": ["resolution.r720p"]}, {"label": "540p", "value": "540p", "standard_keys": ["resolution.sd"]}, {"label": "480p", "value": "480p", "standard_keys": ["resolution.sd"]}], "team": [{"label": "NONE", "value": "NONE"}, {"label": "CBGWT", "value": "CBGWT"}, {"label": "CBGER", "value": "CBGER"}], "tags": [{"label": "中字", "value": "chinese_subtitle", "standard_keys": ["tag.chinese_subtitle"]}, {"label": "国语", "value": "chinese_audio", "standard_keys": ["tag.chinese_audio"]}, {"label": "英字", "value": "english_subtitle", "standard_keys": ["tag.english_subtitle"]}, {"label": "完结", "value": "complete", "standard_keys": ["tag.complete"]}, {"label": "HDR", "value": "hdr", "standard_keys": ["tag.hdr10", "tag.hdr10_plus", "tag.hdr_vivid", "tag.hlg"]}, {"label": "DV", "value": "dolby_vision", "standard_keys": ["tag.dolby_vision"]}, {"label": "原盘", "value": "original_disc", "standard_keys": ["tag.original_disc"]}, {"label": "DIY", "value": "diy", "standard_keys": ["tag.diy"]}]}}`

		return gormDB.Exec(`UPDATE sites SET framework = 'cangbao', auth_type = 'apikey', publish_form_config = ?, updated_at = datetime('now') WHERE domain = 'cangbao.ge'`, formConfig).Error
	})
}
