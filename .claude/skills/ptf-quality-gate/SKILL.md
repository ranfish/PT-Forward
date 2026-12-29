---
name: ptf-quality-gate
description: 'PT-Forward 代码改动后质量门禁细节：灵魂四问（nil 安全/边界安全/go vet+go test 回归/前端构建）+ 常见易错点表。强制清单与回归审核以 AGENTS.md 为准，状态对照 docs/当前任务焦点.md。Use when: 完成任何代码修改之后、git commit 之前、代码审核或回归审核时、排查改动是否遗漏检查项、GORM 错误处理与 JSON 命名规范疑问。'
---

# PT-Forward 质量门禁（灵魂四问 + 回归审核）

> 强制清单与回归审核的**权威版本在 `AGENTS.md`**；本 skill 只补充执行细节与易错点，冲突时以 `AGENTS.md` 为准。
> 回归审核的状态对照文件是 `docs/当前任务焦点.md`（版本/主线/进行中/观察项）。

每次代码改动后必须逐条过完本门禁，不可跳过。全部通过后才可进入部署（见 skill: ptf-deploy）。

## 前置

先过 `AGENTS.md` 的「每次代码改动后强制清单」与「回归审核与灵魂四问」，再按本 skill 展开细节。

## 灵魂四问

### 1. nil 安全

- 所有指针返回值是否检查了 nil？
- map 查找是否有 ok 判断？
- type assertion 是否用了 comma-ok 模式？

### 2. 边界安全

- 空输入 / 空 DB / context 取消 / 并发锁竞争等边界情况是否处理？
- `context.WithTimeout` 后是否都调了 `cancel()`？
- 锁是否有嵌套导致死锁风险？

### 3. 回归通过

`go vet` + `go test` + `vue-tsc -b` + `eslint` + `vitest` 是否全部通过？

- 后端：`go vet ./internal/... ./cmd/pt-forward/` + `go test ./internal/... -count=1 -timeout 180s`
  - **不要**用 `go vet ./...`（`cmd/verify-pieces-hash` 有已知冲突会报错）
  - **删除代码后**必跑 vet，确保测试文件不引用已删符号
- 前端：`vue-tsc -b --noEmit` + `npx eslint src/` + `npx vitest run`（在 `web/` 下执行，PATH 前置 `/home/<user>/.local/bin`）

### 4. 前端构建

本次改动是否涉及 `web/` 目录？

- 如果是 → 必须 `vite build → cp -r web/dist frontend/dist → go build`，三步缺一不可
- `vue-tsc`/`eslint` 只是验证，**不是构建**。`go build` embed 的是 `frontend/dist`，不是 `web/src`。跳过构建 = 前端改动不生效

## 常见易错点（历史教训）

| 场景 | 规则 |
|------|------|
| GORM `Updates`/`Update` | 必查 `.Error` 并处理（243 实测 760 次静默失败的教训，§59.56） |
| API 专用 struct 新增字段 | 在已用 camelCase 的 struct（`updateSiteRequest`、`siteResponse`、`downloaderResponse` 等）中必须用 camelCase，否则前端反序列化失败；Go model JSON tag 保持 snake_case |
| 前端字节/速率显示 | 必须 `import { formatBytes / formatSpeed } from '@/utils/format'`，ESLint 硬约束禁止私有副本（§59.43） |
| 长任务（截图/批量获取） | 脱离 HTTP 生命周期，否则 context canceled（§59.51） |

## 回归审核 finding 输出格式（四段式）

每条 finding 必须写全四段（每段 1–2 句），带 `file:line` 定位：

1. **是什么**：这一处代码在做什么。
2. **问题**：什么输入或场景会导致什么错误结果。
3. **最小修复**：能解决问题的最小改动。
4. **不修的后果**：跳过这项会怎样。

模板：

```
N. **<标题>** (`path/to/file.go:Lxx-Lyy`)
   - **是什么**：...
   - **问题**：...
   - **最小修复**：...
   - **不修的后果**：...
```

## 全部通过后

→ 进入 `ptf-deploy`（编译部署流程）。
