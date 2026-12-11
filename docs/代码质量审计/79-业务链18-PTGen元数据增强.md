# 79 业务链18：PTGen元数据增强

- **状态**：**整改收官（v0.0.1863→1864 §59.677·2026-12-11 复审→补丁）——V-01/V-03 闭合；V-04 定性关闭〔缓存完整行=运维功能面〕；V-02 闭合〔parseEndpointLine 公共单点·queryEndpoint 与 QueryIMDbForEnglish 双路径〕；V-05 闭合〔三泄漏经探针实测收口：行内 key/cspt token/userinfo 均不再入日志〕；详见 §10-§11**
- **日期**：2026-12-04（初审）；2026-12-11（整改后复审）；2026-12-11（三泄漏补修后复核）
- **基线**：`58f81977`（初审）；`17163f20`（复核补强，`main`，本地工作区）；`58f09e3f`（2026-12-09 最新代码复核对齐，v0.0.1834-1）；`14ced3ff`（2026-12-11 复审，v0.0.1853）；`0659ee9f`（2026-12-11 整改后复审，v0.0.1863）；`d57beca2`（2026-12-11 三泄漏补修后复核，v0.0.1864）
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

## 10. 整改后独立复审（2026-12-11，HEAD `0659ee9f`，v0.0.1863）

> 基线：§59.677 整改提交 `98bfe12b`。按当前代码与测试实证复核，不以提交说明为准。

| 编号 | 复审结论 | 当前证据 |
|---|---|---|
| V-01 | **已闭合** | `router.go:650` PTGen 全路由改挂 `writeLimitMW`；`ptgen_handler.go:74-77` query 审计用 defer 在返回时记账，`queryResult` 失败置 `fail`（`:80`）；`:148-149` clean_cache 审计含 `retainDays` 与 `deleted`。行为锚实测不可达端点时审计 result=fail。 |
| V-02 | **部分闭合** | `provider.go:251` 在 `queryEndpoint` 拆分行内 key 后执行 `ValidateSafeURL`，`file/gopher` 被拒，`45002` 独立错误码已加，`query` 主链路覆盖。**残留**：`QueryIMDbForEnglish`（`englishname.go:212-258`）是第二条外部请求路径，自建 `http.NewRequest`/`client.Do`，未调用 `ValidateSafeURL`；该路径由发布链调用（`publish/executor_helpers.go:313`、`publish/derived_columns.go:151`）。`net/http` 本身会拒绝 file/gopher，故协议滥用面有限，但边界不一致：userinfo 形态 URL 在该路径仍会被直接使用（basic auth 随请求发出）。 |
| V-03 | **已闭合** | `ptgen_handler.go:129-136` 增加 `v > 365` → `40014` 护栏；负值/0/非数字走默认 `retainDays=30`（安全方向）。**注**：注释称“负数已拒”，实为静默默认，文案与实现略有出入，不影响安全结论。 |
| V-04 | **定性关闭** | 查询词已截断（`ptgen_handler.go:158-164`，32 字符 + `...`）用于审计/日志；缓存表仍存完整 JSON、列表仍返回完整行（`:112-119`），按“可重建性能缓存、非数据资产”定性保留，与 78 V-05 同族。 |
| V-05 | **仍存在（实证）** | 见下“凭据日志泄漏实证”。三条路径均未落在既有静态锚内（锚只检查 `zap.String("key")` 不存在，抓不到 endpoint 字段与错误串）。 |

**凭据日志泄漏实证**（临时探针测试，运行后已删除，未改生产代码）：

1. **行内 key 入 debug 日志**：`provider.go:227` 在端点失败时记录 `zap.String("endpoint", endpoint)`，此处的 `endpoint` 是**含 `|key` 的原始配置行**（拆分发生在 `queryEndpoint` 内，日志在调用方）。探针输出：
   `{"level":"debug","msg":"ptgen endpoint failed","endpoint":"http://127.0.0.1:1|SECRET_KEY_79",...}`
   生产 logger 的 `SanitizerCore` 只匹配 `key=`/`token=` 等键值形态，不匹配 `|key`，实测未被掩码。
2. **cspt token 经 url.Error 进 Warn 日志**：`provider.go:496` 把 token 拼进 URL path（`/api/ptgen/query/<token>`）；请求失败时标准库 `url.Error` 的字符串包含完整 URL，`provider.go:504` 将其作为 `AppError.Cause`，`provider.go:236` 再包一层，最终 `ptgen_handler.go:84` 以 `zap.Error(err)` 记 Warn（默认 info 级别可见）。探针输出：
   `request http://127.0.0.1:1: Get "http://127.0.0.1:1/api/ptgen/query/SECRET_TOKEN_79?url=x": dial tcp ... connection refused`
   `SanitizerCore` 同样不匹配 URL path 中的 token。
3. **userinfo 随拒绝错误入日志**：`provider.go:252` 的错误消息为 `endpoint %s 被安全策略拒绝: %v`，把完整 endpoint 拼进消息；探针输出：
   `endpoint http://user:pass79@127.0.0.1:1 被安全策略拒绝: URL must not contain userinfo (user:pass@)`
   该错误随后经 `zap.Error` 落日志，等于 78 观察①要收口的“URL 内嵌凭据”在此处又出现一次。

**测试实证**（本轮本地执行）：
- `TestPTGenAudit79_QueryAndCache`：PASS（30.1s·含不可达端点 fail 审计、retainDays=999→400、清理审计）
- `TestPTGenAudit79_StaticAnchors`：PASS
- `go test ./internal/ptgen`：ok
- 命令：`CGO_ENABLED=1 /home/incast/.local/go/bin/go test ./internal/api -run 'TestPTGenAudit79' -count=1 -v`

**复审结论**：V-01、V-03 闭合；V-04 按既有口径定性；V-02 仅覆盖 `queryEndpoint`，`QueryIMDbForEnglish` 消费路径仍缺校验；V-05 未闭合——行内 key 与 cspt token、userinfo 均可经现有日志路径落盘，且经探针实测确认。79 篇不宜表述为“五点全部整改闭环”。本轮只读复审，未改生产代码。

**收尾建议**：
1. 日志与错误消息统一使用“已剥离 key 的 endpoint”（日志点下沉到 `queryEndpoint` 内，或调用方传入净化值）。
2. cspt 请求失败时用不含 URL 的包装错误（如 `errors.New("cspt request failed")` + 脱敏后的状态），或让 `AppError.Error()` 不拼接 `Cause` 的完整字符串。
3. `QueryIMDbForEnglish` 复用同一 endpoint 解析/校验函数（拆分 + `ValidateSafeURL`），避免第二条路径继续绕过。
4. `queryEndpoint` 的 `45002` 错误消息不要回填完整 endpoint（尤其 userinfo 形态）。

## 11. 三泄漏补修后复核（2026-12-11，HEAD `d57beca2`，v0.0.1864）

> 补修提交：`0a6e6535`（§59.677 附·三泄漏 + V-02 残留路径）。本节按当前代码与探针实证复核。

| 复审项 | 复核结论 | 当前证据 |
|---|---|---|
| §10 泄漏①：行内 key 入 debug 日志 endpoint 字段 | **已闭合** | `provider.go:247-264` 提取公共单点 `parseEndpointLine`（拆分+校验+返回净化值）；`provider.go:232` 日志改记 `clean`。探针实测失败日志 endpoint 字段为 `http://127.0.0.1:1`，不再含 `|SECRET_KEY`。 |
| §10 泄漏②：cspt token 经 url.Error 入 Warn 日志 | **已闭合** | `provider.go:271-277` `sanitizeURLError79` 将 `*url.Error` 换成底层 `ue.Err`；`:537` cspt 失败改用 `ptgenError(ErrPTGenRemote, "cspt request failed", sanitizeURLError79(err))`。探针实测错误串为 `cspt request failed: dial tcp ... connection refused`，不含 token。 |
| §10 泄漏③：userinfo 随拒绝错误入日志 | **已闭合** | `provider.go:263` 错误消息改为 `endpoint 被安全策略拒绝: %w`，不回填 endpoint 值；`ValidateSafeURL` 自身错误不含 URL。探针实测为 `endpoint 被安全策略拒绝: URL must not contain userinfo (user:pass@)`，不含 `user:pass79`。 |
| §10 V-02 残留：`QueryIMDbForEnglish` 未校验 | **已闭合** | `englishname.go:229` 复用 `parseEndpointLine(endpointLine, p.apiKey)`，校验失败 `continue` 跳过（该函数既定语义）；`queryEndpoint`（`provider.go:280`）同样走公共单点。两条外部请求路径边界一致。 |
| 回归面核对 | **无新增问题** | `queryStandard`/`queryDoubanInfo`/`queryCspt` 只接收 `parseEndpointLine` 净化后的 endpoint，错误消息中的 `request %s` 不再含凭据；全仓 `ptgen` 仅 `provider.go:232` 一处记录 endpoint 字段且已净化。无效 endpoint 时日志该字段为空串，属可接受的排障信息损失，非泄漏。 |

**测试实证**（本轮本地执行）：
- 临时探针（运行后已删除）：三条路径均输出“已收口”，cspt 错误串/userinfo 消息/debug 日志均不含测试凭据
- `TestPTGenAudit79_QueryAndCache`：PASS（30.1s）
- `TestPTGenAudit79_StaticAnchors`：PASS（新增 parseEndpointLine/clean 日志/sanitizeURLError79/45002 无回填/englishname 复用等断言）
- `go test ./internal/ptgen`：ok
- 命令：`CGO_ENABLED=1 /home/incast/.local/go/bin/go test ./internal/api -run 'TestPTGenAudit79' -count=1 -v`

**复核结论**：§10 提出的三条泄漏与一条未覆盖路径均已闭合，且经探针实测确认。V-01/V-03/V-04 维持 §10 结论（V-03 的“负数静默默认 30”仍为文案级说明，非缺陷）。79 篇无代码级待整改残留。本轮只读复审，未改生产代码。
