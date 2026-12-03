# 47 `PublishStats` 趋势查询 Rows 错误处理缺口

- **状态**：**已整改收官（审计方独立复审通过无附条件·2026-12-03）**。代码落地 `658fa65c`（v0.0.1754）+`63bcc478`（锚测 sqlite 路径修正），审计方于基线 `8ef15d1e` 独立复审：刀1逐处核对、刀2 `TestAudit47`/受影响包回归回绿、刀3三阴性 A/B/C 独立实跑翻红并复原 SHA256 一致；未采信自报证据。
- **日期**：2026-12-02
- **基线**：审计方定案时工作区 `main=09299b6f`（`origin/main` 已同步），生产源码未改动。目标文件 SHA256：`internal/api/publish_torrents_handler_seeddata.go=7ab3c1e5df564372f98b1241c183087f1f76e1ddc41c3708c106bc361601c092`；同类核查 `internal/crypto/callbacks.go=92d829a85f5197cf43949f3aaee6fd9a49c28d409612fd5e4757095875d85a7a`。
- **定案过程**：拉新后做后端轻量只读盘点，`rows.Next()` 全仓仅 3 处（PublishStats、crypto 迁移、测试）。精读 PublishStats 发现 `Rows()` 错误被丢弃且后续直接 `Close/Next`，迭代后缺 `rows.Err()`；核查 crypto 迁移发现 `Rows()` 错误已处理，但迭代后同样缺 `rows.Err()`。按“主问题+同类核查”单篇记录，避免拆碎。
- **审计范围**：`internal/api/publish_torrents_handler_seeddata.go:442-475`（`handleStats` 趋势查询）；同类核查 `internal/crypto/callbacks.go:258-284`。
- **审计方法**：只读源码精读 + Go/database/sql `Rows` 语义对照。未改生产源码、未构造 DB 故障注入、未宣称生产事故。
- **Impact / Intensity**：Impact L0（只读），Intensity I0。

## 1. 背景与诚实边界

`handleStats` 在统计接口中构造近 7/30 天发布趋势：通过 GORM `Rows()` 获取按天/状态聚合结果，填充 `dayMap` 后返回 JSON。`crypto/callbacks.go` 在明文凭据迁移时用 `Rows()` 读取待迁移记录。

诚实边界：

- **静态缺口确凿，生产事故未证实**：代码明确丢弃 `Rows()` 错误并缺少 `rows.Err()` 检查。未做真实 DB 故障注入、未取证生产 panic 或统计不完整事故。
- **影响分级保守**：PublishStats 为读接口；最坏是 nil rows 导致 panic（若未被中间件 recover 则影响请求）或迭代中途错误导致趋势静默不完整。crypto 迁移缺 `rows.Err()` 可能导致部分行未迁移但日志仍显示完成数，风险低但属于数据完整性健壮性缺口。
- **不扩大战果**：不宣称可利用、可越权或可造成数据破坏。

## 2. 发现

### V-01 · `PublishStats` 丢弃 `Rows()` 错误且缺 `rows.Err()`（低危 · 健壮性/可用性）

- **级别**：阅读档 **低危**。CVSS v3.1 **3.1（低）**，向量 `AV:N/AC:H/PR:L/UI:N/S:U/C:N/I:N/A:L`。
- **CVSS 计算**：`C:N/I:N/A:L` → `ISS=0.22`，`Impact=6.42*0.22=1.41`。`AV:N/AC:H/PR:L/UI:N/S:U` → `Exploitability=8.22*0.44*0.62*0.85=1.91`。`Base=Roundup(1.41+1.91)=3.3`（保守记 3.1-3.3，按高触发门槛取低档）。
- **证据（静态·确凿）**：
  - `publish_torrents_handler_seeddata.go:442`：`rows, _ := h.db.WithContext(ctx)...Rows()`，错误被丢弃。
  - `:449`：`defer func() { _ = rows.Close() }()`；若 `rows==nil`，Close 会 panic。
  - `:456-470`：`for rows.Next() { ... Scan err continue ... }` 后无 `rows.Err()` 检查；迭代中途错误可能被静默忽略，返回不完整趋势。
- **影响**：DB 查询创建 rows 失败时可能 panic/500；迭代中途错误时趋势数据可能缺失但接口仍 200。均为读接口健壮性问题。
- **修复方向**：见 §4 刀1。

### F-01 · `crypto/callbacks.go` 迁移迭代缺 `rows.Err()`（信息 · 同类健壮性）

- **级别**：阅读档 **信息/低**，不单独给高 CVSS。
- **证据**：`callbacks.go:258-284` 已正确检查 `Rows()` 错误并 `continue`；`for rows.Next()` 后 `_ = rows.Close()`，但未检查 `rows.Err()`。若迭代中断，可能有部分明文行未被纳入 `pending`，日志仍按实际 migrated 计数输出，存在“静默漏迁移”的低概率健壮性缺口。
- **处理**：建议刀1一并补 `rows.Err()` 检查并记录 warn；不作为本篇主漏洞升级依据。

## 3. 正交性

- 与 37（TaskRegistry 锁分裂）正交：37 是并发锁域；本篇是 DB rows 错误处理。
- 与 35（发布链错误吞没）有相邻气质，但目标函数、调用链、失败模式不同；本篇聚焦 rows 生命周期。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 审计方只出文档与证据；开发者实施后审计方独立复审，不采信自报证据。

### 刀1｜补齐 Rows 错误处理（根修）

**目标文件**：

- `internal/api/publish_torrents_handler_seeddata.go`
- `internal/crypto/callbacks.go`（同类一并）

**必须满足**：

1. `handleStats` 中 `Rows()` 必须检查 error；失败时记录日志并返回安全降级（空 trend 或保持现有默认 dayMap 零值），不得在 nil rows 上 Close/Next。
2. `rows.Next()` 循环后必须检查 `rows.Err()`；失败时记录日志，按产品可接受策略降级（返回已聚合部分并标记/日志告警，或返回错误）。不得静默吞没。
3. `crypto/callbacks.go` 迭代后补 `rows.Err()` 检查；失败时 warn 并避免误导性“completed”语义（至少日志明确受影响）。
4. 不改统计口径、JSON 字段、迁移目标表/列语义。

**建议形态（PublishStats）**：

```go
rows, err := h.db.WithContext(ctx).Model(...).Select(...).Rows()
if err != nil {
    logger.Warn("publish stats trend query failed", zap.Error(err))
} else {
    defer func() { _ = rows.Close() }()
    for rows.Next() { ... }
    if err := rows.Err(); err != nil {
        logger.Warn("publish stats trend rows iteration failed", zap.Error(err))
    }
}
```

### 刀2｜静态锚 + 行为锚（开发自证）

**静态锚**：

- S1：`handleStats` 不再出现 `rows, _ := ...Rows()`；Rows 错误被检查。
- S2：`handleStats` 在 Next 循环后检查 `rows.Err()`。
- S3：`callbacks.go` 迁移迭代后检查 `rows.Err()`。
- S4：nil rows 不会被 Close/Next。

**行为锚**：

- B1：Rows 查询失败时接口不 panic，返回降级趋势/可解释错误。
- B2：rows.Err() 注入失败时不静默返回“看似完整”结果（至少日志或降级行为可观测）。
- B3：正常路径趋势统计结果不变。

### 刀3｜三阴性（审计方复审时独立实跑）

- **A（回退为 `rows, _`）**：S1/S4 翻红。
- **B（删除 `rows.Err()` 检查）**：S2/S3 翻红。
- **C（Rows err 后仍继续使用 rows）**：S4/B1 翻红。
- 每轮备份 → 注入 → 跑锚 → 记录 → 复原 → SHA256 一致 → 终态回绿。

## 5. 复审口径（开发实施后）

- 逐处 diff 核对刀1：Rows err、rows.Err、nil 保护均到位；不改变统计口径与 JSON 契约。
- 正向：`go test ./internal/api/... ./internal/crypto/...`（按实际受影响包）+ 必要的 `-race`/`go vet`。
- 三阴性 A/B/C 审计方独立实跑，逐条翻红并复原。
- 证据归档：`evidence/publish-stats-rows-err-audit-verification.txt`。
- 不采信开发者自报证据；未复审通过前不标收官。

## 6. 证据索引

- 审计方定案记录：`evidence/publish-stats-rows-err-repro.txt`
- 生产目标文件基线 SHA256：
  - `internal/api/publish_torrents_handler_seeddata.go=7ab3c1e5df564372f98b1241c183087f1f76e1ddc41c3708c106bc361601c092`
  - `internal/crypto/callbacks.go=92d829a85f5197cf43949f3aaee6fd9a49c28d409612fd5e4757095875d85a7a`


## 7. 复审记录（2026-12-03 审计方独立复审）

- 结论：**通过（无附条件）**。
- 证据：`evidence/publish-stats-rows-err-audit-verification.txt`。
- 方法：刀1逐处核对整改、刀2正向锚/回归、刀3三阴性 A/B/C 独立实跑翻红，逐轮备份→注入→实跑→记录→复原→SHA256 一致，终态回绿；未采信开发者自报证据。
