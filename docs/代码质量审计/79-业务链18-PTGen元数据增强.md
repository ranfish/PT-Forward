# 79 业务链18：PTGen元数据增强

- **状态**：**已整改收官（v0.0.1863 §59.677·2026-12-11）——五点处置：V-01 writeLimitMW〔第十族〕+审计〔query 成败分流+清理行数〕/ V-02 endpoint scheme 校验〔拆分后纯 endpoint·45002〕/ V-03 retainDays [1,365]/ V-04 查询词截断+缓存定性 / V-05 独立 key 兜底已有+行内=主用形态定性〔实配实证〕**
- **日期**：2026-12-04
- **基线**：`58f81977`（初审）；`17163f20`（复核补强，`main`，本地工作区）；`58f09e3f`（2026-12-09 最新代码复核对齐，v0.0.1834-1）
- **审计范围**：PTGen 查询/缓存 API、PTGen Provider（端点选择、远程请求、缓存读写/清理）、发布/元数据链对 PTGen 的调用边界。
- **审计方法**：只读精读 + 代码实证；未运行测试、未实机访问 PTGen 端点、未改生产代码。
- **不纳入（仅记依赖）**：前端 PTGen 页面交互、发布链如何消费 PTGen 字段生成最终表单、各外部 PTGen 端点的协议稳定性与返回真实性。

> 本文为代码质量/安全设计审计结论，不是渗透测试报告。行号为基线快照，实施前请重新定位。

## 1. 结论摘要

| 编号 | 问题 | 处置 | 依据 |
|---|---|---:|---|
| V-01 | PTGen 查询/缓存清理接口仅挂 `rateLimitMW`，缺少写保护与审计 | 待修 | `router.go:618-622`；`api/ptgen_handler.go:35-150` |
| V-02 | PTGen 端点/API Key 来自配置或端点行内嵌入，Provider 会发起服务端外部请求；缺少 URL/目标限制与凭据外送边界 | 待修 | `ptgen/provider.go:46-260,280-520`；`main.go:410-415` |
| V-03 | 查询接口对外部失败统一 502/通用文案，但内部未记录结构化失败分类；缓存清理参数约束弱 | 待评估 | `api/ptgen_handler.go:63-150`；`ptgen/provider.go:120-260` |
| V-04 | 缓存写入/读取缺少容量与敏感内容治理说明；`jsonData` 存储完整结果，清理仅按时间 | 待评估 | `ptgen/provider.go:120-170,520-620`；`api/ptgen_handler.go:90-150` |
| V-05 | 端点配置支持 `endpoint|key` 行内密钥形态，存在日志/配置泄露时的凭据暴露放大风险 | 待评估 | `ptgen/provider.go:286-320,420-460` |

## 2. 审计边界与信任模型

- **访问控制**：`/api/v1/ptgen/query` 与 `/api/v1/ptgen/cache` 挂在 `rateLimitMW`（`router.go:618-622`）。
- **副作用**：查询会读缓存、必要时访问外部 PTGen 端点并写缓存；清理会删除过期缓存。
- **敏感数据**：PTGen API key、端点配置、查询关键词、返回的影片元数据/海报链接/简介等。

## 3. 重点发现

### 3.1 V-01（中 · 待修）PTGen 接口缺少写保护与审计

- **证据**：
  - `internal/api/router.go:618-622`：`/api/v1/ptgen/query`、`/api/v1/ptgen/cache` 仅 `rateLimitMW`。
  - `internal/api/ptgen_handler.go:63-89`：`POST /query` 触发外部查询并可能写缓存。
  - `internal/api/ptgen_handler.go:126-150`：`DELETE /cache` 删除缓存数据。
  - handler 无审计记录。
- **影响**：无法追溯谁触发了外部查询/缓存清理；查询接口可被滥用作外部请求触发器。
- **建议方向**：query/cache 清理纳入写保护或单独限流+审计；记录操作者、查询摘要（脱敏/截断）、结果状态、删除行数。

### 3.2 V-02（中 · 待修）服务端外部请求缺少目标边界

- **证据**：
  - `internal/ptgen/provider.go:46-75`：Provider 可设置 endpoints/apiKey，默认无内置 endpoint。
  - `internal/ptgen/provider.go:213-260`：`queryRemote` 从设置/DB 读取 `ptgen_endpoints`、`ptgen_api_key`，然后逐个请求。
  - `internal/ptgen/provider.go:286-520`：`queryEndpoint/queryStandard/queryDoubanInfo/queryCspt` 直接构造请求并发送；`X-API-KEY`/token 会随请求发出。
  - `cmd/pt-forward/main.go:410-415`：启动时把 settings 中 PTGen endpoints/api key 注入 pipeline。
- **影响**：若配置被误设为内网地址，可形成 SSRF；若配置被指向恶意端点，API key/查询内容会外送。
- **建议方向**：限制 endpoint scheme 为 https（按需允许 http 白名单）、禁止内网/loopback/metadata；对 endpoint/key 变更做审计；拆分密钥存储与端点配置。

### 3.3 V-03（低 · 待评估）失败分类与参数约束偏弱

- **证据**：
  - `internal/api/ptgen_handler.go:79-87`：查询失败统一返回“PTGen 查询失败，请稍后重试”。
  - `internal/api/ptgen_handler.go:126-150`：`retainDays` 仅在 `atoi>0` 时采用，否则回退默认 30；无上限/异常审计。
  - `internal/ptgen/provider.go:213-260`：远端失败仅 debug 日志并尝试下一个 endpoint，最终汇总错误。
  - **补充深读结论（2026-12-04 复核后）**：深读 `internal/ptgen/provider.go:213-260,286-320` 确认——`queryRemote` 从 settings/DB 读端点与 key 后直接发起请求；`queryEndpoint/queryStandard/queryDoubanInfo/queryCspt` 无 URL scheme/内网地址限制，key/token 随请求发出（与 V-02 互证）。
- **影响**：运维难区分超时、限速、鉴权失败、端点配置错误、解析错误；异常清理参数也缺少可追溯性。
- **建议方向**：区分错误码；记录 endpoint 命中序号（不含密钥）与失败类型；为 retainDays 设置合理范围。

### 3.4 V-04（低 · 待评估）缓存治理不足

- **证据**：
  - `internal/ptgen/provider.go:120-170`：查询结果完整 JSON 序列化后写入 `PTGenCache.JSONData`，并保存 BBCode/海报/链接等。
  - `internal/ptgen/provider.go:520-620`：缓存仅按 query key 和更新时间读取/保存；清理按 `retainDays` 删除。
  - `internal/api/ptgen_handler.go:90-125`：缓存列表接口支持 keyword 搜索并返回缓存内容。
- **影响**：缓存可能积累敏感或过期内容；缺少容量上限/访问控制分级/字段最小化策略。
- **建议方向**：限制缓存返回字段；增加最大条数/大小治理；对缓存查询/清理审计。

### 3.5 V-05（低 · 待评估）端点行内密钥形态扩大凭据暴露面

- **证据**：
  - `internal/ptgen/provider.go:286-300`：支持 `endpoint|key` 行内密钥；解析后提取 key。
  - `internal/ptgen/provider.go:420-460`：doubaninfo/cspt 请求会携带 key/token。
- **影响**：endpoint 配置一旦被日志、导出或截图泄露，密钥可能一并泄露。
- **建议方向**：优先使用独立密钥字段/密钥引用；避免在 endpoint 列表中明文拼接密钥。

## 4. 已确认的正向控制

| 控制点 | 结论 | 证据 |
|---|---|---|
| 查询输入校验 | 空 query 直接拒绝 | `api/ptgen_handler.go:72-78` |
| 缓存优先/强制刷新分离 | `Query` 与 `QueryForce` 语义分离 | `ptgen/provider.go:83-121` |
| 响应体读取封装 | 外部响应使用 `ReadBody/DrainBody` | `ptgen/provider.go:360-390,470-500,560-590` |
| 429/错误码处理 | 部分端点对 429/非 200/业务失败有错误返回 | `ptgen/provider.go:360-520` |
| 缓存清理能力 | 支持按保留天数清理过期缓存 | `ptgen/provider.go:607-620`；`api/ptgen_handler.go:126-150` |

## 5. 建议整改顺序

1. **先补权限与审计**：V-01。
2. **收敛外部请求边界**：V-02、V-05（URL 校验、密钥分离）。
3. **完善治理**：V-03、V-04（错误分类、缓存治理）。

## 6. 验证建议（整改后）

- **V-01**：PTGen 查询/缓存清理具备写保护与审计。
- **V-02/V-05**：非法/内网 endpoint 被拒绝；密钥不出现在 endpoint 明文字段与日志中。
- **V-03**：超时、限速、鉴权失败、解析失败可区分。
- **V-04**：缓存清理支持范围控制，缓存返回遵循最小必要。

## 7. 本次未覆盖

- 未实测各 PTGen 端点真实响应、限速与兼容性。
- 未审发布链最终如何消费 PTGen 字段（仅看注入点）。
- 未审前端 PTGen 管理页面的密钥显示/保存行为。
- 未做高频查询与大缓存量场景压力验证。

## 8. 最新代码复核对齐（2026-12-09，基线 `58f09e3f`，v0.0.1834-1）

| 编号 | 最新状态 | 当前证据 |
|---|---|---|
| V-01 | **仍存在** | `router.go:624-628` PTGen query/cache 仍 `chain(rateLimitMW, ...)`；`ptgen_handler.go` 全文件无 `auditLog`。 |
| V-02 | **仍存在** | `ptgen/provider.go:198-235` 仍从 settings/DB 读 `ptgen_endpoints`/`ptgen_api_key` 后逐个请求；`:238-260` `queryEndpoint` 直接拼接 endpoint；`:359,485-488` 仍发 `X-API-KEY`/token；未见 `ValidatePublicURL`/内网限制。 |
| V-03 | **仍存在** | `ptgen_handler.go:72-77` 查询失败仍统一 502 “PTGen 查询失败，请稍后重试”；`:113-119` `retainDays` 仍仅接受 `>0`，无上限；`provider.go:225-228` 端点失败仅 `Debug` 日志。 |
| V-04 | **仍存在** | `ptgen/provider.go` 仍将完整结果 JSON 写 `PTGenCache`；`ptgen_handler.go:79-110` 缓存列表仍直接返回完整行，无字段最小化/容量上限。 |
| V-05 | **仍存在** | `ptgen/provider.go:238-243` 仍支持 `endpoint|key` 行内密钥（按 `|` 拆分），密钥可随端点配置一并泄露。 |

**结论**：V-01~V-05 全部仍成立，无已修复项。本轮仅文档对齐，未改生产代码。

## 9. 现代码对齐复审（2026-12-11，HEAD `14ced3ff`，v0.0.1853）

| 编号 | 对齐复审结论 | 当前证据 |
|---|---|---|
| V-01 | **仍存在** | `router.go:631-635` PTGen query/cache 仍 `chain(rateLimitMW, ...)`；`ptgen_handler.go` 全文件仍无 `auditLog`。 |
| V-02 | **仍存在** | `ptgen/provider.go:204-206` 仍从 settings/DB 读 `ptgen_endpoints`/`ptgen_api_key`；`:260` 等仍直接按 endpoint 构造请求；未见 `ValidatePublicURL`/内网限制。 |
| V-03 | **仍存在** | `ptgen_handler.go:71-74` 查询失败仍统一 502；`:113-119` `retainDays` 仍仅接受 `>0`、无上限；`provider.go:225` 端点失败仍仅 `Debug`。 |
| V-04 | **仍存在** | `ptgen/provider.go` 仍把完整结果 JSON 写入 `PTGenCache`；`ptgen_handler.go:100-110` 缓存列表仍直接返回完整行，无字段最小化/容量上限。 |
| V-05 | **仍存在** | `ptgen/provider.go:238-243` 仍支持 `endpoint|key` 行内密钥（按 `|` 拆分），密钥可随端点配置一并泄露。 |

**结论**：V-01~V-05 全部仍成立。写保护/审计、外部请求目标边界、错误分类、缓存治理与密钥分离均待整改。本轮只读复审，未改生产代码。
