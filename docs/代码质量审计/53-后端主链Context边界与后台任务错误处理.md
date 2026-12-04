# 53 后端主链Context边界与后台任务错误处理

- **状态**：**精读交叉核验收官（v0.0.1782·V-01 全销案+V-02 点1 销案/点2 小修+V-03 设计锚销案+孤儿清理）**
- **日期**：2026-12-03
- **基线**：`f5f9ac82`（`main`）
- **审计范围**：`internal/publish/`、`internal/seeding/`、`internal/pusher/` 生产代码（主链面）；设计权威：`docs/31` Context 规则（附录A）、后台任务停机（02）、清理错误处理（35）。
- **审计方法**：精读 + 设计权威对照；未复用业主自报证据；本篇为**文档定案，纯文档零生产代码改动**。

> 本文为代码质量定点精读结论，不是安全评估结论。行号/统计为基线快照，实施前请重新定位。

## 1. 结论摘要

- **精读交叉核验（2026-12-04·v0.0.1782）后三发现大半销案**：
  - **V-01 → 全销案（五点全有注释+定案链）**：`artifact_generator.go:51`（配置读取 ctx 占位——settings GetBool 签名要求·快操作无取消需求）/`:549-550`（**注释明示**「无 ctx 需求·Rehost 内部有自身超时」）；`bdinfo_queue.go:178`（**§59.568 刀1 定案明文**——批量后台类·预算自适应 max(30min, size÷6MB/s×1.3)·脱离调用方 ctx 是设计决策〔调用方 ctx 均不适配 5-11min 长任务〕）；`seeding/engine.go:204-209`（**§59.563 刀C 定案**——rootCtx nil 安全读取·附录A §2.5）；`seeding/flush.go:184`（§59.563 刀C 同款·测试形态兜底）。「口径待比对」比对完成=全部对齐。
  - **V-02 → 点1 销案+点2 小修**：点1（:159 go func）**销案——分类错误**：函数内 fan-out/fan-in 并行（miCh 缓冲 1·同函数消费·ctx 传播 ✓）·非脱离请求的后台任务（附录A「后台任务接停机」不适用——它随调用方 ctx 生死）。点2（3 处 `_ = os.RemoveAll`）**小修**：补 `removeTmpDir` helper（错误 Warn 可见——磁盘异常早期信号〔243 有磁盘问题史〕·附录A §2.6 对齐）+清单外同型收编（screenshot.go:122 同包同语义）。
  - **V-03 → 设计锚销案+孤儿清理**：`seeding/contract.go:91`（**注释明示编译期断言**「确保 rule 包语义单点在 seeding 侧可达（双路径一致性）」——设计锚·53 篇列 dead code 未读注释）；其余三文件 4 行（publish/seeding consumer `var _ = fmt.Sprintf`+pusher `var _ = httpclient.DrainBody`/`var _ = strings.TrimSpace`）=重构残留孤儿 import 锚——**已清理**（删 var _ +孤儿 import·编译期即锚·零行为影响）。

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

## 3. 核验后处置（原三刀骨架改判为一刀）

- **刀1（合并）**：①removeTmpDir helper 收编 4 处（artifact_generator×3+screenshot.go 清单外同型——Warn 可见）②孤儿锚清理 3 文件 4 行（contract.go:91 设计锚**保留**）。
- **原刀1（V-01）→ 全销案**：五点全有注释+定案链（§59.568/§59.563/附录A §2.5）——「Context 边界收口」零改动。
- **原刀2 点1 → 销案**：函数内并行非后台任务（分类错误）。

## 4. 验证建议

- Go 包内测试 + vet；回归 publish/seeding/pusher。

## 5. 本次未覆盖

- 未做全链路复核；notification（A）、event/pusher（A 延伸）、publish raw name（35）已分篇。

## 6. 后续方向

- 待启动三刀整改（用户定题方向 N-3）。
