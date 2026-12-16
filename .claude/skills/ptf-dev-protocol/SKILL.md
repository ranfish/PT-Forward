---
name: ptf-dev-protocol
description: 'PT-Forward 开发前强制协议：动手前先查设计文档（docs/31-模块设计决策记录.md、docs/32-站点适配器设计/<站点>.md），再查已有基础设施、优先复用公共函数；含空态三问（条件操作防静默失效）与真实组件离线驱动测试法。Use when: 开始任何开发、修复、优化、重构、站点适配任务之前；提出新方案之前；查找 Detector/Fetcher/Searcher/Resolver/Matcher/Service/Engine 等已有设施；判断问题是"能力缺失"还是"接入遗漏"；需要制作组提取/搜索关键词/种子分类等公共函数；设计/审查条件更新（UPDATE...WHERE、migration、前端状态门）。'
---

# PT-Forward 开发前协议（设计文档优先 + 复用优先）

> 本 skill 是 `AGENTS.md`「开发流程铁律」与「方法论」的扩展细节；强制项以 `AGENTS.md` 为准。

任何开发、修复、优化，动手前必须先走本协议。核心教训（v0.0.606）：跳过调研直接写码，修复成本远超先查文档的成本。

## 流程总览

```
问题/需求
  ↓ ① 先查设计文档（见下）
  ↓   有记录 → 按设计实施；实现与设计不符 → 修正实现（不是绕过设计）
  ↓   无记录 → 与用户讨论设计 → 设计落盘 → 再实施
  ↓ ② 实施开发（复用优先，见下）
  ↓ ③ 灵魂四问 + 回归审核 → 见 skill: ptf-quality-gate
  ↓ ④ 设计文档更新（实施中的偏差与新发现回写设计文档）
```

## 第一步：查设计文档（权威源）

| 文档 | 内容 | 查法 |
|------|------|------|
| `docs/31-模块设计决策记录.md` | 模块设计决策（§55 起，67000+ 行） | grep 关键词定位章节，按需读 50-100 行上下文，**不要一次读全文** |
| `docs/32-站点适配器设计/<站点>.md` | 站点行为/标记/规则的权威定义 | 按站点名找文件 |

### 决策分支

- **有记录** → 按设计实施
- **实现与设计不符** → 修正实现（不是绕过设计）
- **无记录** → 与用户讨论设计 → 设计落盘（写入 docs/31 或 docs/32）→ 再实施

### 反面案例（v0.0.606）

extractFlags 用 `Contains("禁转")` 扫声明文本，偏离 §32/keepfrds.md 六章定义的"站点文字标记"权威源；在其上叠加致谢模板（含"禁转PTT"）时未查设计 → 跨词伪命中 + 定向禁转误判 + 误标 3 个种子禁转。

## 第二步：查已有基础设施（复用优先）

**核心原则**：遇到新问题先查已有基础设施是否有可用数据或方法，再决定是否新建。PT-Forward 基础设施已经很完善，真正的瓶颈往往是**接入遗漏**而非能力缺失。

### 调研清单（提"新方案"前必须过一遍）

1. `grep -rn 'func.*Xxx' internal/` 查全项目是否已有同名/同义函数；`grep` 已有的 `Detector`/`Fetcher`/`Searcher`/`Resolver`/`Matcher`/`Service`/`Engine`（命名约定：能力以接口/结构体名暴露）
2. **对比同类 handler** 的做法（如 `publish_torrents_handler` vs `manual_forward_handler`，一个接入了某设施，另一个可能遗漏）
3. **查数据表内容**：`release_group_mappings`、`SiteCoverageCache`、`torrent_metadata` 等表可能已有你需要的数据（`sqlite3 data/pt-forward.db "SELECT ..."` 确认）
4. 确认是"**能力缺失**"（需新建）还是"**接入遗漏**"（已有设施没调用）

典型案例（§56.33）：tid 反查（`reseed.SearchAndVerifyMatch` 已有）、源站识别（`SourceSiteDetector.Detect` 已有）、三源字段合并（`metadata.Merge` 已有）——六个看似需要"新建"的问题，实际全是"接入遗漏"。

### 典型公共函数清单（禁止重复造轮子）

| 函数 | 用途 |
|------|------|
| `util.ExtractGroupName` | 制作组名提取（曾有 publish/reseed 两份副本，改一处漏一处导致 bug，已合并） |
| `reseed.ExtractSearchKeyword` | 搜索关键词提取 |
| `reseed.SearchAndVerifyMatch` | 搜索+验证匹配（tid 反查用它） |
| `reseed.VerifyMatchWithTruncationCheckAndSource` | 匹配验证核心 |
| `reseed.ValidateInjection` | 注入前校验 |
| `util.ClassifyTorrent` / `util.ClassifyFromDir` | 种子类型分类（movie/tv_series/music + season_pack/partial_pack/single_episode） |
| `util.DetectContentType` | 音乐/视频检测原语 |
| `formatBytes` / `formatSpeed`（`web/src/utils/format.ts`） | 前端字节/速率格式化（ESLint 硬约束禁止私有副本） |

### 私有函数提升规则

已有函数是私有的且跨包需要时，**先考虑提升为公共函数**（改首字母大写或委托到 `util` 包），而非在新包重写一份。

## 方法论：空态三问（§59.403 固化——条件操作防静默失效）

**定义**：条件操作（后端 `UPDATE...WHERE` / migration 扫行 / 前端 `if (x && ...)` 状态门）对"目标数据不存在"的默认语义是 **skip（静默跳过）**——当数据缺失是**意外状态**（首配/重装/清库/时序未到）而非预期的"无事可做"时，skip 就成了 bug。本质=update-only 语义误用在需要 upsert 语义的场景。

**三问**（设计/审查条件更新时逐条过）：

1. **目标不存在走哪条路？**——skip / 创建（upsert）/ 报错，三者必须是有意识的选择而非默认
2. **skip 是预期语义还是意外静默？**——穷举状态矩阵必须含**空态**（无行/未配置/数据未到），空态与"已存在态的子状态"是不同维度
3. **失败可见吗？**——静默 no-op 是否有日志/提示/测试锚兜底；migration 返回 nil 与表单"保存成功"提示都是假阳性信号

**两案索引**：

- §59.378（migration 时机）：UPDATE 扫 0 行 no-op+执行记录已写入→永不重跑（**固化损伤**——时序问题：数据之后会存在，挪序即治）；机制防线已固化=§59.379 TestFreshInstallChain（publish_supported 站配置缺失即 CI 红）
- §59.403（首配写入）：前端 `masked && ...` 首态要求已配置→首配 DB 无行恒短路，真值静默丢弃（**可重试不固化**——状态门问题：数据从未存在，须补状态分支）；前端无单测基建是已知缺口——按需生长：第三案出现时立项

**教训短句**：状态机条件首项即门槛时（`x && ...`），穷举矩阵必须含 x 为空的状态。

## 方法论：真实组件离线驱动测试法（§59.338 首创）

**定义**：测试程序直接 `import internal/*` 生产包、用真实组件构造（如 `httpclient.NewSiteHTTPClient` 完整栈），在 29 离线驱动目标链路——**除业务链路外与生产完全同栈**。

**适用场景**：网络行为/传输栈/限流/连接复用等依赖真实基础设施的验证——mock 单测栈行为失真、生产实测禁碰（环境隔离铁律）的场景。

**三优势**：①完整栈真实（smart dial/limiter/breaker 全生效）②29 合规（零生产触碰）③数据级基线（可复现——§59.338 基线复测 20/20 即此法产出，发版最强证据）。

**实施**：临时程序放 `cmd/tmp-<name>/`（编译验证后即删，不提交）；需长期保留的探测工具放 `cmd/`（如 searchprobe 先例）或 `tools/`（摸站探针 `tools/siteprobe` 先例·2026-11-11 用户指令工具化——**主模块成员身份**（无独立 go.mod）以导入 internal/ 生产链：三模式 `-cred`（凭证解密→bash 管道）/`-fetch`（页面抓取·curl stdin 注 cookie 不落盘）/`-verify`（货架 HTML→生产 adapter+Engine 离线验证））；生产 DB 数据（cookie 等）只读取出后本地使用。

## 完成开发后

→ 进入 `ptf-quality-gate`（灵魂四问 + 回归审核），再进入 `ptf-deploy`（编译部署）。
