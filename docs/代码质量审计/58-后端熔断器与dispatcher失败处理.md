# 58 后端熔断器与 dispatcher 失败处理

- **状态**：**精读交叉核验全销案收官（2026-12-04·三 V 区域描述·V-3 描述的是正确行为·零代码）**
- **日期**：2026-12-03
- **基线**：`55e15a83`（`main`）
- **审计范围**：`internal/dispatcher/`（circuit_breaker/client_selector/dispatcher）、`internal/event/`（dispatcher）相关失败处理。
- **审计方法**：精读 + 设计权威对照；未复用业主自报证据；本篇为**文档定案，纯文档零生产代码改动**。

> 本文为代码质量定点精读结论，不是安全评估结论。行号/统计为基线快照，实施前请重新定位。

## 1. 结论摘要

- **精读交叉核验（2026-12-04）后三 V 全销案——区域描述+零具体缺陷（凑数形态第 3 篇）**：
  - **V-01 → 销案（滞回+过期过滤——仓内滞回范式第 5 例）**：`len(openUntil) > 50` 触发批量清理·**只删已过期条目**（`now.After(until)`——健康条目保留）。与 LogViewer trim（1000→500）/ws messages（200→100）/限流 visitors（2x）同型——52/55 篇已定性先例。内存有界。
  - **V-2 → 销案（事件广播聚合语义=设计选择）**：recover() 捕 handler panic→包装 err 记 lastErr（不中断进程）✓+handler err→lastErr ✓+**循环不中断**（一个 handler 失败不阻断其它 handler——广播语义 vs fail-fast 是设计选择·lastErr 聚合返回）。notification 接线零=AGENTS.md 在案已知状态（「消费侧 Dispatch 接线仍零·按需生长」——审计 50 篇摸底实证）非本篇新问题。
  - **V-3 → 销案（描述的是正确行为）**：`Dispatch(ctx,…)→h.OnTorrents(ctx, events)`——**ctx 正确传播**（handler 拿到调用方 ctx·来源=rss engine 的请求/任务 ctx）。「dispatcher 消费 ctx 来源」未指出任何问题——传 ctx 本身就是 Context 铁律的正确形态。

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

## 3. 核验后处置（原三刀骨架全销案）

- **三刀全部销案**：滞回清理先例（第 5 例）/广播聚合语义设计/ctx 传播正确——零具体缺陷·零代码。

## 4. 验证建议

- Go 包内测试（circuit breaker/dispatcher）。

## 5. 本次未覆盖

- 未深挖 client_selector 选择策略。

## 6. 后续方向

- 待启动三刀整改（用户定题方向 N-8）。
