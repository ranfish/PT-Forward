package db

// migration235 §59.826：馒头 countries（國家/地區）国家级地区映射——
// 发布链首次投递馒头产区（2026-12-28 审核通知：动画类种子「未填
// 國家/地區(countries)」被禁用；电影/剧集分类站点前端隐藏国家选择
// TORRENT_UPLOAD_COUNTRY_HIDE_CATS 九项，其余分类必填）。
//
// 权威源：api.m-team.cc POST /api/system/countryList 实测 165 国
// （2026-12-28；文档 §18.4 列表端点漏录该端点——已补 docs/32）。
// 值集=国家 ID（字符串）；站点前端多选最多 3 个，提交时数组经
// FormData 数组 toString 变逗号分隔串（main.js api 序列化实证）——
// 投递格式 "8" / "2,12" / "8,109,17"。
//
// 与 region 粗桶域分离：馒头另有 processing（6 粗桶 CN/US-EU/HK-TW/
// JP/KR/OT）隐藏字段不在本次范围；countries 是国家级多选，故独立
// value_mappings.countries（每 dict region 键→国家 ID，标签照抄站方
// countryList 英文/原文名）。dict 98 键中 93 键有对应国家 ID；缺口
// 5 键（站点 165 国无对应项，不杜撰）：region.eu（欧洲聚合无国家 ID）
// / region.ky（开曼群岛）/ region.sd（苏丹）/ region.ae（阿联酋）/
// region.other（其他）。
//
// 幂等：value_mappings.countries 已存在整域跳过（新建型）。
// 空态：config/value_mappings 不存在 skip（不制造结构）。

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

// mteamCountryEntry 单个地区键→国家 ID（label=站方 countryList 名称）。
type mteamCountryEntry struct {
	regionKey string
	id        string
	label     string
}

// mteamCountryEntries §59.826: dict region 键→馒头国家 ID 全表（93 项，
// 2026-12-28 countryList 实测；巴基斯坦取 45=文档关键 ID、安哥拉重复项
// 用 172、印尼用 118 站方原文 Republik Indonesia）。
var mteamCountryEntries = []mteamCountryEntry{
	{"region.cn", "8", "中国"},
	{"region.hk", "109", "香港, 中國"},
	{"region.tw", "108", "台灣, 中國"},
	{"region.mo", "110", "澳門, 中國"},
	{"region.us", "2", "United States of America"},
	{"region.gb", "12", "United Kingdom"},
	{"region.jp", "17", "Japan"},
	{"region.kr", "30", "South Korea"},
	{"region.in", "70", "India"},
	{"region.th", "93", "Thailand"},
	{"region.ru", "3", "Russia"},
	{"region.de", "7", "Germany"},
	{"region.fr", "6", "France"},
	{"region.it", "9", "Italy"},
	{"region.es", "23", "Spain"},
	{"region.ca", "5", "Canada"},
	{"region.au", "20", "Australia"},
	{"region.nz", "21", "New Zealand"},
	{"region.sg", "26", "Singapore"},
	{"region.my", "40", "Malaysia"},
	{"region.se", "1", "Sweden"},
	{"region.dk", "10", "Denmark"},
	{"region.br", "18", "Brazil"},
	{"region.vn", "77", "Vietnam"},
	{"region.ph", "59", "Philippines"},
	{"region.id", "118", "Republik Indonesia"},
	{"region.be", "16", "Belgium"},
	{"region.nl", "15", "Netherlands"},
	{"region.ie", "13", "Ireland"},
	{"region.ch", "57", "Switzerland"},
	{"region.hu", "74", "Hungary"},
	{"region.no", "11", "Norway"},
	{"region.lu", "32", "Luxembourg"},
	{"region.at", "37", "Austria"},
	{"region.cz", "46", "Czech Republic"},
	{"region.tr", "55", "Turkey"},
	{"region.pl", "14", "Poland"},
	{"region.mt", "119", "Malta"},
	{"region.fi", "4", "Finland"},
	{"region.bg", "104", "Bulgaria"},
	{"region.is", "62", "Iceland"},
	{"region.gr", "42", "Greece"},
	{"region.pt", "24", "Portugal"},
	{"region.ro", "75", "Romania"},
	{"region.hr", "97", "Croatia"},
	{"region.rs", "47", "Serbia"},
	{"region.lt", "69", "Lithuania"},
	{"region.cr", "102", "Costa Rica"},
	{"region.mc", "138", "Monaco"},
	{"region.li", "132", "Liechtenstein"},
	{"region.mk", "139", "North Macedonia"},
	{"region.uy", "88", "Uruguay"},
	{"region.lv", "101", "Latvia"},
	{"region.cy", "153", "Cyprus"},
	{"region.sk", "135", "Slovakia"},
	{"region.ee", "98", "Estonia"},
	{"region.ua", "72", "Ukraine"},
	{"region.si", "64", "Slovenia"},
	{"region.jo", "133", "Jordan"},
	{"region.pr", "50", "Puerto Rico"},
	{"region.kh", "84", "Cambodia"},
	{"region.by", "136", "Belarus"},
	{"region.jm", "31", "Jamaica"},
	{"region.mw", "163", "Malawi"},
	{"region.do", "41", "Dominican Republic"},
	{"region.lb", "100", "Lebanon"},
	{"region.na", "150", "Namibia"},
	{"region.ng", "61", "Nigeria"},
	{"region.iq", "113", "Iraq"},
	{"region.ir", "112", "Iran"},
	{"region.za", "29", "South Africa"},
	{"region.ma", "131", "Morocco"},
	{"region.cl", "51", "Chile"},
	{"region.ge", "145", "Georgia"},
	{"region.eg", "103", "Egypt"},
	{"region.sa", "116", "Saudi Arabia"},
	{"region.cu", "52", "Cuba"},
	{"region.il", "44", "Israel"},
	{"region.pk", "45", "Pakistan"},
	{"region.dz", "35", "Algeria"},
	{"region.sz", "124", "Eswatini"},
	{"region.ke", "121", "Kenya"},
	{"region.kw", "146", "Kuwait"},
	{"region.mm", "170", "Myanmar"},
	{"region.kz", "114", "Kazakhstan"},
	{"region.tn", "143", "Tunisia"},
	{"region.mn", "147", "Mongolia"},
	{"region.mx", "25", "Mexico"},
	{"region.co", "99", "Colombia"},
	{"region.ar", "19", "Argentina"},
	{"region.pe", "83", "Peru"},
	{"region.ve", "73", "Venezuela"},
	{"region.bo", "173", "Bolivia"},
}

func init() {
	RegisterMigration(235, "mteam_countries_region_config", func(gormDB *gorm.DB) error {
		var config string
		if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE domain = 'api.m-team.cc'").Scan(&config).Error; err != nil {
			return fmt.Errorf("read api.m-team.cc config: %w", err)
		}
		if config == "" {
			return nil
		}
		var cfg map[string]interface{}
		if err := json.Unmarshal([]byte(config), &cfg); err != nil {
			return fmt.Errorf("parse api.m-team.cc config: %w", err)
		}
		vm, ok := cfg["value_mappings"].(map[string]interface{})
		if !ok {
			return nil // 空态 skip：无 value_mappings 不制造结构
		}
		if existing, ok := vm["countries"].([]interface{}); ok && len(existing) > 0 {
			return nil // 幂等：countries 域已存在整域跳过
		}
		entries := make([]interface{}, 0, len(mteamCountryEntries))
		for _, e := range mteamCountryEntries {
			entries = append(entries, map[string]interface{}{
				"label":         e.label,
				"value":         e.id,
				"standard_keys": []string{e.regionKey},
			})
		}
		vm["countries"] = entries
		if ff, ok := cfg["form_fields"].(map[string]interface{}); ok {
			ff["countries"] = "countries"
		}
		blob, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		return gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = 'api.m-team.cc'`, string(blob)).Error
	})
}
