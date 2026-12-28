# 我堡 站点适配器设计

## 站点信息

| 项目 | 值 |
|------|-----|
| 站点名称 | 我堡（OurBits） |
| 域名 | ourbits.club |
| 框架 | NexusPHP |
| Cloudflare | 是 |
| 候选制 | 是（部分用户需提交候选） |
| MediaInfo | 是（简介中附带，非独立字段） |
| IMDb | 是（url 字段，必填） |
| 豆瓣 | 是（dburl 字段，必填） |
| 匿名发布 | 是（uplver） |
| NFO | 否 |
| PT-Gen | 否 |
| 封面图 | 是（picture 字段） |

## Tracker URL
`https://ourbits.club/announce.php`

## 官方制作组

| 组名 | 类型 |
|------|------|
| OurBits | 官方组 |
| PbK | 官方组 |
| OurTV | 官方组 |
| iLoveTV | 官方组 |
| Ao | 官方组 |
| MGs | 官方组 |
| OurPad | 官方组 |
| HosT | 官方组 |
| iLoveHD | 官方组 |
| FLTTH | 合作组 |

### 黑名单制作组（禁止发布）

- FRDS 小组
- FGT 小组

## 发布页面字段

| 字段 | name | 必填 | 说明 |
|------|------|------|------|
| 种子文件 | `file` | 是 | |
| 标题 | `name` | 是 | |
| 副标题 | `small_descr` | 否 | 中文开头必须是中文名 |
| IMDb 链接 | `url` | 是 | 电影和电视剧必填 |
| 豆瓣链接 | `dburl` | 是 | 电影和电视剧必填 |
| 封面图 | `picture` | 否 | |
| 简介 | `descr` | 是 | BBCode |
| 分类 | `type` | 是 | |
| 媒介 | `medium_sel` | 是 | |
| 编码 | `codec_sel` | 是 | |
| 分辨率 | `standard_sel` | 是 | |
| 音频编码 | `audiocodec_sel` | 否 | |
| 来源/地区 | `processing_sel` | 否 | 实际为地区 |
| 制作组 | `team_sel` | 否 | 仅"原创/原抓" |
| 标签 | `tagXX` | 否 | checkbox，6 个可见标签 |
| 匿名发布 | `uplver` | 否 | |
| 候选关联 | `offer` | 否 | 下拉选择关联候选 |

## 分类 (type) — 11 个

| ID | 名称 |
|----|------|
| 401 | Movies / 电影 |
| 402 | Movies-3D / 3D电影 |
| 419 | Concert / 演唱会 |
| 412 | TV-Episode / 电视剧（单集） |
| 405 | TV-Pack / 电视剧包（整季） |
| 413 | TV-Show / 综艺节目 |
| 410 | Documentary / 纪录片 |
| 411 | Animation / 动漫 |
| 415 | Sports / 体育 |
| 414 | Music-Video / MV |
| 416 | Music / 音乐 |

## 质量字段

### 媒介 medium_sel — 8 个

| ID | 名称 |
|----|------|
| 12 | UHD Blu-ray |
| 1 | FHD Blu-ray |
| 7 | Encode |
| 9 | WEB-DL |
| 5 | HDTV |
| 13 | UHDTV |
| 2 | DVD |
| 8 | CD |

### 编码 codec_sel — 7 个

| ID | 名称 |
|----|------|
| 12 | H.264 |
| 14 | HEVC |
| 15 | MPEG-2 |
| 16 | VC-1 |
| 17 | Xvid |
| 19 | AV1 |
| 18 | Other |

### 分辨率 standard_sel — 5 个

| ID | 名称 |
|----|------|
| 1 | 1080p |
| 2 | 1080i |
| 3 | 720p |
| 4 | SD |
| 5 | 2160p |

### 音频编码 audiocodec_sel — 14 个

| ID | 名称 |
|----|------|
| 14 | Atmos |
| 21 | DTS X |
| 1 | DTS-HDMA |
| 2 | TrueHD |
| 4 | DTS |
| 5 | LPCM |
| 13 | FLAC |
| 12 | APE |
| 7 | AAC |
| 6 | AC3 |
| 11 | WAV |
| 32 | MPEG |
| 33 | OPUS |

### 来源/地区 processing_sel — 6 个

| ID | 名称 |
|----|------|
| 1 | CN（中国大陆） |
| 2 | US/EU（欧美） |
| 3 | HK/TW（港台） |
| 4 | JP（日） |
| 5 | KR（韩） |
| 6 | OT（其他） |

> **§59.824 migration221 已配（2026-12-28）**：B 层逐站复查第一批——`processing_sel`（region 域）已注入发布配置。桶键分配：CN=cn / US-EU=欧美组 43 键（§59.823 A 组欧洲+A 组外既有+ru）/ HK-TW=hk+tw+mo / JP / KR / OT=兜底（B/C 组中东美洲词 miss 兜此）。词条源：12 环境 PTGen 摸底全收（dict 98 键）。

### 制作组 team_sel

| ID | 名称 |
|----|------|
| 41 | 原创/原抓 |

### 标签（候选表单 6 个 checkbox）

| 字段名 | 含义 |
|--------|------|
| tagDIY | DIY |
| tagSF | 首发 |
| tagGY | 国语 |
| tagZZ | 中字 |
| tagJZ | 禁转 |
| tagYQ | 应求 |

### 标签（完整 11 个，含 HDR 系列）

| 值 | 名称 |
|----|------|
| sf | 首发 |
| diy | DIY |
| gy | 国语 |
| zz | 中字 |
| yq | 应求 |
| jz | 禁转 |
| db | 杜比视界 |
| hdrvivid | 菁彩HDR |
| hdr | HDR10 |
| hdrp | HDR10+ |
| hlg | HLG |

> 候选表单（offers）仅展示 6 个基础标签（DIY/首发/国语/中字/禁转/应求），HDR 系列标签可能仅在实际 upload 页面出现。

## 缺失字段

- **无 source_sel**
- **无 NFO 上传**
- **无 PT-Gen**
- **无独立 MediaInfo 字段**（在简介中附带）
- **team_sel 仅"原创/原抓"**（无外部制作组列表）

## 禁转检测

候选表单有 `tagJZ` checkbox，实际 upload 页面使用 `tags[]=jz`。禁转通过标签标记。

## 编码矩阵规则

| 编码源 | H.264 | HEVC（含 HDR 信息） |
|--------|-------|---------------------|
| FHD Blu-ray | 720p, 1080p | 1080p |
| UHD Blu-ray | × | 1080p, 2160p |

- 移动视频仅接受 720p
- 不接受非 Blu-ray 源的重编码

## 允许的资源类型

1. 完整高清媒介：蓝光原盘（3D 原盘必须是 ISO 格式）、HD DVD 原盘等
2. OurBits 小组 remux：
   - 必须使用 eac3to demux，须包含 eac3to log 信息
   - 必须封装为 MKV 格式
   - 必须包含源语言、英语（如果有）和中文（如果有）的音轨和字幕
   - 须包含章节信息（如果有）
   - 鼓励添加原创字幕、音轨
3. 来源于上述媒介的高清重编码（须符合编码矩阵）
4. HDTV 流媒体
5. 视频网站下载的高清流媒体
6. 标清视频（仅在无高清片源时允许 DVD 原盘）

## 禁止的资源类型

- FRDS 小组、FGT 小组的资源
- 非官方小组 remux 资源
- REMUX、WEBrip 文件
- 电子书、音乐、写真、软件等非影视资源
- DVDRip、CNDVDRip
- 标清 upscale 视频文件
- RealVideo/RMVB/RM/flv 文件
- 单独样片（须与正片一起上传）
- RAR 等压缩文件
- 损坏文件、垃圾文件
- 非 Blu-ray 源的重编码
- 带水印视频
- 带非中英硬字幕的资源（蓝光原盘/remux 除外）
- 改档资源（添加字幕、修改文件夹结构、修改文件名、增删文件等）
- Adult Video（明确禁止）

## Dupe 重复判定规则

官方小组在 Dupe 规则中具有优先权。官方组已发布后，Dupe 规则终止。

### 官方组未发布时的规则：

| 类型 | 规则 |
|------|------|
| 单集 | 剧集完结后不允许再发任何版本单集 |
| WEB-DL | 不允许添加非 WEB 原生素材，相同质量只保留一个 |
| Remux | 相同质量只保留一个，不含中英字幕的不允许发布 |
| 录制 | 不同分辨率只保留一个版本 |
| DVD | 仅无高清片源时保留，只保留一个 |
| Encode | 只允许 Scene 与 P2P 组各一个版本，优先保留内封中文字幕版本 |
| 蓝光原盘 | 不参与 Dupe，但相同版本后发布的会被删除 |
| 蓝光 DIY | 只保留一个版本，不含中文字幕的不允许发布 |

不同版本（加长版/影院版/家庭版/CC 版/4K 重制版等）不互相 Dupe。

## 标题格式规范

### 电影/演唱会/动漫/纪录片

```
名称.[剪辑版本].[年份].[发布说明].来源.分辨率.视频编码.[音频编码]-发布组名称
```

示例：`The Magnificent Nine 2016 720p Blu-ray x264 DTS-OurBits`

### 电视剧/综艺/动漫

```
名称.S**E**.[年份].[发布说明].分辨率.来源.视频编码.[音频]-发布组名称
```

示例：`Always With You 2018 S01E23 1080p HDTV H.264 AAC-iLoveTV`

### 体育

```
名称.年年年年-月月-日日.客场队 vs 主场队.分辨率.来源.视频编码.[音频]-发布组名称
```

示例：`NBA 20181105 Lakers vs Raptors 1080p HDTV H264 AAC-iLoveTV`

### 原盘标题

原盘标题需注明版本信息，如 `Criterion Collection`、`EUR` 等。

## 副标题格式规范

- 中文开头必须是资源的中文名
- 不要使用全角标点
- 音轨/字幕分别放入中括号
- 禁止博取眼球、主观色彩、剧透的字眼

### 电影格式

```
中文片名 (剪辑版本) | 有关影片的有价值信息 [音轨信息] [字幕信息] 发布者附言
```

### 剧集格式

```
中文名 第X季 第X集
```

### 体育格式

```
中文名 比赛双方（严禁透露比赛结果）
```

## 打包规则

仅允许以下资源打包：

1. 按套装售卖的高清电影合集
2. 整季电视剧/综艺/动漫（**禁止多季混合打包**）
3. 同一专题的纪录片
4. 分卷发售的动漫剧集、角色歌、广播剧等

打包要求：
- 必须来源于相同类型媒介
- 必须有相同分辨率水平
- 音视频编码格式一致
- 属于相同发布组（预告片例外）

不符合打包规则的资源直接删除。

## 简介/截图要求

### 通用要求

- 所有影视资源必须包含三张或以上**原始截图**
- 尽可能包含文件详细信息（格式、时长、编码、码率、分辨率、语言、字幕等）

### Info 要求

- 蓝光原盘须包含 **BDInfo** 信息（非 MediaInfo）
- 其他资源须包含 **MediaInfo** 信息
- DVD 原盘须包含一个 vob 及一个 ifo 的信息
- 可以使用解析后的 info，但仍须提供完整原始 info

### 体育特殊

- 严禁在文字介绍/截图/文件名/文件大小/时长中泄露比赛结果

## H&R 规则

- H&R 作为种子待遇出现，仅对大体积资源生效
- 对 **VIP 之外的所有会员**生效
- 对发布超过 **30 天**的种子不生效
- 下载量不足种子总体积 **10%** 不激活 H&R
- 激活后 **14 天内**必须做种 **48 小时**或分享率达到 **1.0**
- 每次违规获得一个 HR 警告，累计 **10 次**封号
- 消除一个 HR 警告需 **10000 魔力值**
- VIP 等级不受此规则约束

## 账号保留规则

| 等级 | 规则 |
|------|------|
| Veteran User 及以上 | 永远保留 |
| Elite User 及以上 | 封存账号后不会被禁用 |
| 封存账号 | 连续 400 天不登录禁用 |
| 未封存账号 | 连续 150 天不登录禁用 |
| 无流量用户 | 注册 7 天后禁用 |

分享率低于 0.3（下载量 > 50GB）禁用下载权限，下载量 > 100GB 直接禁用账号。

## 促销规则

| 类型 | 条件 |
|------|------|
| 限时免费 | 官方组资源自动限时免费+限时置顶 |
| 限时免费 | 原创资源自动限时免费；Uploader 等级自动限时置顶 |
| 免费 | 电视剧每季第一集 |
| 管理员促销 | 关注度高的种子 |

- 不定期开启全站免费
- 发布者获**双倍上传量**

## 盒子规则

- 自动识别标记盒子 IP
- 发布 **72 小时内**盒子上传最多获种子大小 **3 倍**上传量
- 发布 72 小时后正常计算
- 盒子下载量按优惠等级加成：

| 种子优惠 | 盒子实际下载 |
|----------|-------------|
| Free/30% | 50% |
| 50% | 100% |
| 100% | 150% |

- 发布者始终双倍上传，不受盒子规则限制
- VIP 不受盒子规则限制

## 原盘规范发种奖励（试行）

- **仅限未经加工的蓝光原盘（Untouched）**，UHD 不参与
- 发布信息需填写规范：
  - 表单填写完整
  - 主副标题注明蓝光版本（如 Criterion Collection、EUR 等）
  - 使用对应版本的蓝光封面
  - 包含 BDInfo（非 MediaInfo）
  - 写明花絮（extras）
  - 至少 4 张截图（拒绝 QQ 截图）
- 至少保种一周
- 单种奖励 **5000 魔力值**
- 2018/11/26 00:00 (UTC+8) 后发布的种子有效

## 认领系统

> 认领系统不完善，暂未生效。

- 所有会员均能认领
- 每个种子最多 10 名会员认领
- 月做种 300 小时或月上传量达种子大小 10 倍
- 种子大小 > 2GB 且发布 > 30 天才可获得奖励
- 常规资源每月 800 魔力，官方资源每月 1500 魔力
- 放弃认领需支付 500 魔力值

## 候选发布表单（offers.php）

候选表单等效于 upload 表单，字段结构相同：

| 字段 | name | 说明 |
|------|------|------|
| 分类 | `type` | 11 个分类 |
| 媒介 | `medium_sel` | 8 个选项 |
| 编码 | `codec_sel` | 7 个选项 |
| 音频编码 | `audiocodec_sel` | 14 个选项 |
| 分辨率 | `standard_sel` | 5 个选项 |
| 地区 | `processing_sel` | 6 个选项 |
| 制作组 | `team_sel` | 仅"原创/原抓"(41) |
| 标题 | `name` | text |
| 副标题 | `small_descr` | text |
| IMDb 链接 | `url` | text |
| 豆瓣链接 | `dburl` | text |
| 封面图 | `picture` | text |
| 简介编辑器 | `body` | textarea（BBCode） |
| 标签 DIY | `tagDIY` | checkbox value=yes |
| 标签首发 | `tagSF` | checkbox value=yes |
| 标签国语 | `tagGY` | checkbox value=yes |
| 标签中字 | `tagZZ` | checkbox value=yes |
| 标签禁转 | `tagJZ` | checkbox value=yes |
| 标签应求 | `tagYQ` | checkbox value=yes |
| 提交 | 无 name | submit |

## 特殊说明

1. **processing_sel = 地区**：字段名为处理方式，实际值为中国大陆/欧美/港台/日/韩/其他
2. **媒介区分 FHD/UHD**：FHD Blu-ray(1) 与 UHD Blu-ray(12) 独立，含 UHDTV(13)
3. **标签双系统**：候选表单用 checkbox name（tagDIY/tagSF 等），实际 upload 用 tags[] 字符串值（diy/sf 等）
4. **11 个标签含 HDR 细分**：杜比视界(db)/菁彩HDR(hdrvivid)/HDR10(hdr)/HDR10+(hdrp)/HLG(hlg)
5. **制作组仅"原创/原抓"**：无外部制作组下拉列表，官方组通过标题后缀标识
6. **禁止 REMUX**：非官方组 remux 禁止发布，官方组 remux 须遵循严格规范
7. **3D 电影独立分类**：Movies-3D(402)，3D 原盘必须是 ISO 格式
8. **电视剧分集/合集拆分**：TV-Episode(412) 和 TV-Pack(405) 独立分类
9. **IMDb 和豆瓣必填**：有了信息展示后不用手动填简介
10. **截图必须原始截图**：至少 3 张，拒绝 QQ 截图，须用播放器截图
11. **原盘须 BDInfo**：非 MediaInfo
12. **禁止转载 HosT 种子到空耳 PT**
13. **禁止更改/去除制作组后缀**
14. **禁止 Adult Video**
15. **禁止改档资源**：自行添加字幕、修改文件夹结构、修改文件名、增删文件等
16. **发布者双倍上传量**：不受盒子规则限制

### 附：发布适配记录（v0.0.1289 §59.432）

- **form_config**：migration116 分发（七槽 56 项——type 11/medium 8/
  codec 7/audiocodec 13/standard 5/team 1/tags 11）。**双源互验**
  （本文档 Playwright 采集+4 月资产）全槽一致。
- **实时 upload.php 不可达（资质门铁证）**：29 凭证"通过审核 10 种
  且待修改≤2（当前通过数 5）才可直接发布"——完整表单页返回候选
  提示页（7.5KB 仅 userId）；发布走候选制——**首颗真实发布须走候选
  通道或待权限达标（挂账用户知晓）**。降级验证五二 §59.377 先例：
  双源互验+DryRun 先行；formdiff 不可跑（无完整 HTML 输入），权限
  达标后实时比对补验。
- type 11：**402"Movies-3D" label-only**（柠檬 408 同款保守——cat402
  实态验证参数不生效两页同题无法仲裁+Stereo3D 无 type 路由消费）；
  **412 电视剧单集 label-only（§59.424 系统禁分集——槽位设计即
  站规 13城同款）**+tv_series 全走 405 TV-Pack；419=[concert]+414/
  416 双键。
- medium 8：UHD/FHD Blu-ray 分立各单键+UHDTV=[uhdtv]（extended
  活键——农场/藏宝阁先例）+WEB-DL=[webdl,webrip]。
- codec 7 **值 12 起跳号**（12/14/15/16/17/19/18）：全配键无 X26x
  （压制联动零触发）。
- audiocodec 13 乱序：Atmos=[atmos,truehd_atmos]（慕雪阁模式——
  站方 Atmos 泛项+TrueHD 分立）+DTS X+**AC3=[ac3,dd,ddp] 三键承接**
  （无 DDP 分立）+MPEG/OPUS 配键（青蛙先例）。
- standard 2160p 置尾全配键。
- **team 1 单项"原创/原抓" label-only**（官方专属绝不配——转种恒
  非原创首发同族雷区；miss→nil 不填=站方默认态藏宝阁 NONE 同款）。
- processing_sel=产区槽不配。
- **tags 11 字符串值形态（家园后第二例——sf/diy/gy 值非数字）**：
  sf 首发/jz 禁转绝不配+yq 应求 label-only+diy/gy/zz 配键+**HDR 五族
  细分独立（优堡/天空/家园后第四站）**：db=[dolby_vision]/hdrvivid=
  [hdr_vivid]/hdr=[hdr10]/hdrp=[hdr10_plus]/hlg=[hlg]。
- 字段：url（IMDb 必填）+**dburl（豆瓣必填——FieldDomainDoubanURL
  §59.159 域）**+uplver+anonymous:true；picture/offer（候选关联）
  不配；无 pt_gen/nfo/technical_info。
- **验证**：双源互验全槽一致+DryRun 三形态（① WEB-DL 剧集合集→
  405 TV-Pack ✓+medium=9+tags=[中字]/② UHD 原盘→401+12+5 置尾+
  audio=14 Atmos+**tags=[杜比视界,HDR10,DIY] 三标全中**/③ 演唱会→
  419+1 FHD）+48 包全绿。
- 站规人工把关：编码矩阵（FHD Blu-ray×H.264=720p/1080p、UHD
  Blu-ray×H.264=×、HEVC 含 HDR）+官方组优先 Dupe+黑名单组+电视剧
  必须整季包+标题中文副标题规范+候选制。
- 遗留：首颗真实发布（候选通道）；权限达标后 upload 实时比对+formdiff
  补验。
