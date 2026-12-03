# 40 `AuditLogList` 筛选分页并发回写竞态

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `1f5ac862`（v0.0.1747），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=78be6cd6`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`web/src/views/system/AuditLogList.vue=cdfcdd10608774f0ba13ab4dd0686336852e5057e71827e517c8596e79373e55`。
- **定案过程**：拉新后做轻量只读盘点，发现 `AuditLogList.vue` 多入口触发 `fetchLogs()` 且无请求门闩。精读源码确认筛选/分页/刷新/onMounted 并发入口、await 后无条件回写 `logs/pagination.total`、catch/finally 无条件副作用。审计方用 Node22 同构机制复核旧请求晚返回覆盖新筛选结果；证据落盘。
- **审计范围**：`web/src/views/system/AuditLogList.vue:6-14,25,63-127`；API `web/src/api/system.ts`（`listAuditLogs` 调用契约不变）；设计权威 `docs/31 §59.614`。
- **审计方法**：只读源码精读 + 设计文档对照 + 本地 Node22 同构机制复核。未改生产源码、未做真实浏览器并发取证、未宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0/I1（本地离线复核）。

## 1. 背景与诚实边界

`AuditLogList.vue` 是系统审计日志列表页，自维护 `logs/loading/moduleFilter/actionFilter/startDate/endDate/pagination`。筛选、日期、刷新、表格分页和初次挂载都直接调用 `fetchLogs()`。页面未复用 `usePagination`，也未实现请求序号门闩。

诚实边界：

- **机制确凿，生产事故未证实**：源码存在无条件回写；审计方 Node22 同构复核证实旧响应晚返回覆盖新筛选状态。未取证真实用户投诉或错误审计展示事故。
- **影响限于前端展示一致性**：错筛选日志、错 total、loading 提前归位、陈旧错误提示；不写后端、不改审计数据，刷新可恢复。
- **真实浏览器取证未做**：本次为源码精读+同构机制复核；实施复审可补浏览器/Playwright 延迟编排证据。

## 2. 发现

### V-01 · `fetchLogs` 并发回写无门闩，旧响应可覆盖新筛选/新页（低—中危 · 前端展示一致性）

- **级别**：阅读档 **低—中危**。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:L/A:N`。
- **CVSS 计算**：`C:N/I:L/A:N` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:L/PR:L/UI:R/S:U` → `Exploitability=8.22*0.85*0.62*0.62=2.07`。`Base=Roundup(1.41+2.07)=3.5`。
- **证据一（静态·确凿）**：
  - `:6,9,12,13` 模块/动作/开始/结束筛选 `@change="fetchLogs"`；`:14` 刷新按钮 `@click="fetchLogs"`；`:100-104` 分页 `handleTableChange` 写入分页后调用 `fetchLogs()`；`:127` `onMounted(fetchLogs)`。
  - `:105-124` `fetchLogs()` 无 `requestSeq/generation/AbortController`。
  - `:106` `loading.value = true`。
  - `:116-119` await 后无条件回写 `logs.value` 与 `pagination.total`。
  - `:120-122` `catch` 无条件 `message.error((e as Error).message)`。
  - `:123` `finally` 无条件 `loading.value = false`。
- **证据二（机制复核）**：Node22 同构脚本复现：新筛选（site）先返回 `logs=[site],total=1`；旧筛选（auth）晚返回后覆盖为 `logs=[auth],total=100`，`loading=false`。证据见 `evidence/audit-log-list-race-repro.txt`。
- **影响**：管理员快速切换筛选/日期/页码时，审计日志表可能短暂或最终回跳到旧请求结果；total 可能错；loading 可提前归位；陈旧失败可误提示。刷新可恢复。审计日志属于管理面观察数据，错显可能误导排查，但不修改后端审计记录。
- **修复方向**：见 §4 刀1。

## 3. 正交性与设计权威

- **与 29/38 正交**：29 修 `usePagination`；38 修 `SeedingHistory`；本篇修 `AuditLogList` 独立页面漏接。
- **与 33/36 正交**：非 timer/卸载钩子问题。
- **设计权威**：适用 `docs/31 §59.614` 前端异步回写并发门闩通用铁律。本篇为实现漏接，不新增 docs/31 正文。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜请求序号门闩（根修）

**目标文件**：`web/src/views/system/AuditLogList.vue`

**必须满足**：

1. setup 顶层增加 `let requestSeq = 0`。
2. `fetchLogs()` 入口 `const seq = ++requestSeq`，并保持 `loading.value = true`。
3. `await systemApi.listAuditLogs(params)` 成功后，仅 `seq === requestSeq` 才回写 `logs.value` 和 `pagination.total`。
4. `catch` 仅 `seq === requestSeq` 才 `message.error(...)`。
5. `finally` 仅 `seq === requestSeq` 才 `loading.value = false`。
6. 不改 API 契约、筛选字段、分页语义、列定义、i18n。AbortController 可选增强，不并入最小修复。

**建议形态**：

```ts
let requestSeq = 0
async function fetchLogs() {
  const seq = ++requestSeq
  loading.value = true
  try {
    const params = { page: pagination.current, size: pagination.pageSize, ... }
    const resp = await systemApi.listAuditLogs(params)
    if (seq !== requestSeq) return
    const body = resp.data.data
    logs.value = (body?.items || []) as unknown as Record<string, unknown>[]
    pagination.total = body?.total || 0
  } catch (e: unknown) {
    if (seq === requestSeq) message.error((e as Error).message)
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}
```

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`fetchLogs` 存在请求序号自增与最新请求判断。
- S2：`logs.value` 与 `pagination.total` 回写受门闩保护。
- S3：`catch message.error` 与 `finally loading=false` 受门闩保护。

**行为锚**：

- B1：旧筛选慢、新筛选快，最终显示新筛选日志与 total。
- B2：旧页慢、新页快，旧页不覆盖新页。
- B3：旧请求先 settle 不提前清 loading；最新请求 settle 后才清 loading。
- B4：旧请求失败晚于新请求成功，不弹出陈旧错误、不污染新状态。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（删序号自增/固定 seq）**：B1/B2/S1 翻红。
- **B（删回写门闩）**：B1/B2/S2 翻红。
- **C（回退 catch/finally 门闩）**：B3/B4/S3 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：四入口+mounted 均走受保护 `fetchLogs`；`logs/pagination.total/message.error/loading` 全受门闩保护。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/audit-log-list-race-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方定案记录：`evidence/audit-log-list-race-repro.txt`
- 生产目标文件基线 SHA256：`web/src/views/system/AuditLogList.vue=cdfcdd10608774f0ba13ab4dd0686336852e5057e71827e517c8596e79373e55`
- 设计权威：`docs/31-模块设计决策记录.md` §59.614
- 正交参考：审计 29（usePagination）、审计 38（SeedingHistory）


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/audit-log-list-race-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
