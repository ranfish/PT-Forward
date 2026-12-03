# 43 `DownloadTaskList` 刷新/筛选/轮询并发回写竞态

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `422c9129`（v0.0.1750），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=a0e78203`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`web/src/views/downloads/DownloadTaskList.vue=10e552f267369734a2efa6df99f9c8be843b7f4f4986c5aaa5ff9400078cfaeb`。
- **定案过程**：拉新后只读盘点发现 `DownloadTaskList.vue` 存在筛选、刷新、分页、操作成功后刷新、定时轮询等多入口并发触发 `fetchData()`，await 后无请求门闩直接回写。精读源码并用 Node22 同构机制复核旧响应晚返回覆盖新状态；证据落盘。
- **审计范围**：`web/src/views/downloads/DownloadTaskList.vue:8,14,21,394-410,416,429,441,451,461,506,624-628`；API `web/src/api/downloads.ts:list`；设计权威 `docs/31 §59.614`。
- **审计方法**：只读源码精读 + 设计文档对照 + 本地 Node22 同构机制复核。未改生产源码、未做真实浏览器并发取证、未宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0/I1（本地离线复核）。

## 1. 背景与诚实边界

`DownloadTaskList.vue` 展示下载任务列表，支持客户端/状态筛选、刷新、分页、批量/单项操作，并有 30 秒定时轮询刷新列表与空间统计。列表拉取由 `fetchData()` 负责，未使用 `usePagination`，也无请求门闩。

诚实边界：

- **机制确凿，生产事故未证实**：源码存在无条件回写；Node22 同构复核证实旧响应晚返回覆盖新列表与 total。未取证真实用户投诉或错误展示事故。
- **影响限于前端展示一致性**：错列表/错 total、loading 可提前归位、轮询旧响应可覆盖最新筛选结果。操作成功后立即刷新通常更快，但网络抖动或服务端慢时仍可能回跳。刷新/重新筛选可恢复。
- **`catch` 吞错的现实**：当前 `fetchData()` 在 `catch` 中不报错，仅 finally 清 loading；门闩应至少覆盖回写与 loading，错误提示保持“无提示吞掉”语义（不新增报错），避免把门闩改成行为变更。
- **与 36 正交**：本文件曾做过卸载时清理 `refreshTimer` 的修复（审计 36 相关），本篇是请求回写竞态，与 timer 清理正交。

## 2. 发现

### V-01 · `fetchData` 并发回写无门闩，旧响应可覆盖新筛选/新页/新结果（低—中危 · 前端展示一致性）

- **级别**：阅读档 **低—中危**。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:L/A:N`。
- **CVSS 计算**：`C:N/I:L/A:N` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:L/PR:L/UI:R/S:U` → `Exploitability=8.22*0.85*0.62*0.62=2.07`。`Base=Roundup(1.41+2.07)=3.5`。
- **证据一（静态·确凿）**：
  - `:8,14` 筛选 `@change="fetchData"`；`:21` 刷新；`:416` 分页 `onPageChange` 后调用 `fetchData()`；`:429,441,451,461,506` 多处操作成功后调用 `fetchData()`；`:624` `onMounted` 初次拉取；`:625-628` 30s `setInterval` 轮询 `fetchData()` 与 `fetchSpaceStats()`。
  - `:394-410` `fetchData()` 无 `requestSeq/generation/AbortController`。
  - `:395` `loading.value = true`。
  - `:396-407` await 后无条件回写 `tasks.value` 与 `total.value`，`catch` 吞掉异常。
  - `:408-410` `finally` 无条件 `loading.value = false`。
- **证据二（机制复核）**：Node22 同构脚本复现：新请求先返回 `tasks=[{id:2}],total=1`；旧请求晚返回后覆盖为 `tasks=[{id:1}],total=100`。证据见 `evidence/download-task-list-race-repro.txt`。
- **影响**：轮询、快速切换筛选、翻页、操作后紧跟轮询时，列表可能短暂/最终回跳到旧数据；loading 可提前归位。`spaceStats` 由 `fetchSpaceStats()` 独立拉取，本篇不要求对其加门闩（除非后续发现同型问题）。
- **修复方向**：见 §4 刀1。

## 3. 正交性与设计权威

- **与 29/38/40/41/42 正交**：同为 `docs/31 §59.614` 漏接，不同页面与状态面。
- **与 36 正交**：36 涉及 timer/unmount 清理，本篇仅处理请求回写竞态；`refreshTimer` 的清理逻辑保持不变。
- **设计权威**：适用 `docs/31 §59.614`。本篇为实现漏接，不新增 docs/31 正文。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜请求序号门闩（根修）

**目标文件**：`web/src/views/downloads/DownloadTaskList.vue`

**必须满足**：

1. setup 顶层增加 `let requestSeq = 0`。
2. `fetchData()` 入口 `const seq = ++requestSeq`，并设置 `loading.value = true`。
3. `await downloadsApi.list(...)` 成功后，仅 `seq === requestSeq` 才回写 `tasks.value` 和 `total.value`。
4. `catch` 当前吞错；若保持吞错，则不引入报错行为，门闩仅保证陈旧失败不改变最新请求对应的回写结果（失败路径不写 tasks/total 已由结构保证，门闩主要保证 finally 行为与避免未来改动引入竞态）。
5. `finally` 仅 `seq === requestSeq` 才 `loading.value = false`。
6. 不改分页/筛选/轮询间隔/API 契约/`fetchSpaceStats` 逻辑。可选增强（AbortController）不并入。

**建议形态**：

```ts
let requestSeq = 0
async function fetchData() {
  const seq = ++requestSeq
  loading.value = true
  try {
    const resp = await downloadsApi.list({ page: page.value, size: size.value, client_id: filterClient.value ?? undefined, status: filterStatus.value || undefined })
    if (seq !== requestSeq) return
    const data = resp.data.data
    tasks.value = data.items || []
    total.value = data.total || 0
  } catch {
    // 保持现有吞错语义
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}
```

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`fetchData` 存在请求序号自增与最新请求判断。
- S2：`tasks.value` 与 `total.value` 回写受门闩保护。
- S3：`finally loading=false` 受门闩保护（保持现有无提示吞错语义）。

**行为锚**：

- B1：旧筛选慢、新筛选快，最终显示新筛选结果。
- B2：旧页慢、新页快，旧页不覆盖新页。
- B3：轮询旧响应晚于手动刷新新响应时，不覆盖新列表。
- B4：旧请求先 settle 不提前清 loading（或不影响最新请求的 loading 状态）。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（删序号自增/固定 seq）**：B1/B2/B3/S1 翻红。
- **B（删回写门闩）**：B1/B2/B3/S2 翻红。
- **C（回退 finally 门闩）**：B4/S3 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：`fetchData` 所有调用路径均走受保护逻辑；`tasks/total/loading` 门闩到位；不改 `fetchSpaceStats`、`refreshTimer` 清理。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/download-task-list-race-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方定案记录：`evidence/download-task-list-race-repro.txt`
- 生产目标文件基线 SHA256：`web/src/views/downloads/DownloadTaskList.vue=10e552f267369734a2efa6df99f9c8be843b7f4f4986c5aaa5ff9400078cfaeb`
- 设计权威：`docs/31-模块设计决策记录.md` §59.614
- 正交参考：审计 29（usePagination）、审计 36（unmount timer 清理）、审计 38/40/41/42（同型页面漏接）


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/download-task-list-race-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
