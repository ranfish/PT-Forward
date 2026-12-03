# 42 `SchedulerTaskList` 刷新/操作后刷新并发回写竞态

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `2bc7992b`（v0.0.1749），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=fff05a92`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`web/src/views/scheduler/SchedulerTaskList.vue=44ea930540ded9fef95bb53db251b67cfe8f0257c34537656f6002b81582ea21`。
- **定案过程**：拉新后只读盘点发现 `SchedulerTaskList.vue` 刷新与多个操作成功后都会触发 `fetchTasks()`，无请求门闩。精读源码确认并发入口与无条件回写；审计方用 Node22 同构机制复核旧响应晚返回覆盖新状态；证据落盘。
- **审计范围**：`web/src/views/scheduler/SchedulerTaskList.vue:4,160-257`；API `web/src/api/scheduler.ts:list`；设计权威 `docs/31 §59.614`。
- **审计方法**：只读源码精读 + 设计文档对照 + 本地 Node22 同构机制复核。未改生产源码、未做真实浏览器并发取证、未宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0/I1（本地离线复核）。

## 1. 背景与诚实边界

`SchedulerTaskList.vue` 展示调度任务列表，支持刷新、触发、暂停、恢复、改期、查看详情。列表数据由 `fetchTasks()` 拉取；`viewDetail()` 使用独立的 `detailLoading/detailData`，不写列表。

诚实边界：

- **机制确凿，生产事故未证实**：源码存在无条件回写；Node22 同构复核证实旧响应晚返回覆盖新任务列表。未取证真实用户投诉或错误展示事故。
- **影响限于前端展示一致性**：任务 paused/schedule/last_run/stats 等列表状态可能回跳到旧响应；loading 可提前归位；陈旧失败可误提示。刷新可恢复，不改后端调度状态。
- **与 37 正交**：审计 37 是后端 `TaskRegistry` 锁分裂/data race；本篇是前端列表请求回写竞态，两者可独立存在。
- **真实浏览器取证未做**：本次为源码精读+同构机制复核。

## 2. 发现

### V-01 · `fetchTasks` 并发回写无门闩，旧响应可覆盖新任务状态（低—中危 · 前端展示一致性）

- **级别**：阅读档 **低—中危**。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:L/A:N`。
- **CVSS 计算**：`C:N/I:L/A:N` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:L/PR:L/UI:R/S:U` → `Exploitability=8.22*0.85*0.62*0.62=2.07`。`Base=Roundup(1.41+2.07)=3.5`。
- **证据一（静态·确凿）**：
  - `:4` 刷新按钮 `@click="fetchTasks"`；`:257` `onMounted(fetchTasks)`；`:174,184,194,252` 操作成功后 `await fetchTasks()`。
  - `:160-170` `fetchTasks()` 无 `requestSeq/generation/AbortController`。
  - `:161` `loading.value = true`。
  - `:164` await 后无条件回写 `tasks.value = resp.data?.data?.items || []`。
  - `:166` `catch` 无条件 `message.error(t('scheduler.fetchTaskListFailed'))`。
  - `:168` `finally` 无条件 `loading.value = false`。
- **证据二（机制复核）**：Node22 同构脚本复现：新请求先返回显示 `new`；旧请求晚返回覆盖为 `old`。证据见 `evidence/scheduler-task-list-race-repro.txt`。
- **影响**：管理员快速刷新或连续操作任务时，列表可能回跳到旧状态（如刚暂停的任务又显示运行中、刚改期的 cron 回跳），loading 可提前归位，陈旧失败可误提示。刷新可恢复。
- **修复方向**：见 §4 刀1。

## 3. 正交性与设计权威

- **与 37 正交**：37 修后端 TaskRegistry 锁域/快照；本篇修前端列表回写。即使 37 落地，前端仍需门闩。
- **与 29/38/40/41 正交**：同为 §59.614 漏接，不同页面和状态面。
- **设计权威**：适用 `docs/31 §59.614` 前端异步回写并发门闩通用铁律。本篇为实现漏接，不新增 docs/31 正文。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜请求序号门闩（根修）

**目标文件**：`web/src/views/scheduler/SchedulerTaskList.vue`

**必须满足**：

1. setup 顶层增加 `let requestSeq = 0`。
2. `fetchTasks()` 入口 `const seq = ++requestSeq`，并设置 `loading.value = true`。
3. `await schedulerApi.list()` 成功后，仅 `seq === requestSeq` 才回写 `tasks.value`。
4. `catch` 仅 `seq === requestSeq` 才 `message.error(...)`。
5. `finally` 仅 `seq === requestSeq` 才 `loading.value = false`。
6. 不改任务操作逻辑、API 契约、列定义、`viewDetail` 独立详情加载语义。

**建议形态**：

```ts
let requestSeq = 0
async function fetchTasks() {
  const seq = ++requestSeq
  loading.value = true
  try {
    const resp = await schedulerApi.list()
    if (seq !== requestSeq) return
    tasks.value = resp.data?.data?.items || []
  } catch {
    if (seq === requestSeq) message.error(t('scheduler.fetchTaskListFailed'))
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}
```

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`fetchTasks` 存在请求序号自增与最新请求判断。
- S2：`tasks.value` 回写受门闩保护。
- S3：`catch message.error` 与 `finally loading=false` 受门闩保护。

**行为锚**：

- B1：旧刷新慢、新刷新快，最终显示新任务列表。
- B2：操作后刷新与手动刷新并发，旧响应不覆盖最新列表。
- B3：旧请求先 settle 不提前清 loading。
- B4：旧请求失败晚于新请求成功，不弹出陈旧错误、不污染新状态。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（删序号自增/固定 seq）**：B1/S1 翻红。
- **B（删回写门闩）**：B1/B2/S2 翻红。
- **C（回退 catch/finally 门闩）**：B3/B4/S3 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：刷新/onMounted/操作后刷新均走受保护 `fetchTasks`；`tasks/message.error/loading` 全受门闩保护；`viewDetail` 不被误改。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/scheduler-task-list-race-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方定案记录：`evidence/scheduler-task-list-race-repro.txt`
- 生产目标文件基线 SHA256：`web/src/views/scheduler/SchedulerTaskList.vue=44ea930540ded9fef95bb53db251b67cfe8f0257c34537656f6002b81582ea21`
- 设计权威：`docs/31-模块设计决策记录.md` §59.614
- 正交参考：审计 29（usePagination）、审计 37（TaskRegistry 锁分裂）、审计 38/40/41（同型页面漏接）


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/scheduler-task-list-race-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
