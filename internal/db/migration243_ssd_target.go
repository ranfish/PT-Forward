package db

// migration243 §59.844 刀C: 不可说（SpringSunday）目标站开闸——
// publish_form_config + is_target。
//
// 全字段消费设计（docs/32/springsunday.md §59.844 章）：
//   - form_fields 13 域（type/region→source_sel/medium/standard/codec/
//     audiocodec/small_descr/imdb_url+dburl 双键同投 url（豆瓣优先——
//     setForm 顺序天然实现）/screenshots→url_vimages/technical_info→
//     Media_BDInfo/description→descr）
//   - descr_quote_only=true（劳改所同型先例 §59.541 附十二——SSD 从豆瓣
//     链接自渲染简介，descr 只投 [quote]声明[/quote]）
//   - anonymous=true（SSD 上传页 uplver 默认勾选——匿名发布站默认）
//   - type 值映射不含 category.animation（ssdCategoryValue 按 Value 字段
//     路由 501 Movies/502 TV Series——标准键直查会命中错误桶）
//   - region 值映射覆盖欧美桶 54 键（含刀B 补齐的 27 小国）+ 单地区 8 键
//   - medium encode→BDRip(6)——applyMediumSourceFidelity 自动分流 WEB
//     源压制→WEBRip(8)
//   - audiocodec DTS 三合一（dts_hd_ma/dts_hd_hr/dts_x→DTS-HD(1)——
//     站方 upload.js determine_audio_codec 同款归并）
//   - url_poster 不映射（SSD「留空则使用豆瓣或IMDb的海报」——站方有
//     豆瓣解析基建·审计 #52-54 交叉验证实锤）
//   - offer 不映射（不选）；uplver 走 adapter Anonymous 通道
//
// 幂等：条件写（is_target=0 或配置空才 UPDATE——migration241 模式，
// 用户手动改过不覆盖）。
import (
	"gorm.io/gorm"
)

func init() {
	RegisterMigration(243, "ssd_target_publish_config", func(gormDB *gorm.DB) error {
		return gormDB.Exec(`UPDATE sites SET is_target = 1, publish_form_config = ?,
			updated_at = datetime('now')
			WHERE domain = 'springsunday.net' AND (is_target = 0 OR publish_form_config IS NULL OR publish_form_config = '')`,
			`{"enabled": true, "anonymous": true, "descr_quote_only": true, "framework": "np",
"form_fields": {
	"type": "type",
	"region": "source_sel",
	"medium": "medium_sel",
	"standard": "standard_sel",
	"codec": "codec_sel",
	"audiocodec": "audiocodec_sel",
	"small_descr": "small_descr",
	"imdb_url": "url",
	"dburl": "url",
	"screenshots": "url_vimages",
	"technical_info": "Media_BDInfo",
	"description": "descr"
},
"value_mappings": {
	"type": [
		{"label": "Movies(电影)", "value": "501", "standard_keys": ["category.movie"]},
		{"label": "TV Series(剧集)", "value": "502", "standard_keys": ["category.tv_series", "category.short_drama"]},
		{"label": "Docs(纪录)", "value": "503", "standard_keys": ["category.documentary", "category.documentaries"]},
		{"label": "TV Shows(综艺)", "value": "505", "standard_keys": ["category.tv_shows"]},
		{"label": "Sports(体育)", "value": "506", "standard_keys": ["category.sports"]},
		{"label": "MV(音乐视频)", "value": "507", "standard_keys": ["category.mv", "category.music_video", "category.concert"]},
		{"label": "Music(音乐)", "value": "508", "standard_keys": ["category.music", "category.lossless_music"]},
		{"label": "Audio(有声)", "value": "510", "standard_keys": ["category.audiobook"]},
		{"label": "Other(其他类型)", "value": "509", "standard_keys": ["category.other", "category.game", "category.software", "category.ebook", "category.education", "category.comic"]}
	],
	"region": [
		{"label": "Mainland(大陆)", "value": "1", "standard_keys": ["region.cn"]},
		{"label": "Hongkong(香港)", "value": "2", "standard_keys": ["region.hk"]},
		{"label": "Taiwan(台湾)", "value": "3", "standard_keys": ["region.tw"]},
		{"label": "West(欧美)", "value": "4", "standard_keys": ["region.us", "region.gb", "region.de", "region.fr", "region.it", "region.es", "region.ca", "region.au", "region.nz", "region.ie", "region.at", "region.be", "region.nl", "region.ch", "region.se", "region.dk", "region.no", "region.fi", "region.pl", "region.cz", "region.hu", "region.ro", "region.bg", "region.gr", "region.pt", "region.ua", "region.by", "region.is", "region.ee", "region.lv", "region.lt", "region.lu", "region.mc", "region.mt", "region.cy", "region.sk", "region.si", "region.hr", "region.rs", "region.mk", "region.jm", "region.do", "region.cr", "region.cu", "region.mx", "region.br", "region.ar", "region.cl", "region.co", "region.pe", "region.ve", "region.uy", "region.bo", "region.eu", "region.al", "region.ad", "region.ba", "region.va", "region.me", "region.md", "region.sm", "region.ag", "region.bb", "region.bs", "region.pa", "region.bz", "region.dm", "region.gd", "region.ht", "region.hn", "region.ni", "region.sv", "region.kn", "region.lc", "region.vc", "region.tt", "region.gt", "region.py", "region.ec", "region.gy", "region.sr"]},
		{"label": "Japan(日本)", "value": "5", "standard_keys": ["region.jp"]},
		{"label": "Korea(韩国)", "value": "6", "standard_keys": ["region.kr"]},
		{"label": "India(印度)", "value": "7", "standard_keys": ["region.in"]},
		{"label": "Russia(俄国)", "value": "8", "standard_keys": ["region.ru"]},
		{"label": "Thailand(泰国)", "value": "9", "standard_keys": ["region.th"]},
		{"label": "Other(其他地区)", "value": "99", "standard_keys": ["region.other"]}
	],
	"medium": [
		{"label": "Blu-ray", "value": "1", "standard_keys": ["medium.bluray", "medium.uhd_bluray", "medium.bluray_3d"]},
		{"label": "Remux", "value": "4", "standard_keys": ["medium.remux", "medium.uhd_remux"]},
		{"label": "MiniBD", "value": "2", "standard_keys": ["medium.minibd"]},
		{"label": "BDRip", "value": "6", "standard_keys": ["medium.bdrip", "medium.encode"]},
		{"label": "WEB-DL", "value": "7", "standard_keys": ["medium.webdl"]},
		{"label": "WEBRip", "value": "8", "standard_keys": ["medium.webrip"]},
		{"label": "HDTV", "value": "5", "standard_keys": ["medium.hdtv", "medium.uhdtv"]},
		{"label": "TVRip", "value": "9", "standard_keys": ["medium.tvrip"]},
		{"label": "DVD", "value": "3", "standard_keys": ["medium.dvd"]},
		{"label": "DVDRip", "value": "10", "standard_keys": ["medium.dvdrip"]},
		{"label": "CD", "value": "11"},
		{"label": "Other", "value": "99", "standard_keys": ["medium.other"]}
	],
	"standard": [
		{"label": "2160p", "value": "1", "standard_keys": ["resolution.r2160p"]},
		{"label": "1080p", "value": "2", "standard_keys": ["resolution.r1080p"]},
		{"label": "1080i", "value": "3", "standard_keys": ["resolution.r1080i"]},
		{"label": "720p", "value": "4", "standard_keys": ["resolution.r720p"]},
		{"label": "SD", "value": "5", "standard_keys": ["resolution.r480p"]},
		{"label": "Other", "value": "99", "standard_keys": ["resolution.r4320p", "resolution.r1440p"]}
	],
	"codec": [
		{"label": "H.265/HEVC", "value": "1", "standard_keys": ["video.h265", "video.x265"]},
		{"label": "H.264/AVC", "value": "2", "standard_keys": ["video.h264", "video.x264"]},
		{"label": "VC-1", "value": "3", "standard_keys": ["video.vc1"]},
		{"label": "MPEG-2", "value": "4", "standard_keys": ["video.mpeg2"]},
		{"label": "AV1", "value": "5", "standard_keys": ["video.av1"]},
		{"label": "Other", "value": "99", "standard_keys": ["video.vp9", "video.avs2", "video.h266", "video.xvid"]}
	],
	"audiocodec": [
		{"label": "DTS-HD", "value": "1", "standard_keys": ["audio.dts_hd_ma", "audio.dts_hd_hr", "audio.dts_x"]},
		{"label": "TrueHD", "value": "2", "standard_keys": ["audio.truehd"]},
		{"label": "LPCM", "value": "6", "standard_keys": ["audio.lpcm"]},
		{"label": "DTS", "value": "3", "standard_keys": ["audio.dts"]},
		{"label": "E-AC-3", "value": "11", "standard_keys": ["audio.ddp"]},
		{"label": "AC-3", "value": "4", "standard_keys": ["audio.dd"]},
		{"label": "AAC", "value": "5", "standard_keys": ["audio.aac"]},
		{"label": "FLAC", "value": "7", "standard_keys": ["audio.flac"]},
		{"label": "APE", "value": "8", "standard_keys": ["audio.ape"]},
		{"label": "WAV", "value": "9", "standard_keys": ["audio.wav"]},
		{"label": "MP3", "value": "10", "standard_keys": ["audio.mp3"]},
		{"label": "OPUS", "value": "12", "standard_keys": ["audio.opus"]},
		{"label": "AV3A", "value": "13"},
		{"label": "Other", "value": "99", "standard_keys": ["audio.alac", "audio.dsd"]}
	]
}}`).Error
	})
}
