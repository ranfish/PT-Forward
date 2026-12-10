---
name: ptf-deploy
description: 'PT-Forward 编译部署流程：先提交后部署铁律、部署检查清单、后端/前端构建脚本（go 全路径/CGO_ENABLED=1/版本号 ldflags）、systemd 用户服务重启、打 tag 发布（触发 Docker 镜像 + GitHub Release）、OTA 兼容（Restart=always）、环境隔离规则（29 可操作/生产只读）。Use when: 编译、部署到开发环境 29、重启服务、发布新版本、打 tag、OTA 更新、检查服务状态、Docker 镜像发布。'
---

# PT-Forward 编译部署

## 部署铁律（最高优先级，违反=事故）

1. **先提交后部署**：`git commit + push` 必须在编译/部署**之前**完成。代码必须在 git 历史中先于部署生效。**禁止先部署后提交**
2. **环境隔离**：
   - 开发只在开发机 **29**（`systemctl --user restart pt-forward`，端口 8765）
   - 可 SSH 到生产环境（249/243/65/12/pt30/242/22）做**只读**诊断（日志/磁盘/Docker 状态/DB 查询）
   - **禁止**在生产环境编译、修改代码或数据；生产更新由用户自行执行（`docker compose pull && up -d` 或 OTA）
3. **部署脚本必须裸跑**（输出禁一切管道——详见下节「部署脚本裸跑铁律」）：`deploy-all.sh`/`build-*.sh`/`release-tag.sh` 调用时**禁止** `| grep`/`| tail`/`| head`/`| wc` 等任何管道——管道会把脚本拦截的 `exit 1` 吞成管道尾命令的 0（**假部署绿**）。Agent 工具链对长输出自动截断留全文，**无需手动 tail**。

## 部署检查清单（每次部署前逐条过，不能跳过）

- [ ] 灵魂四问全部通过？（见 skill: ptf-quality-gate）
- [ ] `git status` 是否有未提交的改动？→ 有则先 commit + push
- [ ] 部署脚本调用形态 = **裸跑或 pipefail+显式退出码**？（无任何 `| tail`/`| grep` 管道）
- [ ] 需要打 tag 吗？→ `git tag vX.X.X && git push origin vX.X.X`
- [ ] 本次是纯后端改动？→ 不需要 vite build
- [ ] 本次涉及 `web/`？→ 必须 vite build → cp dist → go build（三步缺一不可）

## 环境与工具（易错）

| 项 | 值 |
|----|----|
| Go | `/home/<user>/.local/go/bin/go`（v1.25，系统 PATH 中无 go，**必须全路径**） |
| Node | `/home/<user>/.local/bin/node`（v22，系统 Node 18 不兼容） |
| CGO | 后端编译必须 `CGO_ENABLED=1` |
| DB | `data/pt-forward.db`（SQLite） |
| 服务 | `systemctl --user restart pt-forward`（用户级 systemd，端口 8765） |
| 版本号 | ldflags 必含 `-X main.version=$(git describe --tags --always --dirty)`，源码默认值 `"dev"` |

## 部署链单入口（Agent 调用铁律）

Agent 部署一律调 deploy-all.sh（**禁止**手工串联三脚本 + 管道截断输出——调用侧管道吞退出码已四次事故[§59.157/159/163×2]）：

```bash
bash .claude/skills/ptf-deploy/scripts/deploy-all.sh              # 全链：前端→后端（仅 29）
bash .claude/skills/ptf-deploy/scripts/deploy-all.sh --backend-only   # 仅后端（29）
bash .claude/skills/ptf-deploy/scripts/deploy-all.sh --frontend-only  # 仅前端构建（不部署 29 服务，后续走全链）
```

判定：最后一行 `✅✅ 部署链全完成` = 真成功；失败即断链绝无此行。前端改动 hash 变化验证仍保留（index-*.js 前后对比）。

⚠️ §59.244：**deploy-all 不触任何生产环境**（243/fnos/PT30/249 等一律用户自行 OTA）。下方"部署到 243"为历史脚本保留，与 §59.244/AGENTS 环境隔离铁律冲突时以铁律为准——Agent 勿用。

## 部署脚本裸跑铁律（§59.670 四刀教训·2026-12-10）

**机制**：shell 管道 `cmd | tail` 的退出码 = **尾命令**的退出码（tail 恒 0）——脚本自身为拦截失败而 `exit 1` 时，调用侧看到的仍是 0。四层构建（vet→test→build→restart）任何一层失败都会被管道吞掉 → **假部署绿**：以为部署成功，实际二进制没更新/测试没过/服务没起。

**历史**：§59.157/159/163×2 四次事故（tail 漏网三轮·build-backend sqlcheck 门 exit 1 被吞·版本由 build-frontend 的 go build 掩盖）；§59.670 四刀（2026-12-10）agent 连续四次 `| tail` 调用 deploy-all——形式违反·靠「✅✅ 判定行+数据级验证+CI」三道兜底未成事故（机制防住了人）。

**❌ 错误形态**（都真实出现过）：

```bash
bash .claude/skills/ptf-deploy/scripts/deploy-all.sh --backend-only 2>&1 | tail -12
bash .claude/skills/ptf-deploy/scripts/deploy-all.sh 2>&1 | tail -8
bash .claude/skills/ptf-deploy/scripts/build-backend.sh | grep -E 'ok|FAIL'   # 同族
```

**✅ 正确形态**（二选一）：

```bash
# ① 裸跑（推荐——Agent 工具链对长输出自动截断+全文留存·无需手动 tail）
bash .claude/skills/ptf-deploy/scripts/deploy-all.sh --backend-only 2>&1

# ② 必须过滤时：pipefail + 显式退出码检查
set -o pipefail
bash .claude/skills/ptf-deploy/scripts/deploy-all.sh 2>&1 | tee /tmp/deploy.log
rc=$?
[ $rc -ne 0 ] && echo "❌ 部署失败 rc=$rc" && exit 1
```

**成功判据**（管道下同样有效·但仍必须裸跑或 pipefail）：输出末行 `✅✅ 部署链全完成`（全链）/`✅ 后端部署完成`（backend-only）——**判定行存在 ≠ 可省退出码检查**（判定行在管道截断下也可能来自缓存错觉）。

**防再犯三件套**（机制不靠记忆）：
1. 调用形态进部署检查清单（上面已加）
2. 长输出焦虑的正解 = Agent 工具链自动截断（不存在「必须 tail 才能读」的场景）
3. 部署后数据级验证兜底（health 版本端点=运行的二进制）——但它是兜底不是替代

## 后端验证与部署（纯后端改动）

一条命令完成（vet → test → build → restart）：

```bash
bash .claude/skills/ptf-deploy/scripts/build-backend.sh
```

等价手动步骤：
1. `go vet ./internal/... ./cmd/pt-forward/`（**不要**用 `./...`）
2. `go test ./internal/... -count=1 -timeout 180s`
3. `CGO_ENABLED=1 /home/<user>/.local/go/bin/go build -ldflags "-s -w -X main.version=$(git describe --tags --always --dirty)" -o pt-forward ./cmd/pt-forward/`
4. `systemctl --user restart pt-forward && sleep 2 && systemctl --user is-active pt-forward`

## 前端验证与部署（涉及 web/）

前端是 Go embed（`frontend/spa.go` 用 `//go:embed all:dist`），修改前端后必须重新构建并重新编译 Go 二进制才能生效：

```bash
bash .claude/skills/ptf-deploy/scripts/build-frontend.sh
```

等价手动步骤：
1. `cd web/ && rm -rf node_modules/.vite && PATH="/home/<user>/.local/bin:$PATH" ./node_modules/.bin/vite build`
2. `rm -rf frontend/dist && cp -r web/dist frontend/dist`
3. `CGO_ENABLED=1 /home/<user>/.local/go/bin/go build -ldflags "-s -w -X main.version=$(git describe --tags --always --dirty)" -o pt-forward ./cmd/pt-forward/`
4. `systemctl --user restart pt-forward && sleep 2 && systemctl --user is-active pt-forward`

## 打 tag 发布

```bash
bash .claude/skills/ptf-deploy/scripts/release-tag.sh v0.0.XXX
```

- push tag 触发 CI：`docker-publish.yml`（GHCR + Docker Hub 镜像）、`release.yml`（GitHub Release 二进制，OTA 用）
- 镜像：`ghcr.io/ranfish/pt-forward:latest`（国外）/ `<作者>/pt-forward:latest`（国内）
- 生产环境更新由**用户自行执行**：OTA（前端侧栏 → 检查更新 → 立即更新）或 `docker compose pull && docker compose up -d`

## 部署到 243（开发验证环境，Docker）

```bash
bash .claude/skills/ptf-deploy/scripts/deploy-243.sh
```

- 前置：已 commit+push + 已跑 build-backend.sh（前端涉及另跑 build-frontend.sh）
- 流程：gzip+ssh 管道传输 → docker cp + 原子 mv → restart → 版本核对 + 前端资产 hash 比对（不一致即报错退出）

## systemd OTA 兼容（勿改坏）

`~/.config/systemd/user/pt-forward.service` 的 `[Service]` 段必须用 `Restart=always`（**不能**用 `on-failure`）：

- OTA 流程是"下载新二进制 → 校验 → 原子 rename → 主动 `exit 0` 等待 systemd 重启"，`on-failure` 不重启正常退出 → OTA 后服务永久停止、网页连不上
- 修改 service 配置后执行 `systemctl --user daemon-reload`
- `systemctl --user stop` 仍可正常停服务（`Restart=always` 只影响进程退出/崩溃，管理员 `stop` 不触发重启）
