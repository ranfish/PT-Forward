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

> **已销案索引**：仓库安全专项九刀（2026-11-18 收官——全案见 docs/31 grep「§仓库安全」）；代码质量审计 01-49 四十九篇全毕收官（01-32 复审通过+33-49 十七篇整改毕并经审计方独立三阴性复审通过——2026-12-03 ed5627cf 归档·00-总索引见 docs/代码质量审计/·证据 evidence/）。

**版本**：v0.0.1810（§59.653 刀1：DiY qualifier 收录+@ 分隔符扩集——242「I Want Your Sex」标题虚标案的 DiY 前缀丢失修复·三形态锚+复现验收三合一〔BDI 真值+规范序+DiY 保留〕·**刀2 生产侧单点化/刀3 消费退役+门禁后续版本**）。近期版本一句话索引：v0.0.1809 §59.652 附：删除规则→绑定引用剥离；v0.0.1808 §59.652 下载规则幂等门+手动专用收缩；v0.0.1807 §59.651 Manager 池自愈+测试激活双刀；v0.0.1806 §59.650 追记二落库漏键；v0.0.1805 §59.650 qb 跳过校验开关；v0.0.1804 §59.649 审计 64 篇；v0.0.1803 §59.648 MI 迟到物化；v0.0.1797 §59.642 追记 backfill 收编；v0.0.1796 §59.642 瓷器域键+PTGen 兜底；v0.0.1795 §59.641 青蛙标签错位；v0.0.1794 §59.640 匿名四件套；v0.0.1793 §59.639 injecting 僵尸；v0.0.1792 §59.638 词条区豆瓣三层；v0.0.1791 §59.636 两小修；v0.0.1790 §59.635 移动竞态门；v0.0.1789 §59.634 附产物入仓；v0.0.1788 §59.634 mpegts patch；v0.0.1787 §59.633 附回归修⑤；v0.0.1786 §59.633 联动复活；v0.0.1785 CI 修复；v0.0.1784 勾选放开；v0.0.1783 §59.632 批量删除；v0.0.1782 审计 50-61 十二篇全毕；v0.0.1781 审计 52 收官；v0.0.1780 审计 51 销案收官；v0.0.1779 二轮回归五修；v0.0.1778 刀4 回归审核四修；v0.0.1777 刀4 D-4 SSE+D-5 events_gen；v0.0.1776 刀3 D 类小项批；v0.0.1775 刀2 聚合三档；v0.0.1774 刀1 集成锚补丁；v0.0.1773 刀1 五修；v0.0.1772 631 联合回归；v0.0.1771 回归三修；v0.0.1770 刀5 锚补全；v0.0.1769 刀4 评估轮+缺口修；v0.0.1768 刀3 语义顺变；v0.0.1767 刀2 回归热修；v0.0.1766 刀2 分派引擎；v0.0.1765 刀1 补丁；v0.0.1764 刀1 模型扩展；v0.0.1763 630 联合回归；v0.0.1762 刀5 锚补全；v0.0.1761 刀4 前端；v0.0.1760 刀1-3 热修；v0.0.1759 刀3 API；v0.0.1758 刀2 worker 引擎；v0.0.1757 刀1 数据模型；v0.0.1756 审计 49 BBCode XSS；v0.0.1755 审计 48 ScoringLogs 竞态门闩；v0.0.1754 审计 47 PublishStats Rows 错误处理；v0.0.1753 审计 46 fetchPublishTargets 门闩（38-46 收官）；v0.0.1752 审计 45 SystemHealth fetchLogs 竞态门闩；v0.0.1751 审计 44 DownloaderDetail fetchTorrents 竞态门闩；v0.0.1750 审计 43 DownloadTaskList 竞态门闩；v0.0.1749 审计 42 SchedulerTaskList 竞态门闩；v0.0.1748 审计 41 TorrentEventList 竞态门闩；v0.0.1747 审计 40 AuditLogList 竞态门闩；v0.0.1746 审计 39 ECharts 泄漏；v0.0.1745 审计 38 SeedingHistory 竞态门闩；v0.0.1744 AV1 软解补全 libdav1d；v0.0.1743 樱花发布适配；v0.0.1742 樱花站点接入；v0.0.1741 审计 37 TaskRegistry 锁分裂竞态修复；v0.0.1740 mpegvideo parser 热修；v0.0.1739 编码矩阵一次补全；v0.0.1738 h264 parser 热修+1737 P5 根治+三二进制+容器瘦身 450MB；更早版本见 docs/31（grep §59.X）及 git log。

**主线状态一句话**：代码质量审计 01-49 四十九篇全毕收官（33-49 十七篇整改+审计方独立复审通过·v0.0.1741-1756 十六版本）；NP 62 站适配收官（§59.450）；辅种覆盖六刀/发布链四维治理/音乐发布链均建成（docs/31 索引）。

**下一步（定案待实施·按用户指令顺序·三刀全文见各篇定案文档）**：
0. **自动发布+下载规则两案开工（进行中·2026-12-03 630 先行）**：
   - **§59.630 自动发布**：刀1 数据模型（v0.0.1757·两表+rule_ids）✓·刀2 worker 引擎（v0.0.1758·双节拍+三件套+盖章四件套+预判五态·回归审核热修三缺陷）✓·刀3 API（v0.0.1759·CRUD+启停刷T0+记录+重试·生产实测全链）✓·**刀4 前端三视图（v0.0.1761）✓**·刀5 回归锚（v0.0.1762·B7/B8）✓**——五刀全毕+联合回归三接缝修正+首簇端到端实证（v0.0.1763·fnos 首颗 pushed 樱花 tid=118878·⑱a waiting 复查全链验证）**（用户多颗观察中）
   - **§59.631 下载规则**：刀1 模型扩展（v0.0.1764+1765 补丁·四点维护闭环）✓→刀2 统一分派引擎（v0.0.1766+1767 回归热修·A/B/C 三修）✓→刀3 语义顺变 UI（v0.0.1768·文案+动作+字段）✓→刀4 任务级评估+三缺口修（v0.0.1769·5min 评估轮+enrich）✓→刀5 回归锚（v0.0.1770·scope+数据保护锚）✓**——五刀全毕+回归审核三修+联合回归④修（v0.0.1771-1772·四修全属三段链路断点·待实规则端到端验证）**
0a. **审计 50-59 十篇新定案修复（2026-12-04 开始·50 刀1 已毕）**：50 通知子系统（刀1-刀4 全毕 1773-1777+一轮回归四修 1778+二轮回归五修 1779〔前端链路登录态/401 循环/toast——两轮互补全栈闭环〕·**通知系统通电**〔消费侧 Dispatch 接线仍零·按需生长〕）→51 篇精读核验销案收官（v0.0.1780）→52 篇精读核验收官（v0.0.1781）→53 篇精读核验收官（v0.0.1782）→54-61 八篇全销案纯文档收官——**50-61 十二篇全毕**（十一篇连验 30V 动手 4·凑数八连〔60/61 漏篇自纠——用户指出·收官前必须全量清单核验禁止正则假设范围〕·V 清单≠验收标准——三关：具体缺陷+惯例核验+设计权威全文比对）
 0b. **§59.632 发布记录批量删除**：✓ 收官（v0.0.1783+1784 回归审核修①）
 0c. **§59.633 禁转解除联动复活**：✓ 收官（v0.0.1786+1787）
 0d. **§59.634 CMCTV 非标 TS DoVi 截图修复**：✓ 收官（v0.0.1788+1789 产物入仓——mpegts.c patch〔0x06+DOVI→HEVC〕·fnos 三实证+六类零回归 MD5 bit-exact）
 0e. **§59.635 主辅分离移动竞态修复**：✓ 收官（v0.0.1790·12 锚）
 0f. **§59.638 词条区豆瓣+ptgen 回填+compliance 豆瓣判据**：✓ 收官（v0.0.1792·springsunday 499080「系统禁转」案——三层修复：①词条区◎锚定定向正则〔词条主提取>faqlink 补充>标题兜底——用户三轮定案〕②ptgen 回填只填空列③compliance hasDouban 放行〔A1+A2·排除词保留·站级独立〕·12 锚+499080 实页终验 douban=35242942·**backfill 存量闭环 fnos 待用户执行**）
 0g. **§59.640 匿名发布四件套（樱花匿名案根治）**：✓ 收官（v0.0.1794——C 默认 false〔设计哲学：系统默认匹配最保守用户起点·用户成长路径=实名→手动开匿名〕+diff added 域级自愈〔等级解锁后重贴 HTML 即见「新增字段」〕+B 被拒降级自动关〔错误关键词宽匹配→重发一次→成功即关开关·同批 DB 天然承接〕+CSRF 对称·**实施中破案：migration153② 全站刷 true 是 57 站红真凶〔SQL json('true') 形态文本 grep 盲区〕+107 三站同族——双收编 no-op（已 applied 存量零影响）**·5 锚+全量绿）
 0h. **§59.641 青蛙标签值集错位修正**：✓ 收官（v0.0.1795·三颗审核拒实证 tid 209836/843/844——站方「含 HDR10+ 须同时勾 HDR+HDR10+」复合规则。根因三层：migration78 三 label 循环错位〔15/12/7〕+163/167 审计被错位 label 骗〔键-label 自洽·label-value 错位〕+复合规则零联动。migration191 修正+HDR 词条挂 [tag.hdr10, tag.hdr10_plus] 双键 OR〔财神先例同型〕·**方法论：值集审计必须复核 value 契约——label 可信前提被错位证伪**·锚=191 直调+fresh 链·249 生产待用户 OTA 后三颗重发）
 0i. **§59.642 瓷器域键+PTGen 缓存兜底三层收敛**：✓ 收官（v0.0.1796+1797 追记 backfill 收编·12/249 四颗审拒实证 tid 844057/844068/844073/844102——①migration192 域键修正〔"douban_url" 死键→"dburl" 权威·§59.559 同坑第二犯的域键侧〕②发布侧 PTGen 缓存兜底〔§59.156 设计句「落库数据+PTGen 缓存兜底」后半句从未建成——applyPTGenLinkFallback 兑现·三层防御第三道〕③IMDb 回填补桥〔§59.638 只桥豆瓣〕·**主源拓扑三要素定案〔置信度/生命周期/可编辑性——列三项全胜故 ptgen 恒兜底〕+「很多正常」假象定性〔站方宽容非投递成功〕**·11 锚+**migration193 存量 backfill 收编〔用户零操作·OTA 即生效——§59.638 fnos 豆瓣挂账+§59.642 IMDb 双清·用户动作收敛为纯 OTA+四颗重发〕**）
 0j. **§59.643 馒头详情链接 API 域错拼修正**：✓ 收官（v0.0.1798·243 实证 10 条 api.m-team.cc/detail/ 错链〔11-28 至 12-04·用户报 1305307〕——馒头双域架构〔Domain=api 域/Web=kp.m-team.cc〕·resolveBaseURL 语义辖域=API 请求域被误用于用户可见链接。模板体系正道四点：supported_sites 模板+mteamDetailURL〔三处收编〕+detailURLOf 模板分支〔dedup 场景同修〕+migration194 存量十条修正·**方法论：双域站〔apikey 族〕用户可见链接一律走 details_url_template·禁用 API 域构造**·9 锚·243 生产待用户 OTA）
 0k. **审计 61 篇 V-1/V-2 整改（后端转移检查）**：✓ 收官（v0.0.1799·61 篇独立复审的未闭两点——交叉验证全属实+补扫模式族单点收敛〔全仓唯一裸 go Background 触发〕。V-1 手动触发接 h.baseCtx〔§59.563 刀3 同 handler 漏网兄弟点先例复刻+主体 nil 门〕·V-2 Marshal 显式判错→Warn→failed·锚三〔取消语义行为锚+裸 Background 指纹+吞错指纹〕·V-3 闭合确认零动作）
 0l. **审计 62 篇八点全清（业务链 01 认证与访问控制）**：✓ 收官（v0.0.1800·首篇业务链——交叉验证八点全属实+用户大白话讨论四项定案。V-1 换锁〔改密=轮换 signing key=全 token 立即失效·先持久化再换内存消除不一致+锁读补裸读竞态·降级保底 RevokeAllRefreshTokens〕·V-2 CLI reset 补齐〔用户威胁模型切分：OS 级沦陷=死局·真实价值=自救时踢网络层小偷·1523 三层防复发〕·V-5 脱敏〔用户三要素质疑→组合链定性：config 两要素+匿名密文=应用层唯一凭证明文路径·后端删明文行+前端留空语义〕+V-6/8+V-3/4/7 文档化〔ws 注释+README 暴露面〕·锚 5〔换锁双失效/生成强度/GET 无明文〕·**摸排两发现：后端空串=不改天然成立〔*string 联动不需要〕+同包复用 maskSensitiveValue**）
 0m. **审计 63 篇七点全清（业务链 02 站点管理与适配配置）**：✓ 收官（v0.0.1801+1802 口令加密立项收官·交叉验证八点全属实+用户三轮讨论定案〔站级原子性/三层门/域名族/产品裁决：不支持自建反代+换域等 OTA〕+一轮回归 3 修正 3 补齐〔V-2 降级形态/V-4 依赖 V-7/V-3 六键+GetSeedBaseURL/seed 空/降级兼容〕。V-1 三层方案〔域名族校验〔合法集=seed base_url+domain+in.Domain 白名单背书·自证洞堵死〕+导出权威化〔BaseURL 取 seed〕+alt 本机字段〔33→32 列〕+字段漂移〕·V-2 降级同步·V-3 六键失效·V-4 脱敏·V-7 白名单〔+publish.form_fields.* 前缀族〕·V-8 校验·V-6 文档化·锚 W1-W6+**V-5 口令加密导出（v0.0.1802 §59.647——POST 导出+PBKDF2 600k+AES-256-GCM 信封+导入识别解密复用三层门+前端双 Modal+明文二次警示·锚 E1-E5+W7 端到端往返）**·存量影响面：29 两站域名漂移〔修道院 in.Domain 兜底/不可杜纠正回官方〕·**测试 fixture 死键修正〔rss.free_scrape 等历史随手键→白名单真实键·V-7 防线实证拦截〕**）
 0n. **审计 64 篇下载器四刀（业务链 03 下载器管理与连通性）**：✓ 收官（v0.0.1804·六点交叉验证全属实〔V-5 复核定性强正向零动作〕+用户三点裁决〔A 响应字段/源码扫描锚/README〕。V-1 禁用门〔buildClient enabled 拦截·**代码事实切分：HandleTest :574 不走 buildClient 独立诊断路径天然豁免——「先建后测」流不受影响**〕·V-2 runtimeSynced 响应字段〔三处 reload 失败调用方可观测〕·V-3 targets 校验〔client/site 存在双查+mapping JSON〕·V-6 级联源码扫描锚〔模型含 client_uid vs 删除清单比对〕·V-4 README·锚 D1-D3·**实施坑自纠：ClientConfig.Enabled gorm default:true——Create 零值 false 被默认值吃掉〔测试数据用 map Update 显式写〕+fixture 对齐〔预置站行+mapping JSON 形态〕**）
 0o. **§59.650 qb 跳过校验开关+state 门防线（分支任务）**：✓ 收官（v0.0.1805+**追记二 v0.0.1806 skip_checking 落库漏键**〔242 实证：HandleUpdate 只改内存 struct·落库硬编码 map Updates 11 键无该键→PUT 响应〔内存〕true 而 DB/回读/前端恒 false——**同族教训：struct 字段改动必须核对所有落库 map 清单**·锚 D4 锁 DB 真值〕·用户需求+虚假做种风险防控·精摸三面〔推种链/qb 客户端/qb+tr 源码〕。qb 每次推种全量校验 IO 极重→per-downloader 开关+**state 门防线**〔锚定种四态族 uploading/stalledUP/forcedUP/pausedUpload=qb 完整校验过硬证据·不过安全降级回现状校验路径〕·**双柱安全论证**〔state 门+piece 兼容〔辅种 pieces_hash 匹配=piece 布局相同+发布站方种改 announce 不改 piece〕〕·qb 源码实锤 skip_checking→seed_mode「Skip checking and directly start seeding」无文件也做种·tr 4.x 内建嗅探快校验〔is_new_torrent_a_seed 五重检查〕零改动·**辅种单下载器闭环用户权威定案**〔辅种随资源走·代码验证 match.ClientUID 单值〕·锚 S1-S5+D4·前端 qb 条件开关+tr 防残留〔create+update 双侧〕·**附观察：242 CPU 200-360%〔25k 种双下载器轮询重载·PUT 10-30s〕**）
 0p. **§59.651 Manager 池自愈+测试激活双刀**：✓ 收官（v0.0.1807·242「测试通过页面恒断开」孤岛案——测试=纯诊断〔直连不碰池〕与池运行态是孤岛·reload 失败〔CPU 过载 10s 超时〕不入池后无自愈。刀A 测试成功入池〔testConnection 第四返回值透出实例→Manager.Pool·enabled 守门=§59.649 V-1 禁用语义镜像〕+刀B 30s 自愈轮〔DB enabled 且池无→逐个补建·10s 连接窗·ctx 停机联动〕——任何掉池 30s 自愈〔不再需重启〕·锚 T1-T4〔失败/禁用不 Pool+自愈失败容忍+Pool 幂等〕·race 零·**回归深挖：Close 只关 idle 连接〔在途请求不中断零 panic 面〕+Pool 与自愈同窗竞态有覆盖防御**）
 0q. **§59.652 下载规则幂等门+手动专用收缩**：✓ 收官（v0.0.1808+v0.0.1809 附·242 DTU「超过5个种子就暂停」规则验证案——§59.631 设计端到端实证抓出幂等缺陷〔07:48 轮 451 颗+07:58 轮同批 448 颗重复执行·分派引擎 ActionExecutor pause 无幂等门〕。用户四轮设计讨论定案：读写模型〔读域五层/写域十动作/投影关系〕+因果耦合三律〔恒命中族→动作层门/自收敛族→不门/瞬态族→不门〕+可逆性分级〔轻指令自动域/重资源+物理数据手动专用域〕。实施三门〔pause=IsPaused/set_category=相等/set_tags=集合全等——替换语义非⊆·参数无效旁路到 dispatch fail 显性提醒〕+recheck/set_save_path 收缩手动专用〔配置层拒绝+执行层拦截+UI 下拉移除三层防线·存量排查 7 环境实测零〕+set_category/set_tags 参数必填〔「配置好才执行」〕。**242 OTA 复验门生效 A/B 铁证**〔旧版两轮 883 条 vs 新版首轮 1 条+后续零——「木乃伊」单颗执行证明门不误拦〕。**附 v0.0.1809：删除规则→绑定引用剥离**〔243 残留实证「创建→绑定→删除」悬空 id 挂绑定 CSV——handleDelete 加 stripRuleIDFromBindings·数值精确匹配不误伤 '13'/'30'·两域绑定全覆盖+剥离失败不阻塞删除〕）
 0r. **§59.653 标题重组「单点填表人」制度（三刀制·进行中）**：242「I Want Your Sex」标题虚标案——源头 HDHome 官发即虚标（BDI 实测 DTS-HD MA 5.1×2）·自转载链两站各错一颗（樱花 120429+瓷器 844505〔用户已手工改瓷器〕）。根因五层：①onBDInfoScanDone 刷技术列不刷重组列〔级联断裂·12:31 分叉时刻〕②发布「现算+锚定」两源③qualifier 白名单缺 DiY+@ 分隔符④发布记录 title 记 meta.Title〔显示≠实投〕⑤recompute 跳过 BDI 盘。**用户七轮设计讨论定案**：生产→消费单向流〔一个填表人制度〕——单点函数〔FinalizeTitle 完整迁入+计算型派生列全产出+E1a 读时最新守卫〕+四路统一〔fetch/recompute/编辑/BDI+D1 编辑簇级联〕+消费归位〔发布纯读列·列空拒发§59.254 承接〕+三道门测试锚。**刀1 v0.0.1810 ✓ 收官**〔DiY qualifier 收录+@ 分隔符扩集+三形态锚——复现验收 'DTS-HD MA 5.1-DiY@HDHome' 三合一〕·**刀2 生产侧单点化〔实施中〕**·**刀3 消费退役+门禁〔待〕**。用户挂账：樱花 120429 手工修正。
 1. **孤儿恢复优化线收官观察**（§59.182-225·遗留：辅种侧三态口径回流、柯南站方资源形态——见 docs/31）
2. **辅种 L2 三态门口径实战回流观察**（§59.184-185·遗留观察项见 docs/31）
3. **Tab1 数据源对齐+X 重构收官**（§59.226-242·全案见 docs/31 索引）
4. 发布配置 diff 维度补 StandardKeys 对比（低优先）
0. **站点级禁转小组黑名单·后续**（§59.580 定案③：摸系统支持站点的禁止规则——通用字段已就位零代码接入）

**已销账（2026-09-14）**：~~PT31 批量重获治愈 223 簇存量~~（DB 实证 mi=0/ss=0 均零——09-08 批量重获 11232 行已治愈）；~~幸运审核实战观察~~（advisory 引擎稳定运行，§59.166）；~~修道院新种站方审核观察~~（tid=1850-56 观察期毕）；~~team 域词条建设~~（R3-5/R3-6 遗留——用户销账放弃，SHB931 形态分类已归纳备查）

**活跃观察项（未闭环）**：
- ~~**自编二进制能力收窄观察（§59.628 追记二·2026-12-02）**~~（**2026-12-02 销案：追记六 AV1 libdav1d 收官**——v0.0.1739 提前补齐 mpeg2/mpeg4/vp9/vp8/avi（内置零依赖）+ v0.0.1744 补齐 AV1 真软解（dav1d·fnos 实证 `Selected decoder: libdav1d`+截图 EXIT 0）——收窄全量逆转·矩阵生产表现并入常态运维）
- **瓷器分集漏拦案残留（§59.613·2026-11-30）**：①243 生产跑 v0.0.1680 未含事实门+双层防线——用户 OTA 到 v0.0.1719+ 后续转发才治住（借颜簇红标即天然正向验证场景）；②已漏拦 6 颗（tid 843033/843034/843036/843037/843040/843084·标题 S01×内容单集不符）待用户处置（自删/观察站方反应）；③残留窗口不预实施（E01 起部分包/中文集号文件名）+误拦死局定案（人工排查·误拦多了再修）
- ~~**特征辅种 API 站案（§59.543·2026-11-20 全清单闭环）**~~：任务 2 对好大/二师兄零结果→五项全闭环（项1 SearchByPiecesHash 1534·项2 BatchMatchHashes 删除 1535·项3 导入 1:1 镜像定案·项5 import-precheck 工具 1537·项6 销案〔piecesHashSites=0 为熔断轮瞬态·21:40 健康轮铁证 queried=825 matched=15 piecesHashSites=1·追记七〕）+下载 403 修复（1536·UA 判罚根因终裁·追记四五）；生产成果：L0 31 hits+特征批量 15 命中+5 注入成功
- ~~**猪猪令牌 API 适配（2026-11-16 挂账·§59.538）**~~（**2026-11-17 销账**：API 已部署上线·PiggoAdapter 全链建成（§59.540-541 获取+值集刀+发布）·**首战五连发收官**（§59.541 附五：五颗 pushed tid 57289-57293+做种 100%·五层洋葱 1512-1515 全录）——残留观察：站方 {{ptgen}} 渲染块形态+MI 双通道接受度）
- **海豹/朱雀/可乐首颗真实发布（2026-11-04 用户定案统一挂账——用户另行安排时间测试）**：
  - 海豹：五刀+三前置+回归审核修+DryRun 全绿工程就绪（v0.0.1341 终态）；前置=用户一次性设置（设置→截图格式切 png→目标素材 Tab3 重截）+首颗两项假设终验（fetchMovieData 覆盖行为/genre 英文键接受度）
  - ~~朱雀~~（**2026-11-22 销账：首测期收官**——§59.554-555 三刀+复测修正·六连 pushed tid 55835-55840 全完美〔用户确认〕·用户连发五颗批量流畅；残留：存量两颗 5001/5002 站方编辑页手动补 note+tmdbid）
  - 可乐：获取链全通收官（§59.460）；发布侧等用户发种机权限+automation scope 勾选后探三步字段契约
- **我堡/五二目标站适配结果人工审核（§59.433 挂账——用户指令）**：两站均降级验证发版（form_config 值集未经站方当前实态实时确认）——人工审核发现漂移/拒收回传 upload HTML 走 formdiff 定位链闭环；各自前置：五二首颗发布+候选权限/我堡候选通道或权限达标补验；~~财神~~（2026-11-14 销账：实发 106 颗·84 过审+22 拒全破案修复（§59.529 杜比单键+值去重+Atmos MI 铁证）+67 站实态审计财神 diff=0——实发核验完成）
- ~~批量补推生产验证挂账（§59.509 附六）~~（2026-11-15 销账：API 小批量子项已被 OKPT 案实战覆盖——45563 案 7 颗批量补推全 pushed·新判据版；浏览器全流程为同端点低风险形态随案关闭·§59.534 附三）
- **好学重适配（§59.533 进行中·2026-11-15）**：站方改版离开 NP（Next.js+/api/v1 REST）·摸底两刀+收官完成（发布 FormData 15 字段+CSRF double-submit flux_csrf↔x-csrf-token/section-dict 值集 70 制作组含 FRDS/tags 9/详情 /detail 端点/download ✓/RSS 无）；四定案=内容全放开+旧特化（拦截/年级教材注入）废+新 framework hxpt（API 直发）+price 恒不传+anonymous 系统默认；刀2 获取链完成（HxptAdapter+factory+migration169 framework 刷+publish 临时关+双 JSON+端到端七链全绿·v0.0.1479 已发）；刀2-5 工程全链完成（v0.0.1479 获取链/1480 发布链+值集/1481 DryRun 借壳验证+tags 断链修复·五键全中 dry_run_ok）；**§59.572 关闸等站方（2026-11-25 用户定案）**：首颗实测三根因全破案——①Success 标志+②query 参数契约已修〔v0.0.1618〕·③站方 open API 不注入 source（web 路径注入·指纹库实证）→同 info_hash 下载器去重无法做种〔我方不可修〕→migration183 软关闸（is_target=0+form_config.enabled=false·json 声明保留可重开）——**重启前置=站方 API 补 source 注入+用户举报删 23941 反馈 bug**；观察项：站方修复通知/重开后契约复验（含 descr 通道刀3 nfo 定案）——观察项：source 域缺失站方容忍度/重复发种形态/promotion 非 null 值形态；~~上传权限 403~~（§59.533 附三已实证=账号权限非系统问题）
- ~~**压制编码器词组装死锁（§59.532 挂账）**~~（**2026-11-25 销账：§59.576 解挂提前实施**——用户定案（馒头 1298316 冻结案=第二次咬人）·Encode 透传门（mi.Encoded 铁证信号替代原 SourceType 启发式）+classify 连字符区分+六态锚·ground truth Zhizn 复跑 HEVC→x265 ✓）；另 Dr Strangelove 简介嵌 MI 案挂账（原站嵌套引用·用户定后处理）；引用块消费面两理论窗口零实证挂账（statement 内嵌来源规格行+desc_raw 国语/粤语/短剧未剥 quote——§59.540 附七盘点·设计无影响·误报系人工分析非系统）
- **我方声明回流治（§59.542 三刀已实施·2026-11-19）**：存量清洗待执行——243 实证 295 颗回流+13 颗双份累积·待 v0.0.1520 到 243 后前端点「简介引用清洗」backfill 一遍；获取链 DeclFilter 回调挂点已补（fetcher 直落路径）·观察新重获 statement 干净度；source_description 的 ptgen 套娃层（12172 字形态）单独立案未动
- §59.208 降级链不对称观察（fetch 无 yearless/rawname｜recovery 无 area=1）——按需生长纪律：零案例不预实施；第 3 次跨链不对称实证触发轮次库抽取重构
- ~~build-backend go test 偶发"首跑 FAIL 重跑过"~~（09-20 销账——时序 flake 族三案全闭：recordMap CreatedAt 零值×2+EventBus 异步断言×1，单核轰击验证零复现）

**已销观察项**：LuckAudit 过审率（09-02 收官——除 Suspiria MI 误判外全部正常过审，幸运专线 §59.155-163 实战验证完成）；阮玲玉两态放行（09-02 双路闭环 ✓）；243 错加无关种（用户已删）；keepfrds 列表页容量假设（朋友站日发种个位数，消解）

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

**历史详情**：§55-§59.161 全过程见 `docs/31-模块设计决策记录.md`（grep "§59.X" 定位章节）。

**⚠️ 本段维护铁律**：任务焦点只保留——版本/下一步/未闭环观察项/行为铁律。完成的章节一律一句索引行（`§59.X 见 docs/31`），**禁止累积过程叙事**（本段曾膨胀至 11.4k token——2026-09-01 治理）。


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
