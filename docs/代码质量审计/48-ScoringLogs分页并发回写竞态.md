# 48 `ScoringLogs` 分页并发回写竞态

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `d39d32bd`（v0.0.1755），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=546ed31d`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`web/src/views/seeding/ScoringLogs.vue=63cd3ce38cc55c4c2e927c4b78e4b6cd15cd303c02b520dc4237a94217ecadc5`。
- **定案过程**：拉新后静态盘点 §59.614 漏接存量，发现 `ScoringLogs.vue` 分页 `@change` 与 `onMounted` 共用 `fetchData()`，await 后无请求门闩。精读源码 + Node22 同构机制复核旧响应覆盖新页数据，证据落盘。
- **审计范围**：`web/src/views/seeding/ScoringLogs.vue:18,60-76`；API `web/src/api/seeding.ts:listScoringLogs`；设计权威 `docs/31 §59.614`。
- **审计方法**：只读源码精读 + 设计文档对照 + 本地 Node22 同构机制复核。未改生产源码、未做真实浏览器并发取证、未宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0/I1（本地离线复核）。

## 1. 背景与诚实边界

`ScoringLogs.vue` 展示评分日志：分页器 `@change` 更新 `page/pageSize` 后触发 `fetchData()`；`onMounted` 首次加载也调用同一函数。`fetchData()` 负责拉取列表和总数并回写 `logs/total`。

诚实边界：

- **机制确凿，生产事故未证实**：源码存在无条件回写；Node22 同构复核证实旧响应晚返回覆盖新页数据。未取证真实用户投诉或错误展示事故。
- **影响限于前端展示一致性**：日志列表回跳、总数错误、loading 提前归位、陈旧错误提示；只读展示，刷新可恢复。
- **与既有定案正交**：与 38/40-46 同为 §59.614 漏接，不同页面/状态链，非重复。

## 2. 发现

### V-01 · `fetchData` 并发回写无门闩，旧响应可覆盖新页日志（低—中危 · 前端展示一致性）

- **级别**：阅读档 **低—中危**。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:L/A:N`。
- **CVSS 计算**：`C:N/I:L/A:N` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:L/PR:L/UI:R/S:U` → `Exploitability=8.22*0.85*0.62*0.62=2.07`。`Base=Roundup(1.41+2.07)=3.5`。
- **证据一（静态·确凿）**：
  - `:18` 分页 `@change` 更新 `page/pageSize` 后调用 `fetchData()`；`:76` `onMounted(fetchData)`。
  - `:60-76` `fetchData()` 无 `requestSeq/generation/AbortController`。
  - `:61` `loading.value = true`。
  - `:66-67` await 后无条件回写 `logs.value/total.value`。
  - `:69-70` catch 无条件 `message.error('加载评分日志失败')`。
  - `:71-73` finally 无条件 `loading.value = false`。
- **证据二（机制复核）**：Node22 同构脚本复现：新请求先返回 id=2/total=50；旧请求晚返回覆盖为 id=1/total=10。证据见 `evidence/scoring-logs-race-repro.txt`。
- **影响**：快速翻页时旧页响应覆盖新页日志和总数；loading 可提前归位；陈旧失败可误提示。刷新可恢复。
- **修复方向**：见 §4 刀1。

## 3. 正交性与设计权威

- **与 38/40-46 正交**：同为 `docs/31 §59.614` 漏接，不同页面/状态链。
- **与 47 正交**：47 是后端 rows 错误处理；本篇是前端分页并发回写。
- **设计权威**：适用 `docs/31 §59.614`。本篇为实现漏接，不新增 docs/31 正文。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜请求序号门闩（根修）

**目标文件**：`web/src/views/seeding/ScoringLogs.vue`

**必须满足**：

1. setup 顶层增加 `let scoringLogsRequestSeq = 0`。
2. `fetchData()` 入口 `const seq = ++scoringLogsRequestSeq`，并设置 `loading.value = true`。
3. `await seedingApi.listScoringLogs(...)` 成功后，仅 `seq === scoringLogsRequestSeq` 才回写 `logs.value` 与 `total.value`。
4. catch 仅 `seq === scoringLogsRequestSeq` 才 `message.error('加载评分日志失败')`。
5. finally 仅 `seq === scoringLogsRequestSeq` 才 `loading.value = false`。
6. 不改 API 契约、分页参数语义与表格展示。

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`fetchData` 存在请求序号自增与最新请求判断。
- S2：`logs.value/total.value` 回写受门闩保护。
- S3：`catch message.error` 与 `finally loading=false` 受门闩保护。

**行为锚**：

- B1：旧页慢、新页快，最终显示新页日志与总数。
- B2：快速连续翻页，旧响应不覆盖最新页。
- B3：旧请求先 settle 不提前清 loading。
- B4：旧请求失败晚于新请求成功，不弹出陈旧错误、不污染新状态。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（删序号自增/固定 seq）**：B1/S1 翻红。
- **B（删回写门闩）**：B1/B2/S2 翻红。
- **C（回退 catch/finally 门闩）**：B3/B4/S3 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：请求序号门闩覆盖回写/catch/finally；不破坏分页参数与表格展示。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/scoring-logs-race-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方定案记录：`evidence/scoring-logs-race-repro.txt`
- 生产目标文件基线 SHA256：`web/src/views/seeding/ScoringLogs.vue=63cd3ce38cc55c4c2e927c4b78e4b6cd15cd303c02b520dc4237a94217ecadc5`
- 设计权威：`docs/31-模块设计决策记录.md` §59.614
- 正交参考：审计 38/40/41/42/43/44/45/46（同型页面漏接）、47（后端 rows 错误处理）


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/scoring-logs-race-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
