# 31 下载器 Reload 覆盖旧实例不 Close

- **状态**：**已整改收官（审计方独立复审通过无附条件·纯 Go 修复）**。2026-11-30 用户指令「继续 A2」定题 **A2「`internal/client/manager.go` Reload 覆盖旧实例不 `Close`」**（承接第 30 篇盘点短名单；本篇未重做盘点，按用户指定方向直接精读定案）。代码基线 `6229cc0c`（30 篇定案已推送·纯文档零生产代码改动；生产源码自 `1ed0ecde` 未变）。
- **日期**：2026-11-30
- **定案过程**：用户定题后按开发流程铁律先查设计文档——`docs/31 §50.8`（`:57143-57151`）「DownloaderClient Close 方法（审计 2.3，v0.0.136）」明定 Manager reload 时旧 HTTP 连接池须显式 `Close()`，`§59.22`（`:67087-67104`）载明全量 `Reload`/单客户端 `ReloadClient` 两条路径并存——**有既有设计锚**（与 29 篇「设计空白、须新增铁律」不同，本篇同 27/28/30 篇属「实现违反设计」）。再精读 `internal/client/manager.go` 全文（329 行）与既有 `manager_test.go`，最后用离线 Go 包内临时测试真实驱动生产 `LoadClients`/`ReloadClient`/`HealthCheck`（`httptest` 模拟 qBittorrent 登录 + 可观测 `Close` 计数 stub）取证：阴案 A 翻红、正例 P/阳案 B 全绿、同型 A2 登记红、静态锚 S1 绿/S2 红/S3 注入自证绿。照 01-30 单案模式：技术文档直接给定案，不另起方案/规格篇。
- **复审记录**：开发者于 2026-12-01 推送整改提交 `bad60e23`（v0.0.1722），审计方独立复审通过：包内测试与 `go vet`通过、三阴性 A/B/C 翻红、复原 SHA256一致；证据见 `evidence/client-reload-close-leak-audit-verification.txt`。
- **审计范围**：`internal/client/manager.go`（`:31-83` `LoadClients`，其中 `:47` 建新实例、`:57-67` 连接、`:69` `m.clients[cfg.ID] = client` **裸覆盖**、`:73-80` 对不再活跃实例 `old.Close()`；`:130-132` `Reload` 委托；`:135-171` `ReloadClient`，其中 `:140-142` 禁用删除路径 `old.Close()`、`:163-166` 替换路径先 `old.Close()` 再赋值——**同文件正例铁证**；`:224-259` `HealthCheck`、`:261-295` `healthCheckConnected`、`:297-321` `tryReconnect` 为 F-02 同型登记范围）；设计权威 `docs/31-模块设计决策记录.md`（`:57143-57151` §50.8、`:67087-67104` §59.22）；可达性 `internal/api/client_handler.go:31/335/494/564`（create/update/delete 经 `Reload`/`ReloadClient`）、`internal/client/manager_test.go:13-23/92-118`（既有测试基建）；既有 `manager_test.go` 无「覆盖旧实例是否 Close」观测（F-02 附带）。本篇是后端第九篇系统性审计（承 01-24/26/30 后端线），也是首个**下载器客户端实例生命周期**审计。
- **审计方法**：只读源码精读 + 设计文档对照 + 离线 Go 临时测试取证（真实组件离线驱动测试法·§59.338）。临时测试放包内 `internal/client/zz_repro31_test.go`，以 `httptest.Server` 模拟 qBittorrent `/api/v2/auth/login` 返回 `Ok.` 让生产 `LoadClients` 走通覆盖路径，复用同包既有 `stubClient` 嵌入为 `countingClient`（覆盖 `Close()` 做 atomic 计数）；阴案 A=生产 `LoadClients` 覆盖旧实例未 `Close`（当前翻红），正例 P=同文件 `ReloadClient` 已 `Close`（绿），阳案 B=测试内同构修复版 `repro31LoadClientsFixed`（绿），同型 A2=`HealthCheck` 移除不活跃实例未 `Close`（登记红），静态锚 S1/S2/S3 用 `go/ast` 按函数体内 `Close` 调用相对 `m.clients[...]` 覆盖赋值的先后位置判定（S2 当前红、S3 注入自证绿）。两轮原始输出一致；临时测试取证后即删，生产两文件 SHA256 前后一致（工作区零生产改动）。工具版本与原始输出见 `evidence/tool-versions.txt`、`evidence/client-reload-close-leak-repro.txt`。
- **Impact / Intensity**：Impact L0（只读·审计方不改生产源码）、Intensity I0/I1（白盒源码精读 + 本地离线复现，不碰靶机/生产/真实用户数据）。

## 1. 背景与诚实边界

`Manager` 维护 `clients map[uint]model.DownloaderClient`（`:20`，键=恒定 DB ID）。`LoadClients`（`:31-83`）从 DB 读所有 `enabled=true` 的配置，逐个新建客户端、连接成功后写入 map（`:69`），最后清理不再活跃的配置（`:73-80`，此处**有** `old.Close()`）。`Reload`（`:130-132`）直接委托 `LoadClients`；`ReloadClient`（`:135-171`）是单客户端重连路径，替换前明确 `old.Close()`（`:163-165`）。

问题在 `:69`：当某个下载器配置仍然存在、但被全量 `Reload` 重新连接时，新实例直接覆盖 map 槽位，**旧实例没有任何 `Close()`**——其持有的 `http.Client` / transport 空闲连接池只能在 GC 时被动回收。设计 §50.8 早在 v0.0.136 就为这件事新增了 `Close()` 接口并明定 reload 时关闭旧连接池，同文件两条路径也已落地，唯独 `:69` 这条覆盖路径漏接。

必须先说清影响边界，不夸大：

- **后果是旧连接池/fd 延迟回收，非数据破坏**：不涉及保密性、不写后端状态、不丢数据；旧实例的 `Close()` 未调用，进程退出时 OS 兜底回收。
- **触发需全量 Reload 路径**：`client_handler.go:335/564` 的 create/delete 走全量 `Reload`（→ `LoadClients`）；update 走 `ReloadClient`（`:494`，已有 Close）。因此缺陷集中在 create/delete 等触发全量重载的场景，不是每次编辑下载器都踩到。
- **未取证生产事故**：没有证据表明线上发生过 fd 累积告警、连接数异常或用户可感故障；本篇结论限于源码形态与离线机制复现，不宣称生产事故。
- **真实频率未实测**：离线用可控 stub 证明「覆盖时 `Close` 是否被调用」这一确定性形态，未测量真实环境下全量 Reload 频率与旧实例存活时长——「形态可发生且违反设计」确凿，「多久发生一次」未取证。

## 2. 发现

### V-01 · `LoadClients` 裸覆盖旧实例，未 `Close`（低危 · 资源生命周期/设计一致性）

- **级别**：阅读档 **低危**。CVSS v3.1 **2.7（低）**，向量 `AV:N/AC:L/PR:H/UI:N/S:U/C:N/I:N/A:L`——经认证的管理端点触发（AV:N），条件确定无需竞态（AC:L），需高权限管理操作（PR:H），无需用户交互（UI:N），影响限于旧连接池/fd 延迟回收的可用性轻微下降（A:L），无保密性/完整性损害。按公式：ISS=1-(1-0)(1-0)(1-0.22)=0.22、Impact=6.42×0.22=1.41、Exploitability=8.22×0.85×0.77×0.27×0.85=1.23、Base=Roundup(1.41+1.23)=**2.7**。阅读档按「旧实例进程退出即回收、未取证生产 fd 累积」列低危，不夸大；若日后取证到 fd 累积导致可用性下降可据实上调。
- **证据一（静态·确凿）**：`manager.go:69` `m.clients[cfg.ID] = client` 之前无 `old.Close()`；紧邻的 `:73-80` 清理段有 `old.Close()`，同文件 `ReloadClient:163-165` 也有 `old.Close()`——「同处正例」铁证。静态锚 S2（`go/ast` 按 `LoadClients` 函数体内 `Close` 调用相对覆盖赋值的先后位置判定）实测 `false` 翻红；S1（`ReloadClient` 同判定）实测 `true` 绿。
- **证据二（行为·真实生产 `LoadClients` 实证）**：离线用例 A——本地 `httptest` 模拟 qBittorrent 登录使生产 `LoadClients` 首次连接成功，注入可观测 `countingClient` 为旧实例，再次调用生产 `LoadClients`。实测 `[阴案A] LoadClients 覆盖 id=1 旧实例总数=1 已关闭=0`，断言 `closed != 0` 翻红；两轮原始输出一致。对照正例 P（生产 `ReloadClient`）实测 `已关闭=1` 绿，证明「覆盖前 Close 旧实例」的能力在同文件已存在、只是 `LoadClients` 漏接；阳案 B（测试内同构修复版）实测 `已关闭=1` 绿。
- **影响**：每次全量 Reload 重连仍活着的下载器时可能遗留一个旧实例的连接池未显式关闭；长期运行 + 频繁 create/delete 可能累积空闲连接与 fd。单次泄漏轻微、进程重启即清零。未实测累积速率，不宣称 fd 耗尽事故。
- **复现**：`cd internal/client && CGO_ENABLED=1 /home/incast/.local/go/bin/go test -run '^TestRepro31_' -v -count=1 .`（临时测试已删，原始输出与测试源码存档 `evidence/client-reload-close-leak-repro.txt`）。
- **整改**：见 §4 刀1——覆盖前补 `if old, ok := m.clients[cfg.ID]; ok { old.Close() }`，与 `ReloadClient:163-165` 同构。

### F-01 · 既有设计明定 reload 关闭旧连接池，属实现违反设计（信息 · 设计权威）

- `docs/31 §50.8`（`:57143-57151`）「DownloaderClient Close 方法（审计 2.3，v0.0.136）」：`:57145` 问题陈述「Manager reload 时旧 HTTP 连接池无显式 Close，靠 GC 回收，频繁 reload 可能堆积 FD」；修复清单 `:57148-57151` 含「DownloaderClient 接口新增 `Close()` 方法」「`TRClient.Close()`/`QBClient.Close()` 调用 `transport.CloseIdleConnections()`」「LoadClients 重载时对被移除的旧 client 调用 `Close()`」「所有 mock 实现补 `Close()` 空实现」。`§59.22`（`:67087-67104`）进一步载明 update 改用 `ReloadClient` 单客户端重连、create/delete 保持全量 Reload——两条路径并存的权威说明。
- 与 29 篇（设计层无前端并发回写口径、属**设计空白**、须新增铁律）不同：**本篇是既有设计条目被实现漏接**，与 27/28/30 篇同型。因此刀2 设计锚**引用 §50.8 既有条目 + 同文件正例（`:141`/`:164`），不新增通用铁律、定案阶段不改 `docs/31` 正文**；与开发铁律「有记录→按设计实施，实现与设计不符→修正实现（不是绕过设计）」一致。
- **诚实口径**：§50.8 修复清单字面写「被移除的旧 client」，生产 `:73-80` 对不再在配置中的实例确已 `Close`；V-01 聚焦的是「仍在配置中、被同名同 ID 覆盖替换的旧实例」（`:69`）未 `Close`。该场景落在 §50.8 问题陈述「reload 时旧 HTTP 连接池须显式释放」的范围与意图之内，但字面条目未逐字点名「覆盖替换」——因此定性为**实现违反既有设计**，不虚构设计空白，也不擅自代用户改设计正文。

### F-02 · 同型延伸登记：`HealthCheck` / 失败分支未 `Close`（信息 · 非定题范围）

- **同型 A2（离线实证）**：`HealthCheck:251-258` 对不在 `activeIDs` 的实例只 `delete(m.clients, id)` 不 `Close()`；离线用例 A2 注入可观测旧实例后删除 DB 配置再调生产 `HealthCheck`，实测 `已关闭=0` 翻红（`t.Logf` 登记，非断言）。
- **另两处静态同型（未单独行为取证）**：`healthCheckConnected:286-288` ping 失败且重连失败时只 `delete` 不 `Close()`；`tryReconnect:315-317` 覆盖 `m.clients[cfg.ID] = client` 前无 `Close()`；`LoadClients:64` 连接失败分支 `delete(m.clients, cfg.ID)` 同样不 `Close()`。
- **边界登记**：以上均非用户定题 A2 的 `:69` 覆盖路径，**默认不并入刀1 最小修复**；是否连同整改由用户裁决。若裁决并入，复审范围扩展至这些路径并另补锚，不在本篇定案内自行扩大。

## 3. 正交性与设计权威

- 与 **09（HTTP 边界资源治理）**：09 管 `resp.Body` 排空与 transport 全局替换；本篇管 `Manager` 持有的下载器客户端实例（内含 `http.Client`）的替换生命周期——同为资源治理，但所有者与机制不同（transport vs map 槽位替换），正交。
- 与 **24（日志端点句柄泄漏）**：24 管文件句柄的 `defer` 累积与 gz 双关；本篇管连接池 `Close()` 的调用位置，正交。
- 与 **30（竞速拨号超时分支不回收迟到连接）**：30 管单次拨号内部败者 `net.Conn` 的回收；本篇管长生命周期 Manager 实例的替换回收，正交。
- 与 **02（后台任务生命周期与优雅停机）**：02 管组件 Start/Stop 在册性；本篇不涉及停机链，正交。
- 与 **18（channel 关闭责任）**：本篇不改任何 channel 关闭配对，正交。
- **设计权威明确**：见 F-01。本篇整改是**实现对齐既有设计 §50.8**，不是新增设计铁律——与 27/28/30 篇同型，与 29 篇相反，定案时已如实标注，不虚构「设计空白」。

## 4. 整改三刀（待用户实施，审计方不碰生产源码）

> 角色分工（承 23 篇更正铁律）：审计方只出本文档与证据；代码由业主实施并提交推送；审计方再按 §5 口径独立复审，不采信业主自报证据。代码基线冻结在 `6229cc0c`（生产源码自 `1ed0ecde` 未变）。修复形态以阳案 B `repro31LoadClientsFixed` 为标杆。

**刀 1｜`LoadClients` 覆盖前 `Close` 旧实例（根修·一处）**

- `internal/client/manager.go:69`：在 `m.clients[cfg.ID] = client` 前插入：

  ```go
  if old, ok := m.clients[cfg.ID]; ok {
      old.Close()
  }
  ```

  与同文件 `ReloadClient:163-165` 完全同构（含 `ok` 判断与持 `m.mu.Lock()` 调用，`:39-40` 已持锁）。
- **位置不可前移**：必须放在 `connectClient` **成功之后**（`:57-67` 的 `!connected` 分支已 `continue`）。先建新连接、成功后再关旧实例，避免新连接失败时旧实例被误关造成服务中断窗口；这与 `ReloadClient:155-166` 的顺序一致。
- 不改：`createClient`/`connectClient` 逻辑、错误分类与日志、`activeIDs` 清理段（`:73-80`）、函数签名、锁粒度、`Reload` 委托、任何调用点。
- 可达性佐证：`client_handler.go:335/564` 的 `Reload`（→ `LoadClients`）全部经此单点——一处修复覆盖全部全量重载消费点，无需逐 handler 改动；update 路径 `:494` 走 `ReloadClient` 已有 Close，零改动。

**刀 2｜阴阳双锚 + 静态位置锚 + 既有设计锚**

- 行为阴阳锚（针对真实生产 `LoadClients`/`ReloadClient`）：阴案 A（覆盖未 Close，当前 `closed=0/1` 翻红）整改后应转绿；正例 P（`ReloadClient` 当前 `1/1` 绿）常绿，防误改已有正例；阳案 B（同构修复版当前 `1/1` 绿）作整改形态标杆与可落地单测骨架。
- 静态位置锚（针对生产源码 `go/ast`，按函数体内 `Close` 调用相对 `m.clients[...]` 覆盖赋值的**先后位置**判定，不接受「函数体任意位置有 Close」的弱判定——`LoadClients:76` 清理段已有 Close，弱锚会假绿）：S1 `ReloadClient` 覆盖前有 Close（当前绿）、S2 `LoadClients` 覆盖前有 Close（当前红、整改后须转绿）、S3 对源码文本注入修复后重解析转绿（取证阶段已实证，证明 S2 非恒红虚锚）。
- 设计锚：引用 `docs/31 §50.8`（`:57143-57151`）与 `§59.22`（`:67087-67104`）既有条目 + 同文件正例（`:141`/`:164`）作为整改依据——**既有条目、定案阶段不改正文**；复审须确认实现与该条目对齐，而非新增或改动设计口径。

**刀 3｜三阴性 A/B/C 审计方独立实跑（复审阶段）**

- A（删覆盖前 Close）：把刀1 插入的 `if old, ok := ...; ok { old.Close() }` 删除 → 行为阴案 A 翻红（`closed=0/1`）+ 静态锚 S2 翻红，精确复现 V-01 原形态。
- B（Close 无条件前置）：把该 `Close` 从成功路径挪到 `createClient` 之前无条件执行，并编排「新实例创建失败」场景（DB 配置 `type` 改为不支持值使 `createClient` 返回 error）→ 旧实例被误关（`closed=1`）翻红，证明 Close 必须在 `connectClient` 成功之后、不能无条件前置。
- C（静态锚退化攻击）：把覆盖前 `Close` 替换为形态相似但无回收效果的操作（如 `if old, ok := m.clients[cfg.ID]; ok { _ = old }`）→ 静态锚 S2 须翻红（证明锚识别真实 `Close` 调用、不是「有个 if/ok」的字符串形态）+ 行为阴案 A 翻红。
- 每轮备份→注入→跑锚→复原→SHA256 逐轮一致→终态回绿；不采信业主自报证据。三阴性分别保护三个面（回收调用存在/位置正确/锚特异性），互为特异性验证。

## 5. 复审口径（用户实施后执行）

- 逐处 diff 核对刀1 与 §4 一致（仅 `:69` 前插入 `if old, ok := ...; ok { old.Close() }`，`createClient`/`connectClient`/清理段/签名/调用点零改动）；灵魂四问（nil 安全：`ok` 判断；边界安全：Close 在 connect 成功后、持锁调用与 `ReloadClient` 同构、createClient/connect 失败不误关旧实例；回归：`go vet ./internal/client/...`、`go test ./internal/client/ -count=1`，`CGO_ENABLED=1`、Go 全路径）；本篇纯 Go 后端改动，无前端验证。
- 静态锚 S1/S3 常绿 + S2 由红转绿；行为阴案 A 由红转绿 + 正例 P/阳案 B 常绿；三阴性 A/B/C 逐条翻红 + 每轮复原 SHA256 一致 + 终态回绿。
- 复审须确认 Close 位于**成功路径之后**（注入 B 判不通过）且带 `ok` 判断（空 map 槽位不 panic）；F-02 同型路径默认不在本篇整改范围——若用户另行裁决并入，复审范围按裁决扩展并另立锚。
- 生产两文件 SHA256 前后一致（审计方不改代码）；工作区干净；证据归档 `evidence/client-reload-close-leak-audit-verification.txt`。
- 等价形态宽容：静态锚基于 AST 位置语义，业主若用等价 helpers（如抽出 `m.replaceClient(id, client)` 内部先 `Close` 再赋值）实现，复审按语义判定通过、不得因文本差异误报；此时三阴性注入点须相应调整并如实记录。

## 6. 未验证 / 推断边界（不宣称）

- 生产环境是否真实发生过 fd 累积/耗尽告警、连接数异常、用户可感故障——未取证，不宣称事故。
- 真实环境下全量 Reload 触发频率、旧实例存活时长、`Close()` 对真实连接释放的数量——未测量；离线只证明「覆盖路径是否调用 `Close`」的确定性形态。
- §50.8 `TRClient.Close()`/`QBClient.Close()` 调用 `transport.CloseIdleConnections()` 的运行时效果——由设计条目记载，本篇未对真实下载器实测。
- F-02 同型路径（`HealthCheck`/`healthCheckConnected`/`tryReconnect`/连接失败分支）默认不并入刀1；是否整改待用户裁决，本篇不宣称这些路径已修复。
- 全仓其它「map 槽位覆盖/移除不 Close」形态未做穷举，本篇聚焦 `LoadClients:69` 定题点，不宣称全清。

## 证据索引

- 原始输出：`evidence/client-reload-close-leak-repro.txt`（命令 + 时间 + 工具版本 + 阴案 A 翻红 `closed=0/1` / 正例 P 绿 `1/1` / 阳案 B 绿 `1/1` / 同型 A2 登记红 `0/1` / 静态锚 S1 绿·S2 红·S3 注入自证绿 verbose 结果 + 两轮原始输出一致 + 临时测试源码全文 + 生产两文件 SHA256 前后一致 + 设计权威与诚实边界说明）。
- 工具版本：`evidence/tool-versions.txt`（本轮追加 31 篇精读段：Go 1.25.0 / CGO_ENABLED=1）。
- 设计权威核查：`docs/31-模块设计决策记录.md:57143-57151` §50.8（`:57145` 问题陈述、`:57148-57151` 修复清单）与 `:67087-67104` §59.22——既有设计锚，实现违反设计（F-01）。
- 生产目标文件基线 SHA256（取证前后一致）：`manager.go=9c370832ecfdb023ac94c9408e5ca99f74fbe038e2b086ccb1bbbc0758d8c270`、`manager_test.go=c6e8aa37d1a204eab36f37a695e36495fa0a051d31d2a856a4096224e26bae54`。
