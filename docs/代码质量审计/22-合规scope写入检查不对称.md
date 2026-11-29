# 22 合规规则 scope 写入—检查不对称与设计口径分裂

- **状态**：已整改（**案 B 收窄**·v0.0.1700·2026-11-29 用户裁决「不需要」：写入侧白名单去 ScopeDownload+前端类型/标签删 download+handleTest 显式 400+F-02 scopeMatch 未知值显式拒绝+getFilteredRules Warn+docs/31 两处统一至「分域图景已被权利/站点范式取代·download 永久收窄」·锚 6 枚+三阴性 A/B/C 全红实锤+31 条存量零动+辅种检查链零改动）
- **日期**：2026-11-29
- **基线**：`78be47f6`（v0.0.1698 主线·审计系列 01-21 全毕且 21 复审通过并推送）。复现采集时 HEAD 同为 `78be47f6`。
- **审计范围**：合规规则 `scope` 字段从写入侧（API CRUD、前端类型与标签、测试层）到检查侧（`internal/compliance/checker.go` 的 `CheckScope`/`scopeMatch`/`getFilteredRules` 与各检查入口）的**全链契约一致性**，并核对设计权威 `docs/31` 对该能力的两处相互矛盾的表述。
- **审计方法**：三路盘点据实立项（旧候选复核 + 新方向扫描 + 设计权威对照），用户从 5 个候选中定题候选 1；包内临时测试直调生产 `Checker` 各入口 + 内存 SQLite 写入真实规则，取证后即删、工作区干净。
- **证据文件**：`evidence/tool-versions.txt`（工具版本 + 各基线 + 采集时间）、`evidence/compliance-scope-repro.txt`（离线复现真实输出：scopeMatch 矩阵、七入口静默放行、share 对照命中、规则测试接口四场景全 Pass）、`evidence/compliance-scope-negative-control.txt`（案 B 整改三阴性 A/B/C 对照实录——注入旧形态→锚红→复原→全绿）。

> **定题前提修正（必读）**：盘点初报将本篇定性为「设计明定 `CheckForDownload`、实现漏做的契约断裂」。精读发现设计文档**自身口径分裂**——`docs/31:63398-63421` 明定 `CheckForDownload` 与下载层调用示例，而 `docs/31:63698-63702`（偏差4）明确写「分层方法推迟到有实际需求时再加（当前无 download-scope 或 publish-only 规则）、代码层未用」。因此不能简单说「设计明定、实现漏做」。但真实缺陷依然成立且更清晰：**写入侧放行 download 规则（含测试层承认其合法性），检查侧对 download 恒不匹配，导致配置静默失效**。整改方向（补齐 download 分层 vs 收窄写入入口）需用户裁决。

> 本文为代码质量定点精读结论，不是安全评估结论；本次为功能静默失效/设计一致性缺陷，非安全边界漏洞。行号为基线快照，实施前请重新定位。复现均为本地离线驱动，未请求真实站点、未接触真实 DB/用户数据、未改生产代码。

## 1. 结论摘要

- 本篇是第 22 篇。**V-01（低—中危·功能静默失效）**：写入侧允许创建 `scope='download'` 的合规规则（API CRUD 白名单 `compliance_handler.go:88`、前端类型 `exclusions.ts:30`、列表标签 `ExclusionList.vue:340`），而检查侧 `scopeMatch` 对 `model.ScopeDownload` **恒返回 false**（`checker.go:66-67`）、`CheckScope` 枚举只有 share/publish/reseed（`:26-30`）、且全库无任何 download 场景检查入口（设计的 `CheckForDownload` 符号 0 处）。结果：用户经 API 配置的「仅下载」规则**永不生效、且无任何提示**。离线复现七入口全 Pass + share 对照命中，实锤。
- **V-02（低危·设计文档内部口径分裂）**：同一份 `docs/31` 的 63398-63421 与 63698-63702 对 Scope 分层给出相反结论；代码实态与偏差4 一致（分层方法未实现），但与前者的 API/测试层放行并存。这不是代码单方违约，而是**设计与实现、设计自身三重失配**，任何按 63398 口径补消费链的工作都会与 63702 的「推迟」结论打架。
- **F-01（诚实边界）**：前端**创建表单下拉只有 4 个值**（`ExclusionList.vue:139-143`，无 download），正常 UI 用户不会新建 download 规则；触发面限于直接调 API 写入或历史/外部数据。**真实 DB 是否存有 scope='download' 规则——未验证**（本次不接触真实 DB）。据此不宣称生产事故，也不把本篇升级为「线上配置大面积失效」。
- **F-02（附带观察·低危）**：`scopeMatch` 的 default 分支对**未知 ruleScope 恒 true**（`checker.go:69`），与 download 恒 false 形成「一边过严、一边过松」：拼写错误或新增未登记的 scope 值会被当作 `all` 静默放行全部场景。建议与 V-01 同批处理（改为显式拒绝 + Warn）。
- **明确不做**：不改生产代码、不碰靶机、不改业务语义；本篇只做精读与整改建议，修复另案。

## 2. 重点发现

### V-01 · 写入侧放行 download 规则，检查侧恒不匹配（低—中危 · 功能静默失效）

- **级别**：CVSS v3.1 **不适用**（非安全边界漏洞，无越权/泄露/DoS 影响面）；阅读档 **低—中危**。理由：确凿的功能静默失效——用户可经 API 写入并看到规则入库/列表显示「仅下载」，但检查链永不消费；因 UI 创建入口未提供 download（F-01），触发面窄且未取证到生产影响，故不升中危。
- **写入侧代码实态**（基线 `78be47f6`）：

```go
// internal/model/compliance_rule.go:29-36 —— 权威定义 5 种 scope
const (
    ScopeAll      = "all"
    ScopePublish  = "publish"
    ScopeReseed   = "reseed"
    ScopeShare    = "share"
    ScopeDownload = "download" // 仅下载
)

// internal/api/compliance_handler.go:84-92 —— CRUD 白名单放行 download
if req.Scope == "" { req.Scope = model.ScopeShare }
switch req.Scope {
case model.ScopeAll, model.ScopePublish, model.ScopeReseed, model.ScopeShare, model.ScopeDownload:
default:
    Error(w, http.StatusBadRequest, 40001, "invalid scope")
    return
}
```

```go
// internal/compliance/checker.go:26-30 —— 检查侧枚举缺 download/all
const (
    ScopeShare   CheckScope = "share"
    ScopePublish CheckScope = "publish"
    ScopeReseed  CheckScope = "reseed"
)

// internal/compliance/checker.go:56-70 —— scopeMatch 对 download 恒 false
func scopeMatch(ruleScope string, checkScope CheckScope) bool {
    switch ruleScope {
    case model.ScopeAll:      return true
    case model.ScopeShare:    return checkScope == ScopeShare || checkScope == ScopePublish || checkScope == ScopeReseed
    case model.ScopePublish:  return checkScope == ScopePublish
    case model.ScopeReseed:   return checkScope == ScopeReseed
    case model.ScopeDownload: return false          // ← download 规则永被跳过
    }
    return true                                     // ← 未知 scope 恒 true（F-02）
}

// internal/compliance/checker.go:100-121 —— getFilteredRules 按 scope 过滤，download 恒被 continue
```

- **测试层承认 download 规则是合法用户配置**：`internal/compliance/rules_test.go:98-118`（`TestSyncComplianceRulesToDB_UserRulesNotOverwritten`）预插 `Scope: "download"` 的 user 规则，并断言内置规则同步后该值**不被覆盖**。即系统的数据层与测试层明确预期「用户可配置 download 规则且应保留」，但检查层从不消费它——这是写入—检查不对称的关键佐证。
- **前端实态**：`web/src/api/exclusions.ts:30` 的类型声明含 `download`；`ExclusionList.vue:334-342` 的 `scopeLabel` 含 `download: '仅下载'`（列表可正确显示历史/外部 download 规则）；但**创建表单下拉 `:139-143` 仅四值**（share/all/publish/reseed），UI 不提供新建入口（F-01）。
- **触达路径**：直接 `POST /api/v1/compliance/rules` 带 `scope:'download'` → 校验通过（`:88`）→ 规则入库并在列表显示「仅下载」→ 任何检查入口（`Check`/`CheckWithTitleAndSubtitle`/`CheckWithSite`/`CheckWithTask`/`CheckWithScope`）经 `getFilteredRules` 过滤时 `scopeMatch('download', …)=false` → 规则被跳过 → 标题命中也不拦截 → **无日志、无提示、测试接口也复现不出命中**。
- **离线复现**（包内临时测试 `internal/compliance/zz_repro22_test.go` 与 `internal/api/zz_repro22_test.go`，取证后即删，完整输出见证据文件）：

| 探针 | 真实输出 | 含义 |
|---|---|---|
| ① `scopeMatch` 矩阵（5 ruleScope + 1 未知 × 3 checkScope） | `download \| share=false \| publish=false \| reseed=false`；`no_such_scope` 三场景全 `true` | download 恒不匹配；未知 default 恒放行（F-02） |
| ② 内存 SQLite 写入 `scope='download'` 规则后，七个检查入口逐一调用 | 七行全部 `passed=true reason="" category=""` | download 规则静默失效，确凿 |
| ③ 对照：换 `scope='share'` 规则，同一标题调 `Check` | `passed=false reason="雪月风花测试禁词" category="forbidden_transfer"` | 检查链本身正常，问题只在 scope 过滤 |
| ④ `POST /api/v1/compliance/test` 四种 req.scope（download/publish/reseed/share） | 四行全 `HTTP 200 {"passed":true,...}` | 规则测试接口无法验证 download 规则（`compliance_handler.go:174-184` 只映射 publish/reseed/default share） |

### V-02 · 设计文档内部口径分裂（低危 · 设计一致性）

- **级别**：阅读档 **低危**。不影响当前运行，但使整改方向无法从设计文档单一取值，任一方向的实施者都会与另一处表述冲突。
- **证据一**（`docs/31:63398-63421`，§56 合规体系章节）：

  > `// CheckForDownload 下载层检查（默认无规则 = 不过滤）`
  > `func (c *Checker) CheckForDownload(ctx context.Context, title string) *Result {`
  > `    rules := c.loadRulesByScope(ctx, []ComplianceScope{ScopeDownload, ScopeAll})`
  > `...`
  > `// 下载层（seeding/consumer.go）`
  > `// ❌ 不调用（默认无规则 = 不过滤）`
  > `// 如用户自行配置 scope='download' 规则，则检查`
  > `result := checker.CheckForDownload(ctx, title)  // 默认返回 Pass`

- **证据二**（`docs/31:63698-63702`，同一章节「偏差4」）：

  > `###### 偏差 4：Scope 分层方法暂未实现`
  > `**设计**：Checker 加 CheckForPublish/CheckForReseed/CheckForShare/CheckForDownload 方法，按 scope 过滤规则。`
  > `**现状**：当前所有规则 scope='share'，现有 Check 方法统一检查所有规则，效果等同 CheckForShare。Scope 分层方法推迟到有实际需求时再加（当前无 download-scope 或 publish-only 规则）。model.ComplianceRule.Scope 字段已定义，DB 已支持，代码层未用。`

- **代码实态对照**：全库 `grep` 仅命中 `CheckWithScope`（`checker.go:142` 定义、`compliance_handler.go:184` 唯一调用，且注释标明「规则测试用」）；`CheckForDownload`/`CheckForPublish`/`CheckForReseed`/`CheckForShare`/`loadRulesByScope` 符号 **0 处**。代码现状与偏差4 一致，但与证据一的「如用户自行配置 download 规则，则检查」相反；同时写入侧（V-01）仍按证据一开放 download。
- **影响**：整改若按证据一补齐 download 分层，需先推翻偏差4 的「推迟」结论并找到真实下载层消费者（当前 `seeding/consumer.go` 无合规检查调用，接线属新能力而非修 bug）；若按偏差4 收窄写入侧，则需修订证据一的调用示例。二者必须择一，不可长期两存。

### F-01 · 触发面与未验证边界（诚实边界）

- 前端创建表单无 download 选项（`ExclusionList.vue:139-143`），正常 UI 流程不会新建该规则；API 直接写入、历史数据、外部导入为理论触发路径。
- `internal/db/migration.go:109` 的 `'download'` 经列序核对为 `seeding_client_configs.role` 列（INSERT 列 `..., scope, role, ...`），**与合规 scope 无关**，不作为「DB 已有 download-scope 规则」的证据。
- **真实 DB 是否存有 scope='download' 的合规规则——未验证**（授权范围 L0 只读，不接触真实 DB）；不据此宣称生产事故。若需取证，应由业主在目标环境执行只读查询 `SELECT scope, COUNT(*) FROM compliance_rules GROUP BY scope` 并提供脱敏结果。
- **F-02**：`scopeMatch` default 恒 true（`checker.go:69`）使未知 scope 值被当作 `all` 全场景放行；与 download 恒 false 的不对称一并整改（改为显式拒绝 + 告警，或收敛为同一张 scope 映射表）。

## 3. 与既有篇目的正交性

- 与 **15（规则引擎条件字段语义契约）**：15 管 `rule/evaluator.go` 与 `seeding/rule_evaluator.go` 的条件字段求值键（`downloadUploadRatio` 零上传语义、expr 字段缺失）；本篇管 `internal/compliance` 包合规规则的 scope 分层，不同包、不同符号、不同失败模式。
- 与 **04（API 输入契约与一致性）**：04 管 body 解码、分页 limit、错误码等通用契约；本篇虽涉及 `handleCreate` 白名单，但治理对象是「一个枚举值的写入放行与其消费端缺失」的跨层不对称，非通用解码契约。
- 与 **21（配置热更新事件总线消费链）**：21 管运行时配置变更的通知链；本篇管规则数据的写入—检查静态契约，正交。
- 与 **18（channel 关闭责任）/ 19（缓存键站点维度）**：并发与缓存键域，均无关。

## 4. 整改建议（**已定案：案 B 收窄 v0.0.1700**·三案留档 + 通用锚要求）

> **2026-11-29 终裁（用户）**：不需要 download 护栏——发布层已有系统级/站点级禁转限制·辅种层被 share 全场景默认防线罩住（零取证到 publish/reseed-only 规则）·下载偏好若将来有需求正确归属=RSS 过滤器。**演进定性**：按业务动作分域的五档图景已被 §59.580/593 权利模型+站点黑名单范式取代——download 在新范式里永久无家。整改四刀 v0.0.1700：①handleCreate 白名单去 ScopeDownload ②前端类型/scopeLabel 删 download（零存量取证 243+29：31 条全 share/builtin）③F-02 scopeMatch 未知值显式拒绝+getFilteredRules Warn ④handleTest 对 download 显式 400+docs/31 两处统一。31 条存量零动·辅种/发布/分享检查链零改动·model 枚举/DB 值域保留。三阴性 A/B/C 输出归档 `evidence/compliance-scope-negative-control.txt`。以下三案原文留档。

> 本篇不替用户定整改方向。三案各有前提，裁决点列明如下。

- **案 A · 补齐 download 分层（功能完备向）**：前提=确有下载层合规检查的真实需求。动作：`CheckScope` 增 `ScopeDownload`，`scopeMatch` 改为单一映射表（download 仅匹配 ScopeDownload），新增 `CheckForDownload` 或在下载链接入 `CheckWithScope(..., ScopeDownload)`，前端创建表单补「仅下载」选项，规则测试接口补 download 映射，docs/31 两处统一到 63398 口径并写明下载层消费点。成本最高（涉及新能力接线，非修 bug）。
- **案 B · 收窄写入侧入口（最小诚实向·推荐于「无真实需求」前提）**：前提=接受偏差4 的「推迟到有实际需求」。动作：API CRUD 白名单去掉 `ScopeDownload`，前端类型与 `scopeLabel` 去掉 download（或保留 `scopeLabel` 仅用于兼容显示历史值），docs/31 两处统一到 63702 口径并明确「download 为预留值、当前不支持配置」。成本最小，消除「配了也没用」。
- **案 C · 保留枚举但显式拒绝 + 告警（折中向）**：动作：`handleCreate` 对 `ScopeDownload` 返回 400 并提示「暂不支持仅下载规则」，写入侧类型/标签保留兼容显示，`scopeMatch` default 改为拒绝 + Warn，docs/31 统一到「预留未支持」。适合担心直接调 API 的历史客户端报错不友好时。
- **通用要求（三案均需）**：①设计文档 63398-63421 与 63698-63702 **必须统一**，不得留两处相反结论；②三层锚——scope 映射表锚（download 与未知值的期望行为逐值锁定）、端到端锚（写入 download 规则后按裁决方向断言命中/拒绝）、静态锚（写入白名单、前端类型、测试接口映射三处与裁决一致）；③三阴性逐条实跑（退回旧形态→锚红→恢复→工作区干净）。
- **复审口径**：逐案核对 + 正向验证（`go test ./internal/compliance ./internal/api`、`go vet ./internal/...`、前端 `vue-tsc -b`/`eslint` 若涉及 `web/`）+ 三阴性红 + 独立复现；三处已知基线失败（`cmd/pt-forward [setup failed]`、`frontend [setup failed]`、`cmd/verify-pieces-hash [build failed]`）不得误判为回归。

## 5. 证据边界与未验证项

- **已取证**：scopeMatch 五值矩阵（含 download 恒 false、未知恒 true）；download 规则写入后七入口全 Pass；share 规则对照命中；规则测试接口四场景全 Pass；设计文档两处原文；写入侧 API/前端类型/列表标签/测试层承认 download 合法性；`CheckFor*` 与 `loadRulesByScope` 符号 0 处；`migration.go:109` 的 `'download'` 属 role 列。
- **未验证/推断**：真实 DB 是否存在 scope='download' 规则；是否存在生产用户经 API 配置后规则失效的实际案例；`seeding/consumer.go` 是否未来计划接入合规检查（无证据，不推断）。**均不宣称**。
- **工具版本与基线**：见 `evidence/tool-versions.txt`；本篇复现采集 `go version go1.25.0 linux/amd64`、HEAD `78be47f6`、2026-11-29 22:10 CST。
