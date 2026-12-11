# 78 业务链17：CloudFP与指纹绕过

- **状态**：**整改收官（v0.0.1861→1862 §59.676·2026-12-11 复审→补丁）——V-02/V-03/V-04 闭合；V-05 定性关闭〔全表清保留+影响行数审计〕；V-01 闭合〔test 审计移至结果判定后+成败分流〕；观察①闭合〔ValidateSafeURL 拒绝 userinfo·公共校验器单点〕；观察②③保留为记录；详见 §10-§11**
- **日期**：2026-12-04（初审）；2026-12-11（整改后复审）；2026-12-11（V-01 残留补修后复核）
- **基线**：`3222d024`（初审）；`d8cb825f`（复核补强，`main`，本地工作区）；`58f09e3f`（2026-12-09 最新代码复核对齐，v0.0.1834-1）；`14ced3ff`（2026-12-11 复审，v0.0.1853）；`185288f8`（2026-12-11 整改后复审，v0.0.1861）；`178cda25`（2026-12-11 V-01 残留补修后复核，v0.0.1862）
- **审计范围**：CloudFP 配置/测试/状态 API、CloudFP service（远端 lookup/report/contribute、熔断、鉴权头）、指纹仓库与指纹 API（作为 CloudFP/绕过能力的数据面）。
- **审计方法**：只读精读 + 代码实证；未运行测试、未实机访问云端指纹服务、未改生产代码。
- **不纳入（仅记依赖）**：辅种/发布链如何消费 CloudFP 结果做“绕过/复用”决策的完整业务策略、前端 CloudFP/指纹页面、云端 PT-IDX 服务端实现。

> 本文为代码质量/安全设计审计结论，不是渗透测试报告。行号为基线快照，实施前请重新定位。

## 1. 结论摘要

| 编号 | 问题 | 处置 | 依据 |
|---|---|---:|---|
| V-01 | CloudFP 管理接口仅挂 `rateLimitMW`；配置更新/连接测试为高副作用操作且缺少审计 | 待修 | `router.go:590-596`；`api/cloud_fp_handler.go:30-140` |
| V-02 | CloudFP API Token 回显已掩码，但测试/后续请求会把真实 token 发往可配置 BaseURL | 待修 | `api/cloud_fp_handler.go:72-140`；`cloudfp/service.go:160-240` |
| V-03 | BaseURL 未做 SSRF/协议限制；CloudFP service 直接请求 `baseURL + path` | 待评估 | `api/cloud_fp_handler.go:107-140`；`cloudfp/service.go:160-220` |
| V-04 | 指纹 API 允许无审计删除单条指纹与清空搜索缓存，且仅 `rateLimitMW` | 待修 | `router.go:598-600`；`api/fingerprint_handler.go:52-166` |
| V-05 | 搜索缓存清理为全表删除（`1 = 1`），缺少范围/确认/审计 | 待评估 | `api/fingerprint_handler.go:156-166` |

## 2. 审计边界与信任模型

- **访问控制**：`/api/v1/cloud-fp/*` 与 `/api/v1/fingerprints*` 均通过 `rateLimitMW` 暴露（`router.go:590-600`）。
- **副作用**：CloudFP 配置影响远端指纹查询/贡献/删除上报；测试接口会携带 Bearer Token 访问 BaseURL；指纹删除/缓存清理会影响本地指纹数据与查询性能/结果。
- **敏感数据**：CloudFP API Token 为外部凭据；指纹记录包含 info_hash、pieces_hash、站点名、torrent_id 等业务敏感标识。

## 3. 重点发现

### 3.1 V-01（中 · 待修）CloudFP 配置/测试接口保护与审计不足

- **证据**：
  - `internal/api/router.go:590-596`：CloudFP config/test/status 仅 `rateLimitMW`。
  - `internal/api/cloud_fp_handler.go:66-88`：`PUT /config` 可修改 enabled、baseURL、token、timeout；保存成功无审计。
  - `internal/api/cloud_fp_handler.go:89-140`：`POST /test` 使用已保存配置向外部服务发请求。
- **影响**：配置被误改会导致凭据外送或指纹链路失效；缺少变更追溯。
- **建议方向**：写接口纳入 `writeLimitMW`；为 config update/test 增加审计（不记录 token 明文）。

### 3.2 V-02（中 · 待修）Token 掩码正确，但存在凭据外送面

- **证据**：
  - `internal/api/cloud_fp_handler.go:57-65,83-87`：GET/PUT 返回通过 `maskCloudFPToken` 掩码 token。
  - `internal/api/cloud_fp_handler.go:72-79`：传入 `"***"` 时保留旧 token（正向）。
  - `internal/api/cloud_fp_handler.go:107-121`：测试请求设置 `Authorization: Bearer <cfg.APIToken>` 并请求 `cfg.BaseURL + "/api/v1/fingerprints/contribute"`。
  - `internal/cloudfp/service.go:205-218`：service 请求同样将 token 作为 Bearer 头发送。
- **影响**：虽然不回显明文，但若 BaseURL 被改为攻击者控制地址，测试/后续 service 请求会携带真实 token。
- **建议方向**：限制 BaseURL 为可信域名/https；配置变更时对 baseURL 变更做高亮审计；考虑分环境 token。

### 3.3 V-03（低 · 待评估）CloudFP BaseURL 缺少 SSRF 边界

- **证据**：
  - `internal/api/cloud_fp_handler.go:107-140`：直接使用 `cfg.BaseURL` 构造请求。
  - `internal/cloudfp/service.go:160-220`：`doRequest` 拼接 `baseURL + path` 发起请求，无 scheme/内网地址限制。
  - `internal/cloudfp/service.go:42-57`：reload 时仅设置 timeout，不校验 URL。
  - **补充深读结论（2026-12-04 复核后）**：深读 `internal/cloudfp/service.go:42-57,160-220` 确认——`reload` 仅设置 timeout 而不校验 BaseURL；`doRequest` 直接拼接 `baseURL + path` 且不做 scheme/内网地址限制；与 V-02 的“token 掩码正确、凭据外送面由 BaseURL 控制”相互印证。
- **影响**：管理面被滥用时可探测内网服务（SSRF）；也可能把 token 发到不可信目标。
- **建议方向**：校验 URL（https、禁止 loopback/link-local/私网/metadata）；或采用允许列表。

### 3.4 V-04（中 · 待修）指纹删除与缓存清理缺少写保护/审计

- **证据**：
  - `internal/api/router.go:598-600`：指纹接口仅 `rateLimitMW`。
  - `internal/api/fingerprint_handler.go:52-74`：支持按 ID 删除指纹。
  - `internal/api/fingerprint_handler.go:156-166`：支持清理搜索缓存。
  - handler 全文件无审计记录。
- **影响**：误删指纹会影响去重/绕过判断与排障证据；缓存清理可被滥用造成性能抖动。
- **建议方向**：删除类操作纳入写保护并审计；返回删除对象摘要；缓存清理增加频控/确认语义。

### 3.5 V-05（低 · 待评估）缓存清理为全表删除

- **证据**：
  - `internal/api/fingerprint_handler.go:156-166`：`Where("1 = 1").Delete(&model.SearchCache{})`，无站点/时间范围参数。
- **影响**：一次操作影响全局缓存，粒度过粗。
- **建议方向**：支持按 site/hash/时间范围清理；默认限制范围并记录影响行数审计。

## 4. 已确认的正向控制

| 控制点 | 结论 | 证据 |
|---|---|---|
| CloudFP token 掩码 | GET/PUT 返回掩码 token | `cloud_fp_handler.go:57-65,83-87,160-169` |
| token 保留语义 | `***` 表示不修改原 token | `cloud_fp_handler.go:72-79` |
| 连接失败不透传细节 | 对外返回通用错误，细节入日志 | `cloud_fp_handler.go:122-129` |
| 熔断器 | 连续失败后熔断，恢复窗口后恢复 | `cloudfp/service.go:250-305` |
| 响应体限制+排空 | 读取上限 1MiB，超限时 DrainBody | `cloudfp/service.go:182-240` |
| 指纹保存同步覆盖 | Save/BatchSave 后同步 coverage 表 | `fingerprint/repository.go:51-118,240-260` |

## 5. 建议整改顺序

1. **先补权限与审计**：V-01、V-04。
2. **收敛外发凭据风险**：V-02、V-03（BaseURL 校验/白名单）。
3. **优化运维粒度**：V-05（缓存清理范围化）。

## 6. 验证建议（整改后）

- **V-01/V-04**：CloudFP 配置/测试、指纹删除、缓存清理均有写保护与审计。
- **V-02/V-03**：BaseURL 指向内网/metadata/非可信目标时被拒绝；不会向非可信地址发送 token。
- **V-05**：缓存清理可按条件执行并返回受影响范围。

## 7. 本次未覆盖

- 未实测 CloudFP 云端 API 真实协议与返回。
- 未审辅种/发布链中 CloudFP 查询结果如何影响“绕过/跳过”决策的完整策略。
- 未审指纹计算（bencode/compute）算法正确性与性能。
- 未做大批量 lookup/contribute/delete 的压力验证。

## 8. 最新代码复核对齐（2026-12-09，基线 `58f09e3f`，v0.0.1834-1）

| 编号 | 最新状态 | 当前证据 |
|---|---|---|
| V-01 | **仍存在** | `router.go:596-602` CloudFP 仍 `chain(rateLimitMW, ...)`；`cloud_fp_handler.go` 全文件仍无 `auditLog`，config 保存/测试仍无变更追溯。 |
| V-02 | **仍存在** | `cloud_fp_handler.go:57-88` token 仍仅掩码回显、`***` 保留旧值；`:107-121` 测试仍把真实 token 作 Bearer 发往配置的 `BaseURL`；`cloudfp/service.go` 后续请求同款。 |
| V-03 | **仍存在** | `cloudfp/service.go:190` 仍 `url := baseURL + path` 直接请求；`reload` 仍只设 timeout，无 `ValidatePublicURL`/scheme/内网限制；`cloud_fp_handler.go` 更新配置亦无 URL 校验。 |
| V-04 | **仍存在** | `router.go:604-606` 指纹接口仍 `rateLimitMW`；`fingerprint_handler.go:133-140` 删除仍不检查 `RowsAffected`，`:142-149` 清缓存；全文件无 `auditLog`。 |
| V-05 | **仍存在** | `fingerprint_handler.go:141` 仍 `Where("1 = 1").Delete(&model.SearchCache{})` 全表清理，无范围参数/确认/审计。 |

**结论**：V-01~V-05 全部仍成立，无已修复项。本轮仅文档对齐，未改生产代码。

## 9. 现代码对齐复审（2026-12-11，HEAD `14ced3ff`，v0.0.1853）

| 编号 | 对齐复审结论 | 当前证据 |
|---|---|---|
| V-01 | **仍存在** | `router.go:604-609` CloudFP config/test/status 仍 `chain(rateLimitMW, ...)`；`cloud_fp_handler.go` 全文件仍无 `auditLog`。 |
| V-02 | **仍存在** | `cloud_fp_handler.go:103-110` 测试仍把真实 token 作 `Authorization: Bearer` 发往配置的 `BaseURL`；`cloudfp/service.go` 后续请求同款。 |
| V-03 | **仍存在** | `cloudfp/service.go:190` 仍 `url := baseURL + path` 直接请求；`reload`（`:46-57`）仍只设 timeout，无 `ValidatePublicURL`/scheme/内网限制；handler 更新配置亦无 URL 校验。 |
| V-04 | **仍存在** | `router.go:611-613` 指纹接口仍 `rateLimitMW`；`fingerprint_handler.go:132-138` 删除仍只取 `.Error`，不检查 `RowsAffected`；全文件无 `auditLog`。 |
| V-05 | **仍存在** | `fingerprint_handler.go:140-141` 仍 `Where("1 = 1").Delete(&model.SearchCache{})` 全表清理，无范围参数/确认/审计。 |

**结论**：V-01~V-05 全部仍成立。CloudFP 写保护/审计、BaseURL 边界、指纹删除审计与缓存清理粒度均待整改。本轮只读复审，未改生产代码。

## 10. 整改后独立复审（2026-12-11，HEAD `185288f8`，v0.0.1861）

> 基线：§59.676 整改提交 `272f637c`。按当前代码与测试实证复核，不以提交说明为准。

| 编号 | 复审结论 | 当前证据 |
|---|---|---|
| V-01 | **基本闭合（含一处审计时点残留）** | `router.go:615` CloudFP 全路由改挂 `writeLimitMW`；`cloud_fp_handler.go:102`（update_config）、`:132`（test）已补审计。**残留**：`:132` 的 test 审计位于 `client.Do`（`:140`）之前且 result 固定为 `"success"`——连接失败（502）、token 无效（401）等失败路径仍会在审计表留下“成功”记录，结果字段失真。对照 77 篇 IYUU 的做法（`:457` 仅在业务成功后记账），此处应移到结果判定之后并区分成败。 |
| V-02 | **已闭合** | `cloud_fp_handler.go:89` 在 `***` 保留解析（`:90-95`）前捕获 `tokenChanged`，不再把保留形态误判为变更；`:102-104` 审计 detail 为 `token_changed` + `maskCloudFPToken` 掩码 + baseURL + enabled；`:178-186` 掩码仅留首尾各 2 位（≤4 位返回 `***`）；`:63` 回显与 `:106` 响应均掩码。锚测试断言“审计零 token 明文”PASS。 |
| V-03 | **已闭合（协议面）** | 三处接线：`cloud_fp_handler.go:77`（update 入口）、`:126`（test 存量兜底）、`cloudfp/service.go:193`（doRequest 消费点，覆盖定时查询链存量配置）。`ValidateSafeURL` = http/https + host 非空；`file://`、`gopher://` 被拒；私网/localhost 放行属 76 定案 A（PT-IDX 自托管主流量），为已定性的风险接受面，非残留。 |
| V-04 | **已闭合** | `router.go:625` 指纹 handler 改挂 `writeLimitMW`；`fingerprint_handler.go:137-140` 删除前 `First` 查存在、未命中返回 404；`:147-148` 审计含站点名 + `truncateHash78` 截断 hash（`:170-176`，>10 位截前 10）；`:161` 缓存清理审计含 `deleted=RowsAffected`。 |
| V-05 | **定性关闭** | 全表清理仍在：`fingerprint_handler.go:153` `Where("1 = 1").Delete(&model.SearchCache{})`，未加范围参数/二次确认。按 §59.676 设计定性：搜索缓存=可重建的性能缓存，非数据资产，全表清属合法运维语义；现已补审计与影响行数，满足留痕要求。 |

**低影响观察**（不改变上述结论，供后续顺手处理）：
1. `ValidateSafeURL` 不拒绝 URL userinfo：若 BaseURL 配成 `http://user:pass@host`，`update_config`（`:104`）与 `test`（`:132`）的审计 detail 会把完整 URL 落库，等于把 URL 内嵌凭据写进审计表。建议校验时拒绝 userinfo，或审计前剥离。
2. `cloud_fp_handler.go:90-95`：当配置表尚无记录而用户提交 `***` 时，`First` 失败后 `input.APIToken` 仍为字面量 `***` 并落库。属既有边角语义，非本次整改引入。
3. 指纹的读接口（list/get/search）与写接口共用同一 handler，现一并受 `writeLimitMW`（默认 200/min）约束；正常 UI 频率下影响可忽略，仅记录该口径变化。

**测试实证**（本轮本地执行）：
- `TestCloudFPAudit78_Config`：PASS（file scheme→400、私网自托管放行、`***` 保留时 `token_changed=false`、审计零 token 明文）
- `TestFingerprintAudit78_DeleteCache`：PASS（删除 404 语义、对象摘要审计、缓存清理行数）
- `TestCloudFPAudit78_StaticAnchors`：PASS（双 writeLimitMW、两审计、双点 SafeURL、doRequest 消费点、缓存审计）
- `go test ./internal/cloudfp`：ok（0.04s）
- 命令：`CGO_ENABLED=1 /home/incast/.local/go/bin/go test ./internal/api -run 'TestCloudFPAudit78|TestFingerprintAudit78' -count=1 -v`

**复审结论**：V-02、V-03、V-04 闭合；V-05 按既有定性关闭；V-01 的写保护与审计主体已落地，但连接测试审计“先记账、固定 success”导致失败操作留成功记录，属结果准确性残留，应为 V-01 的收尾项。76 定案 A 的私网放行在本篇同信任模型下适用，未新增兼容风险。本轮只读复审，未改生产代码。

## 11. V-01 残留补修后复核（2026-12-11，HEAD `178cda25`，v0.0.1862）

> 补修提交：`a647446f`（§59.676 附·test 审计时点 + userinfo 收口）。本节按当前代码与测试实证复核。

| 复审项 | 复核结论 | 当前证据 |
|---|---|---|
| §10 残留：test 审计先记账、固定 success | **已闭合** | `cloud_fp_handler.go:133` 先置 `testResult := "success"`，`:134-137` 以闭包 + `defer testNote()` 在返回时记账；构造失败（`:141`）、连接失败（`:150`）、401（`:156`）、其它非 200（`:161`）均置 `fail`。审计结果与真实业务结论一致。 |
| §10 观察①：BaseURL userinfo 入审计 | **已闭合** | `middleware/ssrf.go:56-62` 在公共校验器 `validateURL` 中拒绝 `u.User != nil`，`ValidateSafeURL`/`ValidatePublicURL` 同时生效；锚测试新增 `http://user:secret@...` → 400。CloudFP update/test、CookieCloud、IYUU 三篇 BaseURL 的审计/日志凭据面由同一单点收口。 |
| 校验器变更影响面 | **已核对，无回归** | `ValidateSafeURL` 另有下载器 URL 两处调用（`client_handler.go:259,403`）。`model/client.go` 的下载器凭据为独立 `username`/`password` 字段，URL 内嵌 userinfo 非既定用法；存量记录仍可用于连接，仅在新建/更新时会被拒，属一致性收紧。锚测试与既有 cookiecloud/cloudfp 测试全绿。 |
| §10 观察②（`***` 空表落库） | **保留为记录** | `cloud_fp_handler.go:90-95` 既有语义未改：无存量配置时提交 `***` 仍会按字面量落库。非本次整改引入，影响低。 |
| §10 观察③（指纹读接口并入 writeLimitMW） | **保留为记录** | `router.go:625` 口径未变；默认 200/min，正常 UI 频率影响可忽略。 |

**测试实证**（本轮本地执行）：
- `TestCloudFPAudit78_Config`：PASS（含 userinfo→400 新断言）
- `TestFingerprintAudit78_DeleteCache`：PASS
- `TestCloudFPAudit78_StaticAnchors`：PASS（含 `testResult = "fail"` 分流形态）
- `TestCookieCloudAudit76_SchemeGuard` / `TestCookieCloudAudit76_StaticAnchors`：PASS（公共校验器收紧后无回归）
- `go test ./internal/middleware`、`./internal/cloudfp`：ok
- 命令：`CGO_ENABLED=1 /home/incast/.local/go/bin/go test ./internal/api -run 'TestCloudFPAudit78|TestFingerprintAudit78|TestCookieCloudAudit76' -count=1 -v`

**复核结论**：V-01 残留闭合；V-02/V-03/V-04 维持闭合；V-05 维持定性；观察①已在公共校验器单点闭合，观察②③为既定记录。78 篇无代码级待整改残留。本轮只读复审，未改生产代码。
