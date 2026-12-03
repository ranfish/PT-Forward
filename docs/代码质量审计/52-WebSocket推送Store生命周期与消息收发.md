# 52 WebSocket推送Store生命周期与消息收发

- **状态**：**已定案（精读完成 · 待启动三刀整改）**
- **日期**：2026-12-03
- **基线**：`e82efd7f`（`main`；含审计 37-49 归档 + 方向 A/N-1 定案合并）
- **审计范围**：`web/src/stores/websocket.ts`、`web/src/stores/auth.ts`（token 来源）、`web/src/views/system/LogViewer.vue`、`web/src/views/dashboard/Index.vue`（`handleWSMessage`）、`web/src/layouts/MainLayout.vue` 接线。
- **审计方法**：精读 + 设计权威 `docs/31 §59.611`（审计 27 刀1：WS stopped latch）比对；前端 store 直读；未复用业主自报证据；本篇为**文档定案，纯文档零生产代码改动**。

> 本文为代码质量定点精读结论，不是安全评估结论。行号/统计为基线快照，实施前请重新定位。

## 1. 结论摘要

- 推送链前端面本次深读覆盖 WebSocket store 生命周期/消息收发 + LogViewer SSE + dashboard 消费。
- **V-01（中 — 前端推送链生命周期）**：LogViewer 的 EventSource 缺少自动重连（onerror 仅置 `connected=false`，`reconnect()` 未挂接）。
- **V-02（低 — 消息收发）**：websocket store `messages` 上限与 trim 不一致（>200 才 trim，trim 到 `-100`）。
- **V-03（低 — 认证/生命周期）**：WS 连接只于建连时读一次 access token（localStorage），无 refresh token → 重连链；access 过期后重连携带过期 token。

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

## 3. 整改建议（三刀骨架，待启动）

- **刀1**：错误处理与自动恢复（V-01）：LogViewer SSE 自动重连 + disconnect/unmount 闸。
- **刀2**：消息收发与状态收敛（V-02）：trim 一致性 + error/connected 判定。
- **刀3**：认证过期重连链（V-03）：refresh→WS 重连。

## 4. 验证建议

- vitest 静态锚（store 源码形态）+ 行为锚（EventSource mock 自动重连/trim）。

## 5. 本次未覆盖

- 未做端到端真实 WS 环境注入；未深挖 MainLayout/全局消费（dashboard handleWSMessage 之外的 topic 路由）。

## 6. 后续方向

- 待启动三刀整改（用户定题方向 N-2）。
