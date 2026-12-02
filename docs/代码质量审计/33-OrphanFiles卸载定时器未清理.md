# 33 OrphanFiles.vue 恢复成功后的延迟刷新定时器未清理（设计条目原始点名对象漏网）

- **状态**：**已整改收官（审计方独立复审通过无阻断问题·纯前端修复）**。2026-11-30 用户裁决「承接旧短名单」并明确题目 **C4「`OrphanFiles.vue` 卸载定时器未清理」**（承接 30 篇盘点短名单，不重做盘点；定题为 C4 而非 C2/C5）。代码基线 `3678de9e`（32 篇 F-02 并入定案已推送·纯文档零生产代码改动；生产源码自 `1ed0ecde` 未变）。
- **日期**：2026-11-30
- **定案过程**：用户定题后按开发流程铁律先查设计文档——`docs/31 §59.32` 修复清单第 6 项（`:68021`）**直接点名**「OrphanFiles.vue 恢复轮询 onUnmounted 清理（防离开页面定时器泄漏与死组件写入）」，与 28 篇属同一条目、不同文件；再精读 `web/src/views/system/OrphanFiles.vue` 全部 timer/promise 链与生命周期钩子，确认 `:478`/`:566` 两处裸 `setTimeout(() => fetchOrphans(), 2000)` 无句柄无清理、全文仅 `onMounted`（`:643`）而无卸载钩子，`:430` 的 `setInterval` 反而在 `:461` `finally` 内正确 `clearInterval`（正例）。最后用离线 vitest 取证：静态形态锚 A1/A2 当前翻红、A3 正例/A4 注入自证绿，行为阴阳 B1 阴案卸载后仍触发 `fetchOrphans`、B2 阳案补清理归零，两轮原始输出一致。照 01-32 单案模式：技术文档直接给定案，不另起方案/规格篇、不加独立非技术摘要（每篇配非技术摘要的目录规范由 `00-总索引.md` 摘要栏承接，与 28-32 篇同例）。
- **复审记录**：开发者于 2026-12-01 推送整改提交 `6bf9fa58`（v0.0.1728），审计方于 2026-12-02 独立复审通过（无阻断问题）：刀1 四处改动核对一致（import `onUnmounted`、`refreshTimer`+`scheduleRefresh()` 单一句柄 helper、两处裸 `setTimeout` 替换、`onUnmounted` 清理），2s 延迟/消息/_status 语义保持，`:430/:461` setInterval 正例未动；专项 `orphan-files-unmount-timer.test.ts` 7/7、全量 Vitest 12 files/145 tests、`vue-tsc -b` exit 0、lint 0 error（224 warning，含新增测试 2 个未使用变量 warning，非阻断）；三阴性 A（删钩子→A1/A2 红）/B（清错变量→A2 红 A1 绿）/C（回退裸调用→A2 红 A3 绿）逐条翻红，复原后 SHA256 一致、专项回绿。证据见 `evidence/orphan-unmount-timer-audit-verification.txt`。
- **审计范围**：`web/src/views/system/OrphanFiles.vue`（`:196-197` `import { ref, onMounted } from 'vue'`——无卸载钩子 import；`:424-463` `recoverOrphan`——`:430` `setInterval` + `:461` `finally clearInterval(timer)` 正例、`:447` `await new Promise(r => setTimeout(r, 3000))` 轮询等待；`:465-494` `recover()`——`:478` 裸延迟刷新；`:496-568` `batchRecover()`——`:566` 裸延迟刷新；`:643-648` `onMounted` 唯一生命周期钩子）；同族正例 `web/src/views/publish/PublishList.vue`（28 篇 A4 锚常绿）；设计权威 `docs/31-模块设计决策记录.md:68021` §59.32 修复清单第 6 项。本篇是前端第四篇系统性审计，与 28（发布页 timer）同型正交、与 25（axios 刷新队列）、27（WS 门闩）、29（分页并发回写）、32（后端 handler 竞态）互不交叉。
- **审计方法**：只读源码精读 + 设计文档对照 + 离线 vitest 取证。取证分两层：A 层静态形态锚以 `?raw` 读真实生产 `.vue` 源码——A1 卸载钩子存在性、A2「裸 `setTimeout(() => fetchOrphans(), …)`」计数（句柄捕获判定：调用前 60 字符有赋值号即视为已捕获）、A3 文件内正例（`setInterval`/`finally`/`clearInterval(timer)` 共存）、A4 注入自证（给源码注入 `refreshTimer = …` + `onUnmounted` 清理后 A1/A2 转绿，证明锚非恒红虚锚）；B 层行为阴阳用真实 Vue 生命周期 + fake timers 的同构最小组件——B1 阴案卸载后到点仍触发 `fetchOrphans`、B2 阳案补 `onUnmounted` 清理后归零。行为层用同构最小组件而非挂载真实大组件（依赖重、内部 ref 不暴露），针对真实源码的确凿结论以 A 层静态锚为准，B 层证因果机制。临时测试 `web/src/views/system/zz_repro33.test.ts` 取证后即删、工作区零生产改动，生产文件 SHA256 `0e7eb8a7…` 前后一致；工具版本与原始输出见 `evidence/tool-versions.txt`、`evidence/orphan-unmount-timer-repro.txt`。
- **Impact / Intensity**：Impact L0（只读·审计方不改生产源码）、Intensity I0/I1（白盒源码精读 + 本地离线复现，不碰靶机/生产/真实用户数据）。

## 1. 背景与诚实边界

SPA 内部通过路由切页时，Vue 组件被卸载（`unmount`），但组件内已注册的 `setTimeout`/`setInterval` 不随组件自动销毁——若卸载钩子没有显式 `clearTimeout`/`clearInterval`，到点回调仍会执行。本组件的两处回调都是 `fetchOrphans()`：一次孤儿列表刷新请求 + 写响应式状态，不涉及弹窗或服务端写入。

必须先说清影响边界，不夸大：

- **一次性、非递归**：两处都是「恢复/批量恢复成功后 2 秒刷新一次列表」，触发一次即终止，不会无限续期，也不像 28 篇的递归轮询那样持续请求。窗口是「操作成功后 2 秒内切走页面」，比递归轮询轻。
- **整页刷新可绕过**：刷新会销毁整个 JS 上下文，所有 timer 一并消失；只有 SPA 内部常规卸载路径（路由切页、组件被移除且不在 `keep-alive` 缓存内）才踩到。
- **设计条目原始点名对象反而漏网**：`docs/31:68021` §59.32 第 6 项本就是为 `OrphanFiles.vue` 写下的清理要求；28 篇把它当通用口径引用去修发布页三处组件，而条目点名的这个文件自身一直没补钩子。这不是设计缺失，是落实漏网——比 28 篇「违反既有通用口径」更直接。
- **未取证真实用户现象**：没有证据表明线上发生过具体事故、告警或用户投诉；未测真实切页频率、悬挂请求时长、已销毁组件写入的可观测后果。本篇结论限于源码形态与离线机制复现，不宣称生产事故。
- **队列中的长轮询另计**：`recoverOrphan:446-447` 的 `100 × 3s` 轮询 `await` 无取消机制，卸载后 promise 链仍会继续请求进度端点——这是同一组件内更广的「卸载后活动」面，但设计条目只点名定时器，本篇刀1 聚焦两处 `setTimeout`，该面作为 **F-02 观察项**登记（§2），不擅自并入刀1、不夸大影响。

## 2. 发现

### V-01 · `recover`/`batchRecover` 两处延迟刷新 timer 卸载后悬挂触发（低危 · 前端可用性/资源泄漏）

- **级别**：阅读档 **低危**。CVSS v3.1 **3.7（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:N/A:L`——需认证（PR:L）、需用户操作后 2 秒内切页（UI:R），影响限于可用性与资源（一次悬挂刷新请求 + 死组件状态写入），无保密性/完整性损害。按公式：ISS=1-(1-0)(1-0)(1-0.22)=0.22、Impact=6.42×0.22=1.41、Exploitability=8.22×0.85×0.62×0.62×0.85=2.28、Base=Roundup(1.41+2.28)=**3.7**；按「一次性、窗口窄、无弹窗、未取证事故」阅读档列低危，不因与 28 篇同型而上调。
- **证据一（静态·确凿）**：静态锚 A1 实测 `hasUnmount=false`（`:196` import 仅 `ref, onMounted`；`:643-648` 全文唯一生命周期钩子是 `onMounted`），翻红；A2 实测 `bareRefresh=2`，即 `:478` 与 `:566` 两处 `setTimeout(() => fetchOrphans(), 2000)` 均无句柄捕获、卸载钩子无从清理，翻红。A3 正例实测 `intervalClearedInFinally=true`（`:430` `const timer = setInterval(...)`，`:461` `finally { if (timer) clearInterval(timer) }`），常绿。
- **证据二（行为·机制实证）**：离线用例 B1——同构最小组件触发 2s 延迟刷新后卸载、推进 2s，`calls=["fetchOrphans"]`（回调仍执行），翻红证明 bug 机制；阳案 B2 补 `onUnmounted` 清理后 `calls=[]`。行为层用同构组件证因果，真实源码的漏清结论以 A 层静态锚为准。
- **影响**：用户完成单个恢复（`:475-478` 命中 `found`）或批量恢复（`:563-566` 有 found）后 2 秒内切到别的页面，后台仍会发一次 `/api/v1/orphans` 列表刷新并写已销毁组件的 `orphans.value`；一次即止，不破坏数据、不改变服务端状态，用户通常无感。
- **复现**：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run src/views/system/zz_repro33.test.ts --reporter=verbose`（临时测试已删，两轮原始输出存档 `evidence/orphan-unmount-timer-repro.txt`）。
- **整改**：见 §4 刀1——两处裸 `setTimeout` 收进组件内 `scheduleRefresh()` helper（统一句柄 + 每次先清旧句柄），新增 `onUnmounted` 清理当前句柄；不改 2s 延迟、刷新语义与消息提示。

### F-01 · 同组件内清理口径不一（信息 · 复发点登记）

`:430` 的 `setInterval` 在 `:461` `finally` 内被正确 `clearInterval`，说明「定时器要清理」的口径在本文件内已经存在；问题在新增 `setTimeout` 时未同步登记到卸载钩子（且本文件此前根本没有卸载钩子）。这与 28 篇 F-01 同型——靠静态形态锚锁死「timer 创建集 ⊆ 清理集」防复发，而不是抽象公共基建。项目正例形态仍是 28 篇引用的 `PublishList.vue:654-668` 组件内 start/stop helper。

### F-02 · `recoverOrphan` 轮询 `await` 无取消机制（低危 · 观察项，不并入刀1）

`recoverOrphan:446-447` 的 `for (let i=0; i<100; i++) { await new Promise(r => setTimeout(r, 3000)); fetch(进度端点) }` 没有取消令牌或卸载守卫：用户在恢复进行中切页后，该 promise 链仍会最多继续约 5 分钟的请求序列，并在 `:471-473`/`:516-518` 通过 onProgress 回调写已卸载组件的 `orphan._elapsed`。设计锚 §59.32 #6 字面只管「恢复轮询 onUnmounted 清理」，可被理解为包含该轮询；但本篇取证与三刀只覆盖两处显式 `setTimeout`，未对 promise 链做终止锚与阴阳实证。登记为观察项：若用户裁决纳入，需另起刀（卸载标志 + 回调/请求链早停）并补行为阴阳，不在本刀1 顺手改，避免未取证的扩大化整改。

## 3. 正交性与设计权威

- 与 **28 篇**：**同一设计条目（§59.32 #6）、同型不同文件**。28 篇修 `PublishTorrents.vue`/`PublishData.vue`/`SeedConfig.vue` 三处防抖与递归轮询；本篇修条目原始点名的 `OrphanFiles.vue` 两处一次性延迟刷新。文件零重叠、timer 形态不同（递归续期 vs 一次性延迟），三刀可各自独立实施与复审。
- 与 **25/27/29**：25 管 axios 排队 Promise、27 管 Pinia WS 连接状态机、29 管 composable 并发回写；本篇管组件内 timer 生命周期，四个前端文件、四类资源，互不交叉。
- 与 **32**：32 管后端 handler 解锁后读共享字段与 `ignoredPaths` map 竞态，本篇管前端组件卸载——分处前后端，正交；两篇消费同一孤儿页面但无共享符号。
- **设计权威已存在且直接点名**：`docs/31:68020-68021` §59.32 修复清单第 6 项明定「OrphanFiles.vue 恢复轮询 onUnmounted 清理（防离开页面定时器泄漏与死组件写入）」。属**实现违反既有设计**（同 27/28/30/31 口径；与 29「设计空白须新增铁律」相反）——刀2 引用既有条目即可，**不改 `docs/31` 正文**。28 篇刀2 计划在 §59 顺延新增的通用铁律条目（组件内每个 timer 均须在卸载钩子清理）若已落盘则一并引用，本篇不重复新增。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 角色分工（承 23 篇更正铁律）：审计方只出本文档与证据；代码由业主实施并提交推送；审计方再按 §5 口径独立复审，不采信业主自报证据。代码基线冻结在 `3678de9e`。整改取向同 28 篇取向 A（最小·组件内 helper·不抽公共 composable）。

**刀 1｜两处延迟刷新收进组件内 helper + 补卸载清理（根修）**

- `vue` import 增 `onUnmounted`（`:196`）。
- 组件内新增单一句柄与调度 helper（形态建议，等价实现宽容）：`let refreshTimer: ReturnType<typeof setTimeout> | undefined`；`function scheduleRefresh() { if (refreshTimer) clearTimeout(refreshTimer); refreshTimer = setTimeout(() => { refreshTimer = undefined; fetchOrphans() }, 2000) }`。
- `:478` 与 `:566` 两处 `setTimeout(() => fetchOrphans(), 2000)` 均改为调用 `scheduleRefresh()`——两处经同一路径、同一句柄。
- 新增 `onUnmounted(() => { if (refreshTimer) clearTimeout(refreshTimer); refreshTimer = undefined })`；允许用 `onBeforeUnmount`、多句柄 `Set` 或等价 helper，只要两处 timer 均可被卸载钩子清理且刀2 静态锚转绿。
- **不改**：`fetchOrphans()` 语义、2000ms 延迟、`message` 提示与 `_status` 变更、批量并发逻辑、`:430`/`:461` 的 `setInterval` 正例、服务端契约与调用点。禁止「只把裸调用改成有句柄赋值但无卸载钩子清理」的假绿形态。

**刀 2｜阴阳双锚 + 静态形态锚 + 既有设计锚**

- 静态形态锚（针对真实生产 `.vue` 源码，确凿层）：A1 断言卸载钩子（`onUnmounted`/`onBeforeUnmount`）存在；A2 断言裸 `setTimeout(() => fetchOrphans(), …)` 计数为 0（等价口径：所有刷新 timer 均捕获句柄且卸载钩子内 `clearTimeout` 覆盖该句柄）；A3 正例锚（`:430` `setInterval` + `:461` `finally clearInterval(timer)`）常绿；A4 注入自证锚（对注入修复后的源码重跑 A1/A2 应转绿，证明非恒红虚锚）。当前 A1/A2 翻红、A3/A4 绿，取证已实证。
- 行为阴阳锚（机制层）：B1 阴案（未清——卸载后到点仍触发 `fetchOrphans`，`calls=["fetchOrphans"]`）、B2 阳案（补清理——`calls=[]`）；复审时以同构最小组件 + fake timers 重建等价测试。
- 设计锚：`docs/31:68021` §59.32 第 6 项直接点名，引用不改正文。

**刀 3｜三阴性审计方独立实跑（每条须逐项翻红并给出点名锚）**

- **阴性 A（删清理/删钩子）**：把卸载钩子或其 `clearTimeout` 去掉 → A1 和/或 A2 翻红 + B1 复现 `calls=["fetchOrphans"]`。
- **阴性 B（形似而实非：句柄错位）**：保留钩子但钩子清的是另一个未使用的变量、两处 timer 仍写裸调用或写回未被清理的句柄 → A2 翻红（A1 可绿，证明两锚独立有效）。
- **阴性 C（回退原形态）**：把两处恢复成裸 `setTimeout(() => fetchOrphans(), 2000)` → A2 翻红 + B1 红，正例锚 A3 保持绿（证明锚特异性、不误伤 `setInterval` 正例）。
- 每轮注入后记录原始输出与 SHA256，复原后 SHA256 必须与基线一致、正向锚回绿。

## 5. 复审口径（用户实施后审计方独立执行）

1. **逐处 diff**：核对 `:196` import、新增 helper、`:478`/`:566` 两处调用替换、`onUnmounted` 清理四条改动，确认 2s 延迟与消息/`_status` 语义零改动、`:430`/`:461` 正例未动、无生产范围外改动。
2. **灵魂四问**：句柄 `undefined` 边界安全（重复触发先清旧句柄）；卸载时已触发回调的竞态（回调内 `refreshTimer = undefined`）；前端验证 `npm test`、`npx vue-tsc -b`、`npm run lint`（0 error，存量 warning 登记）；本次仅前端改动，不涉及 Go 编译。
3. **正向锚全绿**：A1/A2 转绿、A3 常绿、A4 自证绿、B2 阳案绿；行为层重建测试须与取证同构。
4. **三阴性全红**：A/B/C 逐条翻红，每条给出点名锚与原始输出；复原 SHA256 与各轮一致、终态正向回绿。
5. **工作区与留痕**：审计方复审期间零生产改动；临时取证文件即建即删；结论给出通过/附条件/不通过，不采信业主自报证据。

## 6. 挂账与证据边界

- **挂账**：F-02 promise 链取消机制为观察项（§2），待用户裁决；本篇不擅自并入刀1。28 篇待落盘的 §59 通用铁律条目若同步实施，C4 复用引用即可，不重复改设计正文。
- **未验证，不宣称**：真实用户切页频率、悬挂请求的实际时长与次数、已销毁组件写入的可观测后果、生产事故或投诉、整页刷新之外的其它卸载路径占比。
- **证据**：`evidence/orphan-unmount-timer-repro.txt`（两轮一致：A1/A2 红、A3/A4/B1/B2 绿）、`evidence/tool-versions.txt`（本轮工具快照与 SHA256）；临时测试已删，生产文件 SHA256 取证前后一致。
