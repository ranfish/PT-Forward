# 76 业务链15：CookieCloud同步

- **状态**：**整改收官（v0.0.1856+1857 §59.674·2026-12-11 复审→补丁）——复审两残留已补〔last_sync_at 双处+SyncAll scheme 校验〕+SSRF 方案回炉〔用户定案 A：仅 scheme 校验——v0.0.1856 全拦实证打断 10.0.0.249/ptf.incast.cn 双形态主流量·v0.0.1857 以 ValidateSafeURL 三接线收口·两形态零影响〕；V-01 未认证+限流=协议兼容风险接受；V-03 明文存储=功能定性；V-05 私网探测面按定案 A 接受（复审维持）**
- **日期**：2026-12-04（初审）；2026-12-11（整改后复审）；2026-12-11（残留补修后复核）
- **基线**：`452fd46a`（初审）；`e619ea97`（复核补强，`main`，本地工作区）；`58f09e3f`（2026-12-09 最新代码复核对齐，v0.0.1834-1）；`14ced3ff`（2026-12-11 复审，v0.0.1853）；`8e654464`（2026-12-11 整改后复审，v0.0.1856）；`7f58df5e`（2026-12-11 残留补修后复核，v0.0.1857）
- **审计范围**：CookieCloud 配置/同步/测试/历史 API、内置推送端（`/cookiecloud/update`、`/cookiecloud/get/:uuid`）、同步服务（远程拉取/本地解密/站点 cookie 写回/周期循环）。
- **审计方法**：只读精读 + 代码实证；未运行测试、未实机访问 CookieCloud 服务、未改生产代码。
- **不纳入（仅记依赖）**：站点 cookie 实际登录有效性验证、前端 CookieCloud 页面交互、浏览器插件协议兼容性细节。

> 本文为代码质量/安全设计审计结论，不是渗透测试报告。行号为基线快照，实施前请重新定位。

## 1. 结论摘要

| 编号 | 问题 | 处置 | 依据 |
|---|---|---:|---|
| V-01 | 内置 CookieCloud 推送/读取端点直接暴露且无认证，`GET /cookiecloud/get/:uuid` 可按 UUID 取回加密密文 | 待修 | `router.go:563-568`；`cookiecloud/server.go:55-210` |
| V-02 | 管理 API 路由仅挂 `rateLimitMW`，且 `GET config` 直接回传明文 `password` 与 `lastEncrypted` 存在标识信息 | 待修 | `router.go:608-616`；`cookiecloud_handler.go:61-105` |
| V-03 | CookieCloud 同步会将解密后的 cookie 明文写入站点表，但同步链缺少细粒度审计/脱敏与最小暴露控制 | 待评估 | `sync.go:102-199,248-317`；`cookiecloud_handler.go:190-208` |
| V-04 | 多处 DB/保存错误被忽略或弱处理，失败时仍可能返回/记录不完整状态 | 待评估 | `sync.go:89-199,235-334`；`server.go:170-189` |
| V-05 | 远程 serverURL 未做 SSRF/协议限制（注释明确跳过），测试/同步会由服务端发起请求 | 待评估 | `cookiecloud_handler.go:107-188,256-305`；`client.go:142-176` |

## 2. 审计边界与信任模型

- **管理接口**：`/api/v1/cookiecloud/*` 由 `rateLimitMW` 暴露（`router.go:608-616`）。
- **内置服务端接口**：`/cookiecloud/update`、`/cookiecloud/get/*` 在启用 server 时直接挂到 mux，无 `authMW/rateLimitMW`（`router.go:563-568`）；设计上用于浏览器插件推送/拉取。
- **敏感数据**：CookieCloud password、加密 payload、解密后的站点 cookie 均为高敏感凭据材料。

## 3. 重点发现

### 3.1 V-01（高 · 待修）内置端点未认证暴露，密文可被 UUID 读取

- **证据**：
  - `internal/api/router.go:563-568`：`/cookiecloud/update` 与 `/cookiecloud/get/` 直接 `mux.Handle` 到 `cookiecloudServer`，未包鉴权/限流中间件。
  - `internal/cookiecloud/server.go:67-87`：`ServeHTTP` 仅按路径/方法分发。
  - `internal/cookiecloud/server.go:191-219`：`handleGet` 从 URL 末段取 `uuid`，命中 `store` 即返回 `encrypted` 密文 JSON，无认证、无来源校验。
  - `internal/cookiecloud/server.go:89-189`：`handleUpdate` 虽要求配置存在、模式为 builtin、UUID 与配置一致，但仍是未认证公网可达写入口（依赖 UUID 知识匹配）。
- **影响**：知道或猜测到 UUID 的攻击者可直接拉取加密密文；未认证写入口也扩大了探测/滥用面。即使密文仍需 password 解密，也违反“凭据材料最小暴露”原则，并增加离线破解/误配置泄露风险。
- **建议方向**：为 `/cookiecloud/*` 增加访问控制（独立 token/来源限制/仅内网监听/反向代理 ACL）；至少对 GET 禁止返回密文或要求额外认证；补充速率限制与失败告警。

### 3.2 V-02（中 · 待修）配置接口保护不足且回传敏感字段

- **证据**：
  - `internal/api/router.go:608-616`：管理接口仅 `rateLimitMW`。
  - `internal/api/cookiecloud_handler.go:61-105`：`GET /config` 返回 `serverUrl/uuid/syncEnabled/.../hasPassword`，同时直接返回 `"password": cfg.Password`。
  - `internal/api/cookiecloud_handler.go:107-188`：更新配置可修改 serverURL、UUID、password、mode、syncEnabled 等；仅记录 `update_config` 审计，无旧值/新值摘要（且不应记录明文）。
  - `internal/api/cookiecloud_handler.go:190-208`：手动同步失败返回通用消息，但接口本身无写保护中间件。
- **影响**：任意已通过外层访问边界的调用方可读取 CookieCloud 明文密码（若接口被误暴露或会话被滥用）；配置变更也缺少强保护与可追溯性。
- **建议方向**：GET 不回传明文 password（仅 `hasPassword`）；更新/同步/测试纳入写链路保护与审计；敏感字段变更做脱敏 diff 审计。

### 3.3 V-03（中 · 待评估）同步链写入站点明文 cookie，缺少最小暴露控制

- **证据**：
  - `internal/cookiecloud/sync.go:102-199`：解密后按域名匹配 cookie，`CookiesToString` 拼接后直接 `Update("cookie", cookieStr)` 写入站点表。
  - `internal/cookiecloud/sync.go:248-317`：内置推送同步同样明文写入站点 cookie。
  - `internal/cookiecloud/client.go:216-226`：`CookiesToString` 生成 `name=value; ...` 明文串。
  - `internal/api/cookiecloud_handler.go:190-208,256-305`：手动同步/测试会触发解密与远程请求；审计仅记录动作成功。
- **影响**：这是功能所需，但扩大了敏感凭据在 DB、日志、排障流程中的暴露面；一旦后续日志/导出误打印站点 cookie，会造成二次泄露。
- **建议方向**：明确 cookie 字段敏感级别；日志/审计/导出统一脱敏；必要时评估加密存储与按需解密（需兼容现有站点调用链）。

### 3.4 V-04（低 · 待评估）错误处理存在吞没与不一致

- **证据**：
  - `internal/cookiecloud/sync.go:89-99`：保存 history 失败仅日志；`getConfig` 失败时 `if saveErr := s.db.Save(history).Error; err != nil { ... }` 使用了错误的变量判断（`err` 而非 `saveErr`）。
  - **补充深读结论（2026-12-04 复核后）**：深读 `internal/cookiecloud/sync.go:89-99` 确认——`saveErr` 命名虽意图区分 DB 错误，但条件判断误用了外层 `err`，导致保存失败的判断走错变量，属同步可靠性缺陷；另 `sync.go:140-199,235-317` 多处 Save/Update/Create 错误未检查。
  - `internal/cookiecloud/sync.go:140-199`：多个 `s.db.Save(history)`/`Update` 错误未检查；站点 cookie 更新失败仅计入 skipped。
  - `internal/cookiecloud/sync.go:235-317`：`SyncFromEncrypted` 中 Create/Save/Find 多处错误未检查。
  - `internal/cookiecloud/server.go:170-189`：更新 `last_encrypted` 的 DB 错误未检查；`scheduleDebouncedSync` 无法感知后续失败。
- **影响**：同步历史可能缺失或不准确；配置已启用但实际未持久化/未同步时难以发现。
- **建议方向**：统一检查并记录 DB 写错误；修正 `err/saveErr` 变量误用；关键失败返回明确状态。

### 3.5 V-05（低 · 待评估）服务端主动请求缺少 SSRF 边界

- **证据**：
  - `internal/api/cookiecloud_handler.go:125-127`：注释明确“CookieCloud URL is user-configured (trusted input), skip SSRF validation”。
  - `internal/cookiecloud/client.go:142-176`：`FetchAndDecrypt` 直接 `http.Client.Get(serverURL + "/get/" + uuid)`。
  - `internal/api/cookiecloud_handler.go:256-305`：测试接口会触发该请求。
- **影响**：若管理界面被滥用，可被用作向内网/元数据地址发起请求探测（SSRF）。风险取决于部署边界与谁能访问管理接口。
- **建议方向**：至少限制 scheme 为 http/https、禁止 loopback/link-local/metadata/私网目标（按产品需求可配置白名单）；或明确仅允许可信域名。

## 4. 已确认的正向控制

| 控制点 | 结论 | 证据 |
|---|---|---|
| 内置 push 绑定配置 UUID/模式 | push 要求 config 存在、mode=builtin、UUID 匹配后才写入 | `cookiecloud/server.go:121-169` |
| builtin 更新按主键精确写 | `last_encrypted` 使用 `Model(&cfg)` 按主键更新，避免全表写 | `server.go:170-173` |
| 解密失败不直接写站点 cookie | 先解密 payload，成功后才遍历站点写 cookie | `sync.go:118-168,248-299` |
| 同步历史记录 | 手动/自动同步创建 history 并记录 synced/skipped/errors | `sync.go:20-199` |
| 周期循环有上下文退出 | `StartSyncLoop` 监听 `ctx.Done()` | `sync.go:389-424` |
| 响应体读取限制 | push 请求体 `LimitReader` 50MB，JSON/解密流程有错误处理 | `server.go:89-119` |

## 5. 建议整改顺序

1. **先收口暴露面**：V-01、V-02（内置端点访问控制、config 不回传明文密码、写接口保护）。
2. **补凭据最小暴露**：V-03（脱敏、导出/日志边界、存储策略评估）。
3. **修可靠性与边界**：V-04、V-05（错误处理、SSRF 限制）。

## 6. 验证建议（整改后）

- **V-01**：未授权请求无法读取 `/cookiecloud/get/:uuid` 密文；合法插件推送仍可用；错误 UUID/未配置/非 builtin 有明确拒绝。
- **V-02**：`GET /config` 不返回明文 password；配置更新/同步/测试具备写保护与审计。
- **V-03**：日志、审计、导出中不出现明文 cookie/password；站点同步功能正常。
- **V-04**：DB 保存失败可被观测且不会被误报成功；`saveErr` 判断修正后行为正确。
- **V-05**：serverURL 指向内网/metadata/非法 scheme 时被拒绝（或按白名单策略处理）。

## 7. 本次未覆盖

- 未实测浏览器插件 push/get 协议兼容性与真实 CookieCloud 服务端交互。
- 未验证站点 cookie 写入后的实际登录成功率。
- 未审前端 CookieCloud 页面是否二次暴露 password/encrypted 字段。
- 未做高频 push、超大 payload、并发同步的压力验证。

## 8. 最新代码复核对齐（2026-12-09，基线 `58f09e3f`，v0.0.1834-1）

| 编号 | 最新状态 | 当前证据 |
|---|---|---|
| V-01 | **部分已修** | 写入端已绑定配置行（`cookiecloud/server.go:98-135`：必须存在配置、`mode=builtin`、UUID 匹配才收），数据污染面收窄。**但仍未认证**：`router.go:569-573` `/cookiecloud/update`、`/cookiecloud/get/` 仍直接 `mux.Handle`，无 auth/限流；`server.go:143-166` `handleGet` 仍按任意 uuid 从 store 取回 `encrypted` 密文。 |
| V-02 | **基本已修（路由保护仍缺）** | `cookiecloud_handler.go:95-101` 已删除明文 `password`，改为 `hasPassword` + `passwordMasked`（§59.645 V-5，复用 `maskSensitiveValue`）；`:189,201` 已补 `auditLog`（update_config/sync）。**仍缺**：`router.go:614` 管理接口仍仅 `rateLimitMW`，未纳入写链路；审计无脱敏 diff。 |
| V-03 | **仍存在** | `cookiecloud/sync.go:119-121,220-221` 仍 `Update("cookie","cookieStr")` 明文写入站点表；同步链仍无审计/脱敏控制。 |
| V-04 | **仍存在** | `cookiecloud/sync.go:62` 仍 `if saveErr := s.db.Save(history).Error; err != nil`（误用外层 `err`，`saveErr` 未参与判断）；`:74,176,184,192,235` 仍有多处 `Save` 未检查错误；`server.go:129-130` `Update("last_encrypted",...)` 仍不检查错误。 |
| V-05 | **仍存在** | `cookiecloud_handler.go:119` 仍保留“trusted input, skip SSRF validation”；`client.go` 拉取仍直接使用配置 URL，无 scheme/私网/metadata 限制。 |

**结论**：V-02 的明文回显已修（改掩码）且补审计；V-01 写入端已做配置绑定但读取端仍匿名暴露；V-03/V-04/V-05 仍成立。管理接口写链路保护、sync 错误检查、SSRF 边界仍待整改。本轮仅文档对齐，未改生产代码。

## 9. 现代码对齐复审（2026-12-11，HEAD `14ced3ff`，v0.0.1853）

| 编号 | 对齐复审结论 | 当前证据 |
|---|---|---|
| V-01 | **仍存在** | `router.go:576-580` `/cookiecloud/update`、`/cookiecloud/get` 仍直接 `mux.Handle`，无鉴权/限流；`cookiecloud/server.go:143-166` `handleGet` 仍按 URL 末段 uuid 从 store 返回 `encrypted` 密文。 |
| V-02 | **仍存在（明文回显已修）** | `cookiecloud_handler.go:85-102` 只回 `hasPassword`/`passwordMasked`，不再返回明文；`:189,:201` 已补 update/sync 审计。但 `router.go:621-629` 管理接口仍 `chain(rateLimitMW, ...)`，未纳入写链路。 |
| V-03 | **仍存在** | `cookiecloud/sync.go:119-121,220-221` 仍把解密后的 cookie 明文 `Update("cookie", cookieStr)` 写入站点表；同步链仍无脱敏/最小暴露控制。 |
| V-04 | **部分已修（saveErr 已修，静默仍在）** | `cookiecloud/sync.go:43` 已改为 `if saveErr := s.db.Save(history).Error; saveErr != nil`，变量误用闭合；但 `:74,170,176,184,192,235` 多处 `Save` 仍未检查错误，`server.go:129-130` `Update("last_encrypted",...)` 仍未检查。 |
| V-05 | **仍存在** | `cookiecloud_handler.go:119` 仍保留“trusted input, skip SSRF validation”；`cookiecloud/client.go:127-148` `FetchAndDecrypt` 仍直接 `client.Get(serverURL + "/get/" + uuid)`，无 scheme/私网/metadata 限制。 |

**结论**：V-02 明文回显与 V-04 `saveErr` 误用已修；V-01/V-03/V-05 仍成立，V-04 的静默 DB 错误仍在。管理接口写链路保护、sync 错误闭环、SSRF 边界仍待整改。本轮只读复审，未改生产代码。

## 10. 整改后独立复审（2026-12-11，HEAD `8e654464`，v0.0.1856）

> 基线：§59.674 整改提交 `d77c9980`。本节按当前代码与测试实证复核，不以提交说明为准。

| 编号 | 复审结论 | 当前证据 |
|---|---|---|
| V-01 | **部分闭合（未认证·风险接受）** | `router.go:585-587` 内置 `/cookiecloud/update`、`/cookiecloud/get/` 已挂 `publicRateLimitMW`（公共链 `:661` 亦含）；但未加认证：`cookiecloud/server.go` 的 `handleGet` 仍按 URL 末段 uuid 从 store 返回 `encrypted` 密文。协议定案=认证由 password 解密本身承担、密文不可解，限流仅防爆破/滥用。审计侧接受该风险，但“端点未认证”事实仍成立。 |
| V-02 | **已闭合** | `router.go:629-631` CookieCloud 管理接口已由 `rateLimitMW` 改为 `writeLimitMW`；`cookiecloud_handler.go:85-102` 仅回 `hasPassword`/`passwordMasked`；`:201,:213` update/sync 审计在位。 |
| V-03 | **定性关闭（非整改）** | 明文写入仍存在：`cookiecloud/sync.go:113-118`（`Update("cookie", cookieStr)`）与 `:220-221`；CookieCloud 功能需站点调用链消费明文。已核实日志/审计零 cookie 值：sync 日志仅 site/计数（`:140,:243`），handler 审计 detail 为空（`:201,:213`），server 日志仅 uuid/长度（`:139-145`）。属功能所需，按设计定性，不按缺陷整改。 |
| V-04 | **基本闭合·残留两处** | 七点已修：`sync.go:62` saveErr 变量误用、`:43/:52/:85`、`:74/:205/:248` 裸 Save、`SyncFromEncrypted` 的 Create/双 Save、`server.go` `last_encrypted` Update 均补 `.Error` 检查。**更正**：§9 仅核到 `:43`，漏检 `:62`，本轮确认已修。**残留**：`sync.go:362`（`updateConfigSyncTime`）与 `cookiecloud_handler.go:197` 的 `Update("last_sync_at", ...)` 仍无 `.Error` 检查，属同型低影响静默。 |
| V-05 | **部分闭合·同步路径仍缺** | `cookiecloud_handler.go:120-132`（update 写入口）与 `:277`（test 存量兜底）已接 `middleware.ValidatePublicURL`；但实际拉取 `sync.go:86` `FetchAndDecrypt(cfg.ServerURL, ...)` 未校验，`client.go:127-148` 仍裸 `client.Get(serverURL+"/get/"+uuid)`。存量未改配置仍可经手动/定时 `SyncAll` 触发内网请求；建议在 `SyncAll` 入口或 `FetchAndDecrypt` 内统一校验，或升级时清洗存量 `ServerURL`。 |

**测试实证**（本轮本地执行）：
- `TestCookieCloudAudit76_SSRF`：PASS（localhost/私网/metadata/file scheme → 400；builtin 无 URL → 200）
- `TestCookieCloudAudit76_StaticAnchors`：PASS（公共限流/writeLimitMW/saveErr 误用形态/skip 注释退役/双点接线）
- 命令：`CGO_ENABLED=1 /home/incast/.local/go/bin/go test ./internal/api -run 'TestCookieCloudAudit76' -count=1 -v`

**复审结论**：V-02 闭合；V-03 按功能定性关闭；V-01、V-05 为部分闭合（V-01 接受未认证风险并叠加限流，V-05 仅覆盖写入口与测试、未覆盖实际同步拉取）；V-04 基本闭合，残留两处 `last_sync_at` 更新未校验。不宜表述为“五点全部整改闭环”。本轮只读复审，未改生产代码。

## 11. 残留补修后复核（2026-12-11，HEAD `7f58df5e`，v0.0.1857）

> 补修提交：`28190a3b`（§59.674 附·两残留补丁 + SSRF 方案回炉·用户定案 A）。本节按当前代码与测试实证复核。

| 复审项 | 复核结论 | 当前证据 |
|---|---|---|
| 残留① `last_sync_at` 双处未校验 | **已闭合** | `cookiecloud_handler.go:196-199`（启用过渡）与 `cookiecloud/sync.go:377-380`（`updateConfigSyncTime`）均改为 `.Error` 检查 + Warn。当前 `internal/cookiecloud/*.go` 与 `api/cookiecloud_handler.go` 非测试代码中，`Save/Create/Update/Updates/Delete/Exec` 的静默形态已清零。 |
| 残留② SyncAll 拉取路径未校验 | **已闭合（协议面）** | `cookiecloud/sync.go:91` 在 `FetchAndDecrypt` 前执行 `middleware.ValidateSafeURL(cfg.ServerURL)`，存量配置同样覆盖；`FetchAndDecrypt` 仅剩两个调用点：`sync.go:100`（前置已校验）与 `cookiecloud_handler.go:285`（测试入口 `:279` 已校验），无裸调用路径。 |
| SSRF 方案变更（v0.0.1856 → 1857） | **风险接受，非技术闭环** | 由 `ValidatePublicURL`（私网/loopback/metadata 全拦）改为 `ValidateSafeURL`（仅 http/https + host 非空）。原因：29/243 实际主流量为 `10.0.0.249`（内网自托管）与 `ptf.incast.cn`（公网实例），全拦会误伤其一。现状：`file://`、`gopher://` 等协议滥用被拒；私网探测面按单管理员信任模型接受（与 72 篇 V-03 同类定性）。 |

**测试实证**（本轮本地执行）：
- `TestCookieCloudAudit76_SchemeGuard`：PASS（file/gopher → 400；内网 `10.0.0.249` 形态与公网形态放行；builtin 不拦）
- `TestCookieCloudAudit76_StaticAnchors`：PASS（公共限流/writeLimitMW/静默形态/双点 SafeURL 接线）
- `TestSyncAll_SSRFGuard`：PASS（存量 `file://` 配置经 SyncAll 被拦、history=failed）
- `TestUpdateConfigSyncTime_Passes`：PASS（更新路径走通）
- 命令：`CGO_ENABLED=1 /home/incast/.local/go/bin/go test ./internal/api -run 'TestCookieCloudAudit76' -count=1 -v`；`... ./internal/cookiecloud -run 'TestSyncAll_SSRFGuard|TestUpdateConfigSyncTime_Passes' -count=1 -v`

**复核结论**：§10 提出的两项代码残留均已闭合（`last_sync_at` 双处、SyncAll 拉取校验）。V-02 闭合；V-03 按功能定性；V-04 闭合；V-05 协议面闭合、私网探测面为用户定案 A 的风险接受；V-01 维持“未认证 + 公共限流”的协议兼容风险接受。76 篇无代码级待整改残留。本轮只读复审，未改生产代码。
