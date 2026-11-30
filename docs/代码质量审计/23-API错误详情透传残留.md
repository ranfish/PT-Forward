# 23 API 错误详情 `err.Error()` 透传残留

- **状态**：已整改（**案 A · 5xx/404 优先收敛**·v0.0.1702·2026-11-30 实施：V-01 16 处稳定文案+服务端日志·V-02 生产 6 处收敛+dryrun 2 处保留详情（调试语义）+client :983 判别保留·F-01 裸信封 10 处统一+前端读序 e.message 主路径·锚 9 枚（四探针端到端+正例+静态四枚+前端）+三阴性 A/B/C 归档 evidence/api-error-negative-control.txt·交叉验证两发现入实施：拦截器死分支实证+可选链锚形态修正）
- **日期**：2026-11-30
- **基线**：`195b27ae`（v0.0.1700 主线·审计系列 01-22 全毕且 22 案 B 收窄已复审）。复现采集时 `HEAD = origin/main = 195b27ae`。
- **审计范围**：`docs/代码质量审计/04-API输入契约与一致性.md:153/159-163` 明确登记的「范围外残留·待后续单独盘点」——`internal/api/form_config_handler.go`、`debug_handler.go`、`client_handler.go`、`delete_rule_handler.go` 把内部 `err.Error()` 文本写入 HTTP 错误响应的位置；并对照 04 D1 已落地的「稳定 message + 服务端日志」口径与同包稳定文案正例。
- **审计方法**：只读源码盘点 + `grep -n` 逐处锚定；本地包内临时测试 `internal/api/zz_repro23_test.go` 经 `httptest` 直调生产 `ServeHTTP`，用内存 SQLite 构造可触发内部错误的请求，取证后即删。工具版本与原始输出见 `evidence/tool-versions.txt`、`evidence/api-error-detail-repro.txt`。

> 本文为代码质量定点精读结论，不是安全评估结论。行号/统计为基线快照，实施前请重新定位。

## 0. 结论摘要

- 04 篇 D1 已收敛 21 处 5xx 内部 `err` 透传，但同篇 §8 明确排除的四类残留**至今未动**：四个 handler 共 **25 处** `err.Error()` 字面出现，其中 **24 处进入响应**（1 处 `client_handler.go:967` 仅用于字符串判别，不回显）。
- 按用户 04 定案口径可分为两族：
  - **V-01（5xx/404 详情）**：`form_config_handler.go` 9 处 + `debug_handler.go` 1 处 + `client_handler.go` 测试连接/创建客户端 6 处，共 **16 处**。把 GORM 错误、站点适配器错误、URL 构造错误等实现细节直接写进 `message` 或裸 `error` 字段。
  - **V-02（400 校验/测试详情）**：`client_handler.go` URL 校验 2 处 + `delete_rule_handler.go` 表达式/条件校验与 dryrun 6 处，共 **8 处**。回显解析器/校验器内部文案；按接口语义属于「调试类可留、生产接口倾向固定文案」的裁决面。
- **F-01**：`form_config_handler.go:59/83/118/131` 使用裸 `{"error": ...}` 信封，绕过全站 `Response{code,message,data,detail}` 契约；前端 `web/src/views/publish/FormConfigPanel.vue:195/210` 明确读取 `e.response.data.error`，收敛时必须同步前端或保留 `error` 键并脱敏。
- 离线复现四探针全中：404 回显 `record not found`、500 回显 `no such table: sites`、400 回显 URL scheme 解析细节、400 回显字段名白名单校验细节；同包正例（删种规则列表）返回稳定文案 `查询删种规则失败`，证明稳定文案形态在本包已可行。
- 未验证：是否有真实客户端依赖这些具体错误文本、是否发生实际信息泄露事故、前端之外是否有脚本按文本分支。**不宣称生产事故**。

## 1. 静态盘点明细

| 文件 | `err.Error()` 处数 | 进入响应 | 位置与形态 |
|---|---:|---:|---|
| `internal/api/form_config_handler.go` | 9 | 9 | `:59/:83/:118` 裸 `writeJSON(..., {"error": err.Error()})` 404；`:131` 裸 `{"error":...}` 500；`:167` `Error(500, 500, err.Error())`；`:201/:251` `Error(404,40401,err.Error())`；`:221` `Error(500,50001,err.Error())`；`:263` `Error(500,50001,"保存失败: "+err.Error())` |
| `internal/api/debug_handler.go` | 1 | 1 | `:45` `Error(500,50000,"search error: "+err.Error())` |
| `internal/api/client_handler.go` | 9 | 8 | `:251/:385` `Error(400,40001,"url 不合法: "+err.Error())`；`:672/:675/:681/:684` `testConnection` 返回 `err.Error()` 作 message（`:592` 以 502/11003 回显）；`:724/:733` `AppError{Code:11002, Message:"创建 ... 失败: "+err.Error()}`（经 `writeAppError` 默认映射 500 回显）；`:967` 仅 `strings.Contains` 判别重复键，不回显 |
| `internal/api/delete_rule_handler.go` | 6 | 6 | `:143/:270` `Error(400,14003,"表达式语法错误: "+err.Error())`；`:152/:228` `Error(400,14004,"条件校验失败: "+err.Error())`；`:448/:468` dryrun `reason` 回显表达式编译/求值错误 |
| **合计** | **25** | **24** | — |

同包/同域正例：

- `internal/api/delete_rule_handler.go:91` 列表失败返回固定 `查询删种规则失败`，不回显 GORM 错误。
- `internal/api/auth_handler.go:205-217` `writeAppError` 对未知错误统一返回 `50000 "内部错误"`，AppError 仅回显已登记的 `Message`。
- `internal/api/response.go:32-42` `Error`/`ErrorWithDetail` 是标准信封单点；04 D1 已按「稳定 message + 服务端日志」收敛过一批同型问题。

## 2. 发现

### V-01 · 5xx/404 内部错误文本透传（低—中危 · 代码质量/信息暴露面）

- **级别**：阅读档 **低—中危**。CVSS v3.1 **未打分**：错误文本可达性与敏感级别未取证，不强行量化；若按信息暴露下限理解，阅读档取低—中危。
- **证据一（静态）**：见上表 16 处。`form_config_handler.go:59` 把 `loadSite` 的 `gorm.ErrRecordNotFound` 直接写进 404 响应；`:167` 把 `Find(&sites)` 的 SQL 错误写进 500 响应；`debug_handler.go:45` 把站点适配器 `SearchTorrents` 错误写进 500 响应；`client_handler.go:592` 把 `testConnection` 的构造/连接错误以 502 回显。
- **证据二（离线复现·`evidence/api-error-detail-repro.txt`）**：

  ```
  form_config/get 404: HTTP 404 body={"error":"record not found"}
  form_config/targets 500: HTTP 500 body={"code":500,"message":"no such table: sites"}
  ```

  前者证明 GORM 错误文本进入客户端；后者证明底层 SQL 错误文本与裸 `error` 键同时外泄。
- **影响**：客户端可收到实现细节（表名、SQL 状态、站点适配器内部错误、下载器构造细节）；响应契约不稳定，同一失败在不同实现版本文案会变。前端 `FormConfigPanel.vue:195/210` 会把这些文本直接弹给用户。
- **复现**：`$GO test ./internal/api -run TestRepro23 -count=1 -v`（临时测试已删，原始输出存档）。
- **整改**：5xx/404 一律稳定文案；原始 err 只写服务端日志（沿用 04 D1 口径）。裸 `{"error":...}` 同步收敛到标准信封或保留键但脱敏。

### V-02 · 400 校验/测试接口详情透传（低危 · 契约裁决面）

- **级别**：阅读档 **低危**。属于 04 §8 用户明定「按接口语义个案判断」的部分，不直接等同漏洞。
- **证据一（静态）**：8 处进入响应，见上表。`client_handler.go:251/385` 回显 `middleware.ValidateSafeURL` 的 scheme /host 解析文案；`delete_rule_handler.go:143/152/228/270` 回显字段白名单与操作符白名单文案；`:448/:468` 回显表达式编译/求值错误。
- **证据二（离线复现）**：

  ```
  client/create 400: HTTP 400 body={"code":40001,"message":"url 不合法: URL scheme must be http or https, got \"ftp\""}
  delete-rule/create 400: HTTP 400 body={"code":14004,"message":"条件校验失败: 条件 1 字段 \"no_such_field\" 不在支持清单（拼写错误？）"}
  ```

- **影响**：校验类详情对调试/配置类接口有正向价值（用户能知道拼错哪个字段），但生产接口会把白名单内部文案暴露给终端用户；若将来解析器文案变更，前端展示随之变化。
- **复现**：同 V-01 的 `TestRepro23` 另外两个子测试。
- **整改**：按接口语义裁决——调试/测试端点可保留详情；面向普通用户的配置端点收敛为稳定文案 + 服务端日志，必要时用 `ErrorWithDetail` 受控暴露。

### F-01 · 响应信封分裂（信息）

- `form_config_handler.go:59/83/118/131` 的裸 `{"error":...}` 与 `Response{code,message,data,detail}` 并存；前端 `FormConfigPanel.vue:195/210` 明确读取 `error` 字段作为兜底之一，说明该分裂已被客户端依赖。
- 这不是 D1 回归，而是同域历史遗留；整改若只改后端信封会破坏现有前端展示，必须前后端同批。

### F-02 · 触发面与未验证边界（诚实边界）

- 已取证：四个 handler 当前仍存在 25 处 `err.Error()`；四探针离线复现成功；同包稳定文案正例存在。
- 未验证/推断：真实客户端/脚本是否按具体错误文本分支；是否存在实际信息泄露投诉或安全事件；`debug_handler.go` 的站点适配器错误是否含敏感头信息（未接触真实站点，不取证）。**均不宣称**。
- 04 §8 原话「5xx/detail 透传优先收敛；400 校验详情按接口语义个案判断」是用户已有定案，本篇不推翻，只把范围落到具体行号与端点。

## 3. 与既有篇目的正交性

- 与 **04（API 输入契约）**：04 D1 收敛了 21 处，§8 明确把本篇四文件排除在 D1 之外；本篇承接该残留，不重审已修部分。
- 与 **03（错误处理与可观测性）**：03 管 5xx 业务日志与 err 透传的通用纪律，本篇管 04 §8 点名的具体 handler 残留与前端信封依赖，属落地面而非纪律面。
- 与 **23 之外候选**（通知死链、RSS 时间过滤、截图临时目录）均无符号/主题重叠。

## 4. 整改建议（**已定案：案 A · 5xx/404 优先收敛**·三案留档 + 通用锚要求）

> 2026-11-30 用户从三案中定案 **案 A**（承接 04「5xx/detail 透传优先收敛、400 按接口语义个案判断」的用户定案）。三案前提留档如下。

- **案 A · 5xx/404 优先收敛（承接 04 用户定案·推荐·已定案）**：前提=接受「5xx/detail 透传优先收敛、400 按接口语义个案判断」。动作：先改 V-01 的 16 处——5xx/404 稳定文案 + 服务端日志；`form_config` 裸信封保留 `error` 键但值脱敏，或前后端同批改标准信封；V-02 的 8 处逐接口裁决，调试/dryrun 保留详情、生产配置端点收敛。成本中等，兼容风险集中在前端 `error` 字段读取。
- **案 B · 全量稳定文案**：动作：24 处进入响应的 `err.Error()` 全部替换为稳定文案 + 日志，`ErrorWithDetail` 仅在明确需要时使用；前端统一改读 `message/detail`。成本最高，会改变用户可见文案，需确认无脚本依赖。
- **案 C · 单点收编+静态锚**：动作：新增统一 helper（如 `stableAPIError`），把四文件所有错误出口走同一函数，日志中保留原始 err；前端 `FormConfigPanel.vue` 同步改读 `message`。成本中等，收益是后续新增 handler 不会再散落裸 `err.Error()`。
- **通用要求（三案均需）**：①三层锚——静态锚（`grep err.Error()` 在四 handler 的允许/禁止清单）、端到端锚（复现四探针升级为长期测试，断言响应不含 `record not found`/`no such table`/scheme 解析细节）、前端锚（`FormConfigPanel.vue` 读取字段与后端信封一致）；②三阴性逐条实跑（退回旧形态→锚红→恢复→工作区干净）；③前端抽查 `FormConfigPanel.vue` 与其他消费方文案展示；④复审比对已知三处基线失败（`cmd/pt-forward [setup failed]`、`frontend [setup failed]`、`cmd/verify-pieces-hash [build failed]`），不误判为回归。
- **复审口径**：逐案核对 + `go test ./internal/api -count=1`、`go vet ./internal/...` + 三阴性 + 前端静态 grep（本环境无 node/npm，`vue-tsc`/`eslint` 未执行需标注）。

## 5. 证据边界与未验证项

- **已取证**：25 处静态锚（24 处进入响应）；四探针离线复现原始输出；同包稳定文案正例；前端 `FormConfigPanel.vue:195/210` 对 `error` 字段的依赖；04 §8 用户定案原文。
- **未验证/推断**：真实客户端/脚本对错误文本的依赖；实际信息泄露事故；`debug_handler` 适配器错误内容敏感性；前端之外是否存在按 `error` 键分支的调用方。**均不宣称**。
- **工具版本与基线**：`go version go1.25.0 linux/amd64`；基线 `195b27ae`；复现采集 `2026-11-30 06:49:45 CST`；原始输出 `evidence/api-error-detail-repro.txt`；工具版本快照 `evidence/tool-versions.txt`。
