package db

import (
	"gorm.io/gorm"
)

// migration242 §59.841 附二: 可乐 form_config 发布策略对齐 Web 六步表单
// （用户实读 Web 页面逐项对齐后的三处修正）：
//
//	① 摘 screenshots 域——04 步零截图地址+05 步截图内嵌 description
//	  （[img] BBCode·"内容简介已包含图片时不再强制三张截图"Web 口径；
//	  §59.541 附十一机制反向利用：无 screenshots 域 → assembleDescription
//	  自动内嵌 [img] ≤8 张——零代码配置驱动）
//	② anonymous:true——06 步发布选项「匿名发布开关开启」（用户定案；
//	  可乐无 uplver 域键不受 §59.640 fresh_install「uplver 站默认 false」
//	  断言约束）
//
// 幂等：LIKE 条件——form_config 仍含旧 screenshots 域键才重写（重写后
// 不再匹配）；用户已自行调整掉该域的行零触碰。本 migration 是站方适配
// 策略级修正（241 幂等的「用户手改不覆盖」让位于行为级变更——保留的
// 键会被策略升级覆盖，删除过该键的自定义行保持不动）。
func init() {
	RegisterMigration(242, "cola_publish_strategy_alignment", func(gormDB *gorm.DB) error {
		return gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now')
			WHERE domain = 'www.colapt.com' AND publish_form_config LIKE '%"screenshots": "screenshots"%'`,
			`{"enabled": true, "anonymous": true, "framework": "cola",
"form_fields": {
	"type": "category",
	"medium": "source",
	"standard": "resolution",
	"codec": "video_codec",
	"small_descr": "subtitle",
	"description": "description",
	"technical_info": "media_info"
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
