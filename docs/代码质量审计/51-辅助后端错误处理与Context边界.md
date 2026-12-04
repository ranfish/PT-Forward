# 51 辅助后端错误处理与 Context 边界

- **状态**：**精读交叉核验销案收官（v0.0.1780·三发现两个半销案+一清单外小修）**
- **日期**：2026-12-03
- **基线**：`b1e7d8ce`（`main`；含审计 37-49 归档 + 方向 A 定案合并）
- **审计范围**：`internal/` 辅助后台/查询服务包面扫：`metrics` / `health` / `watcher` / `cloudfp` / `bdinfo` / `comment` / `companion` / `coverage` / `stats` / `ptgen` / `screenshot`（生产代码，排除已由 01 Context / 05 DB / 09 HTTP / 24 fd / 27 WS / 33-36 timer / 37 TaskRegistry / 38-49 race+XSS 覆盖的包面）。
- **审计方法**：三路盘点后新方向定题；本轮为**辅助包面扫**（错误处理 `_ =` 吞没、Context 使用、资源关闭）；设计权威：`docs/31` Context 规则（附录A）、HTTP 边界（附录H）；未复用业主自报证据；本篇为**文档定案，纯文档零生产代码改动**。

> 本文为代码质量定点精读结论，不是安全评估结论。行号/统计为基线快照，实施前请重新定位。

## 1. 结论摘要

- **精读交叉核验（2026-12-04·v0.0.1780）后三发现两个半销案**：
  - **V-01 → 销案（仓惯例+设计默认）**：Encode 写侧错误吞没是仓内 7 处一致惯例（含 09 治理后主写入口 `api/response.go:21`——活证据）；写侧 Encode 失败=对端断连常态（响应头已写·服务端无可补救），与构造侧 Marshal 失败（数据问题·审计 50 刀1 V-5 所修）不同物；09 附录H 三条铁律不含写侧——原「与 09 同源」的说法不成立。改 1 处破坏 7 处一致性·收益负。
  - **V-02 → 两个子项销案+一清单外小修**：①`_ = resp.Body.Close()` 销案——net/http 官方语义：Body.Close 错误=连接不可复用提示非数据错误（Go 标准库 transport 自身忽略）；读侧 err 已正确处理（:219）。②retry 重放核验**正确**——`req.Body = io.NopCloser(bytes.NewReader(body))` 重置防御到位·GET 空 body 无害。③**清单外新发现（精读核验抓出）**：`io.ReadAll(io.LimitReader(resp.Body, 1<<20))` 读满上限时残余 body 未排空→连接不可复用（09「ReadBody+DrainBody 成对」铁律漏网点——09 收编 17 处裸 ReadAll 时此处因带 LimitReader 漏网）——已修（读满上限补 DrainBody+1<<20 提常量）。
  - **V-03 → 销案（附录A 白名单先例）**：附录A §2.5 明文「nil 兜底可保留……参见 bdinfo 先例」+§4 合理保留示例表直接列 `bdinfo.go 入参 nil 兜底 → 边界防御`；ctx.Err() 检查=01 建立的取消传播语义——「口径待比对」比对完成=完全对齐·改了反而违反设计。
- 其余候选辅助包（metrics/watcher/comment/companion/coverage/stats/ptgen/screenshot 等）本轮扫检未检出新增真问题——刀3 抽查保留为观察项。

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

## 3. 核验后处置（原三刀骨架改判）

- **刀1（原 V-01/V-02 收口）→ 销案 2.5 项+一小修**：V-01/V-02 Close/重放销案（见 §1）；唯一代码改动=cloudfp 残余 body 排空（读满 `maxRespBodySize` 补 `httpclient.DrainBody`+常量提升）+三锚（B1 上限截断+不挂/B2 小响应回归/B3 retry body 重放防回退）。
- **刀2（原 V-03 校准）→ 销案**：附录A 白名单先例·零改动。
- **刀3（辅助包面抽查）→ 保留观察项**：本轮未检出新增·后续按需抽查。

## 4. 验证建议

- Go 包内测试 + httptest；回归相关包。

## 5. 本次未覆盖

- 本次为辅助包面扫，未做完整事务/并发面复核；未覆盖 notification（方向 A 另篇）、event/dispatcher/pusher（A 延伸面）、publish/seeding/rss 主链。

## 6. 后续方向

- 待启动三刀整改（用户定题方向 N-1）；整改后按三刀独立复审。
