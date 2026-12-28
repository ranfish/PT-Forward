package model

import "encoding/json"

// §59.147 站点发布配置中心 — PublishFormConfig: 每站一份发布表单完整配置文档。
//
// 存于 sites.publish_form_config（单列 JSON），三层消费流：
//
//	种子流: sites_source_keys JSON → 新站接入初始值（出厂模板）
//	更新流: 配置 UI（HTML 上传 diff 确认）改 DB 即时生效——站方改版零发版响应
//	消费流: 发布链 DB 优先（切片 2 执行器切读；切片 1 先落库）
//
// C1 双开关: Enabled=配置启停（处方）；发布时选站勾选=动作开关（开药）。
type PublishFormConfig struct {
	// Enabled 配置启用位（数据+启停一体——§59.147 C1）
	Enabled bool `json:"enabled"`

	// Framework 配置生成形态（np/unit3d/...——L5 框架边界，切片 2 限 NP 家族）
	Framework string `json:"framework,omitempty"`

	// PreAuditURL 站方官方预审接口（§59.150：提交前预检——passed 才提交）
	PreAuditURL string `json:"pre_audit_url,omitempty"`

	// Anonymous 匿名发布站点默认（§59.159 用户定案：站点配置-发布配置勾选项——
	// 勾选=该站发布默认匿名 uplver=yes；发布请求可显式覆盖）
	Anonymous bool `json:"anonymous,omitempty"`

	// Offer 候选发布站点默认（§59.421 用户定案：站点配置-发布配置勾选项——
	// 勾选=该站发布走候选流程 offers/asoffer=yes；默认不勾=直接发布。
	// checkbox 语义：勾=自愿进候选区（站方管理员审核）；优堡积分制/
	// 家园 Crazy User 等级为站方后端强制路由层与此独立）
	Offer bool `json:"offer,omitempty"`

	// DescrQuoteOnly §59.541 附十二: 其它信息仅投引用块（劳改所形态——
	// 站方详情页有独立「豆瓣信息」渲染区：根据 pt_gen 链接自动解析简介，
	// descr 里的 PTGen 正文是重复冗余。勾选=descr 仅引用块+来源声明）
	DescrQuoteOnly bool `json:"descr_quote_only,omitempty"`

	// FormFields 逻辑域 → 表单字段名（站方 HTML 真名，如幸运 medium_sel[4] data-mode 后缀）
	FormFields map[string]string `json:"form_fields,omitempty"`

	// ValueMappings 域 → 站方值列表（label→standard_key 化——§59.147 C2 归拢）
	ValueMappings map[string][]FormValueMapping `json:"value_mappings,omitempty"`

	// TagConfig 存量兼容（mode+span 字段名已入 FormFields.tags；切片 2 收敛后可移除）
	TagConfig *SiteTagConfig `json:"tag_config_legacy,omitempty"`
}

// 逻辑域常量（FormFields key）：发布链内部统一域，站点差异收敛在字段名。
const (
	FieldDomainType        = "type"
	FieldDomainMedium      = "medium"
	FieldDomainCodec       = "codec"
	FieldDomainStandard    = "standard"
	FieldDomainAudiocodec  = "audiocodec"
	FieldDomainTeam        = "team"
	FieldDomainTags        = "tags"
	FieldDomainSmallDescr  = "small_descr"
	FieldDomainIMDBURL     = "imdb_url"
	FieldDomainIMDbID      = "imdb_id"     // §59.399: IMDb 编号形态（学校站 imdbid=tt4154756——URL 尾部编号提取）
	FieldDomainPTGen       = "pt_gen"      // §59.159: PT-Gen 链接（幸运必填——用户实战指认）
	FieldDomainDoubanURL   = "dburl"       // §59.159: 豆瓣链接（PTNexus 同款）
	FieldDomainDoubanID    = "douban_id"   // §59.399: 豆瓣编号形态（学校站 doubanid=24773958——subject/ 尾部编号提取）
	FieldDomainBangumiURL  = "bangumi_url" // §59.806: Bangumi 条目链接（动画类——馒头 API bangumi 字段/获取侧自动搜索）
	FieldDomainUplver      = "uplver"      // §59.159: 匿名发布（checkbox value=yes——语义由 Anonymous 承载，域仅记录存在性）
	FieldDomainOffer       = "offer"       // §59.421: 候选发布（checkbox value=yes——语义由 Offer 承载，域记录存在性；站方字段名两形态优堡 asoffer/家园 offers——form_fields 映射承载）
	FieldDomainRegion      = "region"      // §59.471: 地区单选（HDVideo region_sel[4] 必填——适配遗漏补）
	FieldDomainCountries   = "countries"   // §59.826: 国家级地区多选（馒头 countries——逗号分隔国家 ID ≤3；state 单独于 region 粗桶）
	FieldDomainSource      = "source"      // §59.664 支线三站: 来源域（原始载体 taxonomy——家园 source_sel；二师兄 source_id/海豹 source 已配同键兼容）
	FieldDomainStyle       = "style"       // §59.471: 风格多选（HDVideo style_sel[4][] 必填——适配遗漏补）
	FieldDomainSeason      = "season"      // §59.472: 季数（海胆 text——剧集类必填·0=不区分季）
	FieldDomainEpisode     = "episode"     // §59.472: 集数（海胆 text——0=全季）
	FieldDomainCollages    = "collages"    // §59.472: 合集 checkbox（海胆·多季/多部电影勾选·value=1）
	FieldDomainCNName      = "cnname"      // §59.164: 中文名独立字段（修道院——幸运并入 name）
	FieldDomainDescription = "description"
	FieldDomainTechInfo    = "technical_info"
	FieldDomainCover       = "cover" // §59.510: 海报外链 URL 直填（瓷器——PTGen 简介首行剥壳）
	// §59.541 附十一: 截图独立框（劳改所——URL 一行一张·配置此域的站
	// assembleDescription 不再内嵌截图 [img]·descr 保持无图形态）
	FieldDomainScreenshot = "screenshots"
)

// FormValueMapping 单个下拉/checkbox 选项的三方绑定。
// CanonicalDivergentFamilies §59.378: canonical 双体系形态分叉族
// （dict 真源键 vs extended 值域键——同义两形态并存）。发布消费 meta 列
// 产出 dict 侧——Diff 松查产物若仅命中 extended 侧补 dict 侧成双键
// （§59.376/§59.377 家族）。新分叉族发现时补入本清单（测试锚
// TestFormConfigDivergentKeysPaired 引用同源防漂移；放 model 因
// publish↔db 测试引用会 import cycle）。
var CanonicalDivergentFamilies = [][]string{
	{"category.documentary", "category.documentaries"},
	{"category.mv", "category.music_video"},
}

type FormValueMapping struct {
	// Label 站方显示名（HTML option 文本）
	Label string `json:"label"`
	// Value 站方表单值（HTML option value / checkbox 数字 ID）
	Value string `json:"value"`
	// StandardKeys 反查 standard_key（可多个——vc 双形态 canonical x265/HEVC 双键等）
	StandardKeys []string `json:"standard_keys,omitempty"`
	// Auto 条件标签标记（nil=可自动映射；false=组合条件禁自动勾——§59.150 幸运"英语 22"）
	Auto *bool `json:"auto,omitempty"`
	// ImpliedValues §59.711 投递层站点规则：本条目被投递时联动投递的
	// value 集（站方「勾 A 须同时勾 B」类站规——青蛙 13/HDR10+ 须同时
	// 勾 7/HDR）。推导层统一 canonical 不变——投递按站点规则特化。
	ImpliedValues []string `json:"implied_values,omitempty"`
}

// ParseFormConfig 从 JSON 字符串解析 PublishFormConfig；空串返回 nil（未配置）。
func ParseFormConfig(s string) *PublishFormConfig {
	if s == "" {
		return nil
	}
	var cfg PublishFormConfig
	if err := json.Unmarshal([]byte(s), &cfg); err != nil {
		return nil
	}
	return &cfg
}

// Serialize 序列化为 JSON 字符串（存 sites.publish_form_config）。
func (c *PublishFormConfig) Serialize() string {
	data, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(data)
}

// MappingByLabel 按 label 查域内映射（发布链正向：standard_key→value 走 ReverseLookup）。
func (c *PublishFormConfig) MappingByLabel(domain, label string) *FormValueMapping {
	for i, m := range c.ValueMappings[domain] {
		if m.Label == label {
			return &c.ValueMappings[domain][i]
		}
	}
	return nil
}
