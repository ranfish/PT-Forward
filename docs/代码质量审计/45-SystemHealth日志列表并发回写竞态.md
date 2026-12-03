# 45 `SystemHealth` 日志列表并发回写竞态

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `72c2f102`（v0.0.1752），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据；本篇范围仍仅 `fetchLogs`。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=80347805`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`web/src/views/system/SystemHealth.vue=08dfbeacb327c1f0f4032a73f89334f6af82871d457f00b2eae2dea9cf3ec332`。
- **定案过程**：拉新后只读盘点发现 `SystemHealth.vue` 日志 Tab 的 `fetchLogs()` 由日志级别筛选、刷新按钮触发，无请求门闩。精读源码并用 Node22 同构机制复核旧响应晚返回覆盖新状态；证据落盘。
- **审计范围**：`web/src/views/system/SystemHealth.vue:55,65,126-127,178-189`；API `web/src/api/system.ts:listLogs`；设计权威 `docs/31 §59.614`。
- **审计方法**：只读源码精读 + 设计文档对照 + 本地 Node22 同构机制复核。未改生产源码、未做真实浏览器并发取证、未宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0/I1（本地离线复核）。

## 1. 背景与诚实边界

`SystemHealth.vue` 包含健康状态和日志两个 Tab。日志列表由 `fetchLogs()` 拉取；本篇只定案 `fetchLogs()` 并发回写，不覆盖 `fetchHealth/fetchInfo/fetchAll`。

诚实边界：

- **机制确凿，生产事故未证实**：源码存在无条件回写；Node22 同构复核证实旧响应晚返回覆盖新日志列表。未取证真实用户投诉或错误展示事故。
- **影响限于前端展示一致性**：错日志级别结果、loading 提前归位、陈旧错误提示；不写后端、不改日志数据，刷新可恢复。
- **真实浏览器取证未做**：本次为源码精读+同构机制复核。

## 2. 发现

### V-01 · `fetchLogs` 并发回写无门闩，旧响应可覆盖新日志筛选结果（低—中危 · 前端展示一致性）

- **级别**：阅读档 **低—中危**。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:L/A:N`。
- **CVSS 计算**：`C:N/I:L/A:N` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:L/PR:L/UI:R/S:U` → `Exploitability=8.22*0.85*0.62*0.62=2.07`。`Base=Roundup(1.41+2.07)=3.5`。
- **证据一（静态·确凿）**：
  - `:55` 日志级别筛选 `@change="fetchLogs"`；`:65` 刷新按钮 `@click="fetchLogs"`。
  - `:178-189` `fetchLogs()` 无 `requestSeq/generation/AbortController`。
  - `:179` `logsLoading.value = true`。
  - `:181-184` await 后无条件回写 `logEntries.value`。
  - `:185-187` `catch` 无条件 `message.error((e as Error).message)`。
  - `:188` `finally` 无条件 `logsLoading.value = false`。
- **证据二（机制复核）**：Node22 同构脚本复现：新请求先返回 `new`；旧请求晚返回覆盖为 `old`。证据见 `evidence/system-health-logs-race-repro.txt`。
- **影响**：管理员快速切换日志级别或连续刷新时，日志列表可能回跳到旧筛选结果；loading 可提前归位；陈旧失败可误提示。刷新可恢复。
- **修复方向**：见 §4 刀1。

## 3. 正交性与设计权威

- **与 29/38/40/41/42/43/44 正交**：同为 `docs/31 §59.614` 漏接，不同页面与状态面。
- **设计权威**：适用 `docs/31 §59.614`。本篇为实现漏接，不新增 docs/31 正文。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜请求序号门闩（根修）

**目标文件**：`web/src/views/system/SystemHealth.vue`

**必须满足**：

1. setup 顶层增加 `let logsRequestSeq = 0`。
2. `fetchLogs()` 入口 `const seq = ++logsRequestSeq`，并设置 `logsLoading.value = true`。
3. `await systemApi.listLogs(...)` 成功后，仅 `seq === logsRequestSeq` 才回写 `logEntries.value`。
4. `catch` 仅 `seq === logsRequestSeq` 才 `message.error(...)`。
5. `finally` 仅 `seq === logsRequestSeq` 才 `logsLoading.value = false`。
6. 不改 API 契约、筛选字段、清空日志行为、健康信息加载。

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`fetchLogs` 存在请求序号自增与最新请求判断。
- S2：`logEntries.value` 回写受门闩保护。
- S3：`catch message.error` 与 `finally logsLoading=false` 受门闩保护。

**行为锚**：

- B1：旧筛选慢、新筛选快，最终显示新日志结果。
- B2：旧请求先 settle 不提前清 loading。
- B3：旧请求失败晚于新请求成功，不弹出陈旧错误、不污染新状态。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（删序号自增/固定 seq）**：B1/S1 翻红。
- **B（删回写门闩）**：B1/S2 翻红。
- **C（回退 catch/finally 门闩）**：B2/B3/S3 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：`fetchLogs` 受保护；`logEntries/logsLoading/message.error` 门闩到位；不误改健康信息 fetch。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/system-health-logs-race-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方定案记录：`evidence/system-health-logs-race-repro.txt`
- 生产目标文件基线 SHA256：`web/src/views/system/SystemHealth.vue=08dfbeacb327c1f0f4032a73f89334f6af82871d457f00b2eae2dea9cf3ec332`
- 设计权威：`docs/31-模块设计决策记录.md` §59.614
- 正交参考：审计 29（usePagination）、审计 38/40/41/42/43/44（同型页面漏接）


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/system-health-logs-race-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
