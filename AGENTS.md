# PT-Forward 项目 Agent 指令

## Skills 索引（按需加载，正文在 .claude/skills/）

| skill | 用途 | 触发时机 |
|-------|------|---------|
| `ptf-dev-protocol` | 开发前协议：设计文档优先 + 复用优先 | 任何开发/修复/优化动手前 |
| `ptf-quality-gate` | 灵魂四问 + 回归审核 + 强制清单 | 任何代码改动后、commit 前 |
| `ptf-deploy` | 编译部署脚本 + 打 tag 发布 | 部署到 29、发版时 |
| `ptf-infra-notes` | mpv 编译/截图引擎/采集策略/CookieCloud/Playwright | 涉及基础设施时 |
| `pt-idx-ops` | PT-IDX 云端指纹服务运维 | 操作 PT-IDX 时 |

> ⚠️ 强制流程内容（铁律/灵魂四问/强制清单）已内嵌本文件，**必须执行**；skills 是其扩展细节，加载 skill 不替代本文件的强制项。

## 开发流程铁律（最高优先级，v0.0.606 教训）

**任何开发、修复、优化，动手前必须先查设计文档**：

1. `docs/31-模块设计决策记录.md`（grep 关键词定位章节，按需读 50-100 行上下文）
2. `docs/32-站点适配器设计/<站点>.md`（站点行为/标记/规则的权威定义——**涉站点问题必查该站文档**：§59.289 教训——修道院 type 修复时未查 xdy.md 的 type 映射权威表，虽文档未覆盖 standard_key 翻译层，过程仍属违规）
3. 站点表单映射相关改动：README"映射命名铁律"——standard_key 必须对齐 dict canonical，新建映射后全集 diff 比对

```
问题/需求
  ↓ ①先查设计文档
  ↓   有记录 → 按设计实施；实现与设计不符 → 修正实现（不是绕过设计）
  ↓   无记录 → 与用户讨论设计 → 设计落盘 → 再实施
  ↓ ②实施开发
  ↓ ③灵魂四问 + 回归审核
  ↓ ④设计文档更新（实施中的偏差与新发现回写设计文档）
```

**反面案例（v0.0.606）**：extractFlags 用 `Contains("禁转")` 扫声明文本，偏离 §32/keepfrds.md 六章定义的"站点文字标记"权威源；在其上叠加致谢模板（含"禁转PTT"）时未查设计 → 跨词伪命中 + 定向禁转误判 + 误标 3 个种子禁转。修复耗时远超先查文档的成本。

## 每次代码改动后强制清单（不可跳过）

1. **设计落盘** — 改动记录到 `docs/31-模块设计决策记录.md` 或 `docs/32-站点适配器设计/`
2. **灵魂四问** — nil 安全 / 边界安全 / `go vet`+`go test` / 前端构建（如涉及 `web/`）
3. **先提交后部署** — `git commit + push` → 再编译部署
4. **打 tag** — 如需发布新版本（`git tag vX.X.X && git push origin vX.X.X`）
4b. **push 后盯 CI 到绿** — push/tag 后用 gh run list 确认 ci/release/docker 三流水终态（v0.0.1785 教训：CI 红五版本无人知·push ≠ 交付完成）
5. **AGENTS.md 更新** — 如任务状态变化

## 当前任务焦点（新会话必读）

> **已销案索引**：仓库安全专项九刀（2026-11-18·全案见 docs/31 grep「§仓库安全」）；代码质量审计 01-49（2026-12-03·00-总索引见 docs/代码质量审计/·证据 evidence/）；审计 50-61 十二篇（2026-12-04·docs/31）。

**版本**：v0.0.1874（§59.683——审计83 篇整改〔V-01 修正：chain 内层已含 authMW·审计「未鉴权」不成立·真实残留=写操作对齐 writeLimitMW 第十三族（tasks/action+torrent-events/cleanup）〕〔V-02：terminate 移除+终态幂等拒绝 409+Updates 错误检查+auditLog 状态迁移·六路锚〕〔V-03：cleanup 入审计·范围参数定性不做〕〔V-04：activities 全表 Find→当前页站点 IN 收窄〕〔V-05：定性关闭·单用户面板无角色体系〕；82 篇 1873 待复审·83 篇 1874 待复审；62-81 复审毕·84-85 待推进）。

**主线状态一句话**：代码质量审计 01-83 整改毕（62-81 独立复审毕·82/83 待用户复审·84-85 复核待整改）；NP 62 站适配收官（§59.450）；辅种覆盖六刀/发布链四维治理/音乐发布链均建成（docs/31 索引）。

**进行中（定案待实施）**：
0. **§59.656 数据主权分类学与日志链设计（四刀纵切·✓ 全毕收官 v0.0.1831-1834）**：刀1 配置+引擎基建→刀2 前端+任务+手动→刀3 轨迹节流→刀4 收编收官〔+三轮回归补丁〕——全案设计+四轮回归见 docs/31 §59.656
0. **§59.655 下载配置 1:N 任务化（四刀纵切·✓ 全毕收官 v0.0.1823-1828）**：刀1 基建→刀2 下载域〔+回归补丁四缺陷〕→刀3 刷流域〔+回归补丁兼容窗删〕→刀4 磁盘接线+清场——全案设计+四轮回归见 docs/31 §59.655
0. **导出种子功能（挂账·2026-12-08 用户定案：目前不开发）**：fnos 能力测试通过（tr 侧 config/torrents/{hash}.torrent 文件路径·100 颗剪切验证；qb 侧原生 torrents/export 接口）——两下载器能力不对称·按需开发时注意
0. **§59.630 自动发布**：五刀全毕+联合回归+首簇端到端实证（v0.0.1763·fnos 首颗 pushed 樱花 tid=118878）——用户多颗观察中
1. **§59.631 下载规则**：五刀全毕+回归+联合回归（v0.0.1771-1772）——待实规则端到端验证
2. **§59.580 定案③ 站点级禁转小组黑名单**：摸系统支持站点的禁止规则——通用字段已就位零代码接入
3. 发布配置 diff 维度补 StandardKeys 对比（低优先）
4. 遗留观察线（零案例不预实施·全案见 docs/31）：§59.182-225 孤儿恢复（辅种三态口径回流/柯南资源形态）、§59.184-185 辅种 L2 三态口、§59.208 降级链不对称（第 3 次跨链实证触发轮次库抽取重构）

**已收官索引（一句行·案内细节/根因/方法论一律见 docs/31 grep §59.X）**：§59.670 下载器限速双向治理（1848-1851·四刀全毕）；§59.632 批量删除（1783）；§59.633 禁转解除联动复活（1786）；§59.634 CMCTV DoVi 截图（1788+1789）；§59.635 移动竞态（1790）；§59.638 词条区豆瓣回填（1792）；§59.640 匿名四件套（1794）；§59.641 青蛙标签错位（1795）；§59.642 瓷器域键+PTGen 兜底（1796+1797）；§59.643 馒头详情链接（1798）；审计 61 篇 V-1/V-2 整改（1799）；审计 62 篇认证（1800）；审计 63 篇站点管理+口令加密导出（1801+1802）；审计 64 篇下载器（1804）；审计 65 篇下载域六点（1835）；审计 66 篇调度编排六点（1836）；审计 67 篇 RSS 六点（1837·62-67 独立复审毕）；审计 68 篇种子获取五点（1838·62-68 独立复审毕）；审计 69 篇元数据审阅五点（1839·62-69 独立复审毕）；审计 70 篇禁转合规五点（1840）；§59.663 支线前端列绑定缺陷（1841）；§59.664 支线三站发布规则（1843）；审计 71 篇生命周期背压五点（1844）；审计 72 篇手动发布执行五点（1845）；§59.650 qb 跳过校验开关（1805+1806）；§59.651 Manager 池自愈（1807）；§59.652 下载规则幂等门+绑定剥离（1808+1809）；§59.653 标题重组全案+案外附二（1810-1821）；Tab1 数据源对齐+X 重构（§59.226-242）；辅种特征 API 站/猪猪 API/编码器死锁/二进制收窄/批量补推/审计 50 通知子系统等已销案见 docs/31。

**活跃观察项（未闭环）**：
- **§59.613 瓷器分集漏拦残留**：已漏拦 6 颗（tid 843033/843034/843036/843037/843040/843084）待用户处置（自删/观察站方反应）；残留窗口（E01 起部分包/中文集号文件名）不预实施·误拦死局人工排查
- **海豹/可乐首颗真实发布（2026-11-04 用户统一挂账·另行安排时间测试）**：海豹=五刀+DryRun 全绿工程就绪（v0.0.1341）+前置（设置截图格式切 png→目标素材 Tab3 重截+首颗两项假设终验〔fetchMovieData 覆盖行为/genre 英文键接受度〕）；可乐=获取链全通（§59.460）·发布侧等用户发种机权限+automation scope 勾选后探三步字段契约
- **我堡/五二目标站适配结果人工审核（§59.433 用户指令挂账）**：两站降级验证发版（form_config 值集未实时确认）——人工审核发现漂移/拒收回传 upload HTML 走 formdiff 定位闭环；前置：五二首颗发布+候选权限/我堡候选通道或权限达标补验
- **好学重适配（§59.533 关闸等站方·2026-11-25 用户定案）**：首颗实测三根因全破案（①Success 标志+②query 参数契约已修 v0.0.1618·③站方 open API 不注入 source〔web 路径注入·我方不可修〕）→migration183 软关闸（is_target=0+form_config.enabled=false·json 声明保留可重开）——重启前置=站方 API 补 source 注入+用户举报删 23941；观察：站方修复通知/重开后契约复验/source 域缺失容忍度/重复发种形态/promotion 非 null 形态
- **我方声明回流治（§59.542 三刀已实施）**：存量清洗待执行——243 实证 295 颗回流+13 颗双份累积·前端「简介引用清洗」backfill 一遍；获取链 DeclFilter 已挂（fetcher 直落路径）·观察新重获 statement 干净度；source_description 的 ptgen 套娃层（12172 字形态）单独立案未动
- **§59.540 附七残留挂账**：Dr Strangelove 简介嵌 MI 案（原站嵌套引用·用户定后处理）；引用块消费面两理论窗口零实证（statement 内嵌来源规格行/desc_raw 国语粤语短剧未剥 quote——设计无影响·误报系人工分析非系统）
- **242 环境观察**：稀疏 DB 锁（每小时 0-3 次 database is locked·编辑链/fetch 链/BDI 回调三处已重试+Warn）+WAL 1.24GB 膨胀（checkpoint 被持续读阻塞）+CPU 200-360%（双下载器轮询重载·fd 修复后 12-09 仍 203%·规模已 45.6k——见 fd 墙条）——持续观察
- **243/242 下载器 fd 墙（2026-12-09 事故+修复毕·两遗留）**：243 PT0〔compose 无 Ulimits·fd 软限 1024·23.7k 种〕accept() EMFILE 184 万次/21h→RPC 2-3.7s→发布加种全链超时〔自动重推 3 次仍败·manager 池剔除↔§59.651 自愈循环实证——12-08 02:31 67 条 client 2 not found 同根因〕→332 条 uploaded 未做种〔H&R 敞口〕——当日「一种多站发布均失败」主因〔辅因：23 站 Too many pieces=站方对 147GB 大包 piece 上限·非我方错误〕；242 同款墙 45.6k 种〔发布量低未积压〕。修复〔用户执行〕：宿主 sysctl〔file-max 655350/nr_open 1073741816〕+compose ulimits 655350+recreate〔243 18:13/242 18:43〕——双复验四项全绿。教训：**reboot/restart≠compose recreate**〔restart:always 拉起旧容器不带新 Ulimits——判定三件套=Created 时间戳+Ulimits+日志行数〕。遗留①243 332 条 uploaded 批量补推〔242 仅 4 条站方配额〕②CPU 轮询墙仍在〔fd 治 accept 不治序列化·长期唯减种〕

**用户侧待办**：樱花 tid=120429 手工修正（标题虚标同瓷器 844505）；朱雀存量两颗（5001/5002）站方编辑页手动补 note+tmdbid；§59.638+§59.642 backfill（migration193 存量收编·纯 OTA 即生效——未 OTA 环境执行）+瓷器四颗（844057/844068/844073/844102）重发+青蛙三颗（209836/209843/209844）重发（249 OTA 后）；243 fd 事故遗留 332 条 uploaded 批量补推（transmission 已修复）

**行为铁律（全文保留——约束每次开发）**：
- **调 API 一律用 ops token 变量（2026-11-20 用户指令定案）**：操作各环境 API 必须用 `.env` 的 `OPS_TOKEN_<环境>`（Bearer 头·一环境一个·用户生成配置）。**禁止走 admin 密码登录通道·禁止 reset-password**（历史事故：Agent reset 与用户改密互相覆盖·双方密码轮番作废——v0.0.1523 案）。未配 token 的环境需要调 API 时·先请用户按三步配置（宿主机生成→compose environment 加 PTF_OPS_TOKEN→up -d→串入 .env）·不走密码捷径。
- **全量覆盖端点禁止稀疏 payload 实测**（2026-10-06 §59.318 附五教训）：导入（sites/import）语义=整行替换，`Select(siteImportFields)` 强制写 35 列含零值——缺省字段=清零非部分更新。实测必须用完整导出文件或测试专建站点，禁止手造稀疏 JSON 打真实 DB（29 两站 35 列清零事故，243 真值回填恢复）。
- **生产站实测禁止直接上传**（2026-09-26 用户定案）：验证发布链路必须走 DryRun/正常发布流程——手工 takeupload 会创建真实种子且可能无权删除（修道院 id=3620 复现事故）。
- **发布链资产消费白名单**：发布=纯消费种子配置落库资产。网络动作仅允许 ①目标站交互（pre-audit/dedup/上传/下载新种）②下载器 RPC ③**发布投递所需图片下载**（§59.458/§59.459 附二：封面 PosterURL+Tab3 截图 URL——现场下载→内存 base64→投递完即弃零持久化；数量门=站方 images 上限合计 ≤6；逐张失败降级跳过不阻塞；不开放其它图床下载）——其余外部 API 一律禁止（发布用 assembleDescription 纯本地组装，禁止复用采集组件）
- **发布四终态**：pushed/pushed_existing（302 权威 ID 自动推种）/existing（信文案不信页面 ID，不推走辅种）/failed——已存在=终态非失败；重试=人工幂等再执行，无自动重试引擎
- **上传判定二元化**：仅接受成功页种子（302 最终 URL+uploaded=1）；body 通用提取禁止（推荐位误推）；"其它页面的种子是辅种业务的工作"
- **幸运判据八条**（§59.151 终版：MI 唯一真相/HDR Profile 语义/语言四通道/粤语复合/媒介 title 词优先/音频组合键/英语条件映射/映射完备）——全文见 docs/31 §59.151 终局节
- **站点下线=双 JSON 移除条目随版本生效（全站通用铁律·§59.512 修订）**：supported_sites.json（唯一权威·启动对账判定源）+ data/sites.json 同步移除（漏删=启动断言 fail-fast 显性拦截）；对账每次启动强制 DB 收敛于支持集（migration DELETE 一次性语义防不住数据恢复路径·已废弃——243 pt.cdy.skin 镜像重构复活案）；导入导出双过滤为入口/出口防线；复活时按新站重新走接入流程（2026-09-04 用户定案+2026-11-10 §59.512 三防线）
- **新站骨架永不默认启用（全站通用铁律）**：migration/seed 默认增加的支持站点一律 `enabled=false`（落"未启用"列表）——只有用户自行添加认证凭证并启用的站点才进入"我的站点"（2026-09-04 用户定案；migration 33 修道院 Enabled=true 反例教训）
- **系统级禁发剧集分集（§59.424 用户定案·行为铁律层）**：所有站点仅允许发布合集/完结/全集形态剧集——范围 {tv_series, animation, tv_shows}（动漫电影形态无 S/E 信号天然豁免）；放行信号任一：源站采集标签 complete ∨ 主标中英词形（\bcomplete\b/完结/全集/全季）∨ 副标中英词形直查 ∨ 全集一集（E01∧eps=1）；挂归一后 PushOnly 分支之后（补推豁免——形态恒定 vs flags 时变挂载策略不同）；纯代码规则零配置
- **转存发布禁勾"首发"标签（全站通用铁律）**：首发=PT 圈首次发布，站管/压制组官方专属，转载人员不允许使用（2026-09-02 用户权威定义）
- **context 使用遵循 `docs/代码质量审计/附录A-Context使用规范.md`**（四类约定：Request=r.Context / Task=serviceCtx+超时 / Service=根 ctx 停机总闸 / Finalize=Background+短超时+注释；后台任务必须接入停机·超时用命名常量·副作用错误不静默）
- **转存发布禁勾"禁转"类标签（全站通用铁律·2026-11-23 用户权威定义）**：禁转=「这个资源只在本站发布，不允许转载发布到其它站点」——站点/原发布者专属权力声明，转载者不能替代任何人行使，在任何目标站都无权勾选。与采集侧「禁转标志」同名不同物：标志=源站采集输入信号（标签/标题说明）由拦截链消费（§59.369 禁转必检+§59.548 复检实态化），真禁转种走不到发布这步；标签=发布侧投递动作，我们永远不投（四层防线：拦截链六处+tag_inferer 无禁转 canonical 键+55 站值集 label-only+站点特化不投——§59.560 追记二代码实证）
- **站点代理解析公共单点**：`site.ResolveSiteProxy(db,ctx,site)` + `httpclient.NewSiteHTTPClient` 组合，禁止裸 client（§59.156）
- **测试工具镜像禁入生产环境（2026-11-10 用户指令）**：Playwright/浏览器工具等测试镜像只在开发环境 29 拉取运行——29 容器 --network host 访问生产环境才是正确工作方式；生产环境（243/249/12/22/65 等）禁止 docker pull 测试工具镜像（243 曾有 17 个月前遗留 playwright 3.6GB 已清理）
- **新增发布终态纪律（§59.546·v0.0.1544）**：新增 publish_result_records 终态 → 先在 `model/publish.go` 两常量登记（判断语义归属：List=记录在案口径含 existing / Skip=发布事实口径不含 existing——existing 不入 Skip 是用户定案〔保留推种选择权〕）→ 改锚测试 `publish_status_sets_test.go` 内容锁定 → 再 grep 消费面接线。**禁止任何查询点手写裸终态清单**（源码扫描锚 `TestNoBarePublishStatusList` 会拦：`"pushed", "pushed_existing"` 相邻指纹只许出现在常量定义处）。
- **clients 表查询铁律（§59.251/v0.0.995 教训）**：按 UID 查下载器必须 `Where("id = ?", uid)`（uint 列）；`Where("name = ?", ...)` 仅限真名字场景——**uint 变量查 name 列=恒 miss 静默错**（isLocal/role 五处漏网实证，mock 测试不掩盖 DB 查询语义）。clients.id 带 AUTOINCREMENT 永不复用；悬空引用（rss 订阅/转移目标）由消费方失败处理容忍（§59.251 保留面定案）
- **改代码禁用 python str.replace（§59.681 附二/附三·两连教训）**：`s.replace(old, new)` 未命中**零报错零警告**——文件原样写回·构建绿灯掩盖一切·「以为修了」直达假绿发版（1871 delete 分支漏+1872 三处 err.Error() 漏=两版返工实证；根因=replace 模板与实际代码字面量/缩进不匹配·凭 API 文档记忆写模板必错）。**必须用 edit 工具**（oldString 未命中=显式报错+最近行提示·错误即时暴露）；确需脚本批量改（几十处同名重构）时**逐处 `assert s.count(old) == 1` 锁命中数**后再 replace——模板必须从实际代码复制粘贴·禁止凭记忆书写。同型本质：工具零反馈下的假设成功（§59.26/§59.156/§59.159 第四型）。

**历史详情**：§55-§59.161 全过程见 `docs/31-模块设计决策记录.md`（grep "§59.X" 定位章节）。

**⚠️ 本段维护铁律（2026-12-08 二次治理 51.7KB→29.6KB）**：任务焦点只保留——版本/进行中/已收官索引/未闭环观察项/用户侧待办/行为铁律。完成的章节一律一句索引行（`§59.X 见 docs/31`），**禁止累积过程叙事**（2026-09-01 首治时曾膨胀 11.4k token）。**硬上限五条（防无界增长复发）**：①版本行「近期索引」≤10 版——新版本入列时删最旧一条（更早版本 docs/31+git log 本就冗余）②版本行禁止「附：」链式累积——当前版本一句话入位·历史由索引行承载③已收官条目=「案名+版本号」一句——案内细节/根因/方法论一律落 docs/31 ④观察项销案即删——不留 strikethrough 墓碑（docs/31 有全案记录）⑤本文件总量警戒线 35000 字节——`wc -c` 超线即触发本章治理。

## 前端格式化函数规范（§59.43）

- **禁止页面私有字节/速率格式化函数**：所有体积/速率展示必须 `import { formatBytes / formatSpeed } from '@/utils/format'`（单点维护，防 toFixed 位数/进制/后缀漂移）
- ESLint 硬约束已启用（no-restricted-syntax）：私有 formatSize/formatBytes 同名副本 + toFixed×字节单位拼接形态直接报 error；utils/format.ts 本体豁免；非字节场景 `eslint-disable-next-line` 注释豁免
- 历史教训：§59.26 snake_case、§59.43 字节副本——"知道该统一"不等于"不会漏"，靠机制不靠记忆

## JSON 字段命名规范

| 场景 | 风格 | 示例 |
|------|------|------|
| Go model JSON tag | snake_case | `json:"supports_pieces_hash_api"` |
| API 专用请求/响应 struct（site/downloader 等） | **camelCase** | `json:"supportsPiecesHashApi"` |
| API raw map 响应（publish/seeds 等新 handler） | snake_case | `"info_hash": hash` |
| 前端 TS 类型 | 跟 API（struct 端点 camelCase，raw map 端点 snake_case） | — |

**核心规则**：在已使用 camelCase 的专用 struct（如 `updateSiteRequest`、`siteResponse`、`downloaderResponse`）中新增字段时，**必须用 camelCase**，否则前端反序列化失败。

## 站点角色术语定义（§59.369+§59.593 权威·2026-11-28 语义重定义）

- **术语**：**源站**=种子初始发布站（官组首次发布于官方站点——组→官组站映射即权利归属表）；**来源站**=获取种子信息的站点（可能是源站也可能是转载站·采集回退链终点）；**目标站**=官组可选（无官组=转载站）；源站/目标站可交叉
- **站点角色**：`is_source`「作为源站」=采集优先级标记（源站优先·转载回退——非能力硬门·有官组才能标记）；**source_site 字段存的是获取来源站（术语表：来源站）**——名字与术语错位系历史沿革（DB 列/JSON API 契约稳定·注释重释）
- **禁转权利模型**（§59.593 用户九轮定案·PT 圈共识）：仅初始发布者（组的官组站）有权禁转——gate 判定见 NoTransferGateBlock（标签/标题签按组映射判身份·描述命中保守拦·转载站签越权不拦）
- **源站适配=站点适配的自然结果**（能正确采集+有官组 ⟹ 即好），不独立工程；**目标站适配=发布适配**（一站一指令+长期维护）——未适配的站目标站开关用户不可开（§59.318 publish_supported 门槛即此语义）
- **源站适配必含禁转必检**（§59.369 附，用户权威）：必须能采集禁转类标签/特征（详情页标签 + 主/副标题头尾部文字标注——描述域三层防线后命中保守拦），适配验收用站内已知禁转种实测采集链命中；docs/32 文档必须含禁转标记形态章节
- 纯官组/混合不数据区分（区分点=目标站门槛自然收敛）

**settings 表键名（§59.368 定案）**：新键一律 **snake_case**（Go 常量 `setting.Key*` 惯例）；camel 遗留清单锁定（`httpProxy`/`otaUseProxy`/`socksProxy`/`cookieCloudUrl`/`cookieCloudUuid`/`cookieCloudPassword`/`websocketEnabled`——§55-56 前端直传时代产物）——**仅在因功能触碰时顺路迁移，禁止新增 camel 键**。

## 环境信息

> **§仓库安全-1**：基础设施信息不入库——实际值见本地 `.env`（不入库）·模板见 `.env.example`

- **gitleaks**：`~/.local/bin/gitleaks`（v8.24.3·第三刀防线·新克隆环境需 `git config core.hooksPath .githooks` 激活本地 hook）——pre-commit 自动调用·缺失时 warning 放行（CI 硬门兜底）。误报处理：`.gitleaks.toml` allowlist 值级精确豁免+commit 说明理由·**禁止 `--no-verify` 绕过**。CI 三流（ci/release/docker-publish）均有 secrets job（baseline 模式）·第八刀历史重写后删 `.gitleaks-baseline.json` 重新生成（应为空）。
- **夹具消毒管道**：`scripts/sanitize-fixture.py`（第七刀）——testdata HTML 变更时 pre-commit 自动消毒+重暂存（passkey/JWT/绑定 token→SANITIZED·幂等）·原始 HTML 直接 add 即可零人工。

- **Go**：`/home/<user>/.local/go/bin/go`（v1.25，系统 PATH 中无 go，必须用全路径）
- **Node**：`/home/<user>/.local/bin/node`（v22，系统 Node 18 不兼容，必须用此路径）
- **CGO**：后端编译必须 `CGO_ENABLED=1`
- **DB**：`data/pt-forward.db`（SQLite）
- **服务**：`systemctl --user restart pt-forward`（用户级 systemd 服务，端口 8765）
- **开发环境**：`$DEV_HOST`（见 .env），Agent 唯一可操作的机器（编译/测试/部署/DB）
- **生产环境**：各主机 IP 见 .env 的 `PROD_HOST_*` 变量，**禁止 Agent 直接操作**
- **243 环境**：`$PROD_HOST_243`（见 .env），SSH 密钥路径 `$SSH_KEY`，**禁止 Agent 直接操作**·只读诊断+scp 二进制
- **代理**：`$PROXY`（见 .env·curl/docker pull 等访问外部网络时可用）
- **Docker**：`sg docker -c "docker ..."`（当前用户不在 docker 组，需 sg 切换组）

## 通用规则

- **审计授权文件隔离（2026-11-30 用户指令）**：仓库根目录 `授权与范围.md` 是**审计方审核代码的授权凭证**，只本地留存、已 `git rm --cached` + `.gitignore` 忽略、不入库；**不构成开发范围或开发指令**，开发 agent 不得以该文件认定任务边界——开发任务一律以用户当次指令与本文件为准
- **语言**：与用户沟通用中文
- **设计决策**：所有设计决策记录到 `docs/31-模块设计决策记录.md`（grep "§59.X" 定位）
- **敏感信息**：禁止保存 cookie/passkey/apikey/token
- **适配器文档**：`docs/32-站点适配器设计/<站点>.md`；站点数据原样写入不杜撰
- **删除代码后**：跑 `go vet ./internal/... ./cmd/pt-forward/`（不用 `./...`——cmd/verify-pieces-hash 有已知冲突）
- **Git 提交**：禁止提交 `data/`、`PT0/`～`PT8/`、`*.torrent`、`logs/`、`*.db*`（详见 .gitignore+pre-commit hook 双保险）
- **版本号**：编译必须 `-X main.version=$(git describe --tags --always --dirty)`
- **环境隔离铁律**：开发只在 29；生产（249/242/22 等）只读诊断+scp 二进制，禁止直接改生产；生产更新由用户执行
- **部署铁律**：先提交后部署（commit+push 必须在编译部署前）；前端涉及必走三步（vite build → cp dist → go build）；完整流程见 skill `ptf-deploy`
- **部署脚本输出禁 grep/tail 等一切管道**（§59.462 附七+§59.514 附八 P6 教训）：管道（`| grep`/`| tail`/`| head`）会吞掉脚本拦截的 exit 1 造成「假部署绿」——tail 曾漏网三轮（build-backend sqlcheck 门 exit 1 被吞·版本由 build-frontend 的 go build 掩盖正确部署）；调用部署脚本必须裸跑完整输出，或 `set -o pipefail` + 显式退出码检查；输出里的陌生标记（如 suspects=N）=红旗必查
- **临时诊断代码禁 commit 进 main**：诊断用 `cmd/tmp-*/` 离线驱动（§59.338，编译即删）或本地改动（build 前 stash）；确需部署验证的诊断改动，验证后必须 rebase squash 清理历史再 push（v0.0.1339 诊断期 5 个临时 commit 进远端 main 后 force push 清理的返工教训）
- **部署后必须数据级验证**（版本号/migration 记录/功能端点实测——脚本退出码≠生效，§59.155 竞态教训）
- **设计文档改动后必须 `wc -l` 行数验证**（docs/31 曾被清空未察觉——§59.161 教训）


## 方法论：复用已有基础设施

**核心**：新问题先查已有基建（Detector/Fetcher/Searcher/Resolver 等命名约定+同类 handler 对比+DB 表内容），区分"能力缺失"vs"接入遗漏"；**优先公共函数**（grep 同名/同义函数，私有跨包先提升公共——重复造轮子是 §59.26/§59.156/§59.159 三次事故同型）。完整调研清单与典型清单见 skill `ptf-dev-protocol`。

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


## 回归审核第一项（每次审核先查）

- **AGENTS.md 任务焦点同步**：`git log --oneline -10` 的版本推进与"当前主线"描述对照——主线/支线完成项是否已反映？滞后即先补（历史教训：v0.0.631、v0.0.642、v0.0.670 三次同类违规）。

## 灵魂四问（每次代码改动后必须逐条审核）

1. **nil 安全**：所有指针返回值是否检查了 nil？map 查找是否有 ok 判断？type assertion 是否用了 comma-ok 模式？
2. **边界安全**：空输入/空 DB/context 取消/并发锁竞争等边界情况是否处理？`context.WithTimeout` 后是否都调了 `cancel()`？锁是否有嵌套导致死锁风险？
3. **回归通过**：`go vet` + `go test` + `vue-tsc -b` + `eslint` 是否全部通过？
   - **`vue-tsc` 必须带 `-b`**（build 模式/project references）——根 tsconfig 是 solution 文件，裸 `--noEmit` 会静默跳过全部子项目检查（v0.0.988 CI 全红教训：8 处类型错本地漏检）
   - **前端改动必须 vitest 三跑齐**：vue-tsc+eslint+**vitest**（v0.0.1785 教训：1779 只跑前两者埋 EventSource 雷——CI 红五版本才爆；vitest 23 文件 248 测试本地 8s——无理由跳过）
   - **改 `dict/*.json` 后必跑 `go run ./cmd/gen-dict` 并提交生成的 `web/src/generated/dict.ts`**——CI 有 drift check，漏生成必红（§59.219/§59.235 教训）
4. **前端构建**：本次改动是否涉及 `web/` 目录？如果是，是否执行了 `vite build → cp -r web/dist frontend/dist`？`vue-tsc`/`eslint` 只是验证，**不是构建**。`go build` embed 的是 `frontend/dist`，不是 `web/src`。跳过构建 = 前端改动不生效。

## 验证与部署

后端/前端验证部署完整流程与脚本：见 skill `ptf-deploy`（`bash .claude/skills/ptf-deploy/scripts/build-backend.sh` / `build-frontend.sh` / `release-tag.sh vX.X.X`）。关键点：Go/Node 必须全路径（系统 PATH 无）；CGO_ENABLED=1；版本号 ldflags；前端三步缺一不可（vite build → cp dist → go build）；systemd 必须 Restart=always（OTA 兼容）。

<!-- 镜像地址/Dockerfile/本地构建/CI 发布/用户部署：已抽出至 skill ptf-deploy（.claude/skills/ptf-deploy/SKILL.md）-->

<!-- mpv 编译/截图工具引擎/数据采集策略/CookieCloud/Playwright 注意事项：已抽出至 skill ptf-infra-notes（.claude/skills/ptf-infra-notes/SKILL.md）-->

<!-- PT-IDX 云端指纹服务（路径/DB/部署/代码复用/采集规则）：已抽出至 skill pt-idx-ops（.claude/skills/pt-idx-ops/SKILL.md）-->

## 版本管理

- **编译部署前**：必须先提交并推送代码，然后在 commit message 中注明版本号和变更内容
- **禁止先部署后提交**：代码必须在 git 历史中先于部署生效
- **打 tag 发版**：`git tag v0.0.x && git push origin v0.0.x`（触发 Docker 镜像 + GitHub Release 自动发布）
