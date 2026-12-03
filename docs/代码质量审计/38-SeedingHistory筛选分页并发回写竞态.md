# 38 `SeedingHistory` 筛选分页并发回写竞态

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `d3b185be`（v0.0.1745），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据。
- **日期**：2026-12-01（预审） / 2026-12-02（重审定案）
- **基线**：审计方重审时工作区 `main=e3ddc2aa`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`web/src/views/seeding/SeedingHistory.vue=993cfd7dfeda0539a5ba05cf2ae5c5f32fd31fc5642131c6652e45f70d8e1f42`。
- **定案/重审过程**：先查设计权威 `docs/31 §59.614`（前端异步回写并发门闩通用铁律，审计 29 落盘）与审计 29/34/36 正交边界；再精读 `web/src/views/seeding/SeedingHistory.vue`，确认页面自建 `fetchData()`，未复用已修复的 `usePagination`。模板筛选/搜索/分页三入口直接调用 `fetchData()`；`fetchData()` await 后无条件回写 `records/total/sites/clients`，catch 无条件 `message.error`，finally 无条件清 `loading`。审计方用 Node22 做同构机制复核（临时脚本，未落盘）验证旧页晚返回覆盖新页与派生筛选项；原始摘要与边界记录在 `evidence/seeding-history-race-repro.txt`。
- **审计范围**：`web/src/views/seeding/SeedingHistory.vue:6-12,29,63-121`；API 调用 `web/src/api/seeding.ts:getHistory`；设计权威 `docs/31 §59.614`；正交参考审计 29（`usePagination`）。
- **审计方法**：只读源码精读 + 设计文档对照 + 本地同构机制复核。未改生产源码、未请求真实站点/用户数据、未做真实浏览器并发取证。结论限于源码形态与机制可达性，不宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0/I1（本地离线复核）。

## 1. 背景与诚实边界

`SeedingHistory.vue` 是独立历史列表页，自维护 `page/pageSize/filters/records/total/sites/clients/loading`。它没有复用审计 29 已整改的 `usePagination`，因此不自动继承“仅最新请求可写回”门闩。

诚实边界：

- **机制确凿，生产事故未证实**：源码存在无条件回写；审计方同构复核可稳定复现旧响应覆盖新状态。未取证真实用户投诉、错误页展示事故或频率。
- **影响限于前端展示一致性**：错页/错筛选结果、派生筛选项污染、loading 提前归位、陈旧失败提示，均不写后端、不改数据库；刷新可恢复。无保密性/完整性破坏证据。
- **真实浏览器取证未做**：本次按用户“暂停真实组件取证”边界，只做源码精读和本地同构机制复核。后续实施复审可补浏览器/Playwright 延迟编排证据。

## 2. 发现

### V-01 · `fetchData` 并发回写无门闩，旧响应可覆盖新筛选/新页（低—中危 · 前端展示一致性）

- **级别**：阅读档 **低—中危**。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:L/A:N`。
- **CVSS 计算**：`C:N/I:L/A:N` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:L/PR:L/UI:R/S:U` → `Exploitability=8.22*0.85*0.62*0.62=2.07`。`Base=Roundup(1.41+2.07)=3.5`。
- **证据一（静态·确凿）**：
  - `:6,9,12,29` 三类入口（筛选 select、搜索、分页）直接触发 `fetchData()`；`onMounted` 也直接调用。
  - `:96-119` `fetchData()` 无 `requestSeq/generation/AbortController`。
  - `:104-105` 无条件回写 `records/total`。
  - `:106-113` 从本次响应重建 `siteSet/clientSet` 并无条件回写 `sites/clients`，旧请求可污染派生筛选项。
  - `:114-116` `catch` 无条件 `message.error('加载历史失败')`，陈旧失败可误导当前最新请求。
  - `:117-118` `finally` 无条件 `loading.value = false`，旧请求先 settle 可提前结束 loading。
- **证据二（机制复核）**：审计方本地 Node22 同构脚本复现：新页先返回显示 B/total=1；旧页后返回覆盖为 A/total=100，`sites/clients` 也被旧响应覆盖，`loading=false`。证据摘要见 `evidence/seeding-history-race-repro.txt`。
- **影响**：用户快速切筛选/搜索/翻页时，列表可能短暂或最终回跳到旧请求结果；筛选下拉可被旧响应污染；loading/错误提示可能失真。刷新页面可恢复。
- **整改方向**：见 §4 刀1。在组件内加请求序号门闩，覆盖所有回写与副作用。

### F-01 · 29 已修复 composable 未被复用（信息 · 漏接）

- `usePagination` 已在 `docs/31 §59.614` 落地“仅最新请求可写回”铁律，但 `SeedingHistory.vue` 自建请求流程，未复用该 composable，属于修复后漏网页面，不是 29 回退。

## 3. 正交性与设计权威

- **与 29 正交**：29 修 `usePagination` composable 及其消费面；本篇是未复用 composable 的独立页面漏接。
- **与 33/34/36 正交**：这些是 timer/卸载/轮询生命周期；本篇是请求响应回写竞态。
- **与 37 正交**：37 为后端 TaskRegistry 锁分裂；本篇为前端页面状态竞态。
- **设计权威**：直接适用 `docs/31 §59.614` 通用铁律。本篇是**实现漏接既有设计**，不新增 docs/31 正文；如实施中发现需要页面级补充口径，再单独评估。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜组件内请求序号门闩（根修）

**目标文件**：`web/src/views/seeding/SeedingHistory.vue`。

**必须满足**：

1. 在 setup 顶层增加请求序号：`let requestSeq = 0`。
2. `fetchData()` 入口自增并捕获：`const seq = ++requestSeq`；设置 `loading=true` 前后位置可按现有语义，但必须保证最新请求判定覆盖后续回写。
3. `await seedingApi.getHistory(...)` 成功后，仅 `seq === requestSeq` 才回写 `records`、`total`、`sites`、`clients`；不得让旧请求重建派生筛选项。
4. `catch` 中仅 `seq === requestSeq` 才 `message.error(...)`；陈旧失败不得污染当前页面提示。
5. `finally` 中仅 `seq === requestSeq` 才 `loading.value = false`。
6. 不改 API 契约、字段名、筛选参数、表格列、`onMounted` 初次加载语义。可选增强（AbortController）不并入最小修复。

**建议形态**：

```ts
let requestSeq = 0
async function fetchData() {
  const seq = ++requestSeq
  loading.value = true
  try {
    const { data } = await seedingApi.getHistory({ page: page.value, pageSize: pageSize.value, ...filters } as any)
    if (seq !== requestSeq) return
    records.value = data.data?.items || []
    total.value = data.data?.total || 0
    // rebuild sites/clients only for latest response
    ...
  } catch {
    if (seq === requestSeq) message.error('加载历史失败')
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}
```

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`fetchData` 存在请求序号自增与最新请求判断。
- S2：`records/total/sites/clients` 回写受最新请求门闩保护。
- S3：`catch` 的 `message.error` 与 `finally` 的 `loading=false` 受最新请求门闩保护。
- S4：不引入 `usePagination` 强绑改造导致 API/模板语义变化（本篇允许最小组件内门闩）。

**行为锚**：

- B1：旧页慢、新页快，最终显示新页 `records/total/sites/clients`。
- B2：旧筛选慢、新筛选快，旧筛选结果不覆盖新筛选。
- B3：旧请求先 settle，`loading` 不提前归零；最新请求 settle 后才归零。
- B4：旧请求失败晚于新请求成功，不应弹出陈旧错误或污染新状态。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（删序号自增/固定 seq）**：旧响应可覆盖新响应，B1/B2/S1 翻红。
- **B（删回写门闩）**：`records/total/sites/clients` 被旧响应覆盖，B1/B2/S2 翻红。
- **C（回退 finally/catch 门闩）**：loading 提前归零或陈旧错误提示出现，B3/B4/S3 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：三入口、records/total/sites/clients、catch、finally 均受门闩保护。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/seeding-history-race-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方重审记录：`evidence/seeding-history-race-repro.txt`
- 生产目标文件基线 SHA256：`web/src/views/seeding/SeedingHistory.vue=993cfd7dfeda0539a5ba05cf2ae5c5f32fd31fc5642131c6652e45f70d8e1f42`
- 设计权威：`docs/31-模块设计决策记录.md` §59.614（前端异步回写并发门闩通用铁律）
- 正交参考：`docs/代码质量审计/29-usePagination并发回写竞态.md`


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/seeding-history-race-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
