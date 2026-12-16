# PT-Forward 项目 Agent 指令

> 本文件每次会话固定注入，只放**长期有效的强制规则**。易变状态见 `docs/当前任务焦点.md`；扩展细节见 `.claude/skills/`；历史决策见 `docs/31-模块设计决策记录.md`（grep `§59.X` 定位）。
> **权威顺序**：本文件强制项 > skills 扩展细节 > 其它文档。加载 skill 不替代本文件的强制项。

## Skills 索引（按需加载）

| skill | 用途 | 触发时机 |
|-------|------|---------|
| `ptf-dev-protocol` | 设计文档优先 + 复用优先 + 空态三问 + 真实组件离线驱动测试法 | 任何开发/修复/优化动手前 |
| `ptf-quality-gate` | 灵魂四问细节 + 易错点表 + 前端构建 | 代码改动后、commit 前 |
| `ptf-deploy` | 编译部署脚本 + 打 tag 发布 | 部署到 29、发版时 |
| `ptf-infra-notes` | mpv 编译/截图引擎/采集策略/CookieCloud/Playwright | 涉及基础设施时 |
| `pt-idx-ops` | PT-IDX 云端指纹服务运维 | 操作 PT-IDX 时 |

## 开发流程铁律（最高优先级）

任何开发、修复、优化，动手前必须先查设计文档：

1. `docs/31-模块设计决策记录.md`——grep 关键词定位，按需读 50-100 行上下文，禁止通读全文。
2. `docs/32-站点适配器设计/<站点>.md`——站点行为/标记/规则的权威定义；**涉站点问题必查该站文档**。
3. 站点表单映射改动：README「映射命名铁律」——`standard_key` 必须对齐 dict canonical，新建映射后全集 diff 比对。

```
查设计 → 有记录按设计实施（实现不符改实现，不绕过）→ 无记录先与用户定设计并落盘
      → 实施 → 灵魂四问 + 回归审核 → 偏差与新发现回写设计文档
```

反面案例（v0.0.606）：`extractFlags` 未查 §32/keepfrds.md 权威源，用 `Contains("禁转")` 扫声明文本 → 跨词伪命中、误标 3 个种子禁转。细节见 skill `ptf-dev-protocol`。

## 每次代码改动后强制清单（不可跳过）

1. **设计落盘**——改动记录到 `docs/31` 或 `docs/32`。
2. **灵魂四问**——nil / 边界 / 回归 / 前端构建，逐条过。
3. **先提交后部署**——`git commit + push` 之后才可编译部署。
4. **打 tag**（如需发版）并**盯 CI 到绿**——`gh run list` 确认 ci/release/docker 终态；push ≠ 交付完成（v0.0.1785 教训）。
5. **更新状态**——版本/任务状态变化时更新 `docs/当前任务焦点.md`。

## 当前任务焦点（新会话必读）

> 版本/主线/进行中/已收官索引/活跃观察项**全部**在 `docs/当前任务焦点.md`；本文件不重复承载，避免双源漂移。
> 每次发版或状态变化只更新该文件；回归审核以它为准。当前阶段：代码质量审计全案闭环，发布链/RSS 打磨与观察项推进中。

## 行为铁律（约束每次开发）

- **调 API 一律用 ops token**：只用 `.env` 的 `OPS_TOKEN_<环境>`（Bearer，一环境一个）；**禁止 admin 密码登录、禁止 reset-password**（v0.0.1523 事故）。未配 token 的环境，先请用户按三步配置，不走密码捷径。
- **全量覆盖端点禁止稀疏 payload 实测**：`sites/import` 是整行替换（`Select(siteImportFields)` 写 35 列含零值），缺省字段=清零。实测只用完整导出文件或专建站点（§59.318 附五）。
- **生产站实测禁止直接上传**：发布链验证只走 DryRun/正常发布流程；手工 takeupload 会创建真实种子且可能无权删除（修道院 id=3620 事故）。
- **发布链资产消费白名单**：发布只消费种子配置落库资产。网络动作仅允许 ①目标站交互（pre-audit/dedup/上传/下载新种）②下载器 RPC ③投递所需图片下载（封面 PosterURL + Tab3 截图，现场下载→内存 base64→投递即弃；合计 ≤6 张，单张失败降级；不开放其它图床）。其余外部 API 一律禁止；描述用 `assembleDescription` 本地组装（§59.458/§59.459 附二）。
- **发布四终态**：`pushed` / `pushed_existing`（302 权威 ID 自动推种）/ `existing`（信文案不信页面 ID，不推、走辅种）/ `failed`。`existing` 是终态非失败；人工重试幂等；自动链 3 次有界（可重试白名单 + R 段回置轮询 + 熔断 ≤2 轮 + `task.enabled` 门 + 间隔取站点配置；手动链纯人工）；§59.689。
- **上传判定二元化**：只接受成功页种子（302 最终 URL + `uploaded=1`）；禁止 body 通用提取（推荐位误推）；其它页面的种子属辅种业务。
- **幸运判据八条**：MI 唯一真相 / HDR Profile 语义 / 语言四通道 / 粤语复合 / 媒介 title 词优先 / 音频组合键 / 英语条件映射 / 映射完备——全文见 docs/31 §59.151 终局节。
- **站点下线=双 JSON 移除**：`supported_sites.json`（唯一权威，启动对账源）+ `data/sites.json` 同步移除；漏删=启动 fail-fast。启动对账每次把 DB 收敛到支持集（migration DELETE 已废弃，243 pt.cdy.skin 复活案）；导入导出双过滤；复活按新站重走接入（§59.512）。
- **新站骨架永不默认启用**：migration/seed 新增支持站点一律 `enabled=false`；只有用户自行添加凭证并启用才进「我的站点」（2026-09-04 定案；migration 33 修道院反例）。
- **系统级禁发剧集分集**（§59.424）：仅允许合集/完结/全集形态（`tv_series`/`animation`/`tv_shows`；动漫电影无 S/E 天然豁免）。放行任一：源站 `complete` 标签 ∨ 主标 `complete`/完结/全集/全季 ∨ 副标同词 ∨ 全集一集（E01∧eps=1）。挂归一后 PushOnly 之后（补推豁免）；纯代码零配置。
- **转存发布禁勾「首发」**：首发=PT 圈首次发布，站管/官组专属，转载者永不勾选（2026-09-02 定案）。
- **context 使用规范**：遵循 `docs/代码质量审计/附录A-Context使用规范.md`——Request=`r.Context` / Task=`serviceCtx`+超时 / Service=根 ctx 停机总闸 / Finalize=`Background`+短超时；后台任务接入停机、超时用命名常量、副作用错误不静默。
- **转存发布禁勾「禁转」类标签**（2026-11-23 定案）：禁转=「只在本站发布、不允许转载到其它站」，是站点/原发布者专属权力，转载者在任何目标站都无权勾选。与采集侧「禁转标志」同名不同物：标志是源站输入，由拦截链消费（§59.369/§59.548），真禁转走不到发布；标签是发布动作，永不投（四层防线：拦截链六处 + `tag_inferer` 无 canonical 键 + 55 站值集 label-only + 站点特化不投；§59.560）。
- **站点代理解析公共单点**：`site.ResolveSiteProxy(db,ctx,site)` + `httpclient.NewSiteHTTPClient`，禁止裸 client（§59.156）。
- **测试工具镜像禁入生产**：Playwright/浏览器测试镜像只在开发环境 29 拉取运行；生产（243/249/12/22/65 等）禁止 `docker pull` 测试工具镜像（243 曾遗留 playwright 3.6GB，已清理）。
- **新增发布终态纪律**（§59.546）：先在 `model/publish.go` 两常量登记（List=含 `existing`；Skip=不含，用户定案）→ 改锚 `publish_status_sets_test.go` → 再 grep 消费面。禁止手写裸终态清单（`TestNoBarePublishStatusList` 会拦）。
- **clients 表查询铁律**（§59.251）：按 UID 查下载器必须 `Where("id = ?", uid)`；`Where("name = ?")` 仅限真名字。uint 查 name=恒 miss 静默错。`clients.id` 永不复用；悬空引用由消费方失败容忍。
- **改代码禁用 python `str.replace`**（§59.681 附二/附三）：未命中零报错、文件原样写回、假绿发版（1871/1872 两版返工）。必须用 edit 工具（未命中显式报错）；确需批量脚本时逐处 `assert s.count(old) == 1`，模板从实际代码复制。同型=工具零反馈下的假设成功。

## 前端格式化规范（§59.43）

- 体积/速率一律 `import { formatBytes, formatSpeed } from '@/utils/format'`，禁止页面私有副本（toFixed/进制/后缀漂移）。
- ESLint `no-restricted-syntax` 硬约束已启用；`utils/format.ts` 本体豁免，非字节场景用 `eslint-disable-next-line`。
- 机制优先于记忆：§59.26 snake_case、§59.43 字节副本均为「知道但会漏」的实证。

## JSON 字段命名规范

| 场景 | 风格 | 示例 |
|------|------|------|
| Go model JSON tag | snake_case | `json:"supports_pieces_hash_api"` |
| API 专用请求/响应 struct（site/downloader 等） | **camelCase** | `json:"supportsPiecesHashApi"` |
| API raw map 响应（publish/seeds 等新 handler） | snake_case | `"info_hash": hash` |
| 前端 TS 类型 | 跟 API（struct 端点 camelCase，raw map 端点 snake_case） | — |

**核心规则**：在已使用 camelCase 的专用 struct（如 `updateSiteRequest`、`siteResponse`、`downloaderResponse`）中新增字段必须用 camelCase，否则前端反序列化失败。

## 站点角色术语（§59.369 + §59.593 权威）

- **源站**=种子初始发布站（官组首次发布；组→官组站映射即权利归属表）；**来源站**=获取种子信息的站（可能是源站或转载站，采集回退链终点）；**目标站**=官组可选（无官组=转载站）；源站/目标站可交叉。
- `is_source`「作为源站」=采集优先级标记（源站优先、转载回退；非能力硬门，有官组才能标记）。**`source_site` 存的是来源站**——名字错位系历史沿革，DB/JSON 契约稳定。
- **禁转权利模型**：仅初始发布者（组的官组站）有权禁转；gate 见 `NoTransferGateBlock`（标签/标题按组映射判身份，描述命中保守拦，转载站签越权不拦）。
- 源站适配=站点适配自然结果（能正确采集+有官组）；目标站适配=发布适配（一站一指令+长期维护）；未适配的站用户不可开目标站开关（`publish_supported` 门槛）。
- 源站适配必含禁转必检（§59.369 附）：能采集详情页标签+主/副标题头尾文字标注（描述域三层防线后命中保守拦）；验收用站内已知禁转种实测；`docs/32` 必须含禁转标记形态章节。纯官组/混合不做数据区分。

**settings 键名（§59.368）**：新键一律 snake_case（Go 常量 `setting.Key*`）；camel 遗留仅 `httpProxy`/`otaUseProxy`/`socksProxy`/`cookieCloudUrl`/`cookieCloudUuid`/`cookieCloudPassword`/`websocketEnabled`，仅在功能触碰时顺路迁移，禁止新增 camel 键。

## 环境信息

> 基础设施实际值见本地 `.env`（不入库），模板 `.env.example`；禁止把 IP/密钥写入仓库（§仓库安全-1）。

- **Go**：`/home/<user>/.local/go/bin/go`（v1.25；系统 PATH 无 go，必须全路径）。
- **Node**：`/home/<user>/.local/bin/node`（v22；系统 Node 18 不兼容）。
- **CGO**：后端编译 `CGO_ENABLED=1`。
- **DB**：`data/pt-forward.db`（SQLite）。
- **服务**：`systemctl --user restart pt-forward`（用户级，端口 8765）。
- **开发环境**：`$DEV_HOST`（.env），Agent 唯一可操作机器（编译/测试/部署/DB）。
- **生产环境**：`PROD_HOST_*`（.env），**禁止 Agent 直接操作**；243 另见 `$PROD_HOST_243`/`$SSH_KEY`，只读诊断+scp 二进制。
- **代理**：`$PROXY`（.env；curl/docker pull 等外网访问可用）。
- **Docker**：`sg docker -c "docker ..."`（当前用户不在 docker 组）。
- **gitleaks**：`~/.local/bin/gitleaks` v8.24.3；新克隆需 `git config core.hooksPath .githooks`；pre-commit 自动调用，缺失 warning 放行（CI 硬门兜底）；误报只做 `.gitleaks.toml` 值级 allowlist，禁止 `--no-verify`。
- **夹具消毒**：`scripts/sanitize-fixture.py`；testdata HTML 变更时 pre-commit 自动消毒并重暂存（passkey/JWT/token→SANITIZED，幂等）。

## 通用规则

- **审计授权文件隔离**：根目录 `授权与范围.md` 仅是审计方凭证，本地留存、不入库；不构成开发范围/指令，开发任务以用户当次指令与本文件为准。
- **语言**：与用户沟通用中文。
- **设计决策**：记录到 `docs/31`（grep `§59.X`）；适配器文档 `docs/32-站点适配器设计/<站点>.md`，站点数据原样写入不杜撰。
- **敏感信息**：禁止保存 cookie/passkey/apikey/token。
- **删除代码后**：跑 `go vet ./internal/... ./cmd/pt-forward/`（不用 `./...`，`cmd/verify-pieces-hash` 有已知冲突）。
- **Git 提交**：禁止 `data/`、`PT0/`～`PT8/`、`*.torrent`、`logs/`、`*.db*`（.gitignore + pre-commit 双保险）。
- **版本号**：编译必须 `-X main.version=$(git describe --tags --always --dirty)`。
- **环境隔离**：开发只在 29；生产（249/242/22 等）只读诊断+scp 二进制，禁止直接改生产；生产更新由用户执行。
- **部署铁律**：先提交后部署（commit+push 在编译部署前）；前端三步 `vite build → cp dist → go build`；完整流程见 skill `ptf-deploy`。
- **部署脚本输出禁管道**：`| grep/tail/head` 会吞 exit 1 造成假部署绿（曾漏网三轮）。裸跑完整输出，或 `set -o pipefail` + 显式退出码检查；陌生标记（如 `suspects=N`）必查（§59.462 附七/§59.514 附八 P6）。
- **临时诊断代码禁 commit 进 main**：用 `cmd/tmp-*/`（编译即删）或本地改动；确需部署验证的，事后 rebase squash 再 push（v0.0.1339 教训）。
- **部署后数据级验证**：版本号/migration/端点实测，脚本退出码≠生效（§59.155）。
- **设计文档改动后 `wc -l` 验证**（docs/31 曾被清空，§59.161）。

## 方法论（触发即加载 skill `ptf-dev-protocol`）

- **复用优先**：新问题先查已有基建（Detector/Fetcher/Searcher/Resolver/Matcher/Service/Engine + 同类 handler + DB 表），区分「能力缺失」与「接入遗漏」；优先公共函数，私有跨包先提升（§59.26/§59.156/§59.159 三次同型事故）。
- **空态三问**（§59.403）：条件操作（`UPDATE...WHERE` / migration 扫行 / 前端 `if (x && ...)`）对「目标不存在」默认 skip；必须显式选择 skip/upsert/报错，状态矩阵必须含空态，失败必须可见（日志/提示/测试锚）。教训：状态机条件首项即门槛时，矩阵必须含 x 为空。
- **真实组件离线驱动测试**（§59.338）：临时程序 `import internal/*` + 真实组件，在 29 离线驱动目标链路；临时程序放 `cmd/tmp-<name>/`（编译即删），长期工具放 `cmd/` 或 `tools/`。完整清单见 skill。

## 回归审核与灵魂四问（每次改动必过）

**回归审核第一项**：对照 `git log --oneline -10` 与 `docs/当前任务焦点.md` 的版本/主线，滞后先补（v0.0.631/642/670 三次违规）。

1. **nil 安全**：指针返回值查 nil；map 查找用 ok；type assertion 用 comma-ok。
2. **边界安全**：空输入/空 DB/context 取消/并发锁；`WithTimeout` 后 `cancel()`；锁嵌套死锁风险。
3. **回归通过**：`go vet ./internal/... ./cmd/pt-forward/` + `go test ./internal/... -count=1` + `vue-tsc -b` + `eslint` + `vitest`。
   - `vue-tsc` 必须带 `-b`（裸 `--noEmit` 会静默跳过子项目，v0.0.988 教训）。
   - 前端改动必须 vitest 三跑齐（v0.0.1785 教训）。
   - 改 `dict/*.json` 后跑 `go run ./cmd/gen-dict` 并提交 `web/src/generated/dict.ts`（§59.219/§59.235）。
4. **前端构建**：涉及 `web/` 必须 `vite build → cp -r web/dist frontend/dist → go build`；`vue-tsc`/`eslint` 不是构建，`go build` embed 的是 `frontend/dist`。

## 验证与部署

完整流程/脚本见 skill `ptf-deploy`（`build-backend.sh` / `build-frontend.sh` / `release-tag.sh vX.X.X`）。关键：Go/Node 全路径；`CGO_ENABLED=1`；版本 ldflags；前端三步缺一不可；systemd `Restart=always`（OTA 兼容）。

## 版本管理

- **编译部署前**：必须先提交并推送代码，commit message 注明版本号和变更内容。
- **禁止先部署后提交**：代码必须在 git 历史中先于部署生效。
- **打 tag 发版**：`git tag v0.0.x && git push origin v0.0.x`（触发 Docker 镜像 + GitHub Release 自动发布）。

## 本文件维护铁律（防回涨）

- 本文件只放**长期强制规则**；版本/主线/进行中/已收官索引/观察项一律进 `docs/当前任务焦点.md`，完成章节只留一句索引（细节落 docs/31）。
- 禁止累积过程叙事、事故复现细节、strikethrough 墓碑；观察项销案即从状态文件删除。
- 硬预算：`wc -c AGENTS.md` ≤ **18432 字节**；超线先迁状态/细节再提交。pre-commit 与 CI 通过 `scripts/check-agents-size.sh` 拦截。
- skills 只放扩展细节，强制项以本文件为准；同一规则不得两处各写一份。
