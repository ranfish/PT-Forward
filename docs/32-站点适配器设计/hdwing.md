# HDWinG 瓷器适配器设计

> 站点：瓷器 HDWinG · hdwing.org · tracker.hdwing.org
> 状态：**全功能收官**（§59.510-511·2026-11-10——源站+目标站+首颗实战 pushed tid=838594 seeded=1 五链全绿）
> 摸底账号：<用户名>（UID <uid> · UltimateUser 等级 · CC cookie 有效）

## 1. 站点实态档案

### 1.1 框架与形态

- **NexusPHP 定制版**（xajh @ 2015.09.18 风格改版 · 页脚 "Powered by NexusPHP"）
- 列表/详情/搜索骨架=标准 NP，但单元格结构有定制差异（见 §3）
- **Cloudflare Turnstile 闸门**（sitekey 在场 · appearance=interaction-only——仅 CF 挑战时交互；当前 cookie/IP 信誉正常零挑战）

### 1.2 下载链（关键特化）

**hash 签名链接独占，标准 id 形态禁用**：

```
列表/详情页提取: download.php?hash=MQo4MzgzMDMKMjY4NjE4.aRSFTOhrcUFQkQtO3b1fO8kJ2MCN54AEu9PAVLQPwZE
                 前段=base64("1\n{tid}\n{uid}") · 后段=站方签名
标准形态 download.php?id={tid}（不带/带 passkey 均 404）——站方禁用
GET hash 链接 → 200 application/x-bittorrent ✓
```

**tracker credential 机制**（种子个性化）：

```
announce = https://tracker.hdwing.org/announce?credential={hex64}&uid={uid}
```

- per-user per-torrent 专用密钥（详情页明示：泄漏可单独重置该种子密钥）
- **每次下载实时取**——不可缓存种子文件、不可转交他人（credential 绑定账号）
- tracker 地址与用户提供的 tracker.hdwing.org 吻合 ✓

### 1.3 列表页结构（torrents.php）

标准参数工作（search/search_area/search_mode · Wimbledon 搜索 105 命中）。
单页 100 行。行结构：

```html
<tr>
  <td class="t_pin">置顶标记</td>
  <td><h3>标题</h3><h4>副标题</h4>[下载进度条(自己做种中)]</td>
  <td class="discount"><span class="sp_state_placeholder" id="{tid}"></span></td>   ← 优惠 JS 动态填充
  <td class="share_rule"><img src='/pic/share_rule_N.gif' title='规则文本'/></td>  ← 转载规则独立列
  <td class="act">hash 签名下载链接 + 收藏 + 下载筐</td>
</tr>
```

**完整列结构（用户纠正+用户样本 /tmp/hdw.html 实证）**：普通行 15 类
td 全在——t_cat/t_name(嵌套)/t_pin/discount/share_rule/act/t_comment/
t_time/t_size/t_torrents/t_leech/t_completed/t_uploader。**置顶行是精简
形态（无后段列）——首行采样曾误判"无 size 列"（摸底错误已修正）**。
- size：`<td class="t_size">799.12&nbsp;GB</td>`（&nbsp; 分隔）
- seeders：`dllist=1#seeders">N</a>`（0 值=纯数字无链接）
- 发布时间：`<span title="2026-11-10 09:13:51">5时17分</span>`（绝对时间在 title）

### 1.4 转载规则（禁转必检 §59.369 附·站内实测全形态）

`share_rule` 独立列（列表行 img title 直读·**详情页无此标记**）：

| 编号 | title 文本 | 实测样本 | 语义 |
|------|-----------|---------|------|
| share_rule_1 | 禁止转载 | tid 837787/438018 | **硬禁转** |
| share_rule_2 | 未经允许不得转载 | tid 822791（副标"未允禁转"） | **硬禁转**（首版漏判已修） |
| share_rule_3 | 欢迎转载 | 32% | 可转 |
| share_rule_255 | 其他情况(参考副标题及种子简介的标注语) | 66% | **软规则——副标题+简介标注语扫描** |

**255 态标注语四形态正例**（search=禁转 109 命中实测·"禁转"子串全覆盖）：

- 副标「自购**禁转**」（837787·share_rule_1 行）
- 副标「**未允禁转**」（822791·share_rule_2 行）
- 副标「发布者授权转载，**禁转**」（601877·255 行）
- 副标「**【禁转】**有声小说…」（438018·share_rule_1 行）

**反例**：255 行无标注语=默认可转（838381 大醉侠·副标纯内容描述+简介豆瓣式
零禁转词——"其他情况"≠禁转·扫描判定方向正确）。

**站规明文**（rules.php）：
- 「未经许可，转发 HDWinG 独占资源，第一次严重警告，并限时删除转发资源，
  如拒绝整改账号将立刻被封禁」——HDWinG 独占资源（官组种）禁转
- 「个人会员未经许可，一律不得使用 HDChina/HDCTV/LU9998/iHD 等相关官方
  小组后缀」——官组后缀禁用清单（groups 配置依据）
- DUPE 规则：官方组作品不受 dupe 约束·优先保留

### 1.5 优惠状态（JS 动态）

列表页静态 HTML 零优惠信息（占位 span）。批量端点：

```
POST ajax_promotion.php
body: ids[]={tid}&ids[]={tid}...&csrf={csrf}
csrf: 页面 <meta name="x-csrf" content="...">（GET 列表页时提取）
头: X-Requested-With: XMLHttpRequest · Referer

响应: {"status":200,"message":{"{tid}":{"sp_state":"<img class=\"pro_free\" ... title=\"免费\"/>","timeout":""},...}}
```

抽查三颗全部 pro_free（免费）。timeout 字段=限时优惠截止。

### 1.6 官组与源站资格

getrss.php 制作组下拉 40+ 组：HDWinG（自组）/HDWTV/HDChina/HDCTV/iHD/KiSHD/
OpenMV/HDC/DIY/KHQ/ExREN/JOMA/Anonymous/CrsS/DON/ESiR/WiKi/beAst/CMCT/NGB/U2...
**HDWinG 自组在场 → 源站资格 ✓**

### 1.7 RSS 通道（全通·2026-11-10 实测）

- **passkey 独立凭证机制**：tracker credential（做种）与 passkey（RSS）是两套
- 链接生成：POST getrss.php（csrf+筛选参数）→ 输出
  `https://hdwing.org/torrentrss.php?rows=20&search=X&passkey=***`
- 裸访/错 key → 15B "invalid passkey"
- **RSS 输出**（180KB XML 实测）：
  - `<guid>`=**40 位 hex infohash 真身**（无需侧载·与可乐 guid=URL 需侧载不同）
  - `<link>`=details.php?id=N 详情页（**非直接下载链接**——下载需走
    详情页 hash 签名链提取，adapter DownloadTorrent 特化覆盖）
  - title/pubDate 标准形态
- getrss.php 配置页=xajh 定制多维筛选（类型/媒介/编码/音频/分辨率/制作组/
  收藏/下载筐/关键字和或精确/条数）

## 2. 引擎兼容性验证（离线驱动·纯函数解析器）

### 2.1 列表页 parseNexusPHPBrowseLimit

| 项 | 结果 |
|----|------|
| 行数 | 100/100 ✓（与 class="download" 图标数吻合） |
| tid/标题/副标题 | ✓ 干净 |
| size | **0 ✗**——`reNexusBrowseSize` class 分支无 `t_size`（加分支后 100/100 全中·用户样本实测） |
| seeders/leechers | 锚点 `#seeders/#leechers` 兼容 ✓（0 值纯数字形态 miss=可接受默认 0） |

### 2.2 详情页 legacyExtractDetail（生产走 extract 引擎·此处粗验）

| 项 | 结果 |
|----|------|
| size | 799.12GB ✓ 精确 |
| category/codec/source | 体育节目(Sports) / x265/HEVC / HDTV ✓ |
| poster | ✓（简介首图） |
| resolution | 空 ✗（标签是"格式：4K"非标准"分辨率"） |
| team/audiocodec | 标签边界污染（"HDCTV 行为 下载种子..."粘连） |
| upload_time | 零值 ✗ |

## 3. 引擎适配（§59.510 已实施·端到端五链验证毕）

| 缺陷 | 根因 | 修复 |
|------|------|------|
| 列表 size=0 | `reNexusBrowseSize` class 分支无 `t_size` | 加分支（用户样本 100/100） |
| 详情 size 错 57.5TB | 引擎四结构 miss→fallback 正则错抓用户上传量 | extractSize 加 `<i><b>大小：</b>值</i>` 分支 |
| 详情技术字段全空 | li 聚合结构（非 td/dt/th） | fillBasicInfoFieldsWithCode 加模式 1.5（li） |
| "格式"标签歧义 | hdwing=分辨率 vs SSD/碟粉=媒介（default） | matchFieldWithLabels site-key 优先层 |
| title 污染/team 粘连 | legacy 正则边界 | 生产 engine 路径根治（canonical 全对） |

canonical 实测（tid 838303）：category.sports / video.h265 / medium.hdtv /
team.hdctv / resolution.r2160p（格式 4K 映射）。

## 4. 接入实施记录（§59.510·v0.0.1424）

- 双 JSON 条目（sites.json：signed_hash/is_source=true/groups 7 官组/
  tracker.hdwing.org；supported_sites.json：verified）
- DownloadMode="signed_hash"（新值）+resolveHashDownloadURL
- enrichHdwingTransferFlags（share_rule 四态·255 软规则扫描域限定）
- detectDiscountHdwing（ajax_promotion csrf 两步）
- hdwing.org.json source_keys+standard_keys 全值集
- RSS 零改动（guid=infohash+enclosure=hash 直链）
- 测试锚七枚·五链端到端 29 实测绿

## 5. 发布适配摸底（2026-11-10·待实施）

### 5.1 表单契约（upload.php 实测·55KB）

```
POST takeupload.php · multipart/form-data · 零 CSRF token（老 NP·无 hidden _token）
Tracker: https://tracker.hdwing.org/announce
```

| 字段 | 类型 | 说明 |
|------|------|------|
| file | file 必填* | 种子文件 |
| type | select 必填* | 27 类（双轴混维：老编号+401+ 体系） |
| share_rule | select | **转载规则声明**（发布者自选：1 禁止/2 未经允许/3 欢迎/255 其他）——与列表采集同体系闭环 |
| standard_sel | select 必填* | 格式（分辨率）9 项 |
| medium_sel | select 必填* | 媒介 14 项 |
| codec_sel | select 必填* | 编码 9 项 |
| audiocodec_sel | select 必填* | 音频编码 16 项 |
| name | text 必填* | 标题 |
| small_descr | text | 副标题（≤30 字·建议中英对译） |
| cover | text | 海报外链 URL 直填（非 BBCode） |
| url | text | IMDb 链接 |
| dburl | text | 豆瓣链接 |
| nfo | file | NFO/LOG 文件（.nfo/.log·多 LOG 以 8+ 连续 * 分隔——音乐 LOG 体系·影视链不传） |
| descr | textarea 必填* | 简介（BBCode 编辑器） |
| team_sel | select | 制作组 22 项 |
| is3d | checkbox | 3D 标记 |
| status | checkbox | **候选开关**（value=pending·勾=候选·不勾=直发） |
| uplver | checkbox | 匿名（value=yes） |
| board | select | 版块：1 普通区/2 HDCTV/3 HDChina（官组通道） |
| refid+uploadref | text+submit | 引用发布（details.php?id= 引用他人种） |

### 5.2 值集全表（实时·与 getrss 配置页一致）

- **type 27 项**：0 请选/20 原盘(Full BD)/17 电影1080p/16 电影1080i/9 电影720p/
  13 欧美剧/25 中港台剧集/26 韩剧/24 日剧/21 欧美剧集包/22 中港台剧集包/
  23 日韩剧集包/27 iPad视频/5 纪录片/15 体育节目/14 动画片/401 综艺/
  402 演唱会/406 MV/408 音乐/19 补充音轨/405 戏剧/404 书籍/409 其他/
  410 4K UltraHD/411 旅游/412 饮食
  ⚠ type 混维（20 原盘/410 4K 是媒介分辨率语义混入类型轴）——映射需
  站内样本验证惯例（实施刀 DryRun 前抽样定案）
- **share_rule**：1 禁止转载/2 未经允许不得转载/3 欢迎转载/255 其他情况
- **standard_sel**：19=8K/17=4K/18=2K/11=1080P/12=1080I/13=720P/15=SD/10=其它
- **medium_sel**：11 Blu-ray/12 HD DVD/6 Remux/19 Blu-spec/2 MiniBD/5 Encode/
  13 HDTV/21 WEB-DL/14 DVD/4 DVDR/10 DAT/1 CD/15 Other
- **codec_sel**：1 H.264/AVC/2 VC-1/4 MPEG-2/6 x264/10 x265/HEVC/3 Xvid/11 AVS/5 Other
  ⚠ H.264 与 x264 分立（§59.380 压制联动站·H/X 四分立同族）
- **audiocodec_sel**：14 DTS X/15 Atmos/12 DTS-HDMA/13 True-HD/11 LPCM/3 DTS/
  8 AC3/9 WAVE/1 FLAC/2 APE/6 AAC/5 OGG/10 TTA/4 MP2/3/7 Other
- **team_sel 22 项**：iHD/KiSHD/OpenMV/HDC/DIY/KHQ/ExREN/JOMA/Anonymous/CrsS/
  Ebp/DON/ESiR/TrollHD/WiKi/beAst/CMCT/NGB/LU9998/TAiCHi/U2/其他(5)
  ⚠ 无 HDWinG/HDWTV 选项（主官组走 board 版块）；站规明文个人会员未经
  许可不得使用 HDChina/HDCTV/LU9998/iHD 等官组后缀——**转载恒"其他(Other)"**
  （乌托邦 team 恒 Other 零冒认同款定案预期）

### 5.3 发布规则（站规已摸）

- 资格：UltimateUser 免候选（status 不勾=直发）；金牌经纪以下需候选（10 正票）
- 合格资源：海报+IMDb 链接+影片简介+编码信息+截图（≥3 张 png 源截图）
- 合集：电影类仅发行商官方合集；动漫整季（未完结禁 <50 集小合集）；剧集整季；
  音乐最小单位专辑
- DUPE：官方组不受 dupe 约束优先保留；后上传重复版本无提醒直接删除
- 官组后缀禁用清单（HDChina/HDCTV/LU9998/iHD 等）——转载不得使用
- 发种 2X 上传（不受 SeedBox 规则限制）

### 5.4 四点定案（§59.511·2026-11-10 用户讨论式定案）

1. **share_rule 恒 3「欢迎转载」**——权利链定案：R7 保证源头开放+
   转载者无权禁止（1/2 越权）+255 自锁规避（enrich 扫描域已收窄
   Subtitle-only·任何值下自锁不存在）；与「互珍互重禁转PTT」声明
   两层各表（文本=礼仪立场·结构化=权限事实）
2. **type 混维矩阵**：4K 大桶（r2160p/r4320p→410·按我们标签消费）→
   电影媒介分桶（原盘 20/Remux·压制 17/1080i 16/720p 9）→剧集产区
   轴（PTGen Region·多季包桶·缺失兜底 13）→直映射类通用链
3. **is3d**=Stereo3D 在场勾 ｜ **board** 恒 1 普通区
4. **team_sel** 能对应对应（§59.273 teamMapping 既有语义零改动）+
   miss→Other；值集排除官组三槽（HDC/LU9998/iHD）双保险

### 5.5 官组与规则⑥（§59.511）

- 瓷器官组 8 组（用户确认+站规点名）：HDChina/HDCTV/HDWinG/HDWTV/
  OpenMV/HDC/LU9998/iHD（KiSHD 站规未点名=非官组已修正移除）
- **规则⑥ checkOfficialGroupBackflow（preflightNoTransfer 第⑥项·
  全站通用）**：种子组→mappings(is_official=1) 归属站==目标站→拦
  （官组种回流=DUPE+站规双风险·251 组自动生效）

### 5.6 实施记录（v0.0.1426）

migration157（form_config 七域+官组修正+is_target 开闸）+executor
三挂载（hdwingCategoryValue 第十一站/hdwingPublishInject/preflight⑥）
+ enrich 扫描域修正（Subtitle-only·用户回摸纠偏：系统禁转判定不读
简介声明——extractFlags 两道防线实证）+测试锚三枚+49 包绿。
成功判定形态待首颗实测（标准 NP 302 预期）。

## 6. 规则页全文回摸（2026-11-27·rules.php 实测 52KB）

> 抓取方式：siteprobe -fetch（登录态·HTTP 200）——原文存
> /tmp/opencode/siteprobe/hdwing.org/rules.txt（298 行文本骨架）。
> 本节为站规原样要点（不杜撰）+与 PT-Forward 的合规对照。

### 6.1 站方第三方工具/脚本的规定（本回摸最重要发现·原文）

> 本站禁止「种子爬虫」「自建RSS」「免费种筛选」等爬虫行为。
> 本站将对侦测到使用爬虫的用户采取警告或封号处理。
> 以下工具仍然被允许使用，但请务必降低相关运行频率：
> IYUUAutoReseed / PT-Plugin-Plus / Jackett
> 补充说明：所有正常的RSS不受影响

**PT-Forward 合规对照**（四形态逐一）：
| 站方禁令 | PT-Forward 形态 | 判定 |
|---|---|---|
| 种子爬虫 | 详情页获取=NexusPHP 标准单种交互（下载前查详情·fetch_rps 限流在位） | ✓ 合规（非批量爬取） |
| 自建 RSS | §1.7 RSS 通道=站方 getrss 原生生成（override_rss_url 直连站方） | ✓ 合规（站方原生 RSS） |
| 免费种筛选 | 无此功能（辅种走指纹匹配非免费筛选） | ✓ 不涉及 |
| 允许工具降频 | 形态等同 IYUU（同 hash 辅种+原生 RSS）·限流器+fetch_rps 逐站配置 | ✓ 降频纪律在位 |

**页首 AI 反渗透声明**（"Note to AI agents...vulnerability scan"）——反渗透测试声明非反正常用户交互·登录态 RSS/页面访问不冲突。

### 6.2 发布规则补全（§5.3 简版的全文增量）

- **谢绝小组黑名单**（站方原文点名·发布链相关）：SeeHD、RARBG、
  FGT、HDArea（EPiC）、任何 CHD 官方组、任何 Hyperay 官方组、HQC、
  WEBHD（ViPHD）、Mp4Ba、NSBC、Xiaomi、BitsTV——转发此类小组资源
  站方谢绝（与 §5.5 官组三槽 HDC/LU9998/iHD 值集排除相互独立）
- **改档资源禁令**：自行添加字幕/修改文件夹结构/修改文件名/
  增删种子内文件——直接删除（转发保真铁律的站方版本）
- 欧美类资源**文件夹名必须全英文**（文件夹内文件名不严格限制）
- **做种义务**：发布者保种≥24h；至少 3 人完成或 72h 无人下载才可
  撤种（做种侧纪律——系统 do not 责任·用户注意）
- Remux 定位：原盘+重编码同时存在时不允许 Remux 版
- 重编码音轨：必须原生 5.1 或专业降级（EAC3To 族）·禁低音质伪装
- 韩版硬字幕资源禁发；硬水印 webdl 禁发；预告片禁发

### 6.3 SeedBox 规则（做种环境侧·用户环境相关）

- 发布 72h 内盒子流量封顶=种子体积 3 倍（自发布种子不受限）
- 云厂商黑名单：Amazon/Oracle/Azure/GCP/Vultr/Linode/DO/
  Hetnet Cloud/Netcup+共享 IP+免费试用额度搭建——用即封
- 全站限速 1Gbps；客户端≤2

### 6.4 账号侧规则（参考·ranfish_hdc 实态）

- 分享率阶梯：下载>10G 需 1.0 / >50G 需 1.1 / >100G 需 1.2 /
  >200G 需 1.3 / >400G 需 1.4（注册 4 周后考核）
- 当前实态（2026-11-27 页面）：分享率 14.851·上传 62.6TB·
  下载 4.2TB——远超最高档 ✓
- 账号保留：影业帝国永留；未封存 6 周不登禁用+4 周删

### 5.7 发布三规则修正（2026-12-01 用户定案·支线「瓷器发布调整」）

**案例**：843032 DTF St Louis S01 Complete（region=美国·单季）错投
type=「欧美剧」（13·单集类型）——§59.511 产区轴按 pack 多季信号分流
「单集/剧集包」的设计时序错位：§59.424（11-02）系统级分集拦截先建，
**到达瓷器映射层的 tv_series 恒为合集**→单集四类型（13 欧美剧/25 中
港台剧集/24 日剧/26 韩剧）**永远不该被投出**——映射层未跟上（用户在
站上手动改 843032→欧美剧集包实证）。843035 Everlasting（台湾）同型
错投「中港台剧集」。

**格式/类型两维独立（用户定案）**：type=产区/形态轴（剧集包三桶·不
含分辨率语义）；格式（standard 域）跟随 Tab1 分辨率投递（现有链 ✓
零改动）。**4K 剧集 type=产区剧集包+格式=2160p**——① 4K 大桶 410
仅对非 tv_series（电影/动画等——电影 17/16/9 分辨率桶为站方体系
保持）。

**三刀定案**：

1. **跨季拦截（站点级）**：`hdwingCrossSeasonBlocked`——tv_series ∧
   （tp.SeasonEpisode 跨季形态 ∨ 标题跨季词形 reHdwingMultiSeason）
   → ineligible「整季最小单位·跨季/全系列打包禁发」。跨季在系统层
   §59.424 是合法合集（S01-S02 放行）——瓷器站点级更严（碟粉门控
   同型挂载·episodeReleaseBlocked 之后）。动画跨季形态站规未明
   （§5.3 只提「动漫整季」）——观察项不拦。
2. **类型修正**：hdwingCategoryValue tv_series 分支**提前到 4K 大桶
   之前**+产区轴**一律「剧集包」三桶**（日韩剧集包/中港台剧集包/
   欧美剧集包·去 pack 分流·兜底欧美剧集包）——单集四类型从映射层
   退役。
3. **Encode 媒介**：mediumMappingOf 瓷器分支——web-dl spec ∧
   `tp.MIEncoded` 铁证（§59.576 mi.Encoded·Writing library 在场）
   → 5 Encode（瓷器正确区分 web-dl/webrip：web 资源压制作品媒介勾
   Encode·841592 Spider-Noir WEBRip FRDS 样例）。webrip spec 已走
   medium.encode 原链→5（零改动）；非 web 族压制不受此分支影响。

### 5.8 pieces-hash 辅种 API 跟随（2026-12-01 站方开放·2026-12-29 批量修正）

**站方 API**：`POST https://api.hdwing.org/v1/comp/pieces-hash`·
`Authorization: Bearer $PASSKEY`·body `{"pieces_hash":["<hash>",...],"return_download_url":true}`。

**响应形态（2026-12-01 实测主形态 + 2026-12-29 批量复核）**：
`{"ret":0,"msg":"torrent.querybypieceshash","data":{"<pieces_hash>":{"torrent_id":N,"download_url":"..."}}}`——
`data` 为 hash→对象映射，未命中 hash 不出现在 `data` 中（全 miss 时
`data` 为空对象）；规范示例的 `data.DATA` 单对象形态未实测出现，保留
单 hash 查询兼容解析（防站方形态演进）。

**批量规格（2026-12-29 29 实测）**：`pieces_hash` 必须为数组，单次最多
**100** 项。5 项批量请求正常返回 3 个命中；>100 项返回 `ret=-1` +
`The pieces hash field must not have more than 100 items.`；传字符串返回
`ret=-1` + `The pieces hash field must be an array.`。

**与 NP 通用通道（§33.32/33.34·52 站标准）差异**：URL 独立 API 域
api.hdwing.org+/v1/comp/pieces-hash（非站域 /api/pieces-hash）；认证
Bearer header（非 body passkey）；响应 hash→对象映射（同 NP 通用
hash→tid 映射语义但对象含 torrent_id/download_url）。瓷器此前走通用
通道打错端点 404→特征辅种零命中。

**实施（NP adapter 内站特化分支——hdwing 特判先例：§59.510 t_size/
优惠状态）**：SearchByPiecesHash 入口按 config 域判 hdwing→
hdwingPiecesHash 专函数（独立域+Bearer passkey+ret=0 信封）。批量
≤100（`hdwingPiecesHashMaxBatch=100`），调用方传入超过 100 项时按
100 切块逐块请求并合并结果；先解 `ret/msg` 信封再解 `data`（保证
ret≠0 的站方错误信息透传），`data.<hash>` 映射逐项取 torrent_id，
单 hash 查询兼容 `data.DATA`。`return_download_url` 按规范恒 true。
引擎预查每批本就传 100（QuerySingleCoverage 传单元素），两端契约
兼容。provider/factory/framework 零牵动。

**2026-12-29 批量修正背景**：243 id=2 辅种任务 `reseed_feature_logs`
瓷器 84 轮 `matched` 全 0；同期 L2 `search_verify` 命中 844793，用对应
源种子 pieces_hash 直查瓷器 API 返回 `torrent_id=844793`，确认 API
可用。旧实现逐 hash 单查（误判引擎仅传单元素），每轮 ~779 次串行
HTTP（实测单次 0.3s～9s），且任一请求失败即 `return out, err` 整批
丢弃已命中结果（feature log 仍记 `success/matched=0`）。改批量后每轮
约 8 次请求。锚：`adapter_hdwing_pieces_hash_test.go`（Hit/DATA 兼容/
Miss/Error 信封/BatchHit/BatchChunk100/RouteBranch）。

### 5.7 附：刀C MI 判据精确化修正（2026-12-01 第二轮·12 颗站方媒介纠错案）

**案**：843225/843226/843228/843230/843286-293 共 12 颗（12:00/12:20
两轮发布·刀C 生效后）被瓷器站方评论「媒介选择错误」——全部 WEB-DL
原流被刀C 误判 Encode。

**MI 五类形态实证**（12 颗+841592 对照）：

| WL 值 | 语义 | 媒介正判 |
|---|---|---|
| `Lavf61.7.100` | FFmpeg 封装库（muxer） | WEB-DL |
| `Tencent-V265-1.6.9.5` | 腾讯流平台编码器 | WEB-DL |
| `x264 core 164`+settings | 流平台编码（LiTV） | WEB-DL |
| `libebml+libmatroska`（纯） | mkvmerge 封装库 | WEB-DL |
| `libebml+…/ ShanaEncoder` | 封装库+**压制工具** | **Encode**（841592） |

**学理**：原刀C 用「WL 在场=编码」（§59.151 IsEncode 存在性判·
§59.576 mi.Encoded）——**四类形态证伪**（封装库/流编码器/流平台 x26x
全是 WEB-DL 原流正常标记）。MI 存在性判的语义域=codec 写法权限
（§59.207 x264/x265 写法）·**媒介域须按「值语义分层」**：仅「WL 值
含压制工具名」才是真压制证据。WEB-DL/Encode 的区分本质=来源域
（流提取 vs 重编码）——MI 单凭 WL 存在性不可判来源·**值语义可判**。

**修正**（瓷器按 MI 精确判定——用户定案·非源站标注保真路线）：
`WEB-DL spec ∧ WL 值含压制工具标记（白名单）→ Encode`；其余
（封装库/流编码器/x26x 流侧/无 WL）→ WEB-DL。白名单按需生长
（ShanaEncoder 首项·新压制工具形态实证再扩）。tp.MIEncoded（存在
性）在媒介域退役（codec 域保留——§59.576 语义不动）。

**行为矩阵**：12 颗四类→WEB-DL ✓；841592（WEBRip spec）→原链
Encode ✓；**From 案形态**（WEB-DL 错标+ShanaEncoder 类真压制）→
MI 纠正→Encode ✓（瓷器的 MI 真相域价值保留——站方审媒介·错标站
方打回·MI 提前纠正）。

**12 颗回归路径**：243 OTA 后新发布走修正判定；已发 12 颗站方编辑
页手动改回 WEB-DL（用户侧处置·站方评论在）。
