# 29 `usePagination` 并发回写竞态，旧请求晚返回覆盖新页数据

- **状态**：**已整改收官（审计方独立复审通过无附条件·纯前端修复）**。2026-11-30 用户从只读盘点短名单（C1-C5）定题 C1「`usePagination` 并发回写竞态」。代码基线 `c3b40c76`（28 篇定案文档已推送·纯文档零生产代码改动；生产源码自 `1ed0ecde` 起未变）。盘点同期销案两项：`screenshot.go` 临时目录清理经复核证伪（真正的临时目录在 `internal/publish/screenshot.go`、清理链完整）；A1 通知子系统此前已由用户销案——本篇均不审核。
- **日期**：2026-11-30
- **定案过程**：用户定题后按开发流程铁律先查设计文档（`docs/31` 分页/列表加载/竞态口径），再精读 `usePagination.ts` 本体与 6 个消费页面，最后以离线 vitest 取证（直接 import 生产 composable 驱动行为阴阳 + `?raw` 读真实源码静态形态锚）。照 01-28 单案模式：先讨论方案、技术文档直接给定案、不另起方案/规格篇。
- **复审记录**：开发者于 2026-12-01 推送整改提交 `5a94e938`（v0.0.1720），审计方独立复审通过：专用 11/11、全量 Vitest 124/124、`vue-tsc -b` 与 lint 0 error、三阴性 A/B/C 翻红、复原 SHA256一致；证据见 `evidence/pagination-race-audit-verification.txt`。
- **审计范围**：`web/src/composables/usePagination.ts`（`:16-29` `fetch()` 回写链、`:27-29` `finally`、`:32-36` `onPageChange`）；消费页面 6 处——`web/src/views/reseed/ReseedTaskList.vue:23/497/509/519/529/536`、`web/src/views/fingerprints/FingerprintList.vue:35/118/125/131`、`web/src/views/downloaders/DownloaderList.vue:22/238/250/272/276`、`web/src/views/subscriptions/SubscriptionList.vue:26/360/372/396/412`、`web/src/views/settings/FilterRuleList.vue:26/299`、`web/src/views/seeding/SeedingTorrentList.vue:79/91/123`；设计权威核查 `docs/31-模块设计决策记录.md`（`:42058-42067` §34.11.19 分页参数统一规范、`:86245` P2-09 挂账）。本篇是前端第四篇系统性审计，与 25（HTTP 刷新队列）、27（WS 门闩）、28（卸载 timer）正交。
- **审计方法**：只读源码精读 + 设计文档对照 + 离线 vitest 取证。取证直接 `import` **真实生产 `usePagination`**（仅 mock i18n 文案分支），用可控 `deferred()` Promise 精确编排两个请求的 settle 顺序——A1/A2/A3 阴案翻红即生产形态确凿，无需同构替身；阳案在测试内写同构「请求序号门闩」修复版（B1-B3 全绿）证明整改形态有效；静态形态锚 S1/S2/S3 用 `?raw` 读真实源码文本、注入自证非虚锚。临时测试取证后即删，生产七文件 SHA256 前后一致（工作区零生产改动）。工具版本与原始输出见 `evidence/tool-versions.txt`、`evidence/pagination-race-repro.txt`。
- **Impact / Intensity**：Impact L0（只读·审计方不改生产源码）、Intensity I0/I1（白盒源码精读 + 本地离线复现，不碰靶机/生产/真实用户数据）。

## 1. 背景与诚实边界

`usePagination` 是全仓 6 个列表页面共用的分页加载 composable。它的 `fetch()` 在发起请求时先写 `currentPage`，`await` 返回后无条件把响应写回 `data`/`total`，`finally` 无条件把 `loading` 置 false——**没有请求序号、没有取消、没有任何「仅最新请求可回写」门闩**。用户快速连续翻页、或筛选条件变化与翻页叠加时，两个请求会并发在途；网络时序不确定，先发的请求完全可能晚返回，于是旧页数据覆盖新页数据。

必须先说清影响边界，不夸大：

- **后果限于列表展示**：错的是组件内 `data`/`total`/`loading`/`error` 四个响应式状态，不写后端、不改数据库，用户刷新页面即恢复。属前端功能正确性与可用性问题，非数据破坏、非安全边界失守。
- **触发需要并发**：串行请求（等第一个返回再翻页）不踩到；需要用户操作快于请求返回，或 `watch(filters)` 程序化触发与手动翻页叠加。
- **未取证真实用户现象**：没有证据表明线上发生过具体事故、用户投诉或告警；本篇结论限于源码形态与离线机制复现，不宣称生产事故。
- **真实网络时序未实测**：离线用可控 Promise 编排 settle 顺序（正是竞态的定义性条件），未在真实浏览器网络环境测量发生频率——「能不能发生」确凿，「多久发生一次」未取证。

## 2. 发现

### V-01 · 旧请求晚返回无条件覆盖新页数据（低—中危 · 前端功能正确性）

- **级别**：阅读档 **低—中危**（业务上下文微调）。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:L/A:N`——需认证（PR:L）、需用户快速翻页/筛选交互（UI:R）；影响限于展示内容正确性（旧页数据覆盖新页），无保密性损害、无服务端状态改变。按公式：ISS=0.22（仅 I:L）、Impact=6.42×0.22=1.41、Exploitability=8.22×0.85×0.77×0.62×0.62=2.07、Base=Roundup(1.41+2.07)=**3.5**；阅读档按「6 个列表页共用、错页数据误导用户」列低—中危，不夸大为高危。
- **证据一（静态·确凿）**：`usePagination.ts:16-29`——`:17` `if (page !== undefined) currentPage.value = page` 立即写页码；`:21` `await fetchFn(currentPage.value, pageSize.value)`；`:23-24` 返回后无条件 `data.value = body.data?.items || []`、`total.value = body.data?.total || 0`；`:27-29` `finally { loading.value = false }`。全函数**无请求序号自增、无序号比对、无 AbortController、无 in-flight 守卫**；`:32-36` `onPageChange` 转调 `fetch`，同型无保护。静态锚 S1（`?raw` 解析真实源码 fetch 函数体）实测 `hasCounter=false`、`hasGuard=false`、`ok=false`，翻红。
- **证据二（行为·真实生产 composable 实证）**：离线用例 A1——并发 `fetch(1)`（慢）/ `fetch(3)`（快），先 settle 新请求（page3）后 settle 旧请求（page1），断言最终 `data` 仍为 `['page3-data']`。实测 `expected [ 'page1-data' ] to deeply equal [ 'page3-data' ]`——旧请求把列表覆盖回第 1 页、`total` 同步回写为旧值，`calls=[1,3]` 证明两个请求确实都发出。两轮原始输出一致（evidence 第一/第二轮）。
- **影响**：用户快速从第 1 页翻到第 3 页时，如果第 1 页请求较慢后返回，列表会先显示第 3 页再跳回第 1 页内容（页码指示器与列表可能不一致）；筛选条件变化与翻页叠加时同理。六个消费页面共用同一 composable，形态一致。属展示层错乱，刷新即恢复，不破坏数据。
- **复现**：`cd web && PATH=/home/incast/.local/node22/bin:$PATH ./node_modules/.bin/vitest run src/composables/zz_repro29.test.ts --reporter=verbose`（临时测试已删，原始输出存档 `evidence/pagination-race-repro.txt`）。
- **整改**：见 §4 刀1——请求序号门闩（`let requestSeq = 0`，fetch 入口 `const seq = ++requestSeq`，回写/catch/finally 均先判 `seq === requestSeq` 再动状态）。

### V-02 · `loading` 提前归位与陈旧错误污染（低危 · 状态指示失真）

- **级别**：阅读档 **低危**。同根因的另两种后果，影响限于状态指示器短暂失真，比 V-01 更轻（用户可能转运中看到错误提示或短暂可操作）。
- **证据（行为·真实生产 composable 实证）**：
  - A2——并发 `fetch(1)`（快）/ `fetch(3)`（慢），旧请求先 settle 时最新请求仍在途，断言 `loading === true`。实测 `expected false to be true`——`:27-29` `finally` 无条件清 `loading`，界面提前结束 loading 态、允许用户在请求未完成时再次交互。
  - A3——并发 `fetch(1)`（抛错）/ `fetch(3)`（在途），旧请求抛错后断言 `error === null`。实测 `expected 'stale-error' to be null`——`:25-26` `catch` 无条件写 `error`，陈旧请求的失败污染了最新请求的错误状态（即便最新请求随后成功，`error` 只在下次 fetch 入口才被清空）。
- **影响**：用户在翻页过程中可能看到「列表已加载完」的假象并提前操作，或看到上一页请求的失败提示后当前页其实正常返回。均为短暂误导，无持久状态改变。
- **整改**：见 §4 刀1——`catch` 与 `finally` 同样纳入序号门闩，只有最新请求可写 `error`/`loading`。

### F-01 · 设计层无「前端并发请求回写」权威口径（信息 · 设计空白）

- `docs/31` 全库 grep `分页` / `竞态` / `请求序号` / `loading` 的结果：`§34.11.19`（`:42058-42067`）只规定后端列表端点的 `page`/`size`/`sort`/`keyword` 参数规范；`:86245` 的 `P2-09` 仅挂账「usePagination 12+ 页面渐进·UI 回归成本」；其余「竞态」命中全在后端 TOCTOU/发布流水线定时器章节。**没有任何一处规定前端异步加载的并发回写语义**（仅最新请求可写状态、loading 随最新 settle 归位、陈旧错误丢弃）。
- 与 27 篇（设计明定断线重连而实现有 latch）、28 篇（§59.32 早有卸载清理口径）不同：**本篇是设计空白而非实现偏离**。因此刀2的设计锚须新增通用铁律（顺延编号），不能引用既有条目；定案阶段按 27/28 范式不改 `docs/31` 正文，列为刀2待实施项。
- 这也解释了为何 6 个消费页面与 composable 本身都没有防并发意识：口径从未落盘，靠开发者记忆——与 §59.26/§59.43「知道该统一不等于不会漏」同型。

### F-02 · 六个消费页面均无并发守卫，且 composable 零单测（信息 · 边界登记）

- 6 个消费页面的 `pagination.fetch()` / `pagination.onPageChange()` 调用点全部裸调（`ReseedTaskList` 5 处 fetch + 分页器 change、`FingerprintList` 3 处、`DownloaderList` 5 处、`SubscriptionList` 5 处、`FilterRuleList` 1 处、`SeedingTorrentList` 5 处），无一处检查 `loading`、无防抖、无请求取消。
- 可达路径确凿：`ReseedTaskList.vue:23` 分页器 `@change` 直接调 `onPageChange`，`:497/509/519/529` 是增删改后的 `fetch()`；`SeedingTorrentList.vue:123` 的 `watch(filters, ..., { deep: true })` 在筛选变化时触发 `fetch(1)`，与手动翻页可叠加；`FingerprintList.vue:35` 分页器 change 带 `!searchMode` 条件，`:118/131` 为删除后重拉。这些入口天然可并发。
- 全仓 `find web/src -iname '*pagination*'` 无任何测试文件、`grep -rn 'usePagination' web/src` 无 `*.test.ts` 引用——composable 零单测覆盖，是竞态长期未被拦截的直接原因（静态锚 S3 锁定 6 页面覆盖面，阳案 B1-B3 提供可落地的单测骨架）。
- 边界登记：本篇不逐页面改造消费点（门闩集中在 composable 内即可全覆盖），也不追求全仓其它异步回写形态的穷举（如各页面自建的 `handleSearch`）——那属于独立候选，不在本篇范围。

## 3. 正交性与设计权威

- 与 **25（前端 Token 刷新排队）**：25 管 `api/client.ts` axios 拦截器里等待 token 刷新的排队 Promise（`reject` 通道），本篇管 `composables/usePagination.ts` 内业务响应的回写门闩——不同文件、不同资源、不同失败模型，正交。
- 与 **27（WS `stopped` 门闩）**：27 管 Pinia WS store 的连接状态机（latch 无复位阻断重连），本篇管 HTTP 分页请求的响应回写——一为连接生命周期、一为请求响应时序，正交。
- 与 **28（发布页卸载 timer）**：28 管组件卸载后 `setTimeout`/递归轮询的清理，本篇管组件存活期间并发 fetch 的回写——同为前端可用性审计，但一个是「生命周期结束后的悬挂回调」、一个是「生命周期内的请求竞态」，正交。
- 与 **26（SetupAdmin 状态机）**：后端管理员初始化门闩，分处前后端，正交。
- **设计权威空白**：见 F-01。本篇整改需新增设计铁律（刀2），不是实现对齐既有设计——这是与 27/28 篇的关键差别，定案时已如实标注，不虚构「设计早有口径」。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 角色分工（承 23 篇更正铁律）：审计方只出本文档与证据；代码由业主实施并提交推送；审计方再按 §5 口径独立复审，不采信业主自报证据。代码基线冻结在 `c3b40c76`（生产源码自 `1ed0ecde` 未变）。修复形态以阳案 B1-B3 的同构门闩为标杆。

**刀 1｜`usePagination.ts` 引入请求序号门闩（根修）**

- 在 composable 实例内声明闭包变量 `let requestSeq = 0`（每次调用 `usePagination()` 独立计数，6 个页面实例互不干扰）。
- `fetch(page?)` 内：`:17` 写 `currentPage` 之后、`:18` `loading.value = true` 之前插入 `const seq = ++requestSeq`。
- `:21-24` 成功回写前加门闩：`if (seq !== requestSeq) return`（旧请求的 `data`/`total` 一律丢弃）。
- `:25-26` `catch` 内写 `error` 前加同样的 `if (seq !== requestSeq) return`（陈旧失败不污染最新请求）。
- `:27-29` `finally` 改为 `if (seq === requestSeq) loading.value = false`（只有最新请求 settle 才结束 loading；注意 JS `finally` 在 `return` 后仍执行，所以这里必须用条件判断而非裸赋值）。
- `onPageChange`（`:32-36`）转调 `fetch`，自动继承门闩，**无需单独改动**；复审须确认其确实走门闩路径。
- 不改：函数签名、`defaultSize = 20`、对外暴露的响应式字段集合、6 个消费页面的调用方式、API 响应结构。
- 诚实边界（验收时登记）：门闩只**丢弃**旧响应、不取消在途 HTTP 请求，带宽与服务端查询开销仍在；如需取消属增强项（AbortController），不并入本篇最小修复。

**刀 2｜阴阳双锚 + 静态形态锚 + 设计锚**

- 行为阴阳锚（针对真实生产 `usePagination`）：阴案 A1（旧响应覆盖 `data`/`total`）、A2（旧请求先 settle 清 `loading`）、A3（陈旧失败污染 `error`）当前翻红——整改后三条应转绿；阳案 B1/B2/B3（同构门闩版）常绿，作为整改形态标杆与可落地单测骨架。
- 静态形态锚（针对真实源码文本，`?raw`）：S1 检测 fetch 函数体「有序号自增 + 回写前 `if (seq !== requestSeq) return` + `finally` 内条件清 loading」，当前 `ok=false` 翻红、整改后应转绿；S2 注入自证锚（对源码文本注入门闩后重跑解析转绿，证明锚非恒红虚锚，取证阶段已实证）；S3 六消费页面覆盖锚（锁定覆盖 6 个页面，防「只改 composable 却漏掉某页面走独立路径」的误判）。
- 设计锚：`docs/31 §59` 顺延新增一条通用铁律：「凡含 `await` 的异步回写函数（composable / store action），必须以请求序号或等价门闩保证仅最新请求可写回响应式状态；`loading`/`error` 必须随最新请求的 settle 才归位，陈旧请求的响应与失败一律丢弃。」静态锚引用该条目作为设计依据，防「文档口径缺失→后续新 composable 重犯」（23 篇教训）。按 27/28 范式定案阶段不改正文，列为刀2实施项。

**刀 3｜三阴性 A/B/C 审计方独立实跑（复审阶段）**

- A（删序号自增）：把 `const seq = ++requestSeq` 改为 `const seq = 1`（或等价去自增）→ 行为阴案 A1 翻红（旧响应重新覆盖）+ 静态锚 S1 翻红（无自增形态），精确复现 V-01 原形态。
- B（删回写门闩）：保留序号自增但删掉 `await` 后 `if (seq !== requestSeq) return` → 行为阴案 A1 翻红，证明门闩本身（而非自增）是防覆盖的关键。
- C（回退 `finally`）：把 `finally` 的条件清 `loading` 改回无条件 `loading.value = false` → 行为阴案 A2 翻红，证明 loading 门闩被锚锁死、防回退。
- 每轮备份→注入→跑锚→复原→SHA256 逐轮一致→终态回绿；不采信业主自报证据。三阴性分别对应三刀的不同保护面（序号源/回写门/状态归位），互为特异性验证。

## 5. 复审口径（用户实施后执行）

- 逐处 diff 核对刀1-3 与 §4 一致；灵魂四问（边界安全：序号溢出——JS Number 安全整数范围内页面生命周期内请求数远小于 2^53，不构成实际风险；实例隔离——6 个页面各自 `requestSeq` 独立；`onPageChange` 路径经门闩）；本篇纯前端改动，无 Go 侧验证。
- 前端验证：`npm test`（全量，27 篇基线 93 tests）、`npx vue-tsc -b`（必须带 `-b`）、`npm run lint`（0 error）。
- 静态锚 S1 转绿 + S2 注入自证仍有效 + S3 六页面覆盖锁定；行为阴案 A1-A3 由红转绿 + 阳案 B1-B3 常绿；三阴性 A/B/C 逐条翻红 + 每轮复原 SHA256 一致 + 终态回绿。
- 复审须确认门闩同时覆盖 `fetch` 与 `onPageChange` 两条入口，不能只保护 `fetch(1)` 直调路径；并确认 6 个消费页面未引入绕过门闩的独立加载逻辑。
- 生产文件 SHA256 前后一致（审计方不改代码）；工作区干净；证据归档 `evidence/pagination-race-audit-verification.txt`。
- 等价形态宽容：静态锚基于文本形态，业主若用 AbortController + generation 计数器等**语义等价**但命名/写法不同的实现，复审按语义判定通过、不得因文本差异误报；此时三阴性注入点须相应调整并如实记录。

## 6. 未验证 / 推断边界（不宣称）

- 真实用户「快速换页」「筛选与翻页叠加」的实际发生频率、是否已有投诉或告警——未取证，不宣称生产事故。
- 真实浏览器网络条件下的请求时序分布、旧请求晚返回的实际概率——离线用可控 Promise 编排证明「可发生」，「多常发生」未测量。
- 门闩不取消在途请求，带宽/服务端查询浪费仍在（最小修复边界，非缺陷遗漏）；AbortController 增强未纳入本篇。
- 其它 composable / 页面自建的异步回写（如各页 `handleSearch`）是否存在同型竞态——未做全仓穷举，本篇聚焦 `usePagination` 与其 6 个消费页面，不宣称全清。
- 序号溢出的理论边界（超过 2^53 后 `++` 精度丢失）——页面生命周期内不可达，属纯理论登记，不构成实际风险。

## 证据索引

- 原始输出：`evidence/pagination-race-repro.txt`（命令 + 时间 + 工具版本 + 阴案 A1-A3 翻红 / 阳案 B1-B3 + 静态锚 S1-S3 全绿 verbose 结果 + 两轮原始输出一致 + 生产七文件 SHA256 前后一致）。
- 工具版本：`evidence/tool-versions.txt`（本轮追加 29 篇精读段：node v22.23.5 / vitest 4.1.6）。
- 设计权威核查：`docs/31-模块设计决策记录.md:42058-42067` §34.11.19 分页参数统一规范（仅后端参数）、`:86245` P2-09 usePagination 渐进挂账——均无前端并发回写口径，属设计空白（F-01）。
