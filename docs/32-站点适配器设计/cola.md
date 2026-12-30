# 可乐（ColaPT）站点适配器设计

## 站点信息

| 项目 | 值 |
|------|-----|
| 站点名称 | 可乐（ColaPT） |
| 域名 | www.colapt.com（Web + **官方 open API `/api/v1/*`** + automation 上传面）/ api.colapt.com（旧 MoviePilot 兼容面）/ tracker.colapt.com（Tracker） |
| 官方 API 文档 | **https://www.colapt.com/api-docs**（由站点内置契约生成，当前 contract **40.38.0**，2026-12-29 落盘） |
| 引擎 | reelcore（自研）。当前权威对外契约为 **open API（`x-open-api` 操作 + `X-API-Key` scopes）**；旧 MoviePilot 兼容面（mTorrent schema）属历史通道，不在 `x-open-api` 契约内 |
| 认证方式 | **`x-api-key` 头**（Key 前缀 `rcapi_`） |
| ⚠ 认证禁忌 | 禁止同带 Cookie / Authorization / Origin——带了反被判浏览器请求拒绝 |
| API Key 管理 | /account/tracker?tab=api（Web 登录态）；Key 只显示一次（仅存哈希）；按 scope 分能力 |
| scope 面 | **官方 `/api-docs`（contract 40.38.0，2026-12-29 重读）**：`read`=listMedia/getTorrent/matchTorrentHashes/listMySeeding/personalStats 等；`download`=createDownloadLink/downloadSubtitle；`torrent.upload`=`/api/v1/automation/*`；`seedgroup`；`torrent.withdraw`。任何非 `x-open-api` 端点（含 `api.colapt.com` 兼容面 `/api/member/profile`）对 API Key 一律 403 `api_key_scope_denied`；当前 Key 实配 `read`+`download`+`torrent.upload`。旧「兼容面=mtorrent.compat」记录属旧契约（见下方兼容面历史节） |
| CookieCloud | colapt.com |
| Tracker | https://tracker.colapt.com/announce?passkey=xxx（passkey 嵌 announce——tracker 专用，不进系统凭据） |
| ⚠ 双钥匙 | tracker passkey 与 **RSS Key 是两把不同的钥匙**（实测前缀不同）：RSS Key 用于 torrentrss.php 参数+`/feeds/downloads/{RSSKey}/{id}` 下载直链（account/tracker?tab=rss 页获取） |
| 候选制 | submit → 审核流（API 上传三步终态） |

## 架构分层（三面分离——全库首见）

```
www.colapt.com   = Web 前端外壳（SPA）+ 官方 open API（/api/v1/*，X-API-Key）
                   + automation 上传面（/api/v1/automation/*，torrent.upload）
                   + Web JSON（/api/v1/*，cookie 登录态）
api.colapt.com   = 旧 MoviePilot 兼容面（/api/*——历史通道，非 x-open-api）
tracker.colapt.com = Tracker（passkey 嵌入 announce）
```

- 官方 open API 与 automation 都在 **www 主机**；现有 API Key（`read`+`download`+`torrent.upload`）应使用 www 主机 + `X-API-Key`
- 旧兼容面 `api.colapt.com` 不在 `/api-docs` 契约，任何非 `x-open-api` 端点对 API Key 返回 403 `api_key_scope_denied`
- PT-Forward `base_url` 仍保留 **api.colapt.com**（历史兼容面/RSS 等尚未迁移资产）；**获取链与 API Key 探活已迁 open API，统一走 `config.Domain`（www）**，不得复用 `resolveBaseURL`（§59.838/§59.840 已按此实现）

### framework 定案：`cola`（2026-11-03 用户定案）

可乐是 **reelcore 自研架构**，与 M-Team 各自架构——**不混用 mteam 架构名**：

- `framework: "cola"`（资产+migration142 存量刷正）
- **v0.0.1329 起：独立 `ColaAdapter`**（与 MTeamAdapter 平级；2026-12-29 获取链已迁 open API，不再调用 `mtorrentCore` 兼容面方法；三列分层见 docs/31 §59.460 附五、§59.840）
- ~~Factory：`case "cola"` → MTeamAdapter（实现层同构复用）~~（历史形态，v0.0.1329 前）
- ~~默认路径/发布配置仍沿用 mteam 值（发布链待 automation 迁移）~~ **v0.0.2084 起独立**：`defaultPaths("cola")` 走 open API 路径（Upload=`/api/v1/automation/torrents`、Detail=`/api/v1/torrents/{id}`、Browse=`/api/v1/media`、RSS=`/rss`），`defaultPublishConfig("cola")` 独立八域（§59.841）；**API Key 测试端点已改 open API `GET https://<Domain>/api/v1/me/stats`**（§59.840）；**RSS 策略表独立**（guid_regex+RequiresSideLoading——见 §RSS 通道契约，v0.0.1325 修正）
- detect 特征判定：`reelcore` 字样 → cola（探测完备）
- 前端架构标签：`Cola (ReelCore)`

## MoviePilot 兼容面契约（获取链——MTeamAdapter 同构复用）

> **2026-12-29 重读 `/api-docs` 后的定位**：当前官方契约（contract 40.38.0）只文档化 `www.colapt.com` 上的 `x-open-api` 操作与 `X-API-Key` scopes `read`/`download`/`seedgroup`/`torrent.withdraw` + `torrent.upload`（automation）；`api.colapt.com` 旧兼容面不在 `x-open-api` 契约内，现有 Key（read+download+torrent.upload）调 `POST api.colapt.com/api/member/profile` 得 403 `api_key_scope_denied`——**不是缺某个键 scope，而是该端点不属于 open API 契约**。本节保留作旧契约/历史参考；现有 Key 的获取链应改走下方「open API 面」。

| 端点 | 用途 | 权限 | 实测（2026-11-03） |
|---|---|---|---|
| POST /api/member/profile | 用户资料 | Key 有效 | ✓ uid=907 <用户名> |
| POST /api/torrent/search | 关键词搜索 | catalog.read | ✓（响应字段 id/name/smallDescr/size/category/imdb/status.discount） |
| POST /api/torrent/genDlToken?id=N | 换下载票 | torrent.download | ✓（首试超时=节流，冷却后通） |
| GET /downloads/<凭据>/<id> | 下载 .torrent | 凭票访问 | ✓ 7997B bencode |
| POST /api/member/getUserTorrentList | 做种列表 | Key 有效 | ✓ 200（v0.0.1324 实测，条目 `{torrent:{size,source}}`——做种数降级通道） |
| POST /api/tracker/myPeerStatus | peer 状态 | Key 有效 | ✓ **2026-11-04 复验定案**：站方端点=简名 `myPeerStatus`（200 `{code,data:{seeder:N}}` 仅做种数）；代码误用全名 `myPeerStatistics` 恒 403——已改三层降级（全名 M-Team→简名可乐→getUserTorrentList 兜底，v0.0.1327） |
| POST /api/msg/search · markRead | 站内信 | Key 有效 | — |
| POST /api/subtitle/* | 字幕四件套 | catalog.read | 返回空（本站无字幕文件） |
| ~~POST /api/torrent/detail~~ | **✗ 不在契约**（scope_denied 实证） | — | 已解决：Web 面 `GET /api/v1/torrents/{id}` 降级（v0.0.1324/1325，见 §获取链补全） |

### 响应形态

- `{"code":"0"}` 字符串与 `{"code":0}` 数字**混合形态**（profile 字符串/search 数字）——MTeamAdapter `json.Number` 解析容错 ✓
- 错误：`{"error":{"code":"api_key_scope_denied","message":...,"request_id":...}}`

### MTeamAdapter 复用对照

| MTeamAdapter 实现 | 可乐复用性 |
|---|---|
| x-api-key 头（:198） | ✓ 直接复用 |
| POST /api/torrent/search（searchViaAPI :92） | ✓ 同路径同字段 |
| POST /api/torrent/genDlToken（DownloadTorrent :218） | ✓ 同路径 |
| code json.Number 解析 | ✓ 混合形态容错 |
| POST /api/torrent/detail（GetTorrentDetail/Detect） | ✗ **兼容面无此端点**——已实施 Web 面 `/api/v1/torrents/{id}` 降级（403 触发，字段更全） |

### 契约差异修复（2026-11-03 实施代码层，§59.460）

**PT-Forward 工程适配记录**：MTeamAdapter 复用时发现的响应类型差异（MTeamAdapter 原实现对齐 M-Team 响应形态，可乐实际响应为真数字——两站各自实现无关联，仅 PT-Forward 内部共用 adapter）：

| 字段 | MTeamAdapter 原实现（M-Team 形态） | 可乐实际响应 | 修法 |
|---|---|---|---|
| search data[].id | 字符串 `"13573"` | 数字 `13573` | `json.Number` 双兼容 |
| memberCount.shareRate 等 4 字段 | 字符串 `"999999"` | 数字 `999999` | `json.Number` 双兼容 |
| URL 基址 | domain 即 API 主机（api.m-team.cc） | **domain=www 主机，base_url=api 子域** | `resolveBaseURL` BaseURL 优先 |
| 签名 URL 下载 | 带 x-api-key ✓ | **带 x-api-key → 403 scope_denied** | 403 时无头重试（签名自含鉴权） |

### 节流

~~连续快速请求被节流——肉丝同族~~ **定性修正：非环境层，是站方限流器**（Key 维度 60/min 突发 20——见 §限流三层结构定量节）。

## 官方 open API 契约（权威·`/api-docs` contract 40.38.0·www 主机·2026-12-29 落盘）

> 权威入口：`https://www.colapt.com/api-docs`（页面由站点内置契约生成，只收录标记 `x-open-api` 的操作，随契约自动变化）。本节为 2026-12-29 按该页落盘的完整契约摘要；下方/上方的 MoviePilot 兼容面历史节仅作旧通道参考。

### 认证与 scopes

- **凭据**：`X-API-Key` 请求头（Key 在 Web `账号 → API Key` 创建；明文仅展示一次，可建多把按用途管理）。带 Key 的请求**不得**同时带 Cookie、`Authorization`、`Origin`，无需 CSRF。
- **实时鉴权**：每个请求按 Key 所属账号的当前状态与权限判定（禁用账号/撤销权限立即生效）。
- **scope 表**（`MachineScope`）：

| scope | 可调操作 / 端点 | 说明 |
|---|---|---|
| `read` | `getTorrent`、`listConversations`、`listMedia`、`listMediaSubtitles`、`listMySeeding`、`matchTorrentHashes`、`personalStats` | open API 读取面（60 次/分） |
| `download` | `createDownloadLink`、`downloadSubtitle` | open API 下载面（120 次/分） |
| `torrent.upload` | `/api/v1/automation/*` | 发布三步 REST（鉴权段提及，操作未列在 `/api-docs` Operations 表） |
| `seedgroup` | `/api/v1/plugin/seed-group/assignment`、`/api/v1/plugin/seed-group/state` | 只服务保种组插件 |
| `torrent.withdraw` | `removeTorrent` | 撤回发布；API Key 还需 live upload automation access，且仅本人 |

- **非 `x-open-api` 端点**（含 `api.colapt.com` 旧兼容面 `/api/member/profile` 等）对 API Key 一律 `403 api_key_scope_denied`。
- **当前 DB 内 API Key 实配**：`read` + `download` + `torrent.upload`（用户确认；下方实测全部通过）。

### 限流 / 数字 / 错误

- **限流**：每 Key 每分钟 `read` 60 / `download` 120（UTC 自然分钟）；响应头 `X-RateLimit-Limit`/`X-RateLimit-Remaining`/`X-RateLimit-Reset`；超限 `429 rate_limited` + `Retry-After: 60`。`q` 关键词搜索另有 30 次/分独立限制（共享页缓存命中不计）；`matchTorrentHashes` 一次调用（无论多少 hash）计 1 个 read 配额。
- **数字**：`*_bytes` = 十进制整数字符串；caps = 4 位小数字符串；ratio = 4 位小数字符串或 null（分母 0/无限）；时间 = RFC3339；站点读不到的计数 = null（**从不写 0**）。
- **错误信封**：`{"error":{"code":"…","message":"…","request_id":"…","fields":{…}}}`；**按 `code` 分支，不要按 HTTP status 猜**。
- **错误码**：400 `invalid_request`；401 `authentication_required`/`invalid_credentials`；403 `api_key_scope_denied`/`origin_denied`/`password_change_required`/`permission_denied`；404 `not_found`；409 `idempotency_conflict`/`revision_conflict`/`state_conflict`；410 `gone`；413 `payload_too_large`；415 `unsupported_media_type`；429 `rate_limited`；503 `outcome_unknown`/`service_unavailable`。

### 操作清单（open API 全部 `x-open-api` 操作）

| 操作 | 方法与路径 | scope | 要点 |
|---|---|---|---|
| `personalStats` | `GET /api/v1/me/stats` | read | 仅当前用户；返回 `user{id,username,avatar_url}`、`joined_at`、`billed_uploaded_bytes`/`billed_downloaded_bytes`、`raw_uploaded_bytes`/`raw_downloaded_bytes`、`ratio`、`points_balance`、`class_name`、`seeding`、`seeding_bytes`、`leeching`、`completions`、`unread_messages`、`projection_updated_at`、`totals_updated_at` |
| `listMedia` | `GET /api/v1/media` | read | 搜索/最新/榜单；**按作品分组分页**（默认 25 组、每组 8 个版本），响应 `items[]` 含 `group_id`、`media`（可 null）、`versions[]`、`visible_count`、`matched_count`、`seeders_total`、`best_promotion`；顶层 `page/page_size/total/total_pages`。关键参数：`page`、`page_size`、`version_limit`、`sort`（latest/title/year/size/seeders/leechers/completions/rating/imdb_rating/popularity）、`q`（关键词）、`year`、`genre`、`resolution`、`source`、`video_codec`、`hdr`、`audio`、`subtitle`、`seeded`、`version_sort`（resolution/size/latest）、`category`（anime/movie/tv/variety/documentary/other）、`douban_id`、`imdb_id`、`direction`、`view`（media/torrents/series/works）、`since`、`shelf`、`region`、`has_versions`、`chart`、`series_id`、`season_number`、`episode`、`country`、`official`、`effect_subtitles`、`uploader`、`official_first`。未知参数/重复标量参数 400；仅含已过审且完全发布的可见种；`view=torrents&sort=latest&since=…` 为增量拉取（每项带 `info_hash`/`promotion`/`hit_and_run`）；JSON 响应预算 32 MiB |
| `getTorrent` | `GET /api/v1/torrents/{id}` | read | 版本元数据+完整 release_name+文件列表。关键字段：`id`、`release_name`、`subtitle`、`description`、`size_bytes`、`info_hash`、`source_info_hash`、`media_id`、`release_scope`、`release_seasons`、`resolution`、`source`、`video_codec`、`audio`、`hdr`、`subtitles`、`tags`（服务端推导不可写）、`media_info`（MediaInfo 或 BDInfo 文本）、`screenshots`、`files[]`、`status`、`publication_stage`（draft/submitted/published/rejected/withdrawn）、`submitted_at`、`published_at`、`revision`、`site_revision`、`site_write_state`、`actions`、`viewer_is_owner`、`download_allowed`/`download_denied_reason`、`seeders`/`leechers`/`completions`、`promotion`、`promotion_refresh_at`、`seed_guard`、`guard_credit_ratio`、`seed_reward`、`official`、`anonymous`、`publisher`、`draft_expires_at`。不可见返回 404；`pending` 且 `submitted_at=null`=草稿（`publication_stage=draft`）；`approved` 历史行即使 `submitted_at=null` 也是已发布。`screenshots` 为旧式独立截图 URL（文档注明发布时可选、无最少张数；图片也可嵌入 description BBCode）——与 wiki 新手发种指南的截图要求存在口径差，automation 侧实际限制待字段契约探测 |
| `matchTorrentHashes` | `POST /api/v1/torrents/hashes` | read | 请求 `{info_hashes:[], content_keys:[]}`，各 ≤500；一次计 1 read 配额；响应 `{checked, matched[], content[], unmatched}`；`matched[]` 行含 `client_hash`、`id`、`info_hash`、`source_info_hash`、`via`（`info_hash`=已有本站种 / `source_info_hash`=同内容异源源种）、`size_bytes`、`published_at`。同 frozen `GET /api/v1/plugin/match` |
| `listMySeeding` | `GET /api/v1/me/seeding` | read | 当前正在做种列表（live peers，无剩余下载；同一种多客户端去重），按 id 升序；`page`/`page_size`；`items[]` 含 `id`、`seeders`、`size_bytes`；`total` 为做种数；tracker peers 不可读时 503（不返回空列表）；与 `personalStats.seeding`（流量投影优先）最多差一个投影周期 |
| `listConversations` | `GET /api/v1/me/conversations` | read | `page`/`page_size`/`tab`（personal 默认、system）/`q`（≤100 字）/`with`/`unread`；响应 `items/page/page_size/total/total_pages`；站内信未读/会话 |
| `listMediaSubtitles` | `GET /api/v1/media/{media_id}/subtitles` | read | 外部字幕列表+上传限制/奖励/今日用量：`config`+`items[]` |
| `createDownloadLink` | `POST /api/v1/torrents/{id}/download-links` | download | 返回 `{"download_url":"{origin}/downloads/{token}/{id}?exp=<unix>&sig=<hmac>"}`；URL 为单次授权（绑定成员+种子+TTL，TTL 头 `x-download-link-ttl-seconds`）；**下载 `download_url` 时不带 API Key/不需要会话**，站点每次重新校验账号、`torrent.download` 权限与种子 gate，内容带该成员 passkey announce；未过审 404；无 `torrent.download` 403（发种人本人可下载自己的）；无 Origin/CSRF；相当于旧 `genDlToken` 的 open API 版 |
| `downloadSubtitle` | `GET /api/v1/subtitles/{id}/download` | download | `application/octet-stream`（zip 包 `application/zip`）；免费不计流量 |
| `removeTorrent` | `POST /api/v1/torrents/{id}/remove` | torrent.withdraw | 请求体 `{expected_revision, reason}`（reason 非空），`Idempotency-Key` 头必填；204 表示网站状态+审计+通知+发布 outbox 原子提交；仅本人（含管理员 Key）；不删记录、不扣发种积分 |
| `getSeedGroupAssignment` / `reportSeedGroupState` | `GET /api/v1/plugin/seed-group/assignment` / `POST /api/v1/plugin/seed-group/state` | seedgroup | 保种组插件专用；非组员 403；`X-Plugin-Instance` 头上报 state 时必填 |

### 现有 Key 实测（2026-12-29·只读/非提交，仅带 `X-API-Key`）

| 请求 | 结果 | 判定 |
|---|---|---|
| `GET /api/v1/me/stats` | 200 | read ✓ |
| `GET /api/v1/media?page_size=1` | 200 | read ✓ |
| `GET /api/v1/torrents/999999999` | 404 `not_found` | read scope 已过（进入对象查找） |
| `POST /api/v1/torrents/999999999/download-links` | 404 `not_found` | download scope 已过（进入对象查找） |
| `POST /api/v1/torrents/hashes` 空 `info_hashes` | 400 `openops.query_empty` | read ✓（§59.838 已接入） |
| `POST /api/v1/automation/torrents` 空 JSON 体 | 400 `upload.torrent_invalid` | torrent.upload ✓ 进入文件校验；未创建记录 |
| `PUT /api/v1/automation/torrents/999999999/metadata` `{"expected_revision":1}` | 404 `torrent.not_found` | torrent.upload ✓ 路由与鉴权通过 |
| `POST /api/v1/automation/torrents/999999999/submit` 空体 | 400 `common.invalid_input`（`expected_revision` 必填；body 二选一 `media_id` 字符串（`rc…`/`tt…`/豆瓣 URL/TMDB URL）或 `new_media` 对象） | torrent.upload ✓ 进入字段校验 |
| `GET /api/v1/automation/torrents` / `OPTIONS` | 403 `api_key_scope_denied` | 该路由/方法不在 Key 权限内 |
| `POST api.colapt.com/api/member/profile` | 403 `api_key_scope_denied` | 旧兼容面端点非 `x-open-api`，不能据此判断缺 scope |

### 与 PT-Forward 的映射及实施状态（2026-12-29 获取链迁移完成）

| PT-Forward 能力 | open API 对应 | 当前实现（2026-12-29） | 状态 |
|---|---|---|---|
| 搜索 | `GET /api/v1/media`（`view=torrents` 全局按 torrent 分页；`q`/筛选/分页） | `ColaAdapter.searchViaOpenAPI`：`config.Domain` + `X-API-Key`，发 `view=torrents`、`page`/`page_size`/`q`/`sort`/`category`（跨站分类收敛为 open API 枚举，未知值省略）；解析 `items[].versions[]`，`version.promotion` 优先、缺省回落 `best_promotion`，`FreeOnly` 客户端过滤，按 `total_pages` 循环至 `maxResults`；无 Key 回退 Generic | 已完成 |
| 详情 | `GET /api/v1/torrents/{id}`（read） | `detailViaOpenAPI` 走 `X-API-Key`（无 Cookie/Authorization/Origin）；映射 `release_name`/`subtitle`/`description`/`size_bytes`/`info_hash`（小写归一）/技术规格/`media_info`/`screenshots`/`tags`/`published_at`/`files[].{path,size_bytes}`；无 Key 时保留同路径 cookie Web JSON 回退 | 已完成 |
| 用户统计 | `GET /api/v1/me/stats` | `statsViaOpenAPI` 映射 `user.username`、`class_name`、`billed_uploaded_bytes`/`billed_downloaded_bytes`、`ratio`（null/缺失且下载>0 时按上传/下载计算）、`points_balance`、`seeding`、`seeding_bytes` | 已完成 |
| 做种数 | `GET /api/v1/me/seeding`（live）或 `me/stats.seeding`（投影） | `FetchUserStats` 先取 `me/stats`，再请求 `me/seeding?page_size=1` 用 `total` 覆盖；503/失败回落 `me/stats` 投影值（不使统计失败） | 已完成 |
| 种子下载 | `POST /api/v1/torrents/{id}/download-links` → 无 Key GET `download_url` | `downloadViaOpenAPI`：先 POST 取 `download_url`，再对签名 URL **不带 API Key/Cookie/Authorization** 裸 GET；404/403/429 使用统一错误信封分支 | 已完成 |
| 优惠检测 | `getTorrent.promotion` | 实测 `getTorrent.promotion` 与 Web 结构同构 `{accounting_applied,download:{num,den},upload:{num,den},ends_at}`；`discountViaOpenAPI` 走 open API，统一映射 FREE/2XFREE/50%/2X50/25%/30%/70%/75%/2XUP，未知比例或缺失/非法 num/den 回 NONE；无 Key 保留 Web cookie 回退 | 已完成 |
| 辅种 hash 反查 | `POST /api/v1/torrents/hashes` | `ColaAdapter.BatchCrossSeedHashes`（§59.838，已走 Domain+Key） | 已完成 |
| 站点管理「测试 API Key」 | `GET /api/v1/me/stats`（或 `/media?page_size=1`） | `site_handler_crud.testAPIKeyAuth` cola 分支改走 `config.Domain`（www）`GET /api/v1/me/stats` + `X-API-Key`；解析 `{"error":{"code","message"}}`，401 报 Key 无效，403 `api_key_scope_denied` 报「Key 有效但缺 read scope」、`permission_denied` 报账号权限不足、`password_change_required` 报需改密，429 带 `Retry-After`；备选域名探测同步覆盖 Domain；`supported_sites.json` 提示文案已更新为 open API reads/download/torrent.upload | 已完成 |
| 发布上传 | `/api/v1/automation/*` 三步 REST（torrent.upload） | `ColaAdapter.UploadTorrent` 三步（§59.841）：①POST 二进制 .torrent（`application/x-bittorrent`）→201 取 id/revision ②PUT metadata（JSON+`expected_revision`·movie/other 显式 `release_scope:null`）→200 重读 revision ③POST submit（`Idempotency-Key`+`{media_id}` 或 `{new_media}`）→200（submitted 审核中/published 均=成功）；409 `duplicate`/`torrent_conflict`→AppError 15002→现有 executor duplicate 终态；executor `colaPublishInject`（`cfg.Framework=="cola"` 门控）产出 cola 通道字段经 `ExtraFields["cola_publish"]` 桥接；form_config 八域+ValueMappings 走通用 jobs 链；migration241 开闸+双 JSON `publish_supported:true` | **已实施（v0.0.2084·§59.841）**——离线 httptest 锚全绿；真实首颗待用户安排（submit 失败错误码族与 `media/ensure` 均为观察项） |

**获取链迁移测试锚（2026-12-29）**：
- `internal/adapter/adapter_cola_test.go`：promotion 全档位/缺失防御/Web 回退；open API 详情字段与 Web 回退；搜索请求参数（`view=torrents`/`q`/`page`/`sort`/`category` 收敛）/`versions[]`+`best_promotion` 回落/`FreeOnly`/跨页；`me/stats`+`me/seeding` 映射与 503 回落；`download-links` 两步及签名 URL 禁带 Key/Cookie；401/403/404/429/400 错误信封。所有用例以 `Domain=httptest`、`BaseURL=不可达 api 主机` 防误走 `resolveBaseURL`，并断言只带 `X-API-Key`、不带 Cookie/Authorization/Origin。
- `internal/api/site_handler_cola_test.go`：API Key 探活成功/401/403 scope/403 permission/429/503 与备选域名覆盖 Domain。
- `internal/adapter/adapter_cola_crossseed_test.go`：既有 §59.838 cross-seed 锚继续通过。

## automation 上传面（发布链——三步 REST，全库首见第三形态）

**主机：www.colapt.com**（api 子域网关 404 实证——与兼容面分开部署）。

```
① POST /api/v1/automation/torrents          上传原始 .torrent 文件
② PUT  /api/v1/automation/torrents/{id}/metadata  保存版本信息+截图地址
③ POST /api/v1/automation/torrents/{id}/submit    提交审核（media_id 或 new_media）
```

规则（站方 wiki 发种指南+历史探测；`/api-docs` 仅在认证段提及 `torrent.upload` 驱动本面，未列三步字段级契约）：
- 只能操作自己的上传
- **截图 ≥3 个不同有效图片地址**（wiki 新手发种指南口径——URL 直投、API 不提供图片上传；注意 `/api-docs` 的 `getTorrent.screenshots` 说明为旧式独立截图「发布可选、无最少张数、也可嵌 description BBCode」——两处口径不一致，automation metadata 的实际下限待字段契约探测确认）
- **无 PTGen**（描述自组装）
- 作品可使用已有编号（media_id）或自行填写资料（new_media）
- 修改携带 **expected_revision**（乐观锁）
- 提交携带 **Idempotency-Key**（幂等头——肉丝同款）
- 请求结果未知时读该记录核对再继续，不要重复上传
- 退出登录不使 Key 失效；改密/重置 2FA 撤销 Key

### 探测状态（2026-11-03）

| 探测 | 结果 |
|---|---|
| api.colapt.com/api/v1/automation/torrents | 网关 404（openresty——不在此主机） |
| www.colapt.com/api/v1/automation/torrents | `api_key_scope_denied`（**路由存在 ✓**——Key 未勾 automation 面） |

**待办（2026-12-29 更新）**：scope 已确认（现有 Key 含 `torrent.upload`，见下重测）；仍待探三步字段级契约（①上传 .torrent 的 multipart 字段名/必填项 ②metadata 字段集 ③submit 的 `new_media` 结构）——只允许非提交参数探测/契约文档，真实上传须等适配实现与用户另行安排。

### 自动化面重测（2026-12-29·只读/非提交探针）

- 现有 API Key（DB 中 `rcapi_` 前缀 Key，仅在探针进程内解密）：**automation 面 scope 已可用**（不再返回 403 scope_denied）：
  - `POST /api/v1/automation/torrents` 空 JSON 体 → 400 `upload.torrent_invalid`（进入文件校验；未创建记录）
  - `PUT /api/v1/automation/torrents/999999999/metadata` `{"expected_revision":1}` → 404 `torrent.not_found`；带 `title` 字段 → 400 `request.field_not_allowed`（metadata 字段集不接受 title）
  - `POST /api/v1/automation/torrents/999999999/submit` 空体 → 400 `common.invalid_input`：`expected_revision` 必填，body 二选一分支 `media_id`（string，匹配 `rc…`/`tt…`/豆瓣 URL/TMDB URL）或 `new_media` 对象；`media_id` 传数字被拒
  - `GET /api/v1/automation/torrents` 与 `OPTIONS` → 403 `api_key_scope_denied`
- 同一 Key 其它能力（依 `/api-docs` 重读修正）：`POST /api/v1/torrents/hashes` 空 `info_hashes` → 400 `openops.query_empty`；`GET /api/v1/me/stats` → 200；`GET /api/v1/media?page_size=1` → 200；`GET /api/v1/torrents/999999999` → 404；`POST /api/v1/torrents/999999999/download-links` → 404——**read+download scope 均可用**。`POST api.colapt.com/api/member/profile` → 403 `api_key_scope_denied` 只说明该旧兼容面端点不属于当前 x-open-api 契约（任何非 x-open-api 端点对 API Key 均 403），不能据此推断缺 `mtorrent.compat` scope
- **发布适配回归检查**：仓库内发布链尚未实现——
  - `ColaAdapter` 未覆写 `UploadTorrent`，会落到 `GenericAdapter.UploadTorrent`（通用 HTML multipart，默认 `/upload.php` 拼在 `base_url` 的 api 主机），与 automation 三步 REST 不符；
  - 可乐站 `is_target=0`、无 `publish_form_config`；`supported_sites.json` 无 `publish_supported=true` → `IsPublishSupported=false`
  - 结论：**Key 的 automation scope 已通过三步路由校验**，但 PT-Forward 侧仍缺三步 REST adapter + form_config + 完整字段契约（尤其是 metadata 字段集、submit 的 `new_media` 结构）；真实首颗前不得宣称可发布。按用户要求本次测试未做任何真实提交/草稿创建。

### PT-Forward 实施设计（2026-12-29 落盘·§59.841 权威）

> 完整决策链见 docs/31 §59.841；本节是站点侧字段映射的权威定义。

**契约补充事实（40.38.0 spec 精读，checkpoint 前未记录）**：
- `POST /api/v1/automation/media/ensure`（`EnsureMediaRequest{media_id(rc…)/douban_id/imdb_id(tm{7,8})/tmdb_ref/new_media/season}`→`{media_id, created}`）——官方媒体解析/建档前置端点，**v1 不用**（副作用语义未实测）；`GET /automation/me/torrents`（status/stage 过滤）与 `POST .../site-recovery`（site_write_state 恢复）存在，读回核对用 `automationGetTorrent` 即可。
- `TorrentSubmitInput.new_media` 的 `$ref` 带 `"directors": ["Synthetic Director"]` 契约渲染怪癖=合成必填标记（与 UploadNewMedia allOf 条件一致）。
- `PublicationDescription` 上限 65535 **UTF-8 字节**（非 rune 数）；`MediaInfo` ≤1MiB；错误信封实测码与契约 enum 不一致（`upload.torrent_invalid`/`torrent.not_found`/`common.invalid_input`/`request.field_not_allowed` 不在 enum——按 code+HTTP 双判）。

**字段映射终表**：

| Cola 字段 | 源 | 规则 |
|---|---|---|
| release_name | pubReq.Title（重组标题列） | ≤1024 |
| source | form[medium 域]（jobs 通用链） | bluray/uhd_bluray/bluray_disc→Blu-ray Disc；remux/uhd_remux/bluray_remux→Remux；encode/bluray_encode→Encode；bdrip/bd25/minibd→BDRip；webdl→WEB-DL；webrip/feed→WEBRip；hdtv/uhdtv/tv→HDTV；tvrip→TVRip；dvd/dvdr→DVD；dvdrip→DVDRip；**hddvd/cd/other→不投**（PTNexus 旧字典虚标值不照搬） |
| resolution | form[standard 域] | 8 枚举直配；**r4320p/r1440p/sd/other→不投**（契约 optional 合法） |
| video_codec | form[codec 域] | h265/x265→HEVC / H.265；h264/x264→AVC / H.264；av1→AV1；vp9→VP9；vc1→VC-1；mpeg2→MPEG-2；miss 不投 |
| hdr | cola 通道（tp.HDR+BitDepth） | dv+hdr10+→Dolby Vision + HDR10+；dv+hdr10→Dolby Vision + HDR10；dv→Dolby Vision；hdr10+→HDR10+；hdr10/**hdr.hdr（裸 HDR，用户定案）→HDR10**；vivid→HDR Vivid；hlg→HLG；无 HDR 且 10bit→10bit；sdr→SDR；miss 不投 |
| audio | cola 通道（MI 音轨级新函数） | `ParseMISections().Audios` Format+Channel(s)→"DTS-HD MA 5.1"≤20 去重；MI 缺退化 tp.AudioCodec+Channels+Tech 单值 |
| subtitles | cola 通道 | tag.chinese_subtitle/bilingual_subtitle→zh；english_subtitle→en；MI Text 语言 ja→ja；≤4 去重 |
| release_scope | cola 通道 | §59.424 全局拦分集后恒 complete 形态族：anime 五键（anime_type 标题词判：剧场版→movie/ova/ona/特别篇→special/默认 tv；movie→season+episodes=null；ova/special→season=null）；tv/documentary 四键；**movie/other 显式 `"release_scope":null`** |
| release_seasons | cola 通道 | movie/other 不投（§59.424 保证无分集形态·电影无季）；scope 对象内 season 承载 |
| subtitle / description / media_info / screenshots / anonymous | pubReq 对应字段 | description ≤65535 UTF-8 字节截断；media_info=`form[media_info 域]`（TechTextOf 三源）；**screenshots 字段投递 ≥3**（§59.841 附三实证：API submit 硬门槛 `publication.screenshots_minimum` min:3——62932 重放信封实锤；Web 面「内容含图免 3 张」系 Web 端点宽限）；description **三段**=`[quote]声明[/quote]`+`[img]海报[/img]`（简介自带首行·原位）+`[quote]简介正文[/quote]`（**尾部截图块剥除不投**——`colaIntroQuote` 站点特化·嵌套声明深度配平）；anonymous 站默认 true（migration242·06 步开关开启） |
| media_id / new_media | **引用优先+错误码回退**（§59.841 附三·62932 实证 200） | executor 双带：MediaID=豆瓣 subject URL 归一（站方解析到作品库复用〔含未发布层〕）+ NewMedia=完整建档备用（剧组缺失时无备用）；adapter `colaSubmitWithFallback` 三跳：#1 引用→拒（非截图/凭据族）→#2 new_media→拒 douban_id_taken（库被并发建）→#3 引用终跳；listMedia 预查已删（GET /media 仅含已发布种子——作品库未发布层盲区〔霹雳火 title #25300 存在但 total=0〕） |
| release_group | meta.ReleaseGroup 列剥 `team.` 壳 | NOGROUP/other 不投→回落 tp.ReleaseGroup；≤64 |
| effect_subtitles | tag.special_effects_subs | 有则 true |
| media_id | colaLookupMedia 预查（§59.841 附·用户定案「API 完整复刻 Web 流程」） | 豆瓣（`?douban_id=`）/IMDb（`?imdb_id=`）预查命中→`rc<n>`（站内 ID·最精确）；TMDb-only 不预查（标识进 new_media.tmdb_url）；预查失败→failed 拦截可重试 |
| new_media | 预查未命中+标识在场（或 TMDb-only/无标识） | 完整建档：category=本地判定+标识（douban_id/imdb_id/tmdb_url）+PTGen 剧组（directors≥1/actors/synopsis/poster https/year/metadata_source 成对）——**剧组缺失→ineligible 拦**（scope 一致性·修正原回退 other 定案）；无标识→category=other+title（UploadNewMedia 逻辑死锁：非 other 必填标识，无标识内容唯一合法形态 other） |

**四用户定案**：裸 HDR→HDR10；variety（category.tv_shows）五键无数据源→本地 ineligible 拦；music/sports/mv 影视外类别不配 type 键→§59.289 fail-fast 自动拦；submit 失败**不自动回退**（错误码族未实测·404 在 submit 语境=torrent 不存在·原样报错人工重试幂等）。

**submit 失败错误码观察项**（契约 enum，待真实首颗实测）：`media_reference_required`/`media_reuse_required`/`category_required`/`category_scope_conflict`/`scope_category_mismatch`——实测后再决定回退/`media/ensure` 接线。

## 摸底时间线（2026-11-03）

- profile → 200（uid=907 <用户名>，2026-10-20 注册，上传 86MB）
- search → 200（FREE 促销在 status.discount）
- genDlToken → 首试超时（节流）→ 冷却 30s 后 200（签名 URL exp+sig）
- 下载 → 200 7997B bencode（announce=tracker.colapt.com+passkey）
- detail → 403 api_key_scope_denied（兼容面外）
- automation 双主机探测 → 定位 www 主机 + scope 待勾

## 骨架收录（2026-11-03）

- supported_sites.json：framework=mteam / auth_type=apikey / show_apikey+hint（rcapi_ 前缀+勾面提示）/ cookiecloud_domain=colapt.com
- sites.json：base_url=**api.colapt.com**（接口主机）/ tracker_domains=[tracker.colapt.com] / groups=[]（官组未知待挖）/ enabled=false（新站铁律）
- 凭证：用户前端填写（API Key 不落盘文档）；cookie 走 CookieCloud 自动同步

## 待挖清单（2026-11-03 深夜二轮更新；2026-12-29 状态刷新见括号）

1. ~~automation 三步字段级契约~~ ✅ 已按 40.38.0 spec 精读落盘并实施（§59.841·映射终表见「PT-Forward 实施设计」节；真实首颗与 submit 失败错误码族仍为观察项）
2. ~~上传表单 Web 页（表单字段/分类值集——form 资产）~~ ✅ 已销案（2026-12-29 Web 探针）：`/upload` 是 Vite/rolldown SPA（裸 GET 302→login；带 cookie 200 拿 shell+入口 JS 284KB=i18n 文案+运行时·无 upload-layout 独立字典 chunk·表单值集走运行时 API）；入口 JS 内 automation 三步路径仅出现在**站方 API Key 文档文案**（step2/3/4 与 PT-Forward 实现一字不差——官方口径背书）；`GET /api/v1/media/filter-options`（Web 面 cookie）仅含 genres/countries（listMedia 筛选字典，非发布表单值集）。**结论：Web 表单与 automation API 同后端同契约渲染——40.38 spec 即值集权威源，form_config 按 spec 枚举配齐=同源，无需再挖前端字典**
3. 官组信息（groups 收录判断——is_source 定案；Web 面详情 release_group+official 字段可做数据支撑）
4. ~~RSS 通道存在性~~ ✅ 已接入（v0.0.1325）
5. ~~getUserTorrentList/myPeerStatus 实测~~ ✅ 两者均已实测（旧 compat 做种数降级通道；open API 现成对应 `GET /api/v1/me/seeding`）
6. 站规全貌（wiki 篇目已扩至 20 篇，见 2026-12-29 `GET /api/v1/wiki` 实测；禁转标记形态仅转种脚本一句带过，适配源站角色时需深挖）
7. ~~获取链迁移 open API~~ ✅ 已迁移（§59.840·搜索/详情/优惠/统计/下载/探活全走 www `/api/v1/*` + `X-API-Key`，无 Key 保留 Web 回退）

## 摸底方法论：Web 面 vs API 面分离（2026-11-03 用户定案）

三面分离架构下**摸站必须区分通道**——方法/凭证/头/解析四维全不同（2026-12-29 更新：官方 open API 也在 www 主机 `/api/v1/*`，与 Web JSON 同主机同路径前缀、靠凭证区分：API Key 走 `X-API-Key`、禁带 Cookie；Web 登录态走 cookie、不带 Key）：

| 维度 | Web 面摸底 | API 面摸底 |
|---|---|---|
| 主机 | www.colapt.com | 官方 open API=**www.colapt.com**（`/api/v1/*`）；旧 MoviePilot 兼容面=api.colapt.com（历史） |
| 凭证 | cookie（reelcore_session，经 CookieCloud 同步） | x-api-key（rcapi_ 前缀，scopes：read/download/torrent.upload 等） |
| 头 | 浏览器形态（UA/Referer/常规 Accept） | **仅 x-api-key**（禁同带 Cookie/Authorization/Origin——带了反被拒） |
| 响应 | HTML/SPA（需解析或渲染）或 Web JSON | JSON（open API 错误信封 {error:{code,message,request_id,fields}}） |
| 节流 | Cloudflare 层（reset/超时） | 站方层（Key scope 校验 / read 60+download 120 每分钟 / q 搜索 30 每分钟） |

**混合形态警觉**（本案实战）：API 返回的下载 URL 指向 **www 主机** `/downloads/<hash>/<id>?exp&sig`——这是"API 签发的 Web 通道 URL"：对它带 x-api-key 头会触发 www 路由的 scope 校验（`api_key_scope_denied` 403），**无头裸 GET 即 200**（签名参数自含鉴权）。判断通道归属看 URL 主机+路径，不看它从哪个 API 拿到的。

## wiki 权威规则（2026-11-03 实拉——/api/v1/wiki/moviepilot-setup，修订 2/2026-10-20）

> wiki 页面=SPA 前端路由；内容走 **Web 面 JSON API `GET /api/v1/wiki/{slug}`**（cookie 认证，reelcore_session）。
> 站方同时给出规则来源源码路径（internal/publication/publication.go 等——reelcore 源码可能可得，待挖）。

### 限流定量（此前"节流"现象的数字真身）

- **单 Key 60 次/分、突发 20**；全站机器请求 120 次/秒；超限 429 + `Retry-After`
- 2026-11-03 实测吻合：序列实验连发远超突发 20 → api/www 双面挂（30s deadline/reset）

### automation 发种面硬规则（发布链适配核心契约）

| 规则 | 内容 | 错误码 |
|---|---|---|
| release_scope 结构 | movie/other 传 `null`；tv 必填 category/season/scope/episodes；anime 五键（多 anime_type）；variety 另一套；分类须与作品一致 | 400 scope_category_mismatch / invalid_release_scope |
| 种子文件 | 只收**私有 v1** .torrent，≤4MiB，文件树深≤32/≤10000 文件；v2/hybrid 拒 | 400 invalid_torrent / 413 torrent_too_large |
| 截图 | API 提交 **≥3 张**不同 http(s) 直链（≤20 不重复）；**豆瓣图（doubanio.com/imgN.douban.com）站方自动镜像到图床**，镜像失败可换图重试（发布链利好：豆瓣源截图可直投） | 400 invalid_screenshots / 422 image_mirror_failed |
| info_hash 唯一 | 同 hash 仅一条；驳回≠作废可改后 resubmit（不占新额度）；换压制=换文件新 hash | 409 torrent_conflict |
| 做种门 | 审核通过时实时查 swarm，seeders=0 不予通过（查询失败不拦） | 409 torrent_not_seeding |
| 每日额度 | 按等级/用户组（可能不限量），Asia/Shanghai 零点切日 | 403 daily_publication_limit_reached |
| 作品复用 | 站内已有作品标识必须复用，不许新建重复条目 | 409 media_reuse_required |
| H&R 拦下载 | 未解决 H&R 违规禁下载 | 403 hr_download_restricted |

### 凭据/通道规则（与 §摸底方法论 互证）

- 兼容面只认 `X-API-Key`；**同时带 Cookie/Authorization/Origin → 判浏览器请求 401 api_key_required**（站方原文——与下载 URL 通道判定实证一致）
- Key scope 权威名：兼容面=`mtorrent.compat`；发种面=automation（资格单独开通）
- 站点地址只填主域（api.colapt.com 根路径 404——接口主机由客户端换算）

### 兼容面补充契约

- search 结果促销字段 `discount`/`promotionRule`：MP 认识档位 FREE/PERCENT_50/PERCENT_70/_2X，**其它比例显示 NORMAL**（DetectDiscount 消费注意）
- profile 返回中文等级名 `roleName`；`shareRate:999999`=占位值（计费下载 0+上传非 0=无限，非真实分享率）

## 第四面：插件面 + 源码可得性探测（2026-11-03）

### 源码结论：引擎闭源（roadmap gh-pages 分支深挖）

- **主引擎仓库 `ReelCoreHQ/reelcore` 存在但私有**（roadmap data.json `repository` 字段暴露仓库全名；GitHub API 404=私有不可见）
- `reelcore-roadmap` 默认分支空壳，**gh-pages 分支=主仓库进度的静态导出镜像**（80KB data.json，13 阶段 RC00-RC12 全 feature 清单，source_sha 指向主仓库 commit）
- 官方 GitHub org `ReelCoreHQ` 公开 2 仓库：`reelcore-roadmap`（进度镜像）+ **`moviepilot-plugin-colapt`**（官方 MoviePilot 辅种插件，Python v0.10.5，MIT——**API 消费权威参考**，本地 `/tmp/opencode/cola-plugin`）

### reelcore 架构全景（roadmap data.json 2026-09-21 生成）

- **Go 重写引擎，独立于 NexusPHP**（RC02 新 Go 核心三入口/自有 DB 版本化建库/双 module CI；RC06-06 与 NexusPHP 解耦验证）
- **Tracker=Torrust 血统**（RC06-02 "Redis 与 Torrust 故障"；RC04 新 Tracker：租约 fencing/成功前持久化/流水聚合事务一致/计费规则版本化）
- RC09 完整产品 API：账号邀请/完整种子业务/统计首发运营/管理审计/API 安全矩阵
- **RC10 IYUU 原生 API 框架适配**：可乐有 IYUU 协议原生辅种 API（独立凭据）+IYUU ReelCore 适配器（上游 PR 材料——IYUU 主仓库未落地，PR 未提/未并）
- RC11 React 前端（电影分组/双布局/多主题）；RC12 上线演练未完成（scope_note：RC08 长稳跳过）

### 插件面契约（www 主机 /api/v1/*，Cookie 认证）

| 端点 | 用途 | 实测 |
|---|---|---|
| GET /api/v1/plugin/match?hashes=h1,h2 | **info_hash/source_info_hash 批量反查**（辅种核心） | ✓ 200（CC cookie 直用） |
| GET /api/v1/plugin/match?keys=k1,k2 | 文件清单指纹反查（老站版本 400） | 未实测 |
| POST /api/v1/plugin/sessions | 用户名+密码+图形验证码(+2FA) 换 session_token | 未实测（CC cookie 可绕） |
| GET /api/v1/torrents/{id}/download | 下载 | 未实测 |
| GET /api/v1/torrents/{id}/authorizations | 授权信息 | 未实测 |

- **match 响应**：`{"checked":N,"matched":[{client_hash,via,torrent_id,…}],"unmatched":N,"content":[],"limit":500}`
- **via 语义**：`source_info_hash`=客户端有同内容异站种子（可辅种）/`info_hash`=已是可乐种子（跳过）
- 批量上限 **500 hash/请求**（插件保守用 100/批——CF/网关拒大 query）
- **CC 浏览器 cookie（reelcore_session）直接可用**——无需密码+验证码换会话（2026-11-03 实测）→ PT-Forward 辅种/恢复链可用 hash 级反查

### 关键知识：info.source 盖章差异

可乐发布时把 `.torrent` 的 `info.source` 盖成 `[https://www.colapt.com] ColaPT`——**同内容跨站 info_hash 必然不同**（辅种 hash 比对陷阱：可乐下载的种子 hash≠任何源站 hash，announce 嵌 tracker+passkey 同理）；官方插件做 source 替换/剥除重算 hash 归一化反查。PT-Forward 恢复链/VerifyExists 的 hash 比对需注意此语义。

## 第五面：open API cross-seed（L0 子通道·2026-12-29）

### 契约

- **主机**：`www.colapt.com`（open API 面，非 `api.colapt.com` 兼容面）
- **端点**：`POST /api/v1/torrents/hashes`
- **凭证**：`X-API-Key`（`read` scope；禁同带 Cookie/Authorization/Origin）
- **批量**：≤500 `info_hashes`/请求；一次调用计 1 个 read 配额
- **响应**：`matched[]` 行含 `client_hash`/`id`/`info_hash`/`source_info_hash`/`via`/`size_bytes`
- **语义**：
  - `via=source_info_hash` = 客户端持有同内容异源种（**辅种目标**）
  - `via=info_hash` = 客户端已持有本站种（跳过）
- **243 实测闭环**：
  - 用可乐站内种 `info_hash` 反查 → 响应带回 `source_info_hash`
  - 用该 `source_info_hash` 再反查 → `via=source_info_hash` 命中同一颗种

### 实施

- `ColaAdapter.BatchCrossSeedHashes`（`model.CrossSeedHashMatcher`）
  - 请求走 `config.Domain`（www），**不走 `resolveBaseURL`**（那是 api 兼容面）
  - 只回传 `via=source_info_hash` 行
  - `client_hash` → `QueryHash`
  - `info_hash` → `TargetInfoHash`
  - `id` → `TorrentID`
  - `size_bytes`（字符串）→ `Size`
  - 429/`rate_limited` 保留 `Retry-After`；401/403 归 `authError` 并透传站方 message
- 引擎 L0 子通道
  - `preloadCrossSeedForSite`（500/批一次查完）
  - `matchLayer0CrossSeed`（缓存命中 → `MatchMethod=crossseed_hash`）
  - miss **不抑制 L2**（独立信息源，非负缓存）
- **锚**：`adapter_cola_crossseed_test.go` + `engine_match_l0_crossseed_test.go` + `crossseed_contract_test.go`

### 边界

- `getTorrent`（`GET /api/v1/torrents/{id}`）在 243/29 上不稳定（超时/连接重置），实施**不依赖**
- 任务开关沿用 `pieces_hash` 总门（`seed_feature` 默认已含），不新增用户面开关

## wiki 八篇全量+获取链补全（2026-11-03 深夜轮）

### wiki 全目（GET /api/v1/wiki 列表 8 篇）

| slug | 标题 | 关键情报 |
|---|---|---|
| billing-rules | 发种计费知识（修订 23） | **下载全免（仅上传计费）**；raw/billed 双口径；**发种人保护：发布后 24h 非发种人辅种上传按 30% 计账**（「发种守护中」标签）；发种奖励 72/144/360h 额外 0.2/0.5/2.0 倍（基数 raw）；离线规则单次≤1h/72h 内 2 次豁免/累计 4 次失效 |
| site-levels | 站点等级（修订 6） | 7 级迷你罐→可乐大亨；四门槛（实际上传/天数/分享率/完成数）+**付费解锁**（瓶盖+核子可乐）；分享率考核 2026-11-01 起（<1 三天警告→<0.5 限下载→14 天停用）；VIP/工作组豁免 |
| beginner-downloads | 客户端规则（修订 6） | **白名单**：qB 4.0~5.2.4（**禁增强版**）/Deluge 2.x/TR 4.0.1~4.0.4+4.1（**禁 4.0.6**）；禁 uTorrent/BiglyBT；关 DHT/LPD/PEX；当前公示阶段未启用自动拒绝 |
| 1 | Cola 转种脚本 | **站方官方转种油猴脚本**（auto_feed 衍生）——转种友好站；"有禁转需点击两次"（禁转标记存在） |
| beginner-upload-guide | 新手发种指南 | 截图 ≥3 张不同画面+直链可开（拉取截断 90%） |
| moviepilot-setup/crossseed/invite-meds | — | 已读（规则/插件/瓶盖市场） |

**对 PT-Forward 的直接影响**：①下载全免→RSS/获取链优惠检测天然全过（promotion 结构 `download:{num:0,den:1}` 实证）②24h 发种保护→转发后辅种收益 30%（可辅种非禁辅）③**客户端白名单→推种下载器版本合规**（qb 4.x~5.2.4 官方版 ✓）④官方转种脚本存在→Web 表单结构稳定预期。

### 获取链补全实施（v0.0.1324）

| 缺口 | 实施定案 |
|---|---|
| Stats 做种数恒 0 | `myPeerStatistics` 不在兼容面（403 实证）——**行为驱动降级**：非 200 时 fallback `getUserTorrentList` 翻页计数（响应条目 `{torrent:{size,source}}` 嵌套；实测 1 颗 3GB ✓；M-Team 主端点健康零变化） |
| Detail 403 | **行为驱动降级**：`/api/torrent/detail` 403 时 fallback Web 面 `GET /api/v1/torrents/{id}`（cookie 通道——**字段比兼容面假想 detail 更全**：info_hash+**source_info_hash 双 hash 原生**/完整 MI/文件树/release_group+official 官种标记/promotion 分数结构/publication_stage 审核状态机/media_id+release_scope 作品关联/screenshots 直链数组/size_bytes 字符串数字） |
| **RSS** | ~~无公开通道~~ **作废修正（2026-11-03 深夜二轮，用户供链接）**：`torrentrss.php?passkey=<RSSKey>&rows=50&linktype=dl` 完整可用（200/43.7KB/50 条，站方自述"NexusPHP 兼容格式，凭据即 RSS Key"）。**此前 403 cookie_authentication_forbidden 是探测方法错误**——passkey 通道禁混带 cookie（与 x-api-key 通道同族"每通道单一凭证"铁律，裸 GET 即 200） |
| Download 端到端复验 | 修复行为级证据完整（同栈对照：无头 200/32894B vs 带头挂 30s）；完整链复验连续 5 撞限流窗（今日配额烧尽）——**挂明日冷启动首验** |

### 限流三层结构与 PT-Forward 节流器对位（2026-11-03 定案）

**站方限流=请求限流非端点限流**（Key 维度跨端点共享：配额烧尽时 profile/search/genDlToken 同批挂——非各端点独立配额）：

| 层 | 维度 | 数字 | 撞限表现 |
|---|---|---|---|
| 兼容面（api，x-api-key） | 单 Key 请求总数 | 60/min 突发 20 | 429+Retry-After / 挂到超时 |
| www Web 面（cookie/无认证） | IP/连接层（CF） | 未知 | reset/000/截断（无 429 语义） |

**PT-Forward 节流器对位**：GlobalLimiter（§59.340）按**请求主机**分桶——可乐双主机两桶（api/www 各自默认 0.5RPS=30/min，fetch_rps 未配置）；生产链（GetAdapter doer）已在默认桶保护内（30/min < Key 配额 60/min，余量给手动操作）。**烧穿站方配额的是探针/独立 client/curl**（诊断工具绕过 limiter）非生产行为。未来站方降配额或加高频链时按 `fetch_rps` 显式收紧（注意：注册键=domain 列的 www 形态，api 子域桶需单评估）。

## RSS 通道契约与接入（2026-11-03 深夜二轮——用户供链接实测）

### feed 契约（torrentrss.php，NexusPHP 兼容自述）

- **认证**：URL passkey 参数（RSS Key——account/tracker?tab=rss 页获取；**禁混带 cookie**：带了回 403 cookie_authentication_forbidden——与 x-api-key 通道同族"每通道单一凭证"设计；裸 GET 即 200）
- **item 结构**：title/link=enclosure（`/feeds/downloads/{RSSKey}/{id}` 下载直链——RSSKey 直接当下载凭据）/guid=`/torrents/{id}` 详情页 URL（isPermaLink=true）/pubDate/category 多维（分类+分辨率+来源）/description 结构化（大小/做种/下载/完成/分类/作品/分辨率/来源——**无优惠字段**：全站免费站，免费语义在 promotion 不在 feed）/enclosure.length 精确字节
- **参数**：rows=50（条数）/linktype=dl

### cola RSS 策略表（v0.0.1325 修正）

```
HashStrategy: guid（guid=详情 URL 非 40hex → IsFakeHash 自动 true → 侧载链算真 hash，肉丝同款）
SizeStrategy: enclosure（length 精确字节）
IDStrategy: guid_regex + /torrents/(\d+)（link 是路径形态 query_param 恒 miss；guid 路径不含 RSSKey 更稳）
RequiresSideLoading: true
```

离线驱动验证 ✓：50 条全解析（id=13731/13730/13729 提取正确+fake hash 标记+size 精确）。

### 免费判定链（全站免费站的 DetectDiscount 路径）

RSS feed 无优惠字段 → 走 adapter DetectDiscount → `/api/torrent/detail` 403 → **Web 面 promotion 降级**（v0.0.1325）：`GET /api/v1/torrents/{id}`（cookie）解析 `promotion.download:{num,den}`——num==0 → FREE/比例归 PERCENT 档/不认识回 NONE（站方全站免费期恒 FREE）。侧载链走 DownloadTorrent（genDlToken 通道已修——自动可用）。

### 冷启动复验收口（2026-11-04——四发全绿）

①Download 端到端 ✓（1.7s/32894B/真 bencode）②DetectDiscount ✓（promotion→FREE 降级链实测）③RSS 侧载真 hash ✓（生产 bencode 边界解析=站方 Web detail 权威值 4a4a1f49…——前次"不一致"系探针手写边界 bug：字符串内 'e' 字符干扰 depth 计数，生产递归实现正确）④myPeerStatus 端点名定案 ✓（简名 200——三层降级实施+getUserTorrentList fallback 补 StatusCode 检查修非 200 静默零值缺陷）。**可乐获取链全通收官。**

### 站方 BBCode 支持清单（05 · 内容简介·用户实证 2026-12-30）

> 来源：站方上传页工具栏说明（用户从 Web 表单提取）。

| BBCode 标签 | 支持形态 | 备注 |
|---|---|---|
| `[b]` / `[i]` / `[u]` | 粗体/斜体/下划线 | |
| `[quote]` | 引用块 | 标签紧贴渲染干净（§59.841 附七） |
| `[color=blue]` | 命名色 | **hex 色不支持**——§59.841 附六 hex→命名色转换的根因 |
| `[url]` | 链接 | |
| `[img]` | 图片 | 地址包裹形态 `[img]地址[/img]` |
| `[list][*]项目[/list]` | 列表 | |
| `[font=宋体]` | 字体 | |
| `[size=3]` | 字号 | 1-6 对应 12/14/16/18/24/32 像素 |
| 换行 | 直接换行 | |
| `[code]` | 代码块 | **按原文显示**（不解析内部 BBCode） |

**注意**：`[code]` 内按原文显示——MediaInfo/BDInfo 引用块 `[quote]` 内含 MI 文本不受影响（不是 `[code]`）。声明中如含 `[code]` 块需注意内部标签不会被解析。
