# 53 后端主链Context边界与后台任务错误处理

- **状态**：**已定案（精读完成 · 待启动三刀整改）**
- **日期**：2026-12-03
- **基线**：`f5f9ac82`（`main`）
- **审计范围**：`internal/publish/`、`internal/seeding/`、`internal/pusher/` 生产代码（主链面）；设计权威：`docs/31` Context 规则（附录A）、后台任务停机（02）、清理错误处理（35）。
- **审计方法**：精读 + 设计权威对照；未复用业主自报证据；本篇为**文档定案，纯文档零生产代码改动**。

> 本文为代码质量定点精读结论，不是安全评估结论。行号/统计为基线快照，实施前请重新定位。

## 1. 结论摘要

- 本次对后端主链（publish / seeding / pusher）Context 边界与后台任务错误处理扫出：
  - **V-01（Context）**：`context.Background()` / `context.WithTimeout(context.Background(), …)` 等在主链内出现（`artifact_generator.go:51/549-550`、`bdinfo_queue.go:178`、`seeding/engine.go:204-209/306-314`、`seeding/flush.go:184`）。
  - **V-02（后台任务/资源）**：`artifact_generator.go:159 go func` 后台任务；`:313-337` `_ = os.RemoveAll(tmpDir)` 清理错误吞没。
  - **V-03（死代码/错误吞没）**：`var _ = …` dead-code 形态（`publish/consumer.go:53`、`seeding/consumer.go:542`、`seeding/contract.go:89`、`pusher/pusher.go:334-335`）。

## 2. 重点发现

### 2.1 V-01（低 — Context 边界）主链 Background/timeout 用法

- **证据**：`internal/publish/artifact_generator.go:51`（`ctx := context.Background()`）/`:549-550`（无 ctx 需求时用 Background）；`internal/publish/bdinfo_queue.go:178`（`context.WithTimeout(context.Background(), budget)`）；`internal/seeding/engine.go:204/209`、`internal/seeding/flush.go:184`（Background）。
- **影响**：与 Context 铁律（附录A）口径比对；后台任务/队列经 Background 持有，停机取消链需复核。
- **整改**：Context 边界收口。

### 2.2（续）V-02（低 — 后台任务/资源）artifact_generator 后台任务 + 清理错误吞没

- **证据**：`internal/publish/artifact_generator.go:159 go func`；`:313-337` `_ = os.RemoveAll(tmpDir)`（含 defer）。
- **整改**：后台任务接停机/ctx；清理错误处理。

### 2.3（续）V-03（低）dead code / 错误吞没形态

- **证据**：`var _ = fmt.Sprintf` / `var _ = rule.DownloadUploadRatioOf` / `var _ = httpclient.DrainBody` / `var _ = strings.TrimSpace`。
- **整改**：清理/治理。

## 3. 整改建议（三刀骨架，待启动）

- **刀1**：Context 边界收口（V-01）。
- **刀2**：后台任务/清理错误处理（V-02）。
- **刀3**：dead code/错误吞没治理（V-03）。

## 4. 验证建议

- Go 包内测试 + vet；回归 publish/seeding/pusher。

## 5. 本次未覆盖

- 未做全链路复核；notification（A）、event/pusher（A 延伸）、publish raw name（35）已分篇。

## 6. 后续方向

- 待启动三刀整改（用户定题方向 N-3）。
