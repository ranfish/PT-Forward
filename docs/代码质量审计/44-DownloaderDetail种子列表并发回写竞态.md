# 44 `DownloaderDetail` 种子列表并发回写竞态

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `73acb724`（v0.0.1751），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据；本篇范围仍仅 `fetchTorrents`，不宣称同文件其他 fetch 已清零。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=1d0ffd4c`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`web/src/views/downloaders/DownloaderDetail.vue=fa847c1dcf221dab65629882545047a6e2fed1309d9c7fdb772b9873bc44c285`。
- **定案过程**：拉新后只读盘点发现 `DownloaderDetail.vue` 的种子列表 `fetchTorrents()` 有搜索、刷新、Tab 切换、暂停/恢复/删除后刷新等多入口并发触发，await 后无请求门闩直接回写。精读源码并用 Node22 同构机制复核旧响应晚返回覆盖新状态；证据落盘。
- **审计范围**：`web/src/views/downloaders/DownloaderDetail.vue:30,33,41,191,214-216,265-275,304,314,324,416,423`；API `web/src/api/downloaders.ts:getTorrents`；设计权威 `docs/31 §59.614`。
- **审计方法**：只读源码精读 + 设计文档对照 + 本地 Node22 同构机制复核。未改生产源码、未做真实浏览器并发取证、未宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0/I1（本地离线复核）。

## 1. 背景与诚实边界

`DownloaderDetail.vue` 是下载器详情页，包含种子列表、主数据、发布目标三块 Tab。`fetchTorrents()` 负责种子列表；页面还有 `fetchDownloader/fetchMaindata/fetchPublishTargets` 等独立请求链。本篇只定案 `fetchTorrents()` 的并发回写竞态，不将页面其他 fetch 一并批量定性。

诚实边界：

- **机制确凿，生产事故未证实**：源码存在无条件回写；Node22 同构复核证实旧响应晚返回覆盖新种子列表。未取证真实用户投诉或错误展示事故。
- **影响限于前端展示一致性**：错种子列表、loading 提前归位、陈旧错误提示；不写后端、不改下载器状态，刷新可恢复。
- **其他 fetch 未纳入本篇收官范围**：`fetchPublishTargets` 等也有 loading+回写形态，但触发并发面和状态影响需单独精读；本篇只要求修 `fetchTorrents`。

## 2. 发现

### V-01 · `fetchTorrents` 并发回写无门闩，旧响应可覆盖新列表（低—中危 · 前端展示一致性）

- **级别**：阅读档 **低—中危**。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:L/A:N`。
- **CVSS 计算**：`C:N/I:L/A:N` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:L/PR:L/UI:R/S:U` → `Exploitability=8.22*0.85*0.62*0.62=2.07`。`Base=Roundup(1.41+2.07)=3.5`。
- **证据一（静态·确凿）**：
  - `:30` 搜索 `@search="fetchTorrents"`；`:33` 刷新按钮；`:304,314,324` 暂停/恢复/删除成功后调用 `fetchTorrents()`；`:416` Tab 切换到 torrents 且为空时调用；`:423` `onMounted` 调用。
  - `:265-275` `fetchTorrents()` 无 `requestSeq/generation/AbortController`。
  - `:266` `torrentsLoading.value = true`。
  - `:269-270` await 后无条件回写 `torrents.value = body?.items ?? []`。
  - `:271-273` `catch` 无条件 `message.error((e as Error).message)`。
  - `:274` `finally` 无条件 `torrentsLoading.value = false`。
- **证据二（机制复核）**：Node22 同构脚本复现：新请求先返回 `[{hash:'new'}]`；旧请求晚返回覆盖为 `[{hash:'old'}]`。证据见 `evidence/downloader-detail-torrents-race-repro.txt`。
- **影响**：用户搜索、刷新、暂停/恢复/删除后快速操作时，种子列表可能回跳到旧响应；loading 可提前归位；陈旧失败可误提示。刷新可恢复。
- **修复方向**：见 §4 刀1。

## 3. 正交性与设计权威

- **与 29/38/40/41/42/43 正交**：同为 `docs/31 §59.614` 漏接，不同页面和状态面。
- **与 36 正交**：非卸载钩子/定时器问题。
- **设计权威**：适用 `docs/31 §59.614`。本篇为实现漏接，不新增 docs/31 正文。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜请求序号门闩（根修）

**目标文件**：`web/src/views/downloaders/DownloaderDetail.vue`

**必须满足**：

1. setup 顶层增加 `let torrentsRequestSeq = 0`（命名可按局部风格，但语义需清晰，避免与页面其他 fetch 混淆）。
2. `fetchTorrents()` 入口 `const seq = ++torrentsRequestSeq`，并设置 `torrentsLoading.value = true`。
3. `await downloadersApi.getTorrents(id)` 成功后，仅 `seq === torrentsRequestSeq` 才回写 `torrents.value`。
4. `catch` 仅 `seq === torrentsRequestSeq` 才 `message.error(...)`。
5. `finally` 仅 `seq === torrentsRequestSeq` 才 `torrentsLoading.value = false`。
6. 不改 API 契约、搜索过滤、Tab 逻辑、暂停/恢复/删除行为。

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`fetchTorrents` 存在请求序号自增与最新请求判断。
- S2：`torrents.value` 回写受门闩保护。
- S3：`catch message.error` 与 `finally torrentsLoading=false` 受门闩保护。

**行为锚**：

- B1：旧刷新慢、新刷新快，最终显示新种子列表。
- B2：操作后刷新与手动刷新并发，旧响应不覆盖最新列表。
- B3：旧请求先 settle 不提前清 loading。
- B4：旧请求失败晚于新请求成功，不弹出陈旧错误、不污染新状态。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（删序号自增/固定 seq）**：B1/S1 翻红。
- **B（删回写门闩）**：B1/B2/S2 翻红。
- **C（回退 catch/finally 门闩）**：B3/B4/S3 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：`fetchTorrents` 所有调用路径受保护；`torrents/torrentsLoading/message.error` 门闩到位；不误改页面其他 fetch。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/downloader-detail-torrents-race-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方定案记录：`evidence/downloader-detail-torrents-race-repro.txt`
- 生产目标文件基线 SHA256：`web/src/views/downloaders/DownloaderDetail.vue=fa847c1dcf221dab65629882545047a6e2fed1309d9c7fdb772b9873bc44c285`
- 设计权威：`docs/31-模块设计决策记录.md` §59.614
- 正交参考：审计 29（usePagination）、审计 38/40/41/42/43（同型页面漏接）


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/downloader-detail-torrents-race-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
