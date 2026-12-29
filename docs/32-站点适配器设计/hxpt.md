# 好学 站点适配器设计

> **v3（2026-11-25 §59.570 Token 全切）**：站方上线第三方 API 体系（fxo_/fxr_/fxk_ 三凭据）——cookie+CSRF 全链切换为 Authorization Token。本文档以 Token API 为权威；v2 cookie+CSRF 时期内容见文末历史存档。
>
> **v2（2026-11-15 重适配）**：站方彻底改版离开 NexusPHP（Next.js SPA + /api/v1 REST）——旧 NP 适配（§59.453 v0.0.1308 槽位错位特化）全部作废。

## 站点信息

- **域名**: www.hxpt.org
- **架构**: hxpt（Next.js + /api/v1 REST·2026-11 改版）
- **鉴权**: Authorization: Token fxo_...（API Token·auth_type=apikey·api_key 列〔APIKey 字段〕存储——馒头先例同款；§59.570 附：初版误写 AuthKey 字段·v0.0.1616 修正）
- **⚠ §59.572 关闸（v0.0.1618·用户定案）**: 站方 open API 上传不注入 source 字段（web 路径注入——指纹库跨站对照实证：同一内容三站三 hash·唯 API 上传=源 hash 原样存储）→ 站内种子与源站同 info_hash → 下载器去重无法做种（qB/TR 均不建同 hash 第二任务）→ 我方不可修·migration183 软关闸等站方。重启前置=站方 API 补 source 注入+重开目标站+契约复验。
- **上传契约（v0.0.1618 对齐·openapi.json 实拉）**: multipart 只收 `file`（≤4MiB）+可选 `nfo`（文本≤1MiB·简介通道待站方明确）；元数据走**查询参数**：category_id（必填）/name/small_descr/anonymous（"1"=匿名）/price（恒不传——免费·缺省=0 实证）。descr/mediainfo/tags/sections/imdb 无投递通道（API 未完成）。§59.533 v2 的「multipart 15 字段」契约已作废——站方第三方 API 形态不同。
- **定位**: 综合站全品类（用户定案 2026-11-15 全放开——旧「仅纪录片」基于旧站教育定位作废）
- **RSS**: 有（fxr_ token 订阅·/api/v1/rss/{token}——但我们统一走 API Token 通道）

## 一、获取链 API 契约（2026-11-15 活体探针实测）

| 能力 | 端点 | 形态 |
|------|------|------|
| 搜索 | GET `/api/v1/compat/nexusphp/torrents.json` | NP 兼容层·page/pagesize 翻页·has_more 终页·Token |
| 详情 | GET `/api/v1/open/torrents/{id}` | 开放 API 深详情·单端点（descr+mediainfo+sections+hr_policy） |
| 下载 | POST `/api/v1/downloads/keys` → GET `/api/v1/downloads/{id}` | fxk_ 临时凭证两步（30min 泄露窗口） |
| 用户 | GET `/api/v1/plugins/ptppUserInfo` | PT-Plugin-Plus 口径（id/name/bonus/uploaded/seeding/seedingSize/levelName） |
| 详情页 | `/torrent/{id}` | SPA 路由（DetailURL 拼接形态） |

### 关键字段形态

- **统一信封**: `{code, message, data}`；code===0 成功
- **hr_policy**: `{days:14, enabled:true, seed_hours:96}`——HR 判定直读
- **promotion**: 全站当前 null（无促销实证）；非 null 值形态未实证——adapter 宽容字符串匹配+日志留痕·首见后修正
- **created_at**: RFC3339 纳秒精度（`2026-11-06T01:27:35.361831Z`）
- **分类树**: 1电影/2电视剧/3短剧/4音乐/5游戏/6软件/7动漫/8纪录片/9电子书/10有声书/11体育/12综艺/13教育资源（+101 幼儿园 grade 维度）

## 二、发布契约（刀3 摸底定案+实施完成）

- **上传**: POST `/api/v1/open/torrents`（Token+multipart·info_hash 幂等·duplicate=true 不失败）
- **恒发字段**: category_id（必填·1-13 分类树）/anonymous（"true"/"false"）/file（种子文件·≤4MiB）
- **条件发字段**（非空才发·对齐站方 l() 语义）: name/imdb/douban/tmdb/small_descr/descr/poster/mediainfo/sections/tags
- **恒不发字段**（用户定案/站方管理功能）: price（恒免费）/pos_state/pick_type/hr_punish/log/nfo
- **sections 提交形态**: `{"media":443,"codec":435,...}` **纯数字 dict_id**（select 类型不包装——UploadForm JS 逆向；multiselect=`{dict_ids:[]}` 站内无实例不实现）；四维=media/codec/source/team **全站统一值集**（五分类对照实证·section-dict 参数化只是形式）
- **tags 提交形态**: `[9,10]` 数值 id 数组 JSON（tags-dict 9 项：6首发/8禁转/9国语/10中字/11DIY/3官种/4合集/14完结/15独家）
- **响应**: code=0→`data.id`（detail=`/torrent/{id}`）；1002→data=errors map `{field:[msgs]}`；group_suggest.same_source=同组提示（不拦上传）
- **detail 端点的 sections（filetype/standard/year）**=站方自动分析回填维度（非用户提交面——最新种子实证）
- **用户定案**: price 恒不传（免费发布）+ anonymous 系统级默认匿名
- **形态未实证**（首颗暴露）: 重复发种 code/HTTP 形态；上传权限 403 文案

## 三、值集（section-dict 按分类拉取）

GET `/api/v1/section-dict?category_id=N`（分类 8 纪录片实测）：
- **media** 媒介 8（视频/音频/文档/图片/软件/书籍/游戏/其他）
- **codec** 编码 8（H.264/H.265/AV1/XviD/FLAC/MP3/APE/其他）
- **source** 来源 9（WEB-DL/WEBRip/BluRay/HDTV/DVDRip/CD/SACD/自制/其他）
- **team** 制作组 70（含 FRDS@469/CHDBits/TTG/CMCT/HDSky…）
- **全部非必填**（miss 不再是风险——与 NP 站必填槽语义根本不同）
- tags-dict 9 标签（国语/中字/DIY/合集/完结+人工类首发/禁转/官种/独家）
- PTGen 站方内置（/api/v1/ptgen?url=）
- modes 15 分类模式体系（默认模式/电子书/漫画/影视·电影/纪录片/动漫/教育/…）

## 四、适配实施记录

### 刀2 获取链（2026-11-15·§59.533）

- **HxptAdapter**（internal/adapter/adapter_hxpt.go）：framework=hxpt·API-only（回退阀=sites.framework 应急回 nexusphp）
- **factory 注册** + migration169（framework 刷 hxpt + publish_form_config.enabled→false 临时关闭——旧值集全错位防误发·刀4 重造后 re-enable）
- **双 JSON 同步**（supported_sites.json + data/sites.json framework=hxpt）
- **端到端七链验证**（§59.338 离线驱动·真实站点数据）：搜索 8 条/详情双端点合并/HR 96h/折扣 NONE/stats ratio 124.51/下载真 bencode 7657B/VerifyExists 404→false ✓
- 测试锚八枚（adapter_hxpt_test.go·消毒夹具 testdata/hxpt/ 实测形态）

### 刀3 发布链（2026-11-15·§59.533）

- **UploadTorrent**：FormData 契约全实施（恒发/条件发/恒不发三段）+CSRF+sections dict_id 数值化+tags 数组聚合+1002 校验错误透出
- **摸底定案**：sections=纯数字 dict_id（select 不包装）；四维全站统一（五分类对照）；detail 的 filetype/standard/year=站方自动分析维度
- 测试锚五枚（捕获型 RoundTripper 形态断言）——好学锚累计 13 枚
- 与刀4 合并发版（publish enabled=false 期间无用户可见变化）

### 刀4 值集重造+re-enable（2026-11-15·§59.533）

- **migration170 整体替换 form_config**：六键映射（type→category_id/medium→media/codec/team/tags+cover→poster 复用瓷器通道）；type 13 分类（music 大键集归并）；media 视频=14 影视媒介键归并；codec H.264/H.265 双键归并（x264/x265 编码器实现→格式词条）；team 70 组+其他；tags 五键四不接
- **source 域不配置**（处理来源语义——medium 键已消费防一键双域·首颗观察）
- **旧特化清理** -115 行（拦截段+prefill 段+三函数）；enabled=true re-enable
- 三守则自检零违规·TestFreshInstallChain 过·50 包全绿

### 刀5（待实施）

- 刀3：发布链 adapter（FormData 契约+CSRF+sections 组装）
- 刀4：值集键映射 form_config 重造+旧特化清理（hxptOnlyDocumentary/hxptDocumentaryPrefill）+re-enable
- 刀5：DryRun 借壳+首颗实测

## 五、行为注意

- **GetTorrentDetail 双端点合并**：/{id} 元数据 + /{id}/detail 内容——detail 失败时 meta 兜底（Title+InfoHash 过真空检查）
- **组名提取**：API 无独立组字段——标题尾 `-GROUP` 惯用形态解析（hxptGroupOfName）
- **促销形态未知**：DetectDiscount null→NONE 实证；非 null 宽容匹配+日志（首见修正）
- **上传权限**：site-profile 无权限字段——DryRun/首颗 403 自然暴露

## 六、pieces-hash 辅种查询（crossseed lookup·§59.836·v0.0.2081）

**站方契约（openapi 1.5.0·2026-11-25 / 2026-12-29 复核）**：

- **端点**：`POST /api/v1/crossseed/lookup`；`Authorization: Token fxo_...`（API Token 需 `crossseed` scope；缺→HTTP 403 / code 2003）
- **Request**：`{"pieces_sha1":["<hex40>",...],"info_hash_v1":[...]}` 两类合计 ≤500；我方只用 `pieces_sha1`（pieces 层 SHA1 = 我方 `ContentFingerprint.PiecesHash`；**不是** Wiki 提醒的 IYUU 列表校验和 `sha1`）
- **Response**：`{code,message,data:{results:[{match,query,torrent_id,name,size,download_url}]}}`；仅命中项（未命中不出现）；`match=pieces_sha1|info_hash_v1`，`query`=命中的小写 hex40 入参指纹
- **约束**：限流 10 次/分钟、5 万指纹/日（429 / code 1015 + Retry-After）；只返回已审核种（approval_status=1）
- **相关端点**：`POST /api/v1/crossseed/iyuu`（IYUU 外壳·同内核）·`GET /api/v1/crossseed/dl/{torrent_id}`（已命中种下载凭证）

**文档差异**：Wiki「辅种与 IYUU 对接」（2026-11-17）写 `GET /api/v1/crossseed/lookup`，而 openapi 1.5.0 与 2026-12-29 实测均为 `POST` JSON——以 openapi/实测为准。公开 API 接入指南正文未列该端点（指向 openapi/meta），但「辅种与 IYUU 对接」页明确它是站对点辅种接口。

**适配实施（adapter_hxpt_pieces_hash.go）**：

- `SupportsSearchByPiecesHash()=true` + `SearchByPiecesHash` 调 `crossseed/lookup`，按 `hxptPiecesHashMaxBatch=500` 切块（引擎 L0 预查=100/批），解析 `results` 按 `query` 回填 `map[piecesHash]torrentID`（大小写差异回填调用方原始入参键）
- 403/2003 缺 `crossseed` scope 显式报错并保留站方 message；429 / 信封 1015 报 `rate limit` + Retry-After + 站方 message（引擎 preload 据此中止该站剩余批次〔本任务剩余批跳过〕，不标记该站完整查询）
- 引擎侧失败可见（§59.837）：preload 仅在全部批次成功时标记该站已完整查询（`queriedSites`）并记 feature log `success`；部分批次失败保留已命中结果但不标记完整查询（未查源种仍走 L2 回退），feature log 记 `partial` / 全失败 `failed`
- 背景：`sites.json` 好学 `supports_pieces_hash_api=true` 来自改版前批量填充，旧 `HxptAdapter.SupportsSearchByPiecesHash()=false` 导致 L0 永不进入（全走 L2 且曾超时）；原 openapi 已有 crossseed 端点但适配文档未收录。现实现与 flag 一致，好学可进 L0。
- **锚**：`internal/adapter/adapter_hxpt_pieces_hash_test.go`（Supports / BatchHit / Chunk500 / Empty / ForbiddenScope / EnvelopeForbiddenScope / RateLimit429 / EnvelopeRateLimit / EnvelopeError）+ 契约锚 `internal/reseed/pieces_hash_contract_test.go`（HxptAdapter 满足 piecesHashSearcher）+ 预加载限流语义锚 `internal/reseed/engine_preload_rate_limit_test.go`（PartialRateLimit / RateLimitFirstBatch / Complete）

---

## 历史存档：旧 NP 适配（v0.0.1308 §59.453·已作废）

> 站方改版前为全库最极端的 NP 槽位错位站。特化代码（hxptOnlyDocumentary 内容拦截+hxptDocumentaryPrefill 四槽注入）在刀4 清理，此处保留认知存档。

| NP 标准槽名 | 旧好学实际语义 |
|---|---|
| type | 教育阶段（401-406）+410 纪录片 |
| audiocodec_sel | **年级**（幼儿园~高三+其他 14 项） |
| processing_sel | **教材出版社版本**（人教版等 28 项） |
| codec_sel | **文件格式**（MKV/MP4/PDF 等 26 项） |
| source_sel | **发布年份**（2011-2026+2010 年前+Other） |
