# 46 `DownloaderDetail` 发布目标并发回写竞态

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `31da617b`（v0.0.1753），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据；本篇范围仍仅 `fetchPublishTargets`，与 44 `fetchTorrents` 正交。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=1e50f742`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`web/src/views/downloaders/DownloaderDetail.vue=fa847c1dcf221dab65629882545047a6e2fed1309d9c7fdb772b9873bc44c285`。
- **定案过程**：拉新后复核 `DownloaderDetail.vue` 发现 44 已覆盖 `fetchTorrents()`，但同文件 `fetchPublishTargets()` 仍有 Tab 切换/增改删启停后刷新等并发入口，await 后无请求门闩。精读源码并用 Node22 同构机制复核旧响应晚返回覆盖新状态；证据落盘。
- **审计范围**：`web/src/views/downloaders/DownloaderDetail.vue:287-300,387,399,409,418`；API `web/src/api/downloaders.ts:listPublishTargets`；设计权威 `docs/31 §59.614`。
- **审计方法**：只读源码精读 + 设计文档对照 + 本地 Node22 同构机制复核。未改生产源码、未做真实浏览器并发取证、未宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0/I1（本地离线复核）。

## 1. 背景与诚实边界

`DownloaderDetail.vue` 发布目标 Tab 由 `fetchPublishTargets()` 拉取并过滤当前 `client_uid`。该函数与 44 已定案的 `fetchTorrents()` 是独立状态链：不同 loading、不同数据、不同触发入口。本篇只定案 `fetchPublishTargets()`。

诚实边界：

- **机制确凿，生产事故未证实**：源码存在无条件回写；Node22 同构复核证实旧响应晚返回覆盖新发布目标列表。未取证真实用户投诉或错误展示事故。
- **影响限于前端展示一致性**：发布目标列表回跳、loading 提前归位、陈旧错误提示；不写后端配置，刷新可恢复。
- **与 44 同文件但非重复**：44 只覆盖 `fetchTorrents`。本篇覆盖 `fetchPublishTargets`，不得在 44 收官时宣称整页已清零。

## 2. 发现

### V-01 · `fetchPublishTargets` 并发回写无门闩，旧响应可覆盖新发布目标列表（低—中危 · 前端展示一致性）

- **级别**：阅读档 **低—中危**。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:L/A:N`。
- **CVSS 计算**：`C:N/I:L/A:N` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:L/PR:L/UI:R/S:U` → `Exploitability=8.22*0.85*0.62*0.62=2.07`。`Base=Roundup(1.41+2.07)=3.5`。
- **证据一（静态·确凿）**：
  - `:418` Tab 切到 `publish-targets` 触发；`:387` 新增/编辑提交成功后；`:399` 删除成功后；`:409` 启停切换成功后。
  - `:287-300` `fetchPublishTargets()` 无 `requestSeq/generation/AbortController`。
  - `:288` `targetsLoading.value = true`。
  - `:291-293` await 后无条件过滤并回写 `publishTargets.value`。
  - `:294-296` `catch` 无条件 `message.error((e as Error).message)`。
  - `:297-299` `finally` 无条件 `targetsLoading.value = false`。
- **证据二（机制复核）**：Node22 同构脚本复现：新请求先返回 id=2；旧请求晚返回覆盖为 id=1。证据见 `evidence/downloader-detail-publish-targets-race-repro.txt`。
- **影响**：管理员快速编辑/启停/切 Tab 时，发布目标列表可能回跳到旧状态；loading 可提前归位；陈旧失败可误提示。刷新可恢复。
- **修复方向**：见 §4 刀1。

## 3. 正交性与设计权威

- **与 44 正交**：44 修 `fetchTorrents`，本篇修 `fetchPublishTargets`；同文件不同状态链。
- **与 29/38/40/41/42/43/45 正交**：同为 `docs/31 §59.614` 漏接，不同页面/函数。
- **设计权威**：适用 `docs/31 §59.614`。本篇为实现漏接，不新增 docs/31 正文。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜请求序号门闩（根修）

**目标文件**：`web/src/views/downloaders/DownloaderDetail.vue`

**必须满足**：

1. setup 顶层增加 `let publishTargetsRequestSeq = 0`。
2. `fetchPublishTargets()` 入口 `const seq = ++publishTargetsRequestSeq`，并设置 `targetsLoading.value = true`。
3. `await downloadersApi.listPublishTargets()` 成功后，仅 `seq === publishTargetsRequestSeq` 才过滤并回写 `publishTargets.value`。
4. `catch` 仅 `seq === publishTargetsRequestSeq` 才 `message.error(...)`。
5. `finally` 仅 `seq === publishTargetsRequestSeq` 才 `targetsLoading.value = false`。
6. 不改 API 契约、过滤条件（`client_uid === id`）、增改删启停行为、`fetchTorrents` 已有门闩语义。

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`fetchPublishTargets` 存在请求序号自增与最新请求判断。
- S2：`publishTargets.value` 回写受门闩保护。
- S3：`catch message.error` 与 `finally targetsLoading=false` 受门闩保护。

**行为锚**：

- B1：旧刷新慢、新刷新快，最终显示新发布目标列表。
- B2：增改删启停后刷新与 Tab 切换并发，旧响应不覆盖最新列表。
- B3：旧请求先 settle 不提前清 loading。
- B4：旧请求失败晚于新请求成功，不弹出陈旧错误、不污染新状态。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（删序号自增/固定 seq）**：B1/S1 翻红。
- **B（删回写门闩）**：B1/B2/S2 翻红。
- **C（回退 catch/finally 门闩）**：B3/B4/S3 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：`fetchPublishTargets` 受保护；不破坏 44 已修的 `fetchTorrents`；不误改其他 fetch。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/downloader-detail-publish-targets-race-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方定案记录：`evidence/downloader-detail-publish-targets-race-repro.txt`
- 生产目标文件基线 SHA256：`web/src/views/downloaders/DownloaderDetail.vue=fa847c1dcf221dab65629882545047a6e2fed1309d9c7fdb772b9873bc44c285`
- 设计权威：`docs/31-模块设计决策记录.md` §59.614
- 正交参考：审计 44（同文件 fetchTorrents）、审计 29/38/40/41/42/43/45（同型页面漏接）


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/downloader-detail-publish-targets-race-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
