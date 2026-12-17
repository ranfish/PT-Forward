# HDSky（高清天空）站点适配器设计

## 站点信息

| 项目 | 值 |
|------|-----|
| 站点名称 | HDSky（高清天空） |
| 域名 | hdsky.me |
| 框架 | NexusPHP |
| Cloudflare | 是（cf_clearance） |
| 候选制 | 是（终身影帝及以上可直接发布） |
| MediaInfo | 是 |
| IMDb | 是（url） |
| 豆瓣 | 是（url_douban） |
| 匿名发布 | 是（uplver） |
| NFO | 是 |
| 保种组 | 是（认领上限 2000） |
| 新手考核 | 是 |

## 上传表单

**提交地址**: `takeupload.php`（POST multipart/form-data）

> **HDSky 所有字段名均为裸名**（无 `[N]` 后缀）。拥有独立豆瓣链接字段 `url_douban`。标签系统使用 `option_sel[]` checkbox 数组（非 `tags`）。

### 基础字段

| 字段名 | 类型 | 必填 | 说明 |
|--------|------|------|------|
| `file` | file | 是 | 种子文件 |
| `name` | text | 是 | 标题 |
| `small_descr` | text | 否 | 副标题 |
| `url` | text | 否 | IMDb 链接 |
| `url_douban` | text | 否 | 豆瓣链接（独立字段） |
| `nfo` | file | 否 | NFO 文件 |
| `descr` | textarea | 是 | 简介（BBCode） |
| `type` | select | 是 | 分类 |
| `uplver` | checkbox | 否 | 匿名发布 |

### 分类 `type`（17 个）

| ID | 名称 |
|----|------|
| 401 | Movies/电影 |
| 402 | TV Series/剧集(分集) |
| 403 | TV Shows/综艺 |
| 404 | Documentaries/纪录片 |
| 405 | Animations/动漫 |
| 406 | Music Videos/音乐MV |
| 407 | Sports/体育 |
| 408 | HQ Audio/无损音乐 |
| 409 | Misc/其他 |
| 410 | iPad/iPad影视 |
| 411 | TV Series/剧集(合集) |
| 412 | TV Series/海外剧集(分集) |
| 413 | TV Series/海外剧集(合集) |
| 414 | TV Shows/海外综艺(分集) |
| 415 | TV Shows/海外综艺(合集) |
| 416 | Shortplay/短剧 |

> 分类含海外拆分：海外剧集(412/413)和海外综艺(414/415)各分集/合集独立分类。短剧独立分类(416)。

### 媒介 `medium_sel`（16 个）

| ID | 名称 |
|----|------|
| 1 | Blu-ray |
| 2 | HD DVD |
| 3 | Remux |
| 4 | MiniBD |
| 5 | HDTV |
| 6 | DVDR |
| 7 | Encode |
| 8 | CD |
| 9 | Track |
| 11 | WEB-DL |
| 12 | Blu-ray/DIY |
| 13 | UHD Blu-ray |
| 14 | UHD Blu-ray/DIY |
| 15 | SACD |
| 16 | 3D Blu-ray |

### 编码 `codec_sel`（13 个）

| ID | 名称 |
|----|------|
| 1 | H.264/AVC |
| 2 | VC-1 |
| 3 | Xvid |
| 4 | MPEG-2 |
| 10 | x264 |
| 11 | Other |
| 12 | HEVC |
| 13 | x265 |
| 14 | MVC |
| 15 | ProRes |
| 16 | AV1 |
| 17 | VP9 |

> 区分 H.264/AVC(1) 与 x264(10)、HEVC(12) 与 x265(13)。

### 音频编码 `audiocodec_sel`（23 个）

| ID | 名称 |
|----|------|
| 1 | FLAC |
| 2 | APE |
| 3 | DTS |
| 4 | MP3 |
| 5 | OGG |
| 6 | AAC |
| 7 | Other |
| 10 | DTS-HDMA |
| 11 | TrueHD |
| 12 | AC3/DD |
| 13 | LPCM |
| 14 | DTS-HD HR |
| 15 | WAV |
| 16 | DTS-HDMA:X 7.1 |
| 17 | TrueHD Atmos |
| 18 | DSD |
| 19 | PCM |
| 20 | E-AC3 |
| 21 | DDP Atmos |
| 22 | Opus |
| 23 | ALAC |

### 分辨率 `standard_sel`（6 个）

| ID | 名称 |
|----|------|
| 1 | 2K/1080p |
| 2 | 1080i |
| 3 | 720p |
| 4 | SD |
| 5 | 4K/2160p |
| 6 | 8K/4320P |

### 制作组 `team_sel`（18 个）

| ID | 名称 |
|----|------|
| 1 | HDS重编码/remux |
| 6 | HDSky原盘DIY |
| 9 | HDSTV电视录制 |
| 18 | HDSPad移动视频 |
| 22 | HDSCD无损音乐 |
| 24 | Original自制 |
| 25 | AREA11韩剧 |
| 26 | Autoseed |
| 27 | Other |
| 28 | HDS3D |
| 30 | BMDru |
| 31 | HDSWEB |
| 33 | Request |
| 34 | HDSpecial |
| 35 | HDSWEB合集 |
| 36 | HDSAB有声书 |
| 37 | HDSWEB补档 |

> 制作组以站组为主（HDS/HDSky/HDSTV/HDSPad/HDSCD/HDS3D/HDSWEB/HDSAB），外部组仅 BMDru/AREA11。注意 HDSWEB 有三个不同用途 ID（31/35/37）。

### 标签 `option_sel[]`（checkbox 多选）

| ID | 名称 | 转发相关 |
|----|------|---------|
| 1 | 首发 | |
| 2 | **禁转** | **全局禁转标记** |
| 5 | 国语 | |
| 6 | 中字 | |
| 9 | HDR10 | |
| 11 | 粤语 | |
| 12 | 官组 | |
| 13 | DIY | |
| 14 | 自制 | |
| 15 | Dolby Vision | |
| 16 | HLG | |
| 17 | HDR10+ | |
| 18 | SL-HDR1 | |
| 19 | 应求 | |
| 20 | 特效 | |

> 完整标签列表（含 Atmos/DTS-X/DoVi+HDR/限转/DIY纯净版/全景声国语/原生原盘/临境声国语/无广告/去头尾广告纯净版）见「标签 option_sel[]」章节。标签含禁转(2)和限转(25)可用于判断转载限制。

## Tracker URL
`https://tracker.hdsky.me/announce.php`

## 发布页面字段

| 字段 | name | 必填 | 说明 |
|------|------|------|------|
| 种子文件 | `file` | 是 | |
| 标题 | `name` | 是 | |
| 副标题 | `small_descr` | 否 | |
| IMDb链接 | `url` | 否 | |
| 豆瓣链接 | `url_douban` | 否 | |
| NFO文件 | — | 否 | |
| 简介 | `descr` | 是 | BBCode (textarea) |
| 分类 | `type` | 是 | |
| 媒介 | `medium_sel` | 否 | |
| 编码 | `codec_sel` | 否 | |
| 分辨率 | `standard_sel` | 否 | |
| 音频编码 | `audiocodec_sel` | 否 | |
| 制作组 | `team_sel` | 否 | |
| 标签 | `option_sel[]` | 否 | checkbox 多选 |
| 匿名发布 | `uplver` | 否 | |

## 分类 (type，17 个)

| ID | 名称 |
|----|------|
| 401 | Movies/电影 |
| 402 | TV Series/剧集(分集) |
| 403 | TV Shows/综艺 |
| 404 | Documentaries/纪录片 |
| 405 | Animations/动漫 |
| 406 | Music Videos/音乐MV |
| 407 | Sports/体育 |
| 408 | HQ Audio/无损音乐 |
| 409 | Misc/其他 |
| 410 | iPad/iPad影视 |
| 411 | TV Series/剧集(合集) |
| 412 | TV Series/海外剧集(分集) |
| 413 | TV Series/海外剧集(合集) |
| 414 | TV Shows/海外综艺(分集) |
| 415 | TV Shows/海外综艺(合集) |
| 416 | Shortplay/短剧 |

## 质量字段

### 媒介 medium_sel（16 个）

| ID | 名称 |
|----|------|
| 1 | Blu-ray |
| 2 | HD DVD |
| 3 | Remux |
| 4 | MiniBD |
| 5 | HDTV |
| 6 | DVDR |
| 7 | Encode |
| 8 | CD |
| 9 | Track |
| 11 | WEB-DL |
| 12 | Blu-ray/DIY |
| 13 | UHD Blu-ray |
| 14 | UHD Blu-ray/DIY |
| 15 | SACD |
| 16 | 3D Blu-ray |

### 编码 codec_sel（13 个）

| ID | 名称 |
|----|------|
| 1 | H.264/AVC |
| 2 | VC-1 |
| 3 | Xvid |
| 4 | MPEG-2 |
| 10 | x264 |
| 11 | Other |
| 12 | HEVC |
| 13 | x265 |
| 14 | MVC |
| 15 | ProRes |
| 16 | AV1 |
| 17 | VP9 |

### 分辨率 standard_sel（7 个）

| ID | 名称 |
|----|------|
| 1 | 2K/1080p |
| 2 | 1080i |
| 3 | 720p |
| 4 | SD |
| 5 | 4K/2160p |
| 6 | 8K/4320P |

### 音频编码 audiocodec_sel（22 个）

| ID | 名称 |
|----|------|
| 1 | FLAC |
| 2 | APE |
| 3 | DTS |
| 4 | MP3 |
| 5 | OGG |
| 6 | AAC |
| 7 | Other |
| 10 | DTS-HDMA |
| 11 | TrueHD |
| 12 | AC3/DD |
| 13 | LPCM |
| 14 | DTS-HD HR |
| 15 | WAV |
| 16 | DTS-HDMA:X 7.1 |
| 17 | TrueHD Atmos |
| 18 | DSD |
| 19 | PCM |
| 20 | E-AC3 |
| 21 | DDP with Dolby Atmos |
| 22 | Opus |
| 23 | ALAC |

### 制作组 team_sel（18 个）

| ID | 名称 |
|----|------|
| 1 | HDS/重编码及remux小组 |
| 6 | HDSky/原盘DIY小组 |
| 9 | HDSTV/电视录制小组 |
| 18 | HDSPad/移动视频小组 |
| 22 | HDSCD/无损音乐小组 |
| 24 | Original/自制原创资源 |
| 25 | AREA11/韩剧合作小组 |
| 26 | Autoseed/自动发布机器人 |
| 27 | Other/其他制作组或转发资源 |
| 28 | HDS3D/3D重编码小组 |
| 30 | BMDru小组 |
| 31 | HDSWEB/网络视频小组 |
| 33 | Request/应求发布资源 |
| 34 | HDSpecial/稀缺资源 |
| 35 | HDSWEB/(网络视频小组合集专用) |
| 36 | HDSAB/有声书小组 |
| 37 | HDSWEB/(补档专用) |

## 标签 option_sel[]（31 个）

| ID | 名称 | 转发相关 |
|----|------|---------|
| 1 | 首发 | |
| 2 | **禁转** | **全局禁转标记** |
| 5 | 国语 | |
| 6 | 中字 | |
| 9 | HDR10 | |
| 11 | 粤语 | |
| 12 | 官组 | |
| 13 | DIY | |
| 14 | 自制 | |
| 15 | Dolby Vision | |
| 16 | HLG | |
| 17 | HDR10+ | |
| 18 | SL-HDR1 | |
| 19 | 应求 | |
| 20 | 特效 | |
| 21 | Atmos | |
| 22 | 次世代国语 | |
| 23 | DTS-X | |
| 24 | DoVi+HDR | |
| 25 | **限转** | **限制转载标记** |
| 26 | DIY纯净版 | |
| 27 | 全景声国语 | |
| 28 | 原生原盘 | |
| 29 | 临境声国语 | |
| 30 | 无广告 | |
| 31 | 去头尾广告纯净版 | |

## 缺失字段

- **无 source_sel**
- **无 processing_sel**
- **无 PT-Gen**

## 站点规则

### 账号保留规则
1. **Ultimate User 及以上**等级用户永久保留
2. **Veteran User 及以上**等级封存账号后不会被禁用
3. 封存账号连续 **450 天**不登录 → 禁用
4. 未封存账号连续 **90 天**不登录 → 禁用
5. 无流量用户连续 **7 天**不登录 → 删除

### 上传者资格
- 用户等级达到 **终身影帝**可直发
- 注册 **65 周**以上的 VIP 可直发
- 不具备资格需先在候选区提交候选
- 游戏类资源仅 **上传员**及以上等级可自由上传

### 允许的资源
- 高清视频（Blu-ray/HD DVD 原碟、Remux、HDTV 流媒体、高清重编码 ≥720p、高清 DV）
- 标清视频（需管理组允许，≥480p 的标清重编码、DVDISO）
- 无损音轨及 cue 表单（FLAC/APE 等）
- 5.1 声道及以上电影/音乐音轨、评论音轨
- PC 游戏（原版光盘镜像）
- 7 日内高清预告片
- 高清相关软件和文档

### 不允许的资源
- **转发的 REMUX 格式电影或剧集资源**
- 总体积 < 100MB 的资源
- 标清 upscale 视频
- CAM/TC/TS/SCR/DVDSCR/R5/HalfCD 等低质量视频
- RealVideo/RMVB/RM/FLV 文件
- 单独样片
- < 5.1 声道有损音频
- 无正确 cue 的多轨音频
- 硬盘版/高压版游戏
- RAR 压缩文件
- 重复资源
- 色情/敏感内容
- 除官方发布员外不得发布剧集分集
- 不得发布任何非官方的剧集分集

### Dupe 判定规则
- 媒介优先级：Blu-ray/HD DVD > HDTV > DVD > TV
- 高清版本使标清版本判定为重复
- 动漫类 HDTV 和 DVD 相同优先级（特例）
- 相同媒介相同分辨率的重编码按发布组确定优先级
- 保留一个 DVD5 大小的最佳画质版本
- 不同配音的 Blu-ray/HD DVD 原盘不算重复
- **纯字幕 DIY 的 Blu-ray/HD DVD 原盘均视为重复**
- 每个无损音轨只保留一个版本（分轨 FLAC 最高优先级）
- 旧版本断种 45 日以上，新版本不受 dupe 约束

### 官组特权
- **HDSky 制作组及合作制作组不受 DUPE 规则约束**
- 官方版本发布后，其余相同类型版本均视为 DUPE 将被删除
- 已有官方 HDS/HDSPad 资源不允许再上传其他小组重编码/iPad 资源

### 打包规则
- 按套装售卖的高清电影合集
- 整季电视剧/综艺/动漫
- 同一专题纪录片
- 7 日内高清预告片
- 同一艺术家 MV（标清按 DVD 打包，高清需分辨率相同）
- 同一艺术家音乐（≥5 张专辑；两年内专辑可单独发布）
- 分卷动漫剧集/角色歌/广播剧

### 标题规范
- 电影：`影片完整英文 出品年份 片源 分辨率 音频编码 视频编码-制作组`
- 副标题：`中文片名1/中文片名2 [参数] "一句话介绍" (其它信息)`
- 电视剧：同电影格式 + 季集信息
- 音轨：`艺术家英文名 -专辑英文名 年份 版本 音频编码-制作组`
- 综艺：`完整英文 播出日期 片源 分辨率 音频编码 视频编码-制作组`

### 评论规则
- 严禁发表求片/求字幕/求优惠/不尊重发布者言论
- 初犯警告四周，再犯 BAN

## 盒子规则

- **盒子限速 5 Gbps（500 MB/s）**，超速自动禁用
- 盒子下载按"黑种"(100%)计量，不享受促销优惠
- 发布 **72 小时**内，最多得到种子体积 **3 倍**上传流量
- 发布 **1 小时**内，盒子上传量不统计（1 小时后正常统计）
- 72 小时后正常统计
- 自己发布的种子不受此限制
- VIP 仅不计算下载量，三倍上传限制仍然有效
- 禁止恶意刷流（代刷/组群下载旧种）

## 保种规则

- 不得恶意限速（单种连接数 < 10 或上传速度 < 250 KB/s）
- 严禁利用网盘保种辅种
- 超过 24 小时速度异常视同恶意限速
- 违者直接禁号
- 举报限速者奖励 5000-20000 魔力

### 保种组
- 认领上限 **2000** 个种子（普通会员 0 个）
- 官方组：HDSky/HDS/HDSPad/LUTV/iHD/HDSCD/HDSTV/HDSpecial
- 最低考核：认领官方资源 ≥100 个且总体积 ≥2048G
- 月度考核不通过将取消资格（连续 2 个月）
- 享有每月魔力奖励及类 VIP 特权
- 累计 24 月工资后可申请养老组

### 认领规则
- 站点已关闭一般用户的认领功能（仅保种组可认领）

## 新手考核
- 新注册会员需独立完成考核任务
- 严禁他人远程刷流保种过考（ban 号）
- 严禁通过打赏高额魔力过考（双方 ban 号）

## 官组体系

| 小组 | 职责 |
|------|------|
| HDSky | 蓝光原盘 DIY |
| HDS | 重编码及 Remux |
| HDS3D | 3D 重编码 |
| HDSTV | 电视录制 |
| HDSWEB | 网络视频 |
| HDSPad | 移动视频（iPad 等） |
| HDSCD | 无损音乐 |
| HDSpecial | 稀缺资源 |
| HDSAB | 有声书 |
| AREA11 | 韩剧合作 |
| BMDru | 外部合作组 |

## 特殊说明

1. **Dupe 规则严格**：官组资源不受 Dupe 约束，官方版本发布后其余版本视为 DUPE
2. **转发限制**：禁止转发 REMUX 格式电影/剧集
3. **剧集分集限制**：剧集分集仅官方发布员可发
4. **官组保护**：已有官组 HDS/HDSPad 资源不允许再上传其他小组重编码/iPad 资源
5. **豆瓣链接**：支持 url_douban 字段
6. **媒介细分**：Blu-ray(1)/Blu-ray/DIY(12)/UHD Blu-ray(13)/UHD Blu-ray/DIY(14)/3D Blu-ray(16)/SACD(15)
7. **标签含禁转(2)和限转(25)**：可通过 option_sel[] 标签判断禁转/限转状态
8. **编码区分 H.264 与 x264**：H.264/AVC(1) 与 x264(10) 分开，HEVC(12) 与 x265(13) 分开
9. **22 个音频编码**：含 DTS-HDMA:X 7.1(16)/TrueHD Atmos(17)/DDP with Dolby Atmos(21)/DSD(18)/ALAC(23)/Opus(22)/PCM(19)
10. **制作组以站组为主**：HDS/HDSky/HDSTV/HDSPad/HDSCD/HDS3D/HDSWEB/HDSAB 等，External 组仅 BMDru/AREA11
11. **分类含海外拆分**：海外剧集(412/413)和海外综艺(414/415)独立分类，短剧独立分类(416)
12. **发布者无额外上传奖励**：发布者仅获得正常计算的上传量（非双倍）
13. **盒子限速 5Gbps**：超速自动禁用
14. **盒子 1h 冷却**：种子发布 1 小时内盒子上传量不统计
15. **严禁官组资源外流**：禁止分享官组资源到 PT 站以外场所（网盘/论坛/emby 等）
16. **站点已关闭游客访问**：需要保持 Cookie，勿退出或清理
17. **HDR 标签细分**：HDR10/HDR10+/Dolby Vision/HLG/SL-HDR1/DoVi+HDR 六种

### 附：发布适配记录（v0.0.1280 §59.423）

- **form_config**：migration108 分发（七槽 113 项——type 16/medium 15/
  codec 12/audiocodec 21/standard 6/team 17/tags 26）。实时 HTML
  （58.1KB 代理）vs 文档 vs 4 月资产全槽一致；**本文档两处计数错
  勘误**：type"17 个"实 16 项、标签"31 个"实 26 项（最大 ID 非
  count）；**实时实证 nfo 不存在**（本文档漂移——基础字段表有、
  实时无）+url 存在+url_douban 独立豆瓣字段；标签字段名
  **option_sel[]**（全库第三个非标准名——tags[4][]/span[]/tag_list[]
  后）。
- **type 双维路由（typeMappingOf 第五站 hdskyCategoryValue——用户
  定案恒合集+产区路由）**：站规"剧集分集仅官方发布员可发"+我方
  恒整季合集（v1.05）→402/412/414 分集项+411/413 剧集合集
  label-only（必须经产区路由：陆港澳台→411 国产/其余→413 海外/
  无产区默认海外）；403 综艺=[tv_shows]（通用链兜底+特化海外改
  415）；测试锚八态+DryRun 双态实证（美国→413/大陆→411）。
- medium 15：UHD/BD 各自原盘/DIY 四分（13/14/1/12——§59.407 DIY
  联动自动生效）+Remux 双键归并+MiniBD 精确键+SACD/HD DVD/3D
  Blu-ray extended 键形（农场先例）；codec 12 H/X 分立——§59.380
  压制联动自动生效（DryRun 压制种 codec=13 x265 实证）；
  audiocodec 21：TrueHD Atmos 双键+DDP with Dolby Atmos=[ddp_atmos]
  （红豆饭先例）+HDMA:X 7.1=[dtsx]（冬樱先例）+PCM/LPCM 共存各配
  各键（冬樱先例）+DTS 四级细分。
- team 17 label-only：HDS 系官组+Other(27) 兜底（FRDS 不在表）。
- **标签 option_sel[] 26 配键 10**：HDR 细分站（HDR10/HDR10+/DV/
  HLG 独立配键——优堡式五族泛家族归一不适用）+**特效=
  [special_effects_subs]（用户定案——PT 圈语义惯例=特效字幕简写）**
  +原生原盘=original_disc+禁转/国语/粤语/中字/DIY；首发/官组
  （雷区）/限转/SL-HDR1/DoVi+HDR/Atmos（tag 域死键——红豆饭
  extended 零产出验证）/DTS-X/次世代国语/全景声国语/临境声国语/
  DIY纯净版/无广告/去头尾广告纯净版 label-only。
- 字段：url（IMDb）+**url_douban（域键=dburl FieldDomainDoubanURL
  ——海胆 §59.404 同款坑重犯即修：本地单测 draft 产出 dburl 键
  实证；ParsePublishFormHTML 域表补 url_douban 第四形态）**+
  uplver+anonymous:true（§59.422 附二默认开启）。
- **验证**：裸对全槽一致（DTS-HDMA 尾空格对齐解析器 strip——
  13城同款预防性修正）+formdiff 同栈 0 条（双零）+DryRun 四形态
  全绿（WEB-DL 纪录 404+Encode+x265 联动+DTS-HDMA 直配+HDR 细分
  双标 [中字,DV,HDR10]+url_douban 投递+产区路由双态 411/413）。
- **站规发布预览人工把关**：**禁转发 REMUX 电影/剧集（站方明文
  ——REMUX 种发天空必被拒）**+官组 Dupe 特权（已有官组 HDS/HDSPad
  资源不允许再上传其他小组重编码/iPad 资源）+剧集分集仅官方
  发布员+<100MB/RAR/RMVB/upscale 禁+游戏仅上传员+**上传者资格**
  （终身影帝/65 周 VIP 直发否则候选区——29 账号资格挂账首颗验证）。
- 遗留：首颗真实发布+上传者资格验证。

## 种子下载 sign 机制〔§59.727 实证 2026-12-17〕

### 站方行为
- `download.php` 需 **per-torrent sign 参数**：`download.php?id={tid}&passkey={passkey}&sign={32位hex}`——每颗种子独立签名
- 系统模板拼 URL〔缺 sign〕→ 站方 **404 Not Found**（HTML 错误页）——非凭证错误
- 带 sign 实测返回 `.torrent`〔application/x-bittorrent〕✓

### sign 的权威来源
**RSS feed 的 enclosure 元素**：feed〔torrentrss.php?linktype=dl〕每个 item 的 `<enclosure url="https://hdsky.me/download.php?id=X&passkey=Y&sign=Z">` 带完整签名 URL〔30/30 条全带〕。feed 的 `<link>` 是详情页链接（details.php?id=X）——**不含 sign**。

### 系统适配〔§59.727 已实施〕
- fetcher 的 `extractDownloadURL` 优先提取 enclosure → `event.DownloadURL`
- 事件链透传：PushedEvent/PushRequest 均带 DownloadURL
- pusher 下载段：`adapter.(URLDownloader)` 断言成功且 URL 非空 → `DownloadTorrentByURL`〔GET+cookie+限流+下载校验共享段〕直下
- 直下失败兜底走模板旧链〔语义不变〕
- 注意：`DownloadMode="signed"` 的详情页正则形态〔`&t=\d+&sign=`〕**不匹配** hdsky〔`&passkey=..&sign=`〕——hdsky 走 enclosure 直链〔零额外详情页往返〕

### 站点访问特性〔同日观察〕
- hdsky 对 datacenter IP 有慢速惩罚机制（12-15s/请求+随机丢弃）——触发条件为高频请求〔RSS+detect+重试洪流〕
- 缓解：站点 fetch_rps 限速（建议 0.03~0.07 = 2-4 req/min）+ 惩罚冷却期停手
