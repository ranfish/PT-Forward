# 37 `TaskRegistry` 任务状态统计锁分裂竞态

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `1e50f742`（v0.0.1741），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2 `TestAudit37` -race/回归回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据。
- **日期**：2026-12-01（定案） / 2026-12-02（重审补全）
- **基线**：审计方重审时工作区 `main=499fe23c`（`origin/main` 已同步），生产源码未改动。取证基线 SHA256：`internal/scheduler/registry.go=f442701f7ac1e1804282f31bc3ec551f4ab8d8cbfc9c1144d3ad2e8078122432`、`internal/scheduler/registry_test.go=efefbccb467440c252ba8ab76f4ce8bd3e9cdad5ebe98cc997587741d1284469`、`internal/api/scheduler_handler.go=e08ce996b6847dae5737046225af1b8c9ff827417f5b6744c2e95265266ea75a`。
- **定案/重审过程**：先查设计文档 `docs/31 §33.2.32`/`§34.11.13`，确认 TaskRegistry 为全局定时任务权威，Scheduler API 暴露 `TaskEntry`。精读 `internal/scheduler/registry.go`（`:29-37` 双锁、`:107-120` Trigger、`:199-218` List/Get 裸返回、`:264-309` runTask 写运行态/统计）、`internal/api/scheduler_handler.go:55-73`（List/Get 直接序列化裸对象）。审计方在本地包内编写临时 race 测试（并发阻塞 handler + `Trigger` + `List/Get` 读取 `Running/LastRunAt/LastError/SuccessCount/ErrorCount/ConsecutiveErrors`），`CGO_ENABLED=1 go test -race -run TestAudit37StatsLockSplit -count=2 -v ./internal/scheduler` 两轮均检出 DATA RACE；临时测试取证后删除，工作区无生产代码改动。
- **审计范围**：`internal/scheduler/registry.go:29-37,107-120,122-196,199-218,264-309`；`internal/api/scheduler_handler.go:55-73`；现有测试 `internal/scheduler/registry_test.go`；设计权威 `docs/31 §33.2.32`、`§34.11.13`。
- **审计方法**：只读源码精读 + 设计文档对照 + 审计方独立 Go `-race` 复现。证据分层：静态锁域锚（确凿）+ 行为 race 锚（机制确凿）+ 正例锚（同包 `Paused/Schedule` 多数走 `mu`）。不宣称生产事故频率、统计失真已被观测或任务重复执行。
- **Impact / Intensity**：Impact L0（只读审计，不改生产源码/不碰生产）；Intensity I0/I1（本地离线 `-race`）。

## 1. 背景与诚实边界

`TaskRegistry` 用两把锁保护同一个 `*TaskEntry` 的不同可变字段：`mu` 保护 tasks map 与 `Paused/Schedule` 等注册表字段；`statsMu` 保护 `Running/LastRunAt/LastError/SuccessCount/ErrorCount/ConsecutiveErrors`。但 `List()`/`Get()` 只持 `mu.RLock()`，直接返回裸 `*TaskEntry` 指针给调用方；Scheduler API 再直接 JSON 序列化该对象。结果是读端与 `runTask()` 写端跨锁并发访问同一字段集合，构成 Go data race。

诚实边界：

- **机制确凿、事故未证实**：本地 `-race` 两轮稳定检出 DATA RACE，但未取证线上告警、用户可感抖动、统计失真事故、任务重复执行或服务不可用。
- **影响范围限于状态一致性/竞态未定义行为**：Go data race 属未定义行为；当前可观察风险主要是 Scheduler API 状态字段撕裂/不一致、`-race` 下测试失败、并发维护成本高。无证据表明可直接造成越权、数据删除或远程代码执行。
- **并发可达**：Cron 回调和 `POST /scheduler/tasks/{name}/trigger` 都进入 `runTask()`；`GET /scheduler/tasks`、`GET /scheduler/tasks/{name}` 读取同一对象。路径在认证后的管理面，不是死代码。
- **不改设计正文**：`docs/31 §33.2.32/§34.11.13` 定义职责与 API 暴露，不包含逐字段锁纪律；本篇定性为实现内部锁分裂，刀2 只要求实现对齐单一锁域/快照语义，不新增或改写 `docs/31` 正文。

## 2. 发现

### V-01 · `TaskEntry` 运行态/统计字段锁分裂，读端返回裸指针（低危 · 共享状态同步/一致性）

- **级别**：阅读档 **低危**。CVSS v3.1 **3.1（低）**，向量 `AV:N/AC:H/PR:L/UI:N/S:U/C:N/I:L/A:N`。
- **CVSS 计算**：`C:N/I:L/A:N` → `ISS=1-(1-0)*(1-0.22)*(1-0)=0.22`，`Impact=6.42*0.22=1.4124`。`AV:N/AC:H/PR:H/UI:N/S:U` → `Exploitability=8.22*0.85*0.27*0.85=1.603`，`Base=Roundup(min(1.4124+1.603,10))=3.1`。说明：Scheduler API 通常为认证管理面，故采用 `PR:H` 保守口径；若部署将其暴露给普通认证用户，可按 `PR:L` 上调评估，本篇不夸大为高危。
- **证据一（静态·确凿）**：
  - `internal/scheduler/registry.go:30-31` 声明 `mu sync.RWMutex` 与 `statsMu sync.Mutex`。
  - `:264-309` `runTask()` 在 `statsMu` 下读写 `Running`、写 `LastRunAt`、写 `LastError`、`ErrorCount`、`ConsecutiveErrors`、`SuccessCount`，并在 `Running==true` 时跳过。
  - `:199-218` `List()/Get()` 只持 `mu.RLock()`，直接 `append(result, entry)` / `return entry, nil`，返回裸 `*TaskEntry`。
  - `internal/api/scheduler_handler.go:55-73` `handleList/handleGet` 直接 `Success(w, list/entry)`，JSON 序列化会读取导出字段，包含 `LastError`。
  - 正例不对称：`Pause/Resume/PauseAll/Reschedule` 主要通过 `mu` 保护 `Paused/Schedule`；统计字段却拆到 `statsMu`，读端未接入。
- **证据二（行为·审计方独立 `-race`）**：临时测试 `internal/scheduler/zz_audit37_race_test.go`（取证后删除）并发阻塞 handler + `Trigger` + `List/Get` 读取全部可变统计字段。命令：`CGO_ENABLED=1 /home/incast/.local/go/bin/go test -race -run TestAudit37StatsLockSplit -count=2 -v ./internal/scheduler`。结果：两轮均 `DATA RACE`。观察到的写栈样本：`registry.go:291`（`Running=false`）、`registry.go:303`（`LastError=""`/成功分支统计写附近）；读栈样本：临时测试 `List/Get` 并发读取。原始输出已保存到 `evidence/taskregistry-stats-lock-repro.txt`（sqlite3 cgo warning 已过滤，关键 race 栈保留）。
- **影响**：Scheduler 状态 API 可能读到并发撕裂/不一致快照；`-race` 构建或测试会暴露数据竞争；后续维护若基于裸指针扩展读写，竞态面会扩大。未证实生产事故。
- **复现（审计方已执行，临时文件已删除）**：
  1. 在 `internal/scheduler` 新建临时测试，注册阻塞 handler 任务。
  2. goroutine A 调 `Trigger`；goroutine B 循环 `List/Get` 读取 `Running/LastRunAt/LastError/SuccessCount/ErrorCount/ConsecutiveErrors`。
  3. `CGO_ENABLED=1 go test -race -run TestAudit37StatsLockSplit -count=2 -v ./internal/scheduler`。
  4. 观察 DATA RACE；删除临时测试。
- **整改方向**：见 §4 刀1。根修必须统一可变字段锁域，并禁止裸 `*TaskEntry` 外泄。

### F-01 · `LastError` 漏列风险（信息 · 证据完整性）

- 旧草案只列 `Running/LastRunAt/SuccessCount/ErrorCount/ConsecutiveErrors`，漏掉 `LastError`。`LastError` 在 `runTask()` 的 `statsMu` 下写（`:293,303`），且通过 JSON 导出字段被 `List/Get` 读取，必须纳入同一锁域与锚覆盖。

### F-02 · 裸指针外泄是二次竞态面（信息 · 修复边界）

- 即使 `List/Get` 内部加锁读取，若仍返回原始 `*TaskEntry`，调用方在锁外读取/未来写入仍可绕过 Registry 锁域。修复不能只“读时加锁”，必须定义快照/拷贝语义或明确禁止外泄。

## 3. 正交性与设计权威

- **与 32 正交**：32 是 orphan handler 解锁后读共享字段 + ignoredPaths map；本篇是 scheduler TaskEntry 双锁分裂，锁对象、文件、业务域不同。
- **与 31/30/24 正交**：资源生命周期/句柄泄漏，不涉及调度状态锁。
- **与 29 正交**：29 是前端请求序号门闩；本篇是后端共享结构体并发读写。
- **与 18 正交**：18 管 channel owner/close/send 协议；本篇管普通字段锁域。
- **设计权威**：`docs/31 §33.2.32`（TaskRegistry 职责）与 `§34.11.13`（Scheduler API 暴露 TaskEntry）是接口权威；未规定字段锁实现。整改不得改变 API 字段语义、任务调度语义、成功/失败计数口径，只收敛同步实现。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施代码并提交后，由审计方独立复审。禁止采信自报“已测”。

### 刀1｜统一 `TaskEntry` 可变字段锁域，并返回快照（根修）

**目标文件**：`internal/scheduler/registry.go`（必要时仅调整 `internal/api/scheduler_handler.go` 的调用方式，但 API 响应字段语义不变）。

**必须满足**：

1. **单一锁域覆盖可变字段全集**：`Running`、`LastRunAt`、`LastError`、`SuccessCount`、`ErrorCount`、`ConsecutiveErrors`、`Paused`、`Schedule` 以及任何后续新增可变导出字段，都必须在同一明确锁域内读写。推荐方案：将 `statsMu` 职责并入 `mu`，或保留 `statsMu` 但所有触达这些字段的读写都只用它——不得混用。
2. **禁止裸指针外泄**：`List()`/`Get()` 不得返回可被调用方无锁读写的内部 `*TaskEntry`。应返回值拷贝快照（`TaskEntry` 或 `*TaskEntry` 指向新拷贝）或深拷贝后的副本；快照须包含 API 需要的导出字段，且 `LastRunAt` 等指针字段要避免共享可变指针语义问题（可复制值/新指针）。
3. **写端收口**：`runTask()`、`Trigger()` 的运行门闩检查、成功/失败统计更新、`Pause/Resume/PauseAll/Reschedule/Register` 对应字段更新，都要遵守同一锁域。不得出现“写在 statsMu、读在 mu”或反过来。
4. **不改语义**：任务重复运行跳过、成功/失败计数、连续错误、LastError、Paused、cron/reschedule、Stop drain 语义保持不变；API JSON 字段名/含义不变。
5. **不要只补 API 层**：不得只在 `scheduler_handler.go` 临时复制字段而保留 Registry 裸指针竞态。

**建议形态（任选其一，复审按语义判定）**：

- 形态 A：移除 `statsMu`，统一用 `mu`/`mu.RLock` 保护 TaskEntry 全部可变字段；`List/Get` 在锁内构造快照切片/对象返回。
- 形态 B：保留 `statsMu` 专管 TaskEntry 可变字段，但 `List/Get`、`runTask`、`Pause/Resume` 等所有触达这些字段的路径都只用 `statsMu`；map 结构仍可由 `mu` 保护时必须定义清晰嵌套顺序并避免死锁。此形态复杂度高，不推荐。

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚（建议放 `internal/scheduler/registry_race_test.go` 或现有测试文件，按仓库惯例）**：

- S1：`Registry` 不再出现跨域保护同一 TaskEntry 可变字段的双锁写读形态；至少能检出 `runTask` 写统计字段时所持锁与 `List/Get` 读时所持锁不一致的原形态。
- S2：`List/Get` 返回快照/拷贝，不直接返回内部 map 中的裸 `*TaskEntry`（允许返回新分配对象）。
- S3：快照/锁域覆盖可变字段全集：`Running,LastRunAt,LastError,SuccessCount,ErrorCount,ConsecutiveErrors,Paused,Schedule`（及未来新增可变导出字段）；静态或行为锚不得漏 `LastError`。`LastRunAt` 等指针字段快照不得共享可变指针。
- S4：`scheduler_handler.go` 仍通过 Registry API 获取数据，不自行无锁读内部字段。

**行为锚**：

- B1：并发阻塞任务 + `Trigger` + `List/Get`，`go test -race` 零 DATA RACE。
- B2：串行 `Trigger` 成功/失败计数、`LastError`、`ConsecutiveErrors`、`LastRunAt`、`Running` 归位语义不变。
- B3：`Paused` 任务 Trigger 返回 paused 错误且不执行；`PauseAll/Resume/Reschedule` 语义不变。
- B4：`List/Get` 返回快照后，调用方修改返回对象不影响 Registry 内部状态；快照字段值与同一锁域内读取一致。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（回退双锁原形态）**：恢复 `statsMu` 写、`mu.RLock` 读裸指针 → `-race` 应检出 DATA RACE；S1/S2 应翻红。
- **B（只加读锁不做快照）**：`List/Get` 在锁内读但仍返回内部裸 `*TaskEntry` → B4/快照锚应翻红；即使 `-race` 当下不报，也判不通过。
- **C（漏字段）**：快照/锁域漏掉 `LastError` 或 `ConsecutiveErrors` 等任一可变字段 → S3 或针对字段的行为/race 锚应翻红。
- 每轮：备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：锁域统一、快照返回、无裸指针外泄、API 字段语义不变。
- 正向：`CGO_ENABLED=1 go test -race ./internal/scheduler/... -count=1`、相关 `go test ./internal/api/...`（如受影响）、`go vet ./internal/scheduler/... ./internal/api/...`。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/taskregistry-stats-lock-audit-verification.txt`，记录命令、关键输出、SHA256、阴性结果、回绿结果。
- 不采信开发者自报证据；不把 37 标为收官直到审计方复审通过。

## 6. 证据索引

- 审计方重审 race 记录：`evidence/taskregistry-stats-lock-repro.txt`
- 生产目标文件基线 SHA256：
  - `internal/scheduler/registry.go=f442701f7ac1e1804282f31bc3ec551f4ab8d8cbfc9c1144d3ad2e8078122432`
  - `internal/scheduler/registry_test.go=efefbccb467440c252ba8ab76f4ce8bd3e9cdad5ebe98cc997587741d1284469`
  - `internal/api/scheduler_handler.go=e08ce996b6847dae5737046225af1b8c9ff827417f5b6744c2e95265266ea75a`
- 设计权威：`docs/31-模块设计决策记录.md` §33.2.32、§34.11.13（职责/API 权威；无字段锁纪律）。


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/taskregistry-stats-lock-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2 `CGO_ENABLED=1 go test -race ./internal/scheduler -run TestAudit37 -count=1 -v` 与 `go test ./internal/api -run Scheduler -count=1`、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
