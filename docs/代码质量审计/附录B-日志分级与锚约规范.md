# 附录B 日志分级与锚约规范

- **状态**：生效（随 §59.863-§59.865 日志体系治理建立·2027-01-01）
- **来源**：99 爆盘案/12 环境舰队体检/发布竞跑四案考古实证
- **适用范围**：`internal/`+`cmd/` 生产代码；**新增/修改任何日志语句时必须对照本规范**

## 1. 分级判据

| 级别 | 判据 | 案例 |
|---|---|---|
| **error** | 需要人工介入的失败/即将致命 | migration 失败·磁盘预警〔§59.864〕 |
| **warn** | 自动可恢复但值得注意 | domain frozen·circuit tripped·sync failed（风暴源域——限频 core 管着〔§59.865〕） |
| **info** | **低频单行业务里程碑（考古锚域）**——每簇每天个位数条 | fetch 落库·盖章·策略 applied·扫描 enqueued |
| **debug** | 高频过程细节——**默认必须关** | 生产 compose 不得 debug（99 教训：debug×mirror×风暴=28G/天） |

## 2. 三条开发判据（新增日志前自检）

1. **常态路径不打**——跳过/成功/已见是常态。判例：061a812a P0（批量循环逐条 Debug 占 90%）·§59.863 附八处（rule:184 数百万条/天·rss 四门·cookiecloud:153）。
2. **信号通道优先**——metrics 计数器/汇总行/return 值已承载就不打日志。判例：rss 四门有 `RSSTorrentsFiltered` 计数器·cookiecloud 有完成汇总行·rule 跳过有 return 值。
3. **频率预估**——预判超 ~10 条/分钟（限频阈值 §59.865）的日志：考虑聚合形态（一条汇总带计数）或不上。真失败高频重复交给限频 core 兜底，但**作者应当主动聚**而不是依赖兜底。

## 3. 考古锚契约（锚约）

以下锚是**案件考古的时序重建依据**（§59.858 截图案/§59.860 BI 案的时间线全靠它们）。**契约由 `internal/util/zz_log_anchor_contract_test.go` 硬断言钉死——重构挪走/误删任何锚=测试红=强制有意识更新契约表**。

| 锚 | 位置 | 考古用途 |
|---|---|---|
| `metadata fetched and stored` | metadata/fetcher.go | fetch 落库时刻（242 两案时间线起点·§59.865 升级 info） |
| `infer final gated: incomplete` / `infer final tags applied` | api/fetch_postprocess.go | 完整性门轨迹（65 案判定链证据） |
| `mainline ptgen: applied` | api/fetch_postprocess.go | PTGen 主链到达 |
| `screenshot subtitle selection` / `local screenshots captured` / `uploaded local screenshots` | publish/artifact_generator.go | mpv 截图链三段（§59.858） |
| `screenshot strategy applied` / `screenshot cache hit` / `screenshot strategy total failure` | api/fetch_postprocess.go | 截图策略落库/缓存/全灭（§59.858/§59.63） |
| `bdinfo scan enqueued` / `bdinfo rescan requested` | publish/bdinfo_queue.go / api/bdinfo.go | BI 扫描入队（§59.860 判据链） |
| `BDInfo scan starting` | publish/bdinfo.go | BI 起扫里程碑 |
| `cluster reviewed propagated` | api/publish_helpers_cluster.go | 盖章时刻（§59.598） |
| `push: infohash changed by site` / `skip_checking applied` | pusher/pusher.go | 站方改写/跳检（§59.689） |
| `upload multipart fields` | adapter/adapter_nexusphp_upload.go | 投递组装形态 |
| `log storm suppressed` | util/ratelimit.go | 限频汇总（§59.865） |
| `磁盘剩余空间不足` | util/diskwarn.go | 磁盘预警（§59.864） |
| `starting pt-forward` / `screenshot engine enabled for publish` | cmd/pt-forward/main.go | 进程启动/引擎装配 |

**删锚流程**：确需删除（语义废弃等）→ 同步更新契约表与本文档 → 测试绿——禁止静默删除。

## 4. 反契约（禁回涨清单）

§59.863 附八处常态路径刷屏已删（`TestLogNoiseSwept` 禁回涨）：`torrent already seen, skipping` / `torrent skipped by publish time gate` / `torrent skipped by official-only gate` / `torrent skipped: not free` / `cookie synced` / `rule action skipped: target state already reached` / `rule release skipped: not limited (reality gate)` / `BDInfo progress`。

## 5. 相关基建（消费面）

- 限频聚合 core（§59.865）：单键 10/分钟·全局 2000/分钟·5 分钟汇总——新刷屏自动接管
- 磁盘预警 watchdog（§59.864）：1h·<5GB 或 <10% 双门槛·error 级
- 生命周期（§59.864）：max_age_days 兜底 30·compress 指针兜底 true
- error 文件 error-only 语义（§59.863）：sanitize 逐 sink 后 tee
- 配置化（规划 §59.866+）：settings 键+前端 UI+热生效
