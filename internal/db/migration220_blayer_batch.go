package db

// migration220~224 §59.824: B 层第一批 5 站 region 域补配（开闸站逐站
// 复查用户定案——「站方值集=需求方/词表=供给方」§59.823 矩阵应用）。
//
// 案情：B 层扫描（§59.823）实锤 13 站发布表单有地区字段但未配 region
// 域（字段名复用陷阱——source_sel/team_sel/processing_sel 各站实义
// 不同）；用户定案「开闸目标站全部复查」——13 站中 11 站开闸，本批
// 第一梯队 5 站（值集语义最清晰）：垃圾堆/我堡/咖啡/好多油/红豆饭。
//
// 桶键分配规则（§59.823 定案复用）：
//   粗桶站：欧美桶=既有 13 键+A 组欧洲 30 键（m217EuropeKeys 复用）+ru；
//     港台合并桶=hk+tw+mo；SEA 桶含 D 组 mm/kh；
//   分国站（红豆饭 12 桶）：每桶只挂对应国键（us/gb/hk/tw/sg/my），
//     EU 桶=欧洲组——分国精确主义，无桶词 miss 兜 Other；
//   港台分立站（垃圾堆）：台湾桶=tw、香港桶=hk+mo（港澳语义组）；
//   B/C 组（中东/非洲/中亚/美洲）一律不挂——miss 兜底 Other（熊猫
//   migration217 先例·审核实践一致·待定案挂欧美则增量）。
//
// 幂等：region 键已存在整域跳过（新建型——区别于 217 桶键扩容型）。
// 空态：value_mappings 不存在 skip（不制造结构）。
import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"
)

// regionBucketSpec §59.824: 站桶规格（value+label+键集；bare=兜底桶无键）。
type regionBucketSpec struct {
	value string
	label string
	keys  []string
	bare  bool
}

// euroUSBucketKeys 粗桶站欧美桶键集（§59.823 熊猫 217 终态同构）：
// 既有 13 + A 组 30 + ru（nl 经 §59.823 词表全收由死键转活键）。
func euroUSBucketKeys() []string {
	out := []string{
		"region.us", "region.gb", "region.ca", "region.au", "region.fr",
		"region.de", "region.it", "region.es", "region.nz", "region.se",
		"region.nl", "region.eu", "region.ru",
	}
	out = append(out, m217EuropeKeys...)
	return out
}

// hkTWKeys 港台合并桶。
func hkTWKeys() []string { return []string{"region.hk", "region.tw", "region.mo"} }

// seaBucketKeys 东南亚桶（含 §59.823 D 组）。
func seaBucketKeys() []string {
	return []string{"region.th", "region.vn", "region.ph", "region.my", "region.sg", "region.id", "region.mm", "region.kh"}
}

// applyRegionMapping §59.824 共享注入单点：region 域不存在时写入
// form_fields.region + value_mappings.region（整域新建——幂等=已存在跳过）。
func applyRegionMapping(gormDB *gorm.DB, domain, field string, buckets []regionBucketSpec) error {
	var config string
	if err := gormDB.Raw("SELECT publish_form_config FROM sites WHERE domain = ?", domain).Scan(&config).Error; err != nil {
		return fmt.Errorf("read %s config: %w", domain, err)
	}
	if config == "" {
		return nil
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(config), &cfg); err != nil {
		return fmt.Errorf("parse %s config: %w", domain, err)
	}
	vm, ok := cfg["value_mappings"].(map[string]interface{})
	if !ok {
		return nil // 空态 skip：无 value_mappings 不制造结构
	}
	if _, exists := vm["region"]; exists {
		return nil // 幂等：region 域已存在整域跳过
	}
	if ff, ok := cfg["form_fields"].(map[string]interface{}); ok {
		ff["region"] = field
	}
	entries := make([]map[string]interface{}, 0, len(buckets))
	for _, b := range buckets {
		e := map[string]interface{}{
			"label": b.label,
			"value": b.value,
		}
		if !b.bare {
			ks := make([]interface{}, 0, len(b.keys))
			for _, k := range b.keys {
				ks = append(ks, k)
			}
			e["standard_keys"] = ks
		}
		entries = append(entries, e)
	}
	vm["region"] = entries
	blob, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return gormDB.Exec(`UPDATE sites SET publish_form_config = ?, updated_at = datetime('now') WHERE domain = ?`, string(blob), domain).Error
}

func init() {
	// migration220 垃圾堆：source_sel[4]=地区 8 桶（港台分立）。
	RegisterMigration(220, "lajidui_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "pt.lajidui.top", "source_sel[4]", []regionBucketSpec{
			{value: "7", label: "大陆", keys: []string{"region.cn"}},
			{value: "2", label: "台湾", keys: []string{"region.tw"}},
			{value: "8", label: "香港", keys: []string{"region.hk", "region.mo"}}, // 港澳语义组
			{value: "10", label: "日本", keys: []string{"region.jp"}},
			{value: "11", label: "韩国", keys: []string{"region.kr"}},
			{value: "1", label: "欧美", keys: euroUSBucketKeys()},
			{value: "3", label: "印度", keys: []string{"region.in"}},
			{value: "6", label: "Other", bare: true},
		})
	})
	// migration221 我堡：processing_sel=地区 6 桶（港台合并）。
	RegisterMigration(221, "ourbits_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "ourbits.club", "processing_sel", []regionBucketSpec{
			{value: "1", label: "CN（中国大陆）", keys: []string{"region.cn"}},
			{value: "2", label: "US/EU（欧美）", keys: euroUSBucketKeys()},
			{value: "3", label: "HK/TW（港台）", keys: hkTWKeys()},
			{value: "4", label: "JP（日）", keys: []string{"region.jp"}},
			{value: "5", label: "KR（韩）", keys: []string{"region.kr"}},
			{value: "6", label: "OT（其他）", bare: true},
		})
	})
	// migration222 咖啡：source_sel[4]=地区 7 桶（港台合并）。
	RegisterMigration(222, "ptcafe_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "ptcafe.club", "source_sel[4]", []regionBucketSpec{
			{value: "1", label: "大陆", keys: []string{"region.cn"}},
			{value: "2", label: "港台", keys: hkTWKeys()},
			{value: "3", label: "欧美", keys: euroUSBucketKeys()},
			{value: "4", label: "日本", keys: []string{"region.jp"}},
			{value: "5", label: "韩国", keys: []string{"region.kr"}},
			{value: "6", label: "印度", keys: []string{"region.in"}},
			{value: "7", label: "其他", bare: true},
		})
	})
	// migration223 好多油：processing_sel=地区 8 桶（同熊猫形态：港台
	// 合并+SEA 独立+印度独立）。
	RegisterMigration(223, "hdupt_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "pt.hdupt.com", "processing_sel", []regionBucketSpec{
			{value: "1", label: "CN/中国内地", keys: []string{"region.cn"}},
			{value: "3", label: "HK/TW/港台", keys: hkTWKeys()},
			{value: "2", label: "US/EU/欧美", keys: euroUSBucketKeys()},
			{value: "4", label: "JP/日本", keys: []string{"region.jp"}},
			{value: "5", label: "KR/韩国", keys: []string{"region.kr"}},
			{value: "6", label: "India/印度", keys: []string{"region.in"}},
			{value: "8", label: "SEA/东南亚", keys: seaBucketKeys()},
			{value: "7", label: "Other", bare: true},
		})
	})
	// migration225 13城：processing_sel[4]=地区 7 桶（§59.824 实测——
	// 「中国（含港澳台）」合并桶形态：cn+hk+tw+mo 归一桶；泰国独立无
	// 东南亚桶）。历史注：migration103 时代「产区槽不配」旧策略残留
	// （咖啡定案——HDVideo migration149 单站翻转未推广·§59.824 根因）。
	RegisterMigration(225, "city13_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "13city.org", "processing_sel[4]", []regionBucketSpec{
			{value: "1", label: "中国（含港澳台）", keys: []string{"region.cn", "region.hk", "region.tw", "region.mo"}},
			{value: "2", label: "日本", keys: []string{"region.jp"}},
			{value: "3", label: "泰国", keys: []string{"region.th"}},
			{value: "4", label: "印度", keys: []string{"region.in"}},
			{value: "5", label: "韩国", keys: []string{"region.kr"}},
			{value: "6", label: "欧美", keys: euroUSBucketKeys()},
			{value: "7", label: "Other（其他）", bare: true},
		})
	})
	// migration226 农场：source_sel[4]=地区 9 桶（§59.824 实测——港台分立
	// 型同垃圾堆：内地/香港/台湾三桶，欧美粗桶）。
	RegisterMigration(226, "farm_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "pt.0ff.cc", "source_sel[4]", []regionBucketSpec{
			{value: "1", label: "内地 (China,CHN)", keys: []string{"region.cn"}},
			{value: "2", label: "香港 (HKG,CHN)", keys: []string{"region.hk", "region.mo"}},
			{value: "3", label: "台湾 (TWN,CHN)", keys: []string{"region.tw"}},
			{value: "4", label: "韩国 (KOR)", keys: []string{"region.kr"}},
			{value: "5", label: "欧美 (Western)", keys: euroUSBucketKeys()},
			{value: "6", label: "日本 (JPN)", keys: []string{"region.jp"}},
			{value: "7", label: "印度 (IND)", keys: []string{"region.in"}},
			{value: "8", label: "泰国 (Th)", keys: []string{"region.th"}},
			{value: "9", label: "其它 (Other)", bare: true},
		})
	})
	// migration227 OKPT：processing_sel[4]=地区 8 桶（§59.824 实测——
	// 同熊猫 8 桶形态〔中国大陆/港澳台/欧美/日/韩/印/东南亚/其他〕；
	// [5] 特别区 mode 同值集不配——form_fields 单键同熊猫 216 先例）。
	RegisterMigration(227, "okpt_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "www.okpt.net", "processing_sel[4]", []regionBucketSpec{
			{value: "1", label: "中国大陆（CN）", keys: []string{"region.cn"}},
			{value: "2", label: "港澳台（HK/MAC/TW）", keys: hkTWKeys()},
			{value: "3", label: "欧美（EU/US）", keys: euroUSBucketKeys()},
			{value: "4", label: "日本（JP）", keys: []string{"region.jp"}},
			{value: "5", label: "韩国（KR）", keys: []string{"region.kr"}},
			{value: "6", label: "印度（India）", keys: []string{"region.in"}},
			{value: "7", label: "东南亚（SEA）", keys: seaBucketKeys()},
			{value: "8", label: "其他（Other）", bare: true},
		})
	})
	// migration224 红豆饭：processing_sel[4]=地区 12 桶分国（US/UK/EU/
	// HK/TW/SG/MY 独立——分国精确主义：无桶词 miss 兜 Other；EU 桶=
	// 欧洲组不含 ru/us/gb 等已有独立桶国）。
	RegisterMigration(224, "hdfans_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "hdfans.org", "processing_sel[4]", []regionBucketSpec{
			{value: "1", label: "CN/中国大陆", keys: []string{"region.cn"}},
			{value: "2", label: "US/美国", keys: []string{"region.us"}},
			{value: "3", label: "UK/英国", keys: []string{"region.gb"}},
			{value: "4", label: "HK/香港", keys: []string{"region.hk", "region.mo"}},
			{value: "5", label: "TW/台湾", keys: []string{"region.tw"}},
			{value: "6", label: "JP/日本", keys: []string{"region.jp"}},
			{value: "7", label: "KR/韩国", keys: []string{"region.kr"}},
			{value: "8", label: "EU/欧洲", keys: append([]string{"region.se", "region.eu"}, m217EuropeKeys...)},
			{value: "9", label: "Other/其他", bare: true},
			{value: "10", label: "IN/印度", keys: []string{"region.in"}},
			{value: "11", label: "SG/新加坡", keys: []string{"region.sg"}},
			{value: "12", label: "MY/马来西亚", keys: []string{"region.my"}},
		})
	})
	// migration228 麒麟：source_sel[4]=地区 18 桶（§59.824 二批实测——
	// 分国最细：CN/HK/TW/US/EU/JPN/KR/GB/FR/DE/IN/RU/CA/BR/SE/DK/TH/
	// Other，value 实测非连续 15~35。EU 桶=欧洲组（A 组 30+eu+nz——
	// se/dk 有独立桶不重挂）；AU/IT/ES 无桶词 miss 兜 14 Other=分国精确。
	RegisterMigration(228, "hdkyl_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "www.hdkyl.in", "source_sel[4]", []regionBucketSpec{
			{value: "15", label: "CN/中国", keys: []string{"region.cn"}},
			{value: "16", label: "HK/香港", keys: []string{"region.hk", "region.mo"}},
			{value: "17", label: "TW/台湾", keys: []string{"region.tw"}},
			{value: "18", label: "US/美国", keys: []string{"region.us"}},
			{value: "19", label: "JPN/日本", keys: []string{"region.jp"}},
			{value: "20", label: "Kr/韩国", keys: []string{"region.kr"}},
			{value: "21", label: "GB/英国", keys: []string{"region.gb"}},
			{value: "22", label: "FR/法国", keys: []string{"region.fr"}},
			{value: "23", label: "DE/德国", keys: []string{"region.de"}},
			{value: "25", label: "IN/印度", keys: []string{"region.in"}},
			{value: "30", label: "RU/俄罗斯", keys: []string{"region.ru"}},
			{value: "31", label: "CA/加拿大", keys: []string{"region.ca"}},
			{value: "32", label: "BR/巴西", keys: []string{"region.br"}},
			{value: "33", label: "SE/瑞典", keys: []string{"region.se"}},
			{value: "34", label: "DK/丹麦", keys: []string{"region.dk"}},
			{value: "35", label: "TH/泰国", keys: []string{"region.th"}},
			{value: "28", label: "EU/欧洲", keys: append([]string{"region.eu", "region.nz"}, m217EuropeKeys...)},
			{value: "14", label: "Other/其他", bare: true},
		})
	})
	// migration229 猫：team_sel 实义地区 8 桶（§59.824 二批实测——字段名
	// team_sel 但值集是地区，文档+实测双证；「其它」桶语义描述含阿联酋/
	// 柬埔寨等=B/C/D 组兜底一致）。
	RegisterMigration(229, "pterclub_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "pterclub.net", "team_sel", []regionBucketSpec{
			{value: "1", label: "大陆 (Mainland,CHN)", keys: []string{"region.cn"}},
			{value: "2", label: "香港 (HKG,CHN)", keys: []string{"region.hk", "region.mo"}},
			{value: "3", label: "台湾 (TWN,CHN)", keys: []string{"region.tw"}},
			{value: "4", label: "欧美 (Western)", keys: euroUSBucketKeys()},
			{value: "5", label: "韩国 (KOR)", keys: []string{"region.kr"}},
			{value: "6", label: "日本 (JPN)", keys: []string{"region.jp"}},
			{value: "7", label: "印度 (IND)", keys: []string{"region.in"}},
			{value: "8", label: "其它 (Other)", bare: true},
		})
	})
	// migration230 蟹黄堡：processing_sel[4]=地区 7 桶（§59.824 二批实测
	// ——文档记 8 值有误实测 7〔其他/CN/港台/欧美/日/韩/印·无东南亚桶
	// ——泰国词 miss 兜其他〕；[6] 特别区 mode 同值集，form_fields 只配
	// [4] 同 OKPT/熊猫先例）。
	RegisterMigration(230, "crabpt_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "crabpt.vip", "processing_sel[4]", []regionBucketSpec{
			{value: "2", label: "中国大陆（CN）", keys: []string{"region.cn"}},
			{value: "3", label: "港台（HK/TW）", keys: hkTWKeys()},
			{value: "4", label: "欧美（EU/US）", keys: euroUSBucketKeys()},
			{value: "5", label: "日本（JP）", keys: []string{"region.jp"}},
			{value: "6", label: "韩国（KR）", keys: []string{"region.kr"}},
			{value: "7", label: "印度（India）", keys: []string{"region.in"}},
			{value: "1", label: "其他（Other）", bare: true},
		})
	})
	// migration231 阿玲：source_sel[4]=地区 11 桶（§59.824 二批——文档值集
	// 〔实测 500 异常站方防护·值集以文档为准待发布实测修正〕；分国细型：
	// 印尼/泰国/苏联独立桶——苏联是 region.ru 的 variant 归挂）。
	RegisterMigration(231, "aling_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "pt.aling.de", "source_sel[4]", []regionBucketSpec{
			{value: "1", label: "内地", keys: []string{"region.cn"}},
			{value: "2", label: "香港", keys: []string{"region.hk", "region.mo"}},
			{value: "3", label: "台湾", keys: []string{"region.tw"}},
			{value: "4", label: "日本", keys: []string{"region.jp"}},
			{value: "5", label: "朝鲜（韩国）", keys: []string{"region.kr"}},
			{value: "6", label: "印度", keys: []string{"region.in"}},
			{value: "7", label: "印尼", keys: []string{"region.id"}},
			{value: "8", label: "泰国", keys: []string{"region.th"}},
			{value: "9", label: "苏联", keys: []string{"region.ru"}},
			{value: "10", label: "欧米（欧美）", keys: euroUSBucketKeys()},
			{value: "11", label: "其他", bare: true},
		})
	})
	// migration232 野马：region=地区 8 桶（§59.824 二批——文档值集〔实测
	// JSON 拒绝 upload.php 防护·值集以文档为准〕；**value 形态为字符串**
	// 非数字〔"CN(中国)" 等——按文档字面〕；美欧分立：US=[us]、EU=欧洲组
	// 〔澳/加无桶 miss 兜 Other=分国精确〕）。
	RegisterMigration(232, "yemapt_region_config", func(gormDB *gorm.DB) error {
		return applyRegionMapping(gormDB, "www.yemapt.org", "region", []regionBucketSpec{
			{value: "CN(中国)", label: "中国大陆", keys: []string{"region.cn"}},
			{value: "HK/CN(香港)", label: "香港", keys: []string{"region.hk", "region.mo"}},
			{value: "TW/CN(台湾)", label: "台湾", keys: []string{"region.tw"}},
			{value: "US(美国)", label: "美国", keys: []string{"region.us"}},
			{value: "EU(欧洲)", label: "欧洲", keys: append([]string{"region.eu", "region.nz"}, m217EuropeKeys...)},
			{value: "JP(日本)", label: "日本", keys: []string{"region.jp"}},
			{value: "KR(韩国)", label: "韩国", keys: []string{"region.kr"}},
			{value: "Other", label: "其他", bare: true},
		})
	})
}
