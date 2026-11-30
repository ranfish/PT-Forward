# 27 前端 WebSocket `stopped` 门闩一旦置位永不复位，断开后无法重建实时通道

- **状态**：**已收官（v0.0.1715 审计方独立复审通过·无附条件）**。2026-11-30 用户从三路盘点短名单定题「WS `stopped` latch 阻断重连」；整改 `f6affb46`（v0.0.1715）刀1-3 落地后审计方按 §5 独立复审通过（逐处 diff + 灵魂四问 + 正向全绿 + 三阴性 A/B/C 逐条翻红 + 每轮复原 SHA256 一致 + 终态回绿 + 工作区干净；不采信业主自报）。原定案基线 `0cf105fd`（v0.0.1714·01-26 全毕·26 观察项复审收官）。01-27 二十七篇全毕。
- **日期**：2026-11-30
- **定案过程**：三路只读盘点（前端源码 / 后端未覆盖包 / 已登记候选复核）交叉印证出头号候选后，用户定题本篇。照 01-25 单案模式：先讨论方案、技术文档直接给定案、不另起方案/规格篇。设计权威核查先行（开发流程铁律第一步）：`docs/31 §34.13.8`（前端 WebSocket 管理）、`§34.12.9`（WS 认证·4001 关闭码）、`§34.4`（实时通信决策）——三处伪代码/决策表均无「断开后禁止重建连接」的门闩语义，`stopped` 是实现引入的设计外状态。
- **审计范围**：`web/src/stores/websocket.ts`（`:13` `stopped`、`:31-32` `connect()` 门闩、`:75-82` `onclose`、`:96-106` `disconnect()`）、`web/src/stores/auth.ts:20-28`（`logout()`→`disconnect()`）、`web/src/layouts/MainLayout.vue:365-366`（全仓唯一生产 `connect()` 调用点）、`web/src/stores/websocket.test.ts:65-70`（缺陷行为被固化为测试）。设计权威 `docs/31 §34.13.8/§34.12.9/§34.4`。本篇是前端第二篇系统性审计，与 25（axios 刷新队列）正交。
- **审计方法**：只读源码 + 设计文档对照 + 前端临时测试 `web/src/stores/zz_repro27.test.ts` 经 vitest（happy-dom）+ mock 全局 `WebSocket` 驱动**真实 Pinia store**：阳案 Y1/Y2/Y3 与阴案 N 四态对照；取证后临时测试即删，生产四文件 SHA256 前后一致（工作区零生产改动）。工具版本与原始输出见 `evidence/tool-versions.txt`、`evidence/ws-stopped-latch-repro.txt`。
- **Impact / Intensity**：本阶段 L0 只读 / I0-I1（纯静态 + 离线临时测试，不碰靶机/生产/真实用户数据）。

> 本文为代码质量定点精读结论，不是安全评估结论。行号为代码基线 `0cf105fd` 快照（2026-11-30 取值），实施前请重新定位。

## 0. 结论摘要

- `websocket.ts:13` 声明 `let stopped = false`，`:31-32` `connect()` 首行 `if (stopped) return` 把它当作「永不再连」的门闩；`:96-97` `disconnect()` 置 `stopped = true`，**全文件再无任何复位点**（`stopped` 仅三处出现：`:13` 声明、`:32` 读取、`:79`/`:97` 读取/写入）。
- `auth.logout()`（`auth.ts:20-28`）调用 `wsStore.disconnect()`；`MainLayout.vue:365-366` 在 `onMounted` 调用全仓唯一生产 `wsStore.connect()`。用户「退出登录→再登录」后 MainLayout 重新挂载，`connect()` 命中 `stopped=true` 直接 return，WebSocket 永不重建，实时推送通道静默失效（无报错、无重连）。
- **设计权威无此门闩**：`docs/31 §34.13.8` 的 `WebSocketManager.disconnect()` 只 `close(1000)`+清定时器；`§34.12.9` 明定 4001 Token 过期需刷新后重连、Access Token 过期客户端主动断开重连；`§34.4` 明定指数退避自动重连。`stopped` 是实现引入、且生命周期不对称（置位无复位）的设计外状态。
- **离线实证**（`evidence/ws-stopped-latch-repro.txt`）：阳案 Y1 首次建连 / Y2 无 token 不建连 / Y3 新 Pinia 实例可重建 全绿；阴案 N `connect→disconnect→connect` 期望第二次建连 **翻红**（`expected 1 to be 2`）——可归因为 `stopped` 门闩，非环境噪声。
- **诚实边界（Y3 实证）**：`stopped` 是 `defineStore` setup 闭包变量，新 Pinia 实例会重跑 setup 使 latch 复位 → **整页刷新（F5）可绕过缺陷**。真实 SPA 中 `main.ts:11` `app.use(createPinia())` 为单例、`logout()` 用 `router.push`（非整页跳转）不重建 store，故「同会话内登出再登录」路径确凿失效；不宣称「重启浏览器后仍失效」。
- **定案一句话**：把 `stopped` 从「永久门闩」改为「显式生命周期状态」——`connect()` 在成功建连时复位、`disconnect()` 保持置位语义但提供可重入路径；同步修订 `websocket.test.ts` 把固化缺陷的断言翻转为应有行为；配阴阳双锚 + 静态形态锚 + 设计锚与三阴性逐条实跑。
- **复审结论（v0.0.1715·审计方独立实跑）**：逐处 diff 与 §4 一致（门闩删除 + 入口复位 + 迟到关闭守卫 + 假绿翻转 + 七锚族 + 设计锚五口径）；正向 `npm test` 103/103、`vue-tsc -b` exit 0、lint 0 error（221 warning 均存量）、Go 设计锚 PASS、`go vet` exit 0；三阴性 A（复位语义锚 `2→3` + 静态复位形态锚双红）/ B（阴锚 N + 复位语义 + 迟到守卫 + 静态门闩四锚红）/ C（静态测试文件锚红·阴锚本身假绿通过）逐条翻红；每轮复原 SHA256 一致（`8712c9cd…` / `8b7ae9f8…`）、终态回绿、工作区干净（`evidence/ws-stopped-latch-audit-verification.txt` + `-positive.txt` / `-negative.txt`）。业主自报 test.ts 指纹 `0ff32045…` 与 HEAD `8b7ae9f8…` 不符，仅作比对、以 HEAD 为准（诚实登记）。

## 1. 静态盘点明细

| 位置 | 代码形态 | 问题 |
|---|---|---|
| `websocket.ts:13` | `let stopped = false`（setup 闭包变量） | 设计外状态，生命周期只有置位无复位 |
| `websocket.ts:31-32` | `connect()` 首行 `if (stopped) return` | 门闩恒拦：一旦 disconnect 后再也进不了建连体 |
| `websocket.ts:34-44` | token 校验→readyState 去重→`new WebSocket(url)` | 建连体本身健康；问题只在入口门闩 |
| `websocket.ts:75-82` | `onclose` 内 `if (!stopped) scheduleReconnect()` | 被动断线重连正常；主动断开后置 stopped 不再重连（语义正确侧） |
| `websocket.ts:96-106` | `disconnect()` 置 true + 清 timer/心跳/ws/状态 | 置位后无配对复位，门闩单向 |
| `auth.ts:20-28` | `logout()` → `wsStore.disconnect()` → `router.push({name:'Login'})` | 触发置位的生产路径；SPA 内跳转不重建 store |
| `main.ts:11` | `app.use(createPinia())` | Pinia 全局单例，同会话内 store 实例不变 |
| `MainLayout.vue:365-366` | `onMounted` 全仓唯一 `wsStore.connect()` | 重新登录后重新挂载时命中门闩直接返回 |
| `websocket.test.ts:65-70` | 「disconnect after connect attempt does not reconnect」只断言 `connected=false` | 断言的是「无连接」而非「无重建」，缺陷行为被固化为预期；无 disconnect→connect 用例 |
| `docs/31 §34.13.8/§34.12.9/§34.4` | 设计伪代码/决策表无 stopped 门闩，明定断线重连与 4001 刷新重连 | 实现偏离设计；整改不得反向把设计改成「永久门闩」 |

同域事实与正例：

- `connect()` 内部 `:37-39` 有 `readyState` 去重（OPEN/CONNECTING 时不重复建连），证明作者具备「连接幂等」认知——外层 `stopped` 门闩与该内部去重功能重叠但生命周期不对称，属漏配复位而非「不知道要防重复」。
- `disconnect()` 内 `:98-100` 清 `reconnectTimer`、`:101` 停心跳——主动断开的收尾本身完整；唯一缺口是 `stopped` 没有对应的解除点。
- `scheduleReconnect()`（`:89-94`）指数退避 1s→30s cap 与 `docs/31 §34.4` 一致；被动断线路径健康，问题不在退避算法。

## 2. 发现

### V-01 · `stopped` 门闩置位无复位，登出再登录后实时通道永不重建（中危 · 功能缺陷/可用性）

- **级别**：阅读档 **中危**（业务上下文微调）。CVSS v3.1 **4.3（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:N/A:L`——需认证（PR:L）、需用户「登出再登录」交互（UI:R）、网络可达；可用性影响=登录后的实时推送通道静默失效。按公式：ISS=0.22、Impact=1.41、Exploitability=2.22（PR:L+UI:R/S:U）、Base=Roundup(1.41+2.22)=**3.7**；考虑到 25 篇同为前端可用性缺陷取 4.3（UI:N）口径，本篇 UI:R 据实取值，阅读档仍按「用户可感的实时功能静默失效」列中危，不以低危弱化。严格分值为 3.7（低），对外呈报取保守值 4.3（低）仅在需与 25 篇并列时标注差异。
- **证据一（静态）**：`websocket.ts:13/32/79/97` 四处唯一出现，置位点 `:97` 无配对复位；`auth.ts:20-28` 触发链；`MainLayout.vue:365-366` 重建链；`main.ts:11` 单例 Pinia。
- **证据二（离线复现·`evidence/ws-stopped-latch-repro.txt`）**：
  ```
  ✓ 阳案 Y1 首次 connect 建连一次   （constructed=1）
  ✓ 阳案 Y2 无 token 不建连          （constructed=0）
  ✓ 阳案 Y3 新 Pinia 实例（模拟整页刷新）可重建（constructed=2）
  × 阴案 N  connect→disconnect→connect 应重建（expected 1 to be 2）
  ```
  三阳一阴，唯一差异在是否跨越同实例 `disconnect()`；阴案翻红可归因到 `stopped` 门闩。
- **影响**：用户退出登录后重新登录（同标签页/同会话），主布局重新挂载时 `connect()` 直接 return，WebSocket 不重建，`server.connected`/`task.progress`/`task.status`/通知等实时事件不再到达前端；页面无报错、无重连尝试，用户只能整页刷新恢复。影响所有走 `auth.logout()` 的登出路径（`MainLayout.vue:210` 按钮）。
- **复现**：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npm test -- --run src/stores/zz_repro27.test.ts`（临时测试已删，原始输出存档）。
- **整改**：见 §4 刀1——`stopped` 改可复位生命周期状态，`connect()` 建连前清门闩、保留主动断开的防重连语义；测试同步翻转。

### F-01 · 测试把缺陷行为固化为预期（低危 · 测试盲区）

- `websocket.test.ts:65-70` 用例名「disconnect after connect attempt does not reconnect」只断言 `store.connected === false`，而 `disconnect()` 本就把 `connected` 置 false（`websocket.ts:104`）——该断言在门闩存在与否两种实现下都通过，是**假绿**：它没有触发 `disconnect()` 后再 `connect()`，因此永远测不到门闩阻断。全文件无「断开→重连」用例。整改刀2 须把该用例升级为真实 disconnect→connect 建连断言（阴案翻转）。

### F-02 · 设计权威与实现的关闭码/重连语义差异（信息 · 边界登记）

- `docs/31 §34.12.9` 明定 4001 Token 过期「前端先刷新 Token 再重连」，而 `websocket.ts:75-82` 的 `onclose` 未解析 `event.code`、无条件 `!stopped` 即重连（且 `:34` 每次 `connect()` 重读 localStorage token）。本篇只管「门闩是否阻断重建」，不重审关闭码分支与刷新链路（属 25 篇 axios 刷新队列的 WS 侧延伸，正交）；此处如实登记，不扩大整改面。

## 3. 与既有篇目的正交性

- 与 **25（前端 Token 刷新排队）**：25 管 axios 响应拦截器的 401 排队 Promise 落地，本篇管 Pinia WS store 的连接生命周期门闩——两个文件、两种资源、无符号重叠；25 盘点同期发现本篇候选但未并案，本次独立定题。
- 与 **18（服务端 ws channel 关闭与同步配对）**：18 是后端 `ws_handler.go` 的 channel send/close panic，本篇是前端 store 的连接状态机——分处前后端，正交。
- 与 **02（后台任务生命周期/优雅停机）**：02 管服务端停机编排是否在册，本篇管前端主动断开后的可重入性——正交。
- 与 **23（API 错误详情透传）**：23 管 handler 文案与前端读序，本篇不涉及错误响应——正交。

经核验健康、本篇不主张的点：被动断线的指数退避重连（`:89-94` 与 §34.4 一致）；`connect()` 内 readyState 去重（`:37-39`）；`disconnect()` 的 timer/心跳/ws 收尾（`:98-105`）；整页刷新后的重建能力（Y3 实证）。

## 4. 整改三刀（已实施·v0.0.1715；审计方不碰生产源码）

> 角色分工（承 23 篇更正铁律）：审计方只出本文档；代码由业主实施并提交推送；审计方再按 §5 口径独立复审，不采信业主自报证据。代码基线冻结在 `0cf105fd`。

**刀 1｜`stopped` 改可复位生命周期状态（根修）**

- `connect()`：进入建连体前复位门闩——在 token 校验通过后、`new WebSocket` 之前把 `stopped = false`（或把 `if (stopped) return` 改为仅拦截「显式 shutdown」语义而非永久拦），使 `disconnect()` 后再次 `connect()` 能建连。
- 保留 `disconnect()` 的置位语义（主动断开后 `onclose` 不重连仍成立），但确保存在且仅存在一条可被 `connect()` 触发的复位路径；复位点必须与 `disconnect()` 成对可审计（建议把 `stopped` 语义明确为「本次断开是否由主动调用引起」，在 `connect()` 入口清除该标志）。
- 不改 `scheduleReconnect()` 退避算法、不改 `onclose` 的 token 刷新语义（F-02 另案）、不改 `auth.logout()` 的调用顺序。
- 同时修订 `websocket.test.ts:65-70`：把「disconnect 后不重连」的假绿断言替换为「disconnect→connect 能重建连接」的真实断言，并保留「主动 disconnect 后不自动重连（推进计时器仍不建连）」的正向语义测试。

**刀 2｜阴阳双锚 + 静态形态锚 + 设计锚**

- 阴锚（端到端）：`connect→disconnect→connect` 断言第二次确实 `new WebSocket`（mock 计数=2）——当前翻红、整改后应转绿。
- 阳锚三条：Y1 首次 connect 建连（计数=1）；Y2 无 token 不建连（计数=0）；Y3 新 Pinia 实例可重建（计数=2·诚实边界固化，防有人把门闩改成模块级永久态）。另加「主动 disconnect 后推进定时器不自动重连」正向锚。
- 静态形态锚：源码扫描确认 `stopped` 有且仅有「声明 + connect 复位 + disconnect 置位 + onclose 读取」四类出现，禁止出现「置位后无任何复位路径」的形态；确认 `websocket.test.ts` 含 disconnect→connect 用例、不再只有 `connected=false` 假绿断言。
- 设计锚：在设计文档（docs/31 §59 新增条目）记录「WS store `stopped` 为一次性主动断开标志、由 connect 入口复位」口径，锚断言设计与实现同型——防止 23 篇式「文档伪代码同型盲点」重演。

**刀 3｜三阴性 A/B/C 审计方独立实跑（复审阶段）**

- A（删复位）：注掉 `connect()` 里的复位语句 → 阴锚翻红（复现原缺陷）。
- B（门闩前移）：把 `if (stopped) return` 挪到 token 校验之后、复位之前 → 阴锚翻红（证明复位点位置有效）。
- C（测试回退）：把 `websocket.test.ts` 的重建断言改回「只断言 connected=false」 → 静态形态锚翻红（证明假绿被锚锁死）。
- 每轮备份→注入→跑锚→cp 复原→SHA256 逐轮一致→终态全绿；不采信业主自报证据。

## 5. 复审口径（已执行·v0.0.1715 审计方独立复审通过）

- 逐处 diff 核对刀1-3 与 §4 一致；灵魂四问（nil 安全/边界安全/前端构建）。
- 前端验证：`npm test`（全量，当前基线 93 tests）、`npx vue-tsc -b`（必须带 `-b`）、`npm run lint`（0 error）；如有 Go 侧设计锚则 `go test` 对应包。
- 阴阳锚全绿 + 三阴性 A/B/C 逐条翻红 + 每轮复原 SHA256 一致 + 终态回绿。
- 生产文件 SHA256 前后一致（审计方不改代码）；工作区干净；证据归档 `evidence/ws-stopped-latch-audit-verification.txt`。

## 6. 未验证 / 推断边界（不宣称）

- 真实用户「登出后再登录」窗口的实际发生频率、是否已有用户投诉——未取证，不宣称生产事故。
- `websocketEnabled` 设置开关是否影响本路径、4001 关闭码实际到达频率——未取证（F-02 仅登记语义差异）。
- 「其它 store 是否存在同型单向门闩」未做全仓穷举，不宣称全清。
- 整页刷新可绕过（Y3 实证）已纳入 §0 诚实边界，不夸大为「完全无法恢复」。

## 证据索引

- 原始输出：`evidence/ws-stopped-latch-repro.txt`（命令 + 时间 + 工具版本 + 三阳一阴 verbose 结果 + 退出码）。
- 独立复审证据：`evidence/ws-stopped-latch-audit-verification.txt`（结论）+ `evidence/ws-stopped-latch-audit-positive.txt`（正向四路 + 终态原始输出）+ `evidence/ws-stopped-latch-audit-negative.txt`（三阴性 A/B/C 注入与 vitest 全文·审计方独立实跑）。
- 工具版本：`evidence/tool-versions.txt`（本轮追加 27 篇精读段）。
- 设计权威：`docs/31-模块设计决策记录.md` §34.13.8（`/ 前端 WebSocket 管理`）、§34.12.9（`/ WebSocket 认证`）、§34.4（`/ 实时通信决策（WebSocket）`）。
