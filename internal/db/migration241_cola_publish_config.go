package db

// migration241 §59.841: 可乐（ColaPT）目标站开闸——publish_form_config+is_target。
//
// 架构（automation 三步 REST·全库第三形态——非 NP 表单非 API JSON 单发）：
//   - form_fields 八域（type→category/medium→source/standard→resolution/
//     codec→video_codec/small_descr→subtitle/description→description/
//     technical_info→media_info/screenshots→screenshots）——jobs/setForm
//     通用链自动填值（值=40.38 站方枚举，miss 省略）
//   - cola 通道字段（hdr/audio/subtitles/release_scope/release_group/
//     effect_subtitles/media_id/new_media）走 executor colaBuildPublish
//     注入（§59.841——ExtraFields["cola_publish"] 桥接，ColaAdapter 三步消费）
//   - type 值映射六类（movie/tv/anime/variety/documentary/other——
//     documentary 单复数双键 §59.376 铁律；music/sports/mv 等影视外类别
//     不配键→§59.289 fail-fast 本地拦〔§59.841 用户定案〕）
//   - medium/standard/codec 值映射只配 dict 真实键+40.38 枚举交集
//     （miss 省略不投——PTNexus 旧字典虚标值不照搬）
//
// 幂等：条件写（is_target=0 或配置空才 UPDATE——migration139 模式，用户
// 手动改过不覆盖）。启动对账只删幽灵站、SeedSites 只对新行补写
// is_target=false——本 migration 开闸后无重置路径（rousi 先例同构）。
// publish_supported 门槛双 JSON 同步：supported_sites.json 随版加
// publish_supported:true（§59.318 语义）。
import (
	"gorm.io/gorm"
)

func init() {
	RegisterMigration(241, "cola_publish_config", func(gormDB *gorm.DB) error {
		return gormDB.Exec(`UPDATE sites SET is_target = 1, publish_form_config = ?,
			updated_at = datetime('now')
			WHERE domain = 'www.colapt.com' AND (is_target = 0 OR publish_form_config IS NULL OR publish_form_config = '')`,
			`{"enabled": true, "anonymous": false, "framework": "cola",
"form_fields": {
	"type": "category",
	"medium": "source",
	"standard": "resolution",
	"codec": "video_codec",
	"small_descr": "subtitle",
	"description": "description",
	"technical_info": "media_info",
	"screenshots": "screenshots"
},
"value_mappings": {
	"type": [
		{"label": "电影", "value": "movie", "standard_keys": ["category.movie"]},
		{"label": "电视剧", "value": "tv", "standard_keys": ["category.tv_series"]},
		{"label": "动漫", "value": "anime", "standard_keys": ["category.animation"]},
		{"label": "综艺", "value": "variety", "standard_keys": ["category.tv_shows"]},
		{"label": "纪录片", "value": "documentary", "standard_keys": ["category.documentary", "category.documentaries"]},
		{"label": "其它", "value": "other", "standard_keys": ["category.other"]}
	],
	"medium": [
		{"label": "Blu-ray Disc", "value": "Blu-ray Disc", "standard_keys": ["medium.bluray", "medium.uhd_bluray", "medium.bluray_3d"]},
		{"label": "Remux", "value": "Remux", "standard_keys": ["medium.remux", "medium.uhd_remux"]},
		{"label": "Encode", "value": "Encode", "standard_keys": ["medium.encode"]},
		{"label": "BDRip", "value": "BDRip", "standard_keys": ["medium.bdrip"]},
		{"label": "WEB-DL", "value": "WEB-DL", "standard_keys": ["medium.webdl"]},
		{"label": "WEBRip", "value": "WEBRip", "standard_keys": ["medium.webrip"]},
		{"label": "HDTV", "value": "HDTV", "standard_keys": ["medium.hdtv", "medium.uhdtv"]},
		{"label": "TVRip", "value": "TVRip", "standard_keys": ["medium.tvrip"]},
		{"label": "DVD", "value": "DVD", "standard_keys": ["medium.dvd"]},
		{"label": "DVDRip", "value": "DVDRip", "standard_keys": ["medium.dvdrip"]}
	],
	"standard": [
		{"label": "2160p", "value": "2160p", "standard_keys": ["resolution.r2160p"]},
		{"label": "1080p", "value": "1080p", "standard_keys": ["resolution.r1080p"]},
		{"label": "1080i", "value": "1080i", "standard_keys": ["resolution.r1080i"]},
		{"label": "720p", "value": "720p", "standard_keys": ["resolution.r720p"]},
		{"label": "480p", "value": "480p", "standard_keys": ["resolution.r480p"]}
	],
	"codec": [
		{"label": "HEVC / H.265", "value": "HEVC / H.265", "standard_keys": ["video.h265", "video.x265"]},
		{"label": "AVC / H.264", "value": "AVC / H.264", "standard_keys": ["video.h264", "video.x264"]},
		{"label": "AV1", "value": "AV1", "standard_keys": ["video.av1"]},
		{"label": "VP9", "value": "VP9", "standard_keys": ["video.vp9"]},
		{"label": "VC-1", "value": "VC-1", "standard_keys": ["video.vc1"]},
		{"label": "MPEG-2", "value": "MPEG-2", "standard_keys": ["video.mpeg2"]}
	]
}}`).Error
	})
}
