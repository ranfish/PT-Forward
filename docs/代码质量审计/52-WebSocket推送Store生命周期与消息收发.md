# 52 WebSocket推送Store生命周期与消息收发

- **状态**：**精读交叉核验收官（v0.0.1781·V-01 实施销案+V-02/V-03 销案/观察项）**
- **日期**：2026-12-03
- **基线**：`e82efd7f`（`main`；含审计 37-49 归档 + 方向 A/N-1 定案合并）
- **审计范围**：`web/src/stores/websocket.ts`、`web/src/stores/auth.ts`（token 来源）、`web/src/views/system/LogViewer.vue`、`web/src/views/dashboard/Index.vue`（`handleWSMessage`）、`web/src/layouts/MainLayout.vue` 接线。
- **审计方法**：精读 + 设计权威 `docs/31 §59.611`（审计 27 刀1：WS stopped latch）比对；前端 store 直读；未复用业主自报证据；本篇为**文档定案，纯文档零生产代码改动**。

> 本文为代码质量定点精读结论，不是安全评估结论。行号/统计为基线快照，实施前请重新定位。

## 1. 结论摘要

- **精读交叉核验（2026-12-04·v0.0.1781）后三发现一实施两销案/观察**：
  - **V-01 → 确凿实施（刀1）**：`onerror` 仅置 `connected=false` 零重连确凿（SSE 断开即死流·需手动切开关）。修：复用 v0.0.1779 通知流重连范式（close 原生重连+15s 延时重连+token gate 防 401 循环+disconnect/unmount 闸清 timer）。
  - **V-02 → 销案（滞回设计+仓内同型铁证）**：`>200 → slice(-100)` 是**滞回窗口**（hysteresis trimming——200 触发裁到 100·避免 cap=trim 时每消息数组分配抖动）；LogViewer 自身同型 `> maxLogs*2 → slice(-maxLogs)`（1000→500·maxLogs=500）+displayLogs computed 显示层另设防线——**双层设计清晰·非口径 bug**。按原建议「统一口径（cap=200 slice(-200)）」会引入每消息 slice·性能回退。
  - **V-03 → 观察项（三机制稀释·按需生长）**：52 篇表述「只于建连时读一次 token」**不准确**——WS `connect()` 每次重连重读 localStorage（token 更新后下轮重连自然生效）。真实缺口=token 过期+纯挂机无 API 调用时重连循环——但被三机制稀释：①WS auth 一次（连接期间 token 过期无影响）②重连指数退避 30s 封顶（非紧密循环）③任何 API 调用触发 401→refresh→localStorage 更新→下轮 WS connect 成功（自然恢复链）。闭环方案存在（client.ts onTokenRefreshed 钩子挂 WS 重建）但收益边际——纯挂机场景无真实投诉不预实施（按需生长纪律）。

## 2. 重点发现

### 2.1 V-01（中）LogViewer SSE 无自动重连

- **证据**：`web/src/views/system/LogViewer.vue`：`connect()`（EventSource 建立）、`onerror`（仅 `connected.value = false`）、`reconnect()`（定义但未调用）。
- **影响**：SSE 断开后日志流需手动刷新；与后端 SSE/WS 重连机制及前端 27（stopped latch）方向不同，属于前端侧自动恢复缺失。
- **整改**：自动重连调度（受 unmount/disconnect 闸）。

### 2.2 V-02（低）messages trim 不一致

- **证据**：`web/src/stores/websocket.ts`：`if (messages.value.length > 200) messages.value = messages.value.slice(-100)`。
- **整改**：统一 trim 口径（如 cap=200 则 slice(-200)，或 cap=100）。

### 2.3 V-03（低）WS 连接无 refresh→重连链

- **证据**：`web/src/stores/websocket.ts` `connect()` 读 `localStorage.getItem('pt-forward-access-token')；api client（§59.609 刀1）已有 refresh token 队列；WS store 未接入 refresh→重连。
- **整改**：token 过期重连链。

## 3. 核验后处置（原三刀骨架改判）

- **刀1（V-01）→ 已实施**：LogViewer SSE 自动重连（1779 范式复用——onerror close+15s 重连+token gate+disconnect 清 timer·手动开关操作与自动重连正交）。
- **刀2（V-02）→ 销案**：滞回 trim 设计（LogViewer 同型铁证）·零改动。
- **刀3（V-03）→ 观察项**：自然恢复链存在（WS auth 一次/退避封顶/API refresh 触发）·闭环方案（onTokenRefreshed 挂 WS 重建）留档按需生长——纯挂机+token 过期场景实证出现再修。

## 4. 验证建议

- vitest 静态锚（store 源码形态）+ 行为锚（EventSource mock 自动重连/trim）。

## 5. 本次未覆盖

- 未做端到端真实 WS 环境注入；未深挖 MainLayout/全局消费（dashboard handleWSMessage 之外的 topic 路由）。

## 6. 后续方向

- 待启动三刀整改（用户定题方向 N-2）。
