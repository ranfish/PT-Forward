# 41 `TorrentEventList` 筛选刷新并发回写竞态

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `4b3219f7`（v0.0.1748），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=3b8090de`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`web/src/views/events/TorrentEventList.vue=882384f9ac6569950559aeca44895877e8a6df17d7e884920751cc3a374c9e0a`。
- **定案过程**：拉新后做轻量只读盘点，确认 `TorrentEventList.vue` 存在筛选/刷新/清理后刷新/onMounted 多入口触发 `fetchEvents()`，await 后无请求门闩直接回写。精读源码并用 Node22 同构机制复核旧响应晚返回覆盖新状态；证据落盘。
- **审计范围**：`web/src/views/events/TorrentEventList.vue:6-14,75-106`；API `web/src/api/torrent-events.ts:list`；设计权威 `docs/31 §59.614`。
- **审计方法**：只读源码精读 + 设计文档对照 + 本地 Node22 同构机制复核。未改生产源码、未做真实浏览器并发取证、未宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0/I1（本地离线复核）。

## 1. 背景与诚实边界

`TorrentEventList.vue` 展示种子事件列表，支持站点筛选、刷新和清理旧事件。页面自维护 `events/loading/siteFilter/siteNames`，未复用 `usePagination`，无请求门闩。

诚实边界：

- **机制确凿，生产事故未证实**：源码存在无条件回写；Node22 同构复核证实旧响应晚返回覆盖新筛选结果。未取证真实用户投诉或错误展示事故。
- **影响限于前端展示一致性**：错筛选事件、loading 提前归位、陈旧错误提示；不写后端、不改事件数据，刷新可恢复。
- **siteNames 污染面有限**：`siteNames` 仅在首次为空时从响应填充（`:86-90`），旧请求不会持续覆盖已有站点选项；本篇主要风险是 `events/loading/message.error`。
- **真实浏览器取证未做**：本次为源码精读+同构机制复核。

## 2. 发现

### V-01 · `fetchEvents` 并发回写无门闩，旧响应可覆盖新筛选/刷新结果（低—中危 · 前端展示一致性）

- **级别**：阅读档 **低—中危**。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:L/A:N`。
- **CVSS 计算**：`C:N/I:L/A:N` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:L/PR:L/UI:R/S:U` → `Exploitability=8.22*0.85*0.62*0.62=2.07`。`Base=Roundup(1.41+2.07)=3.5`。
- **证据一（静态·确凿）**：
  - `:6` 站点筛选 `@change="fetchEvents"`；`:9` 刷新按钮 `@click="fetchEvents"`；`:100` 清理成功后调用 `fetchEvents()`；`:106` `onMounted(fetchEvents)`。
  - `:75-93` `fetchEvents()` 无 `requestSeq/generation/AbortController`。
  - `:76` `loading.value = true`。
  - `:82-84` await 后无条件回写 `events.value`。
  - `:90-92` `catch` 无条件 `message.error((e as Error).message)`。
  - `:92` `finally` 无条件 `loading.value = false`。
- **证据二（机制复核）**：Node22 同构脚本复现：新筛选（B）先返回后显示 B；旧筛选（A）晚返回覆盖为 A。证据见 `evidence/torrent-event-list-race-repro.txt`。
- **影响**：用户快速切换站点筛选或连续刷新时，事件列表可能回跳到旧请求结果；loading 可提前归位；陈旧失败可误提示。刷新可恢复。
- **修复方向**：见 §4 刀1。

## 3. 正交性与设计权威

- **与 29/38/40 正交**：同为 `docs/31 §59.614` 漏接，但页面和回写字段不同；不是已修复 composable 回退。
- **与 33/36 正交**：非 timer/卸载钩子问题。
- **设计权威**：适用 `docs/31 §59.614`。本篇为实现漏接，不新增 docs/31 正文。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜请求序号门闩（根修）

**目标文件**：`web/src/views/events/TorrentEventList.vue`

**必须满足**：

1. setup 顶层增加 `let requestSeq = 0`。
2. `fetchEvents()` 入口 `const seq = ++requestSeq`，并设置 `loading.value = true`。
3. `await torrentEventsApi.list(params)` 成功后，仅 `seq === requestSeq` 才回写 `events.value`；`siteNames` 首次填充也应受同一门闩保护，避免极端并发下旧响应填充错误首屏选项。
4. `catch` 仅 `seq === requestSeq` 才 `message.error(...)`。
5. `finally` 仅 `seq === requestSeq` 才 `loading.value = false`。
6. 不改 API 契约、筛选字段、列定义、清理动作语义。

**建议形态**：

```ts
let requestSeq = 0
async function fetchEvents() {
  const seq = ++requestSeq
  loading.value = true
  try {
    const params: Record<string, unknown> = {}
    if (siteFilter.value) params.site = siteFilter.value
    const resp = await torrentEventsApi.list(params)
    if (seq !== requestSeq) return
    const body = resp.data.data
    events.value = (body?.items || []) as Record<string, unknown>[]
    if (!siteNames.value.length) {
      const names = new Set<string>()
      events.value.forEach((e: Record<string, unknown>) => { if (e.site_name) names.add(e.site_name as string) })
      siteNames.value = Array.from(names).sort()
    }
  } catch (e: unknown) {
    if (seq === requestSeq) message.error((e as Error).message)
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}
```

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`fetchEvents` 存在请求序号自增与最新请求判断。
- S2：`events.value` 回写受门闩保护；`siteNames` 首次填充受同一保护。
- S3：`catch message.error` 与 `finally loading=false` 受门闩保护。

**行为锚**：

- B1：旧筛选慢、新筛选快，最终显示新筛选事件。
- B2：旧请求先 settle 不提前清 loading。
- B3：旧请求失败晚于新请求成功，不弹出陈旧错误、不污染新状态。
- B4：清理后刷新与手动刷新并发时，仅最新响应生效。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（删序号自增/固定 seq）**：B1/S1 翻红。
- **B（删回写门闩）**：B1/S2 翻红。
- **C（回退 catch/finally 门闩）**：B2/B3/S3 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：筛选/刷新/清理后刷新/onMounted 均走受保护 `fetchEvents`；`events/siteNames/message.error/loading` 全受门闩保护。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/torrent-event-list-race-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方定案记录：`evidence/torrent-event-list-race-repro.txt`
- 生产目标文件基线 SHA256：`web/src/views/events/TorrentEventList.vue=882384f9ac6569950559aeca44895877e8a6df17d7e884920751cc3a374c9e0a`
- 设计权威：`docs/31-模块设计决策记录.md` §59.614
- 正交参考：审计 29（usePagination）、审计 38（SeedingHistory）、审计 40（AuditLogList）


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/torrent-event-list-race-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
