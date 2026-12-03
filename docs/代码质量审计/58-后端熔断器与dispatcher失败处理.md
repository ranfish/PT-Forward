# 58 后端熔断器与 dispatcher 失败处理

- **状态**：**已定案（精读完成 · 待启动三刀整改）**
- **日期**：2026-12-03
- **基线**：`55e15a83`（`main`）
- **审计范围**：`internal/dispatcher/`（circuit_breaker/client_selector/dispatcher）、`internal/event/`（dispatcher）相关失败处理。
- **审计方法**：精读 + 设计权威对照；未复用业主自报证据；本篇为**文档定案，纯文档零生产代码改动**。

> 本文为代码质量定点精读结论，不是安全评估结论。行号/统计为基线快照，实施前请重新定位。

## 1. 结论摘要

- 本次对后端熔断器与 dispatcher 失败处理深读检出：
  - **V-01（低 — 熔结器状态）**：`internal/dispatcher/circuit_breaker.go` in-memory 状态（failureCounts/openUntil/threshold=5/resetTimeout=5min）与 `Allow` 清理（`len(openUntil) > 50`）。
  - **V-2（低 — 失败处理）**：`internal/event/dispatcher.go` handler panic/err 处理（recover + lastErr）与 `internal/dispatcher` handler 失败 → notification 接线。
  - **V-3（Context）**：dispatcher 消费 ctx 来源。

## 2. 重点发现

### 2.1 V-01（低）熔断器状态与清理

- **证据**：`internal/dispatcher/circuit_breaker.go` — `Allow`/`RecordSuccess`/`RecordFailure`，`len(openUntil) > 50` 清理。
- **整改**：状态清理策略复核。

### 2.2（续）V-2（低）dispatcher 失败处理与通知接线

- **证据**：`internal/event/dispatcher.go` — recover/lastErr；`internal/dispatcher/dispatcher.go` — handler failed → notifyService。
- **整改**：失败聚合语义。

### 2.3（续）V-3（Context）dispatcher ctx 来源

- **证据**：`internal/event/dispatcher.go` — `Dispatch(ctx, …)` 传 ctx。
- **整改**：Context 铁律对齐。

## 3. 整改建议（三刀骨架，待启动）

- **刀1**：熔断器状态清理（V-1）。
- **刀2**：失败聚合语义（V-2）。
- **刀3**：Context 对齐（V-3）。

## 4. 验证建议

- Go 包内测试（circuit breaker/dispatcher）。

## 5. 本次未覆盖

- 未深挖 client_selector 选择策略。

## 6. 后续方向

- 待启动三刀整改（用户定题方向 N-8）。
