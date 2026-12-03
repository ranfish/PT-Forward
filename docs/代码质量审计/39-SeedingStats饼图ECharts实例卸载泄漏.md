# 39 `SeedingStats` 饼图 ECharts 实例卸载泄漏

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `27869e07`（v0.0.1746），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2专项锚回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=d5c4b70e`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`web/src/views/seeding/SeedingStats.vue=c8790a5656e8a2a779a4a6281c5180f61cfb4297e7c024954c6809fc3175b3ce`。
- **定案过程**：拉新确认无新提交后，做轻量只读盘点（echarts init/dispose、add/removeEventListener、timer、异步回写形态）。发现 `SeedingStats.vue` 4 个 ECharts 实例中仅 2 个在卸载时 dispose；精读该文件确认 `todayPieChart/historyPieChart` 创建、resize、未 dispose 的静态形态。对照审计 33（timer 未清）与 36（卸载钩子注册时机）确认正交。
- **审计范围**：`web/src/views/seeding/SeedingStats.vue:275-278,300,337,374-378,382-397`。
- **审计方法**：只读源码精读 + 静态形态盘点。未改生产源码、未做真实浏览器内存 profiling、未宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0。

## 1. 背景与诚实边界

`SeedingStats.vue` 在页面内维护 4 个 ECharts 实例：速度趋势 `speedChart`、站点柱状 `siteChart`、今日上传饼图 `todayPieChart`、历史上传饼图 `historyPieChart`。组件已注册 `onBeforeUnmount` 清理 resize 监听和前两个图表，但漏清后两个饼图。

诚实边界：

- **静态泄漏形态确凿，实际内存影响未实测**：代码明确创建并持有 4 个实例，仅 dispose 2 个。未做浏览器 heap snapshot/长时间重复进出页面的内存曲线取证。
- **影响限于前端资源生命周期**：可能造成 SPA 会话内图表实例/DOM 监听残留、内存占用随重复进入增长；不影响后端数据、不写库、不越权。页面刷新可释放。
- **不属于 33/36 重复**：33 是 timer 未清；36 是异步初始化后注册卸载钩子失效；本篇是卸载钩子已生效但清理不完整。

## 2. 发现

### V-01 · `todayPieChart/historyPieChart` 卸载未 dispose（低危 · 前端资源泄漏）

- **级别**：阅读档 **低危**。CVSS v3.1 **3.5（低）**，向量 `AV:N/AC:L/PR:L/UI:R/S:U/C:N/I:N/A:L`。
- **CVSS 计算**：`C:N/I:N/A:L` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:L/PR:L/UI:R/S:U` → `Exploitability=8.22*0.85*0.62*0.62=2.07`。`Base=Roundup(1.41+2.07)=3.5`。
- **证据（静态·确凿）**：
  - `:275-278` 声明 4 个 `echarts.ECharts | null` 实例变量。
  - `:300,337,374,377` 分别 `echarts.init(...)` 创建 4 个实例。
  - `:382-387` `handleResize()` 对 4 个实例都调用 `resize()`，说明饼图实例是活动使用状态。
  - `:389-397` `onMounted` 注册 resize 监听；`onBeforeUnmount` 移除 resize 监听并 `dispose()` `speedChart/siteChart`，但**未 dispose `todayPieChart/historyPieChart`，也未置空**。
- **影响**：用户重复进入/离开做种统计页时，饼图 ECharts 实例可能残留，累计占用内存并保留对已卸载 DOM 的引用。影响限于当前浏览器会话，刷新可恢复。
- **修复方向**：见 §4 刀1。

## 3. 正交性

- **与 33 正交**：33 修 setInterval/轮询未清，本篇无新增定时器。
- **与 36 正交**：36 修卸载钩子注册时机，本篇钩子已在 setup 同步段注册。
- **与 29/38 正交**：29/38 是异步回写竞态，本篇是资源释放缺口。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜补齐饼图 dispose 与置空（根修）

**目标文件**：`web/src/views/seeding/SeedingStats.vue`

**必须满足**：

1. `onBeforeUnmount` 中在清理 `speedChart/siteChart` 的同一位置，补齐 `todayPieChart?.dispose(); todayPieChart = null; historyPieChart?.dispose(); historyPieChart = null;`。
2. 保持现有 `removeEventListener('resize', handleResize)` 与既有两图表 dispose 语义不变。
3. 不改图表初始化、数据请求、模板、ECharts option。

**建议形态**：

```ts
onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  speedChart?.dispose()
  speedChart = null
  siteChart?.dispose()
  siteChart = null
  todayPieChart?.dispose()
  todayPieChart = null
  historyPieChart?.dispose()
  historyPieChart = null
})
```

（若项目现有风格不对前两者置空，至少必须补齐后两者 dispose；推荐四者统一 dispose+置空，避免残留引用。）

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：源码中每个 `echarts.init` 创建的实例变量都在 `onBeforeUnmount`（或等效卸载路径）有对应 `dispose()`。
- S2：`todayPieChart` 与 `historyPieChart` 具备 dispose 与置空（或至少 dispose）。
- S3：`handleResize` 覆盖的实例集合与卸载清理集合一致。

**行为锚**：

- B1：组件 mount/unmount 多轮后，不出现已销毁实例的 resize/setOption 报错。
- B2：四图表功能回归：速度趋势、站点柱状、今日/历史上传饼图正常渲染。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（删 pie dispose）**：S1/S2 翻红，静态锚检出今日/历史饼图未清理。
- **B（只 dispose 不置空，若实现选择置空策略）**：S2 翻红或按约定检查引用残留；若实现不置空则此刀改为“删 removeEventListener/删整个 pie cleanup block”。
- **C（回退 onBeforeUnmount 为仅清 speed/site）**：S1/S3 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：四图表实例均在卸载时 dispose；resize 监听清理保持。
- 正向：`cd web && PATH=/home/incast/.local/node22/bin:$PATH npx vitest run <专项> && npx vitest run && npx vue-tsc -b && npm run lint`（0 error）。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/seeding-stats-echarts-dispose-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方定案记录：`evidence/seeding-stats-echarts-dispose-repro.txt`
- 生产目标文件基线 SHA256：`web/src/views/seeding/SeedingStats.vue=c8790a5656e8a2a779a4a6281c5180f61cfb4297e7c024954c6809fc3175b3ce`
- 正交参考：审计 33（timer 清理）、审计 36（卸载钩子注册时机）


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/seeding-stats-echarts-dispose-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
