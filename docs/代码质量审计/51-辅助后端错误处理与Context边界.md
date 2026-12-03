# 51 辅助后端错误处理与 Context 边界

- **状态**：**已定案（精读完成 · 待启动三刀整改）**
- **日期**：2026-12-03
- **基线**：`b1e7d8ce`（`main`；含审计 37-49 归档 + 方向 A 定案合并）
- **审计范围**：`internal/` 辅助后台/查询服务包面扫：`metrics` / `health` / `watcher` / `cloudfp` / `bdinfo` / `comment` / `companion` / `coverage` / `stats` / `ptgen` / `screenshot`（生产代码，排除已由 01 Context / 05 DB / 09 HTTP / 24 fd / 27 WS / 33-36 timer / 37 TaskRegistry / 38-49 race+XSS 覆盖的包面）。
- **审计方法**：三路盘点后新方向定题；本轮为**辅助包面扫**（错误处理 `_ =` 吞没、Context 使用、资源关闭）；设计权威：`docs/31` Context 规则（附录A）、HTTP 边界（附录H）；未复用业主自报证据；本篇为**文档定案，纯文档零生产代码改动**。

> 本文为代码质量定点精读结论，不是安全评估结论。行号/统计为基线快照，实施前请重新定位。

## 1. 结论摘要

- 本次对辅助后端包面扫发现的**真问题集中且小**：
  - **V-01（低 — 错误处理）**：`internal/health/handler.go:71` 用 `_ = json.NewEncoder(w).Encode(resp)` 吞掉 HTTP 响应写入错误。
  - **V-02（低 — 错误处理/资源）**：`internal/cloudfp/service.go:216` 用 `_ = resp.Body.Close()` 吞响应体关闭错误；retry 循环中 `req.Body` 重放与读取顺序需复核。
  - **V-03（低 — Context）**：`internal/bdinfo/bdinfo.go:138/218` 对 `ctx` 做 `nil → context.Background()` 兜底并 `ctx.Err()` 检查 — Context 边界形态与既定 Context 铁律（附录A）口径待比对。
- 其余候选辅助包（metrics/watcher/comment/companion/coverage/stats/ptgen/screenshot 等）本轮扫检未检出新增真问题。

## 2. 重点发现

### 2.1 V-01（低 — 错误处理 · CVSS 3.3 低）HTTP handler 响应写入错误吞没

- **证据**：`internal/health/handler.go:71`：`_ = json.NewEncoder(w).Encode(resp)`。
- **影响**：健康检查响应写入失败被静默吞掉；与 HTTP 边界治理（09 附录H）既有结论同源但消费点未并案。
- **整改**：错误处理收口。

### 2.2（续）V-02（低 — 错误处理/资源）cloudfp 响应体关闭错误吞没 + retry 复核

- **证据**：`internal/cloudfp/service.go:216`：`_ = resp.Body.Close()`；retry 内 `req.Body = io.NopCloser(bytes.NewReader(body))`。
- **影响**：响应体关闭错误未纳入 lastErr；retry 重放逻辑边界待核对。
- **整改**：错误处理收口 + retry 复核。

### 2.3（续）V-03（低 — Context）bdinfo Context 边界

- **证据**：`internal/bdinfo/bdinfo.go:138/218`：`if ctx == nil { ctx = context.Background() }` + `if err := ctx.Err(); err != nil {...}`。
- **影响**：nil ctx 兜底与显式取消检查；与 Context 铁律（附录A §2/§3）口径比对。
- **整改**：按 Context 铁律校准。

## 3. 整改建议（三刀骨架，待启动）

- **刀1**：错误处理与资源边界收口（V-01/V-02）：handler 写入错误 + resp.Body 关闭错误 + retry 复核。
- **刀2**：Context 边界校准（V-03）：bdinfo nil-ctx 兜底形态与取消检查。
- **刀3**：辅助包面抽查（comment/companion/stats/ptgen/screenshot/metrics/watcher/coverage）错误处理一致性 — 本轮未检出新增，记为后续抽查项。

## 4. 验证建议

- Go 包内测试 + httptest；回归相关包。

## 5. 本次未覆盖

- 本次为辅助包面扫，未做完整事务/并发面复核；未覆盖 notification（方向 A 另篇）、event/dispatcher/pusher（A 延伸面）、publish/seeding/rss 主链。

## 6. 后续方向

- 待启动三刀整改（用户定题方向 N-1）；整改后按三刀独立复审。
