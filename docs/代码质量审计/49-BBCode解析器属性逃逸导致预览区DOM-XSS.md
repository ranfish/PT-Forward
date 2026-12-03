# 49 `BBCode` 解析器属性逃逸导致预览区 DOM XSS

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `8ef15d1e`（v0.0.1756），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据；保持“机制已复核、未做端到端外部响应注入/真实浏览器 XSS 取证”的诚实边界。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=7a70edb7`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：
  - `web/src/utils/bbcode.ts=667db52c68a44bcb0b937e53e674f0971dc0ab5b2180b1c0cad95d85855ec771`
  - `web/src/views/publish/CrossSeedPanel.vue=9cc86dbce7c867d0c44152c272b840f1fc87286287220b3722d70c4f7698ecca`
  - `internal/api/manual_forward_handler.go=00229e5b99f721ed7c8bf90902ff4a4d88d2c422dfbff6397929ae2b9e215c74`
- **定案过程**：拉新后换方向扫前端 HTML 汇聚点，全仓 `v-html` 仅 `CrossSeedPanel.vue:99` 一处；其数据由 `parseBBCode` 生成，而该解析器声称“先转义 HTML 特殊字符（防止 XSS）”却只转义 `& < >`，未转义双引号。精读替换链 + 用真实模块跑 Node22 复核，确认 `[url]/[url=]/[img]` 三个捕获组可携带 `"` 逃逸属性。
- **审计范围**：`web/src/utils/bbcode.ts`（转义与 url/img 替换）；汇聚点 `web/src/views/publish/CrossSeedPanel.vue:99,563,788,791`；上游描述来源 `internal/api/manual_forward_handler.go:232`。
- **审计方法**：只读源码精读 + 数据流追踪 + 本地 Node22 直接加载真实 `bbcode.ts` 模块复核。未改生产源码、未做端到端外部响应注入、未宣称生产 XSS 事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0/I1（本地离线复核）。

## 1. 背景与诚实边界

`parseBBCode()` 把 PT 站常见 BBCode 渲染成 HTML，供交叉做种面板的“渲染视图”预览。函数第一步做 HTML 转义，注释宣称用于防 XSS；随后用字符串替换把 `[url]`、`[url=]`、`[img]` 等标签转成 `<a href=...>` / `<img src=...>`。模板用 `v-html` 把结果插入 DOM，默认视图即 `'rendered'`。

诚实边界：

- **机制确凿，端到端利用未证实**：用真实模块复核，含双引号的 BBCode 会生成可执行的 `onerror`/`onmouseover` 属性。但审计方未构造外部 PTGen/源站响应并完成一次真实浏览器执行，不能宣称已发生生产 XSS。
- **可达性依赖上游描述是否受控**：预览正文来自种子配置的 `description` 与服务端 `rendered_description`。`manual_forward_handler.go:232` 会把外部 PTGen 的 `RawBBCode` 直接回填 `form.description`，是一条可疑的不可信输入路径；该路径能否被攻击者操控未端到端核实。若最终仅管理员自填描述，则退化为“自伤型”，严重度应在复审时下调。
- **影响面在管理端浏览器上下文**：成功时可在已登录管理员的同源上下文执行脚本；不涉及服务端数据写入或越权接口调用本身。
- **本项为防御纵深缺口**：无论上游是否已受控，解析器“防 XSS”的公开契约已被违反，应修复。

## 2. 发现

### V-01 · `parseBBCode` 未转义双引号，`[url]/[url=]/[img]` 可逃逸属性注入事件处理器（中危 · 前端存储/反射型 DOM XSS 风险）

- **级别**：阅读档 **中危**。CVSS v3.1 **4.8（中）**，向量 `AV:N/AC:L/PR:H/UI:R/S:C/C:L/I:L/A:N`；若上游不可信描述路径被证实，`PR` 可下调、评分上升（见 §1 边界）。
- **CVSS 计算**：`C:L/I:L/A:N` → `ISS=1-(1-0.22)(1-0.22)=0.3916`。Scope Changed → `Impact=7.52*(0.3916-0.029)-3.25*(0.3916-0.02)^15≈2.727`。`AV:N/AC:L/PR:H(SC:0.50)/UI:R` → `Exploitability=8.22*0.85*0.77*0.50*0.62≈1.668`。`Base=Roundup(1.08*(2.727+1.668))≈4.8`。
- **证据一（静态·确凿）**：
  - `bbcode.ts:11-13` 仅转义 `&`→`&amp;`、`<`→`&lt;`、`>`→`&gt;`，**未处理 `"`**；同文件 `:9` 注释称“先转义 HTML 特殊字符（防止 XSS）”。
  - `bbcode.ts:46` `[url]`：捕获组 `https?:\/\/[^\]]+`，替换进 `<a href="$1" ...>`。
  - `bbcode.ts:48` `[url=...]`：同样捕获组，替换进 `<a href="$1" ...>`。
  - `bbcode.ts:51` `[img]`：捕获组 `https?:\/\/[^\]]+`，替换进 `<img src="$1" ...>`。
  - `CrossSeedPanel.vue:99` `v-html="previewRenderedDesc"`；`:563` 默认 `previewDescMode='rendered'`；`:788/:791` 用 `parseBBCode` 生成该值。
  - 数据来源：`CrossSeedPanel.vue:434`（种子详情 `d.description`）、`:744`（refresh intro 回填）；`manual_forward_handler.go:232` 把 `ptgen.RawBBCode` 直接作为 `description` 返回。
  - 仓库内无 DOMPurify/sanitize-html 兜底（全仓检索无命中）；`SecurityHeaders` 的 CSP 仅挂在 `/api` 路由（`router.go:621-630`），`frontend/spa.go` 提供 SPA 时不加 CSP，故预览页不受 `default-src 'none'` 保护。
- **证据二（机制复核·真实模块）**：用 Node22 直接加载 `bbcode.ts` 复现，输入含 `"` 的三种标签均逃逸出事件属性。证据见 `evidence/bbcode-attribute-escape-repro.txt`：
  - `[img]https://evil.example/x.png"onerror="alert(1)[/img]` → `<img src="https://evil.example/x.png"onerror="alert(1)" ...>`（加载失败自动触发）。
  - `[url]https://evil.example/"onmouseover="alert(document.domain)[/url]` → `<a href="https://evil.example/"onmouseover="alert(document.domain)" ...>`。
  - `[url=https://evil.example/"onmouseover="alert(1)]click[/url]` → 同上注入。
- **影响**：若不可信 BBCode 进入预览，脚本在管理员浏览器同源上下文执行，可读取页面数据、以管理员身份发起同源请求；`[img]` 形态无需额外交互即可触发。
- **修复方向**：见 §4 刀1。

## 3. 正交性与设计权威

- 与 38/40-48 正交：本项是 HTML 渲染安全，不是异步回写竞态或 DB rows 错误处理。
- 与既有审计无重复：全仓此前无 BBCode/XSS 篇目。
- 设计权威：函数内注释“防止 XSS”即既定安全契约；本篇为实现未满足该契约，不新增设计正文。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜输入转义补齐属性边界（根修）

**目标文件**：`web/src/utils/bbcode.ts`

**必须满足**：

1. 在 BBCode 标签替换**之前**的初始转义阶段，补充双引号转义：`"`→`&quot;`（并建议同步 `'`→`&#39;`，覆盖单引号属性场景）。
2. 保证 `[url]`、`[url=...]`、`[img]` 的替换结果中，属性值不再可能包含原始 `"`；可保留现有 `[^\]]+` 捕获，但输入已在第一步转义。
3. 不改变合法输入（不含引号的常规 `[url]/[img]/[b]/[size]/[color]`）的输出语义；`[color=([#\w]+)]`、`[size=(\d+)]` 仍维持受限字符集。
4. 不引入 `v-html` 之外的新 HTML 汇聚点；不改模板结构。
5. 可选加固：预览侧保留 `parseBBCode` 唯一出口，不新增 `innerHTML` 路径。

**建议形态**：

```ts
let html = text
  .replace(/&/g, '&amp;')
  .replace(/</g, '&lt;')
  .replace(/>/g, '&gt;')
  .replace(/"/g, '&quot;')
  .replace(/'/g, '&#39;')
```

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`parseBBCode` 初始转义包含 `"`（及 `'`）到实体的映射。
- S2：`[url]/[url=]/[img]` 三个替换仍存在且不再能携带原始双引号进入属性。
- S3：`CrossSeedPanel.vue` 仍只有 `:99` 一个 `v-html` 汇聚点，且内容仍来自 `parseBBCode`。

**行为锚**：

- B1：`[img]https://x/y.png"onerror="alert(1)[/img]` 渲染结果不含 `onerror=` 属性（引号被实体化）。
- B2：`[url]https://x/"onmouseover="alert(1)[/url]` 与 `[url=...]` 形态渲染结果不含 `onmouseover=` 属性。
- B3：合法 `[img]https://x/y.png[/img]`、`[url]https://x[/url]`、`[url=https://x]文字[/url]`、`[b]/[i]/[u]/[size=5]/[color=#ff0000]` 渲染输出与整改前一致（逐字节比对）。
- B4：含 `&`、`<`、`>` 的普通文本仍被正确转义，不出现双重转义回归。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（回退双引号转义）**：B1/B2/S1 翻红。
- **B（把双引号转义移到标签替换之后，或只转义 `& < >`）**：B1/B2/S2 翻红。
- **C（仅对 `[img]` 做白名单、漏 `[url]`）**：B2/S2 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：初始转义包含 `"`/`'`；三处替换未被绕过；合法输出不变。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 建议新增 `bbcode` 单测覆盖 B1-B4；审计方复审时独立复跑。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/bbcode-attribute-escape-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。
- 若开发者/业主确认上游描述不可被外部影响，复审时可在文档中下调严重度，但 S1/S2 静态锚仍应保持。

## 6. 证据索引

- 审计方定案记录：`evidence/bbcode-attribute-escape-repro.txt`
- 生产目标文件基线 SHA256：
  - `web/src/utils/bbcode.ts=667db52c68a44bcb0b937e53e674f0971dc0ab5b2180b1c0cad95d85855ec771`
  - `web/src/views/publish/CrossSeedPanel.vue=9cc86dbce7c867d0c44152c272b840f1fc87286287220b3722d70c4f7698ecca`
  - `internal/api/manual_forward_handler.go=00229e5b99f721ed7c8bf90902ff4a4d88d2c422dfbff6397929ae2b9e215c74`
- 设计契约：`web/src/utils/bbcode.ts:9` 注释“先转义 HTML 特殊字符（防止 XSS）”
- 正交参考：审计 38/40-48（不同类问题）


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/bbcode-attribute-escape-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
