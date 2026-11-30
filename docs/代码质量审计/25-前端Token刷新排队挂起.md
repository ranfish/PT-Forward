# 25 前端 Token 刷新排队请求永久 pending（`client.ts` refreshSubscribers 失败分支不清）

- **状态**：**已整改并复审通过（刀1-3 落地 v0.0.1708 → 审计方独立实跑复审通过 v0.0.1709·2026-11-30）**。刀1 排队 reject 通道+failRefreshQueue 单点（catch 绑定 refreshErr/else 传原始 401——两路径各自保真归因）+docs/31 §34.12.8 伪代码同步（含口径标注）；刀2 七锚（阴阳 e2e+静态四·client.ts?raw+设计锚驻 Go 侧）；刀3 三阴性终态全红（每条双锚点名·evidence/token-refresh-queue-negative-control.txt）。锚工程两坑实证（happy-dom URL 遮蔽/vite fs.allow 拒绝跨根 ?raw——详见 docs/31 §59.609）。npm test 93/93·vue-tsc -b·eslint 全绿。三路盘点据实立项（用户定题：前端 401 refresh 排队挂起）；前 24 篇几乎全聚焦后端 `internal/`，本篇是**首个系统性前端代码质量审计**。离线 vitest 临时测试实证阴案排队请求 `pending` / 阳案 `settled`，三阴性 A/B/C 注入翻红、复原全绿（87/87）——见 `evidence/token-refresh-queue-repro.txt`。
- **日期**：2026-11-30
- **定案过程**：2026-11-30 三路盘点（前端源码扫描 + 后端未覆盖方向 + 已登记候选复核）后用户从短名单定题「前端 401 refresh 排队挂起」。照 01-24 单案模式：先讨论方案、技术文档直接给定案、不另起方案/规格篇。定案前提已取证：`docs/31 §34.12.8`（`:42572-42624`）的拦截器伪代码在 `catch` 里同样只 `clearTokens + redirect`、不通知排队者——**设计与实现同型盲点**，整改须连同设计伪代码一并修订。
- **审计范围**：`web/src/api/client.ts:11-21/39-88` 的 axios 响应拦截器——401 自动刷新 Token 时的请求排队/重放机制；对照前端测试 `web/src/api/client.test.ts`（假测试，零生产覆盖）与设计权威 `docs/31 §34.12.8`。本篇是前端方向，与 01-24 后端审计正交。
- **审计方法**：只读源码盘点 + 设计文档对照 + 前端临时测试 `web/src/api/zz_repro25.test.ts` 经 vitest（happy-dom）+ 自定义 axios adapter 离线驱动**生产 client 拦截器**（仅 mock router/i18n 副作用，client.ts 本体真实 import）：并发 401 + refresh 失败 → 观察排队请求是否 settle；取证与三阴性注入后即删（client.ts 逐轮从备份复原，SHA256 前后一致，工作区干净）。工具版本与原始输出见 `evidence/tool-versions.txt`、`evidence/token-refresh-queue-repro.txt`。
- **Impact / Intensity**：本阶段 L0 只读 / I0 被动（纯静态 + 离线临时测试，不碰靶机/生产/真实用户数据）。

> 本文为代码质量定点精读结论，不是安全评估结论。行号为代码基线 `ceeceb99` 快照（2026-11-30 取值），实施前请重新定位。

## 0. 结论摘要

- `client.ts` 的响应拦截器在 401 且非 `_retry` 时触发 Token 刷新。若已有请求在刷新（`:45` `isRefreshing`），并发 401 请求被推入 `refreshSubscribers`，返回的是**只带 `resolve`、无 `reject`、无超时**的 Promise（`:46-51`）。
- **缺陷 A（失败分支不清队列）**：refresh 失败的 `catch`（`:69-75`）与无 refreshToken 的 `else`（`:76-82`）都只做 `refreshSubscribers = []`，没有逐个通知 → 排队 Promise 永不 settle，调用方 `await` 永久挂起，页面 loading 永久旋转且无报错。负责刷新的那个请求自身在 catch 末尾落到 `:85-86` 正常 reject，故**表面看起来「有报错跳转」**，掩盖了其余排队请求的静默挂起。
- **缺陷 B（设计权威同型）**：`docs/31 §34.12.8`（`:42613-42619`）的伪代码 `catch` 只 `clearTokens + window.location.href + return Promise.reject(error)`，同样没有 reject 排队者。实现是照设计写的——属设计与实现同型盲点，不能只改实现留着设计伪代码（回潮风险）。
- **测试盲区**：`web/src/api/client.test.ts` 全文件是「自造局部数组模拟 replay/clear」的假测试，从未 import 生产拦截器；真实失败路径零覆盖，故缺陷长期存活。
- **离线实证**：阴案 `[repro25] A settled=true B verdict=pending`（233ms 观察窗内排队请求不 settle）；阳案 `verdict=settled`（成功路径正常 replay，47ms）。三阴性 A（补通知）/ B（完整整改形态带 reject）使阴案翻红、C（删成功通知）使阳案翻红——两断言各锁真实机制，非假绿。
- **定案一句话**：排队 Promise 改为带 `reject` 且订阅者签名携带可选错误；refresh 失败/无 token 两路径逐个 reject 排队请求后清空；连同 `docs/31 §34.12.8` 伪代码同步修订；配端到端阴阳双锚 + 静态形态锚 + 三阴性逐条实跑。

## 1. 静态盘点明细

| 位置 | 代码形态 | 问题 |
|---|---|---|
| `client.ts:11-12` | `isRefreshing` + `refreshSubscribers: Array<(token: string) => void>` | 订阅者只传 token，无错误通道 |
| `client.ts:45-51` | `isRefreshing` 时 `new Promise((resolve) => addRefreshSubscriber(...))` | 排队 Promise 只 resolve，无 reject / 无超时 |
| `client.ts:64-68` | refresh 成功 → `onTokenRefreshed` 逐个回调 + replay | 正例：成功路径通知完整 |
| `client.ts:69-75` | catch → `isRefreshing=false; refreshSubscribers=[]; clearTokens; router.push(Login)` | **失败分支清空但不通知** → 排队请求挂起 |
| `client.ts:76-82` | 无 refreshToken → 同上 `refreshSubscribers=[]` | **同型第二处**（无 token 也挂起） |
| `client.ts:85-86` | catch 末尾 `return Promise.reject(new Error(msg))` | 负责刷新的 A 正常落地失败，掩盖排队者挂起 |
| `client.test.ts:1-24` | 自造数组模拟 replay/clear | 假测试，零生产覆盖 |
| `docs/31:42572-42624` | §34.12.8 伪代码 catch 无队列通知 | 设计同型盲点 |

同域正例与事实：

- 成功路径 `onTokenRefreshed`（`:14-17`）逐个 `cb(token)` 并清空，证明作者具备「通知队列」认知——失败分支漏接，非「不知道要通知」。
- 后端 `POST /api/v1/auth/refresh`（docs/31 `:40880`、`:42322-42334`）确有刷新端点，401 触发刷新链路可达；缺陷不依赖 refresh 失败的具体形态（500/401/网络错误都落同一 catch）。
- Vue pinia store 单例、axios 模块级 `isRefreshing` 变量均为模块态，跨请求共享；并发 401 是本缺陷的必要条件。

## 2. 发现

### V-01 · refresh 失败分支不清排队请求 → `await` 永久挂起（中危 · 功能缺陷/可用性）

- **级别**：阅读档 **中危**（业务上下文微调）。CVSS v3.1 **4.3（低）**，向量 `AV:N/AC:L/PR:L/UI:N/S:U/C:N/I:N/A:L`（需认证 PR:L、网络可达；可用性影响=前端请求永久挂起、页面 loading 卡死无错误提示）。按 CVSS v3.1 公式：ISS=0.22、Impact=1.41、Exploitability=2.84（PR:L/S:U=0.62）、Base=Roundup(1.41+2.84)=**4.3**——与 24 篇 V-01（同为 A:L 需认证）口径一致。阅读档中危理由：静默挂起无明显报错，用户只能刷新页面恢复，且并发 401 是常见场景（Token 过期瞬间多点请求）；阅读档可按业务上下文上调，但 CVSS 基础分严格按公式取值。
- **证据一（静态）**：`client.ts:45-51` 排队 Promise 无 reject；`:69-75`/`:76-82` 两失败路径只 `refreshSubscribers = []` 不通知。
- **证据二（离线复现·`evidence/token-refresh-queue-repro.txt`）**：
  ```
  [repro25] A settled=true B verdict=pending     （阴案：refresh 500）
  [repro25-positive] verdict=settled              （阳案：refresh 成功）
  ```
  两场景唯一差异在 refresh 成败，挂起可归因到失败分支不清队列。
- **影响**：多请求并发撞 401 且刷新失败时，除首个请求外全部永久 pending；调用方（页面数据加载）无结果无报错，loading 状态无法结束，用户须整页刷新。失败常见诱因：refreshToken 过期/被吊销、refresh 端点临时故障、网络抖动。
- **复现**：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npm test -- --run src/api/zz_repro25.test.ts`（临时测试已删，原始输出存档）。
- **整改**：见 §4 刀1——排队 Promise 带 reject + 失败两路径逐个通知。

### F-01 · 设计权威 §34.12.8 伪代码同型盲点（低危 · 文档缺陷）

- 设计伪代码 `docs/31:42613-42619` 的 `catch` 只 `clearTokens + redirect + Promise.reject(error)`（当前请求），未 reject `refreshSubscribers` 队列。实现照此书写。定案须同步修订设计伪代码，否则后续按文档重建会回潮。
- 另：设计用业务码 `code === 40101`（`:42590`）判定，实现用 HTTP `status === 401`（`:42`）——属演进口径差异，本篇不重审判定口径（后端实际返回 HTTP 401），只在文档修订时如实标注现状。

### F-02 · 测试盲区（信息）

- `client.test.ts` 名为「token refresh queue logic」，实为自造数组模拟，零生产 import；失败路径长期零覆盖。整改刀2 须把阴阳双锚升级为直调生产拦截器的长期测试。

## 3. 与既有篇目的正交性

- 与 **23（API 错误详情透传）**：23 管 handler 的错误文案收敛与前端 `FormConfigPanel` 读序，本篇管前端 axios 层的 Token 刷新排队机制——无符号重叠。
- 与 **18（channel 关闭与同步配对）**：18 是服务端 `ws_handler.go` 的 channel panic，本篇是前端 axios 拦截器——正交。
- 与 **24（日志端点句柄泄漏）**：24 是后端 fd 生命周期，本篇是前端 Promise 生命周期——「资源收尾纪律」家族但对象完全不同，无符号重叠。
- 与 **03（错误处理与可观测性）**：03 管后端日志纪律，本篇管前端请求失败的 Promise 落地，正交。

## 4. 整改建议（**已定案：三刀**·待用户实施后复审）

> 用户流程：本篇定案落盘 → 用户照刀1/2/3 实施 → 审计方按复审口径逐处核对。三刀为唯一方案，不另列备选。

### 刀1 · 排队 Promise 带 reject + 失败两路径逐个通知（根修 V-01 + F-01）

改 `web/src/api/client.ts`：

1. 订阅者类型加可选错误参数：`let refreshSubscribers: Array<(token: string, err?: unknown) => void> = []`；`addRefreshSubscriber` 签名同步。
2. 排队 Promise 改为 `new Promise((resolve, reject) => { addRefreshSubscriber((token, err) => { if (err) { reject(err); return } originalRequest.headers.Authorization = ...; resolve(client(originalRequest)) }) })`。
3. refresh 失败 `catch`（`:69-75`）与无 refreshToken `else`（`:76-82`）：在清空前 `refreshSubscribers.forEach((cb) => cb('', error))`——让所有排队请求以同一失败落地（调用方拿到错误，loading 可结束），再 `refreshSubscribers = []`。建议抽 `failRefreshQueue(err)` 单点收口两路径，避免再漏一处。
4. 同步修订 `docs/31-模块设计决策记录.md §34.12.8` 伪代码（`:42589-42622`）：`catch` 补 `refreshSubscribers.forEach(cb => cb('', error))` 再清空，并把判定口径现状（HTTP 401 vs 业务码 40101）如实标注。

- **不改**：成功路径 `onTokenRefreshed` 的 replay 逻辑（正例）、`isRefreshing` 标志、`_retry` 防重放、baseURL/timeout、router 跳转行为。
- **灵魂四问**：reject 传原始 error 还是包装？传原 error（`axios` 错误对象）保调用方判别语义；空 token `''` 仅占位、err 非空时绝不 replay。两失败路径必须都通知（else 分支是本缺陷第二处，不能只改 catch）。

### 刀2 · 三层锚（端到端阴阳双锚 + 静态形态锚）

- **端到端阴阳锚**：把取证的 `zz_repro25.test.ts` 升级为长期测试（命名 `client-refresh-queue.test.ts` 或并入 `client.test.ts` 但必须真实 import 生产 client），保留自定义 axios adapter 驱动姿势：
  - 阴案锚：并发 401 + refresh 失败（500）→ 断言**所有**请求在观察窗内 settle（不再 pending），且都以 reject 落地（可判别错误）。
  - 阳案锚：并发 401 + refresh 成功 → 断言全部 replay 后 settle（成功通知未回潮）。
  - 观察窗用条件等待或明确超时（本轮 200ms 足够，vitest 默认 5s 超时须避免假绿）。
- **静态形态锚**：扫描 `client.ts` 源码——① 排队 Promise 构造必须含 `reject` 参数；② 失败路径（catch 与 else 两处）必须出现对 `refreshSubscribers` 的通知调用（forEach/failRefreshQueue），不得仅 `= []`；③ 成功路径必须保留 `onTokenRefreshed` 通知。沿用 16-18 篇静态锚惯例（一级目录白名单、filepath.Dir 层级判断、注释截断）。
- **设计锚**：`docs/31 §34.12.8` 伪代码块内须含队列失败通知形态（防文档回潮）。

### 刀3 · 三阴性（逐条实跑，全红才算锚有效）

| 阴性 | 注入方式 | 预期红锚 |
|---|---|---|
| A | 失败 catch 删队列通知（回退 `= []` 裸清空） | 端到端阴案锚红（复现 V-01） |
| B | 排队 Promise 改回只带 resolve（删 reject 通道） | 端到端阴案锚红（复现挂起） |
| C | 成功路径删 `onTokenRefreshed` 通知 | 端到端阳案锚红 + 静态成功路径锚红 |

三条阴性各自独立实跑：备份 client.ts → 注入 → `npm test` 断言翻红 → 复原（SHA256 一致）→ 工作区干净。**不把已知基线失败判为回归**：前端无 Go 三处基线失败问题，但 `vue-tsc -b` / `eslint` 须单独跑（见复审口径）。

### 复审口径

逐处 diff（client.ts 只动 refresh 排队/失败分支 + docs/31 §34.12.8 伪代码）+ 前端验证（`vue-tsc -b`、`eslint`、`npm test` 全绿）+ 刀2 三锚实跑 + 刀3 三阴性独立实跑（注入→红→复原→全绿）+ 工作区干净。灵魂四问额外核：两失败路径是否都通知（else 不能漏）、reject 携带的 error 是否保真、成功 replay 正例是否未动、设计伪代码是否同步修订。

## 5. 证据边界与未验证项

- **已取证**：`client.ts:11-88` 全链路静态盘点；设计权威 §34.12.8 伪代码；阴阳双场景离线原始输出；三阴性 A/B/C 翻红实录与逐轮 SHA256 复原记录；假测试零生产覆盖确认。
- **未验证/推断**：生产是否真实发生并发 401 + refresh 失败的用户可感事故；refreshToken 真实过期/吊销频率；refresh 端点失败的实际状态码（500/401/网络错误——结论不依赖具体形态）；其它模块是否有同型「排队 Promise 无 reject」形态（本轮只锚 client.ts 一处）。**均标注未验证，不宣称事故/全仓穷举**。
- **工具版本与基线**：`node v22.23.5` / `npm 10.9.9` / `vitest 4.1.6`（happy-dom）；代码基线 `ceeceb99`；采集 `2026-11-30 11:20 CST`；原始输出 `evidence/token-refresh-queue-repro.txt`；工具版本快照 `evidence/tool-versions.txt`。

## 6. 复审结论（2026-11-30·审计方独立实跑·v0.0.1709）

**通过**。整改提交 `0732f276`（v0.0.1708）三刀逐处核对与定案一致，审计方不依赖业主自报，独立重跑正向验证与三阴性对照。

- **逐处 diff 核对**：client.ts 只动 refresh 排队/失败分支——`refreshSubscribers` 签名携可选 `err`（`:13`）、`failRefreshQueue` 单点（`:27-30`）逐个通知后清空、catch 绑 `refreshErr` 保真归因（`:83-90`）、else 传原始 401 error（`:91-98`）、排队 Promise 带 reject 且 err 非空先 reject 不空 token replay（`:56-65`）；成功路径 onTokenRefreshed/isRefreshing/_retry 未动。docs/31 §34.12.8 伪代码同步（队列 reject+catch 通知+口径标注「设计 40101 vs 实现 HTTP 401」如实记录）。灵魂四问：两失败路径都通知（else 未漏）、reject 携带原始 err 保真、成功 replay 正例未动、设计伪代码同步——全过。
- **正向验证（审计方实跑）**：`npm test` 7 files / 93 tests passed（基线 87 + 新锚 6）；`vue-tsc -b` exit 0；`eslint` 0 error / 221 warning（均为既有存量警告，与本案无关）；Go 侧设计锚 `go test ./internal/api -run Test25_DesignAnchor_RefreshQueueFailureNotify -count=1 -v` PASS。
- **刀3 三阴性独立实跑（审计方自注入·非复用业主证据）**：备份 client.ts → 逐条注入 → `vitest run client-refresh-queue.test.ts --reporter=verbose` → 红 → cp 复原 → SHA256 逐轮核对一致。A（catch 回退裸清空）= 阴案 e2e 锚红（排队请求挂起精确复现）+ 静态 failRefreshQueue 计数/裸清空恰 2 两锚红（3 failed/6）；B（排队 Promise 回退 resolve-only）= 阴案 e2e 锚红（保真断言 `toThrow('refresh failed')` 使删 reject 通道单独可红）+ 静态 reject 通道锚红（2 failed/6）；C（成功路径删 onTokenRefreshed）= 阳案 e2e 锚红（5s 超时）+ 静态成功路径锚红（2 failed/6）。复原后全量 93/93 回绿，终态 SHA256 `d4cafe10…f584f83b` 与基线一致。
- **七锚有效性**：三阴性 A/B/C 每条均命中对应 e2e 与/或静态锚，锚非虚设，能锁定刀1 修复形态不被回退。
- **证据**：`evidence/token-refresh-queue-audit-verification.txt`（审计方独立复审原始输出：三阴性逐条 verbose 结果 + 退出码 + 逐轮 SHA256 + 复原全量）。业主实施证据 `evidence/token-refresh-queue-negative-control.txt` 归档在案，本次独立复跑结论一致。
- **未验证项维持**：生产真实并发 401+刷新失败事故、refreshToken 真实过期频率、其它模块同型排队 Promise 形态——仍不宣称，复审不改变证据边界。

**结论**：25 案 A 收官（01-25 二十五篇全毕）。审计方复审通过，无附条件。
