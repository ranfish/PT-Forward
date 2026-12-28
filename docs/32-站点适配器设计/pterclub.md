# 猫 站点适配器设计

## 站点信息

| 项目 | 值 |
|------|-----|
| 站点名称 | 猫 |
| 域名 | pterclub.net |
| 框架 | NexusPHP |
| Cloudflare | 否 |
| 候选制 | 否 |
| MediaInfo | 是（放入简介 descr，使用 `[hide=MediaInfo]` 包裹） |
| IMDb | 是（url 字段） |
| 豆瓣 | 是（douban 字段，独立字段） |
| 匿名发布 | 是（uplver） |
| NFO | 否（无独立字段） |
| PT-Gen | 是（外部工具，结果粘贴到简介） |
| 种子检查脚本 | 是（Greasyfork: pterclub-torrent-checker v1.0.22） |

## 上传表单

**提交地址**: `takeupload.php`（POST multipart/form-data）

**字段后缀**: 无（裸名，如 `source_sel` 而非 `source_sel[4]`）

**极简质量字段**: 全站仅 `type`、`source_sel`、`team_sel` 三个下拉框

| 字段 | name | 类型 | 必填 | 说明 |
|------|------|------|------|------|
| 引用ID | `referid` | text | 否 | 转载引用 |
| 种子文件 | `file` | file | 是 | |
| 标题 | `name` | text | 是 | 0DAY 英文命名规范 |
| 副标题 | `small_descr` | text | 是 | 中文名 + 附加信息 |
| IMDb链接 | `url` | text | 是（非华语区） | |
| 豆瓣链接 | `douban` | text | 是 | 独立字段 |
| 简介 | `descr` | textarea | 是 | BBCode（WYSIBB 编辑器） |
| 类型 | `type` | select | 是 | |
| 质量/来源 | `source_sel` | select | 是 | |
| 地区 | `team_sel` | select | 是 | **字段名为 team_sel 但实际含义是地区** |
| 禁转 | `jinzhuan` | checkbox | 否 | |
| 官方 | `guanfang` | checkbox | 否 | **disabled**（仅管理员） |
| 国语 | `guoyu` | checkbox | 否 | |
| 粤语 | `yueyu` | checkbox | 否 | |
| 中字 | `zhongzi` | checkbox | 否 | |
| 英字 | `ensub` | checkbox | 否 | |
| 应求 | `yingqiu` | checkbox | 否 | |
| DIY原盘 | `diy` | checkbox | 否 | |
| 原创 | `pr` | checkbox | 否 | |
| 自购 | `bim` | checkbox | 否 | |
| MV母盘 | `mp` | checkbox | 否 | |
| 匿名发布 | `uplver` | checkbox | 否 | |
| offer | `offer` | hidden | - | |
| has_allowed_offer | `has_allowed_offer` | hidden | - | |

> **注意**：
> - `team_sel` 字段名为制作组但实际是**地区选择器**（大陆/香港/台湾/欧美/韩国/日本/印度/其它）
> - 标签为独立 checkbox（非 `tags[]` 数组），每个标签有独立 name
> - 无 `medium_sel`、`codec_sel`、`standard_sel`、`audiocodec_sel`，所有技术细节通过标题和简介中的 MediaInfo 表达
> - 含隐藏字段 `offer` 和 `has_allowed_offer`
> - `guanfang`（官方）checkbox 为 disabled，仅管理组可操作

## Tracker URL
`https://tracker.pterclub.net/announce`

## 发布页面字段（2026-04-22 Playwright 实际采集验证）

> 用户已登录，页面标题 `ＰＴ之友俱乐部 :: 发布 PTerClub`，表单共 42 个元素。以下数据已与实际页面逐一验证一致。

| 字段 | name | 必填 | 说明 |
|------|------|------|------|
| 引用ID | `referid` | 否 | 转载引用 |
| 种子文件 | `file` | 是 | |
| 标题 | `name` | 是 | 0DAY 英文命名规范 |
| 副标题 | `small_descr` | 是 | 中文名 + 附加信息 |
| IMDb链接 | `url` | 是（非华语区） | |
| 豆瓣链接 | `douban` | 是 | 独立字段 |
| 简介 | `descr` | 是 | BBCode（WYSIBB编辑器） |
| 类型 | `type` | 是 | |
| 质量/来源 | `source_sel` | 是 | |
| 地区 | `team_sel` | 是 | 字段名为 team_sel 但实际含义是地区 |
| 禁转 | `jinzhuan` | 否 | checkbox |
| 官方 | `guanfang` | 否 | **disabled**（仅管理员） |
| 国语 | `guoyu` | 否 | checkbox |
| 粤语 | `yueyu` | 否 | checkbox |
| 中字 | `zhongzi` | 否 | checkbox |
| 英字 | `ensub` | 否 | checkbox |
| 应求 | `yingqiu` | 否 | checkbox |
| DIY原盘 | `diy` | 否 | checkbox |
| 原创 | `pr` | 否 | checkbox |
| 自购 | `bim` | 否 | checkbox |
| MV母盘 | `mp` | 否 | checkbox |
| 匿名发布 | `uplver` | 否 | |

### 缺失字段

- **无 medium_sel / codec_sel / standard_sel / audiocodec_sel / processing_sel** — 全站仅 3 个下拉框
- **无 NFO 独立字段**
- **无 PT-Gen 独立字段** — 结果粘贴到简介
- **无 MediaInfo 独立字段** — 粘贴到简介用 `[hide=MediaInfo]` 包裹
- **无 BDInfo 独立字段** — 粘贴到简介用 `[hide=BDInfo]` 包裹

## 分类 (type)

| ID | 名称 |
|----|------|
| 401 | 电影 |
| 402 | 纪录片 |
| 403 | 动画 |
| 404 | 电视剧 |
| 405 | 综艺 |
| 406 | 音乐 |
| 407 | 体育 |
| 408 | 电子书 |
| 410 | 软件 |
| 411 | 学习 |
| 412 | 其它 |
| 413 | 音乐短片 (MV) |
| 418 | 舞台演出 |

## 质量字段

### 质量/来源 source_sel（16 个）

| ID | 名称 | 适用 |
|----|------|------|
| 1 | UHD Discs | 4K UHD 蓝光原盘 |
| 2 | BD Discs | 标准蓝光原盘（含 3D） |
| 3 | Remux | Remux |
| 4 | HDTV | HDTV/UHDTV |
| 5 | WEB-DL | WEB-DL |
| 6 | Encode | 编码压制（BluRay Encode/DVDRip/WEBRip/HDTVRip 等） |
| 7 | DVD Discs | DVD 原盘 |
| 8 | FLAC | 音乐 FLAC |
| 9 | WAV | 音乐 WAV |
| 10 | ISO | 音乐 ISO |
| 11 | PDF | 电子书 PDF |
| 12 | PUB | 电子书 EPUB |
| 13 | AZW | 电子书 AZW3 |
| 14 | MOBI | 电子书 MOBI |
| 15 | Other | 其他 |

### 地区 team_sel（8 个）

> **§59.824 migration229 已配（2026-12-28 实测）**：字段名 team_sel 实义地区（文档+实测双证）。桶键：大陆=cn / 香港=hk+mo / 台湾=tw / 欧美=欧美组 43 键 / 韩国/日本/印度 / 其它=兜底（「其它」桶站方语义描述含阿联酋/柬埔寨等=B/C/D 组兜底一致）。词条源：dict 98 键。

| ID | 名称 | 覆盖范围 |
|----|------|---------|
| 1 | 大陆 | 中国大陆 |
| 2 | 香港 | 中国香港 |
| 3 | 台湾 | 中国台湾 |
| 4 | 欧美 | 美国/加拿大/欧洲/澳洲/新西兰等 80+ 国家 |
| 5 | 韩国 | 韩国 |
| 6 | 日本 | 日本 |
| 7 | 印度 | 印度 |
| 8 | 其它 | 阿联酋/约旦/尼日利亚/阿富汗/柬埔寨等 |

### 无编码/分辨率/音频编码下拉框

PterClub 是极简字段设计，所有技术细节通过标题和简介中的 MediaInfo 表达，不需要下拉选择。

### 官组后缀

PTer / PTerWEB / PTerTV / PTerGame / PTerMV

## 标签（11 个 checkbox）

| name | 名称 | 说明 |
|------|------|------|
| `jinzhuan` | 禁转 | 官组资源或发布者自制资源 |
| `guanfang` | 官方 | **disabled**，仅管理组 |
| `guoyu` | 国语 | 含国语音轨 |
| `yueyu` | 粤语 | 含粤语音轨 |
| `zhongzi` | 中字 | 内嵌/内封/外挂中文字幕 |
| `ensub` | 英字 | 内嵌/内封/外挂英文字幕（非必填） |
| `yingqiu` | 应求 | 满足求种 |
| `diy` | DIY原盘 | 仅用于自制原盘 |
| `pr` | 原创 | 上传者原创资源（官组不勾） |
| `bim` | 自购 | 自购正版资源 |
| `mp` | MV母盘 | MV 母盘资源 |

## 标题命名规范

### 通用格式（原盘/REMUX）

```
片名(English) AKA原名 年份 S##E## 剪辑版 比例 HYBRID REPACK PROPER 分辨率 地区 介质 HDR DV Hi10P 视频编码 配音 音频编码 音频通道 音频对象 -制作组
```

### 通用格式（Encode/WEB-DL/HDTV）

```
片名 AKA原名 年份 S##E## 剪辑版 比例 HYBRID REPACK PROPER 分辨率 介质 HDR DV Hi10P 音频编码 音频通道 音频对象 视频编码 -制作组
```

### 各类型示例

**电影**:
```
Flying Colors 2015 1080p BluRay x265 10bit DTS 5.1-PTer
```

**电视剧**:
```
The Learning Curve Of A Warlord 2018 S01E01-E25 1080p WEB-DL H264 AAC 2Audios-PTer
```

**综艺**:
```
BTV New Year's Concert 20181231 1080p WEB-DL H264 AAC-PTerWEB
```

**MV**:
```
Fang Wu & Kevin Hsieh - Precious 2017 2160p WEB-DL VP9 Opus-PTerMV
```

**音乐**:
```
JJ Lin - Lost N Found 2011 - FLAC 16bit 44.1kHz - PTerMUSIC
```

**体育**:
```
ESPN NBA Playoffs 2020-2021 R1G1 20210524 LAL VS PHX 720p WEB-DL 60fps H264 AAC-PTer
```

**DVD原盘**:
```
The Dream of the Red Chamber 1962 NTSC DVD9
```

### 命名规则要点

1. **仅英文**：主标题只使用英文（音乐/电子书除外）
2. **空格分隔**：各部分用空格分隔，不用点号
3. **大小写敏感**：1080p（非 1080P）、HEVC（非 hevc）、x264（非 X264）、H265（非 h265）
4. **编码区分**：
   - 原盘/REMUX → AVC/HEVC/MPEG-2/VC-1
   - WEB-DL/HDTV → H264/H265/x264/x265/VP9/AV1
   - Encode → x264/x265/VP9/AV1/Xvid/DivX
   - MV → 使用 AVC/HEVC（例外）
5. **x264 vs H264 判断**：查 MediaInfo "Writing library" 字段含 "x264" 则用 x264，否则 H264
6. **禁止使用**：BDMV/BDISO/BDBOX/DVDISO → 替换为 Blu-ray/BluRay/DVD
7. **BDRip 必须改为 BluRay**（动漫常见错误）

### 分辨率标准

| 标识 | 最大尺寸 |
|------|---------|
| 2160p (4K) | 4096×2160 |
| 1440p (2K) | 2560×1440 |
| 1080p | 1920×1080 |
| 720p | 1280×720 |
| 576p | 1024×576 |
| 480p | 854×480 |

### HDR 标识

HDR10, HDR10+, DV, DV HDR10, DV HDR10+, HLG, PQ10, HDR Vivid

### 音频编码参考

**无损**: TrueHD, DTS:X, DTS-HD MA, LPCM(PCM), FLAC
**有损**: DTS-HD HR, AAC, AC3/DD, E-AC3/DD+/DDP, DTS, MP3, MP2, Opus, WMA

多音轨时选**最主要**的音轨（Default:Yes / 原始语言 / 最多声道 / 最佳编码 / 无损优先）

## 质量判定规则（来源：种子检查脚本逆向分析）

### 从标题和 MediaInfo 判定质量

| 条件 | 判定质量 |
|------|---------|
| 标题含 REMUX | Remux |
| 来源=Blu-ray + 编码=x264/x265/AV1 | Encode |
| 来源=Blu-ray + 制作组∈{FRDS,beAst,WScode,Dream,WiKi,CMCT,ANK-Raws,TLF,HDH,HDS} | Encode |
| 来源=WEB-DL + 制作组=FRDS | Encode |
| 来源=WEB-DL | WEB-DL |
| 来源=WEBRip | Encode |
| 来源=HDTVRip | Encode |
| 来源=HDTV | HDTV |
| 来源=DVDRip 或 编码=XviD/DivX | Encode |
| 来源=DVD + 文件含 .VOB/.ISO | DVD |
| MiniBD 标记 | Encode |

### 分类判定（按顺序，首次匹配）

| 优先级 | 分类 | 条件 |
|--------|------|------|
| 1 | 纪录片 | 简介类型含"纪录片" |
| 2 | 舞台演出 | 副标题含"演唱会" |
| 3 | 动画 | 简介类型含"动画" |
| 4 | 综艺 | 简介类型含"综艺/真人秀/脱口秀" |
| 5 | 电视剧 | 有集数 或 副标题含"短剧" |
| 6 | 电影 | 默认 |

### 地区判定（从简介"制片/产地/国家/地区"字段）

| 选择 | 匹配的简介文本 |
|------|--------------|
| 大陆 | 大陆, 中国, China |
| 香港 | 香港, Hong Kong |
| 台湾 | 台湾, Taiwan |
| 日本 | 日本, Japan |
| 韩国 | 韩国, Korean |
| 印度 | 印度, India |
| 欧美 | US/United States + 80+ 西方国家名 |
| 其它 | 阿联酋/约旦/尼日利亚等 ~20 国 |

### 音频语言检测（从 MediaInfo）

| MediaInfo 检测 | 判定 |
|---------------|------|
| Audio Title 含 "国语/普通话/国配/台配/Mandarin" | 国语 = true |
| Audio Title 含 "粤语/粵語/粤配/Cantonese" | 粤语 = true |
| Audio Language = Chinese/Mandarin | 国语 = true |
| Audio Language = Cantonese | 粤语 = true |

### 字幕检测（从 MediaInfo）

| MediaInfo 检测 | 判定 |
|---------------|------|
| Text Language 含 Chinese/Mandarin | 中字 = true |
| Text Title 含 "cht&eng/中英/chs&eng" | 中字 + 英字 = true |
| Text Language 含 English | 英字 = true |
| Text Title 含 "简繁/双语" | 中字 = true |

## DUPE 规则

| 场景 | DUPE? | 允许? |
|------|-------|-------|
| 同组 + 同分辨率 | 是 | 否 |
| 同组 + 同分辨率 + 增删字幕/NFO 改hash | 是 | 否 |
| 不同组 + 同分辨率 | 否 | 允许共存 |
| 同组 + 不同分辨率 | 否 | 允许共存 |
| 同组 + 同分辨率 + 不同编码 | 否 | 允许共存 |
| 不同区原盘（不同音轨/字幕） | 否 | 允许共存 |
| 充分保种完结 Web-DL + 同分辨率/编码/同源 | 是 | 否（Helper 裁量） |
| 同组 Repack 修复确认错误 | 旧版=DUPE | 新版替换旧版 |

### 死种重发条件（必须同时满足）

- 连续断种 ≥ 45 天
- 已发布 ≥ 6 个月

## 禁止内容

- SD 拉升视频（AI Upscale 需声明）
- CAM/TC/TS/SCR/DVDSCR/R5
- RMVB/RM/FLV
- 无正确 CUE 的整盘音频
- 9KG/色情/成人内容
- 损坏文件/垃圾文件
- 密码保护的压缩包
- 带论坛水印的宣传视频
- FGT/RARBG/Mp4Ba 等黑名单组
- 国家版权局重点保护预警名单作品

## 禁止图床

imgur.com, loli.net, ibb.co, ax1x.com, picgd.com, p.sda1.dev, gifyu.com, i.duan.red, z4a.net, helloimg.com, chdbits.co, ubitspho.top, ik.jcwsr.top, stonestudio2015.com, img.m-team.cc, cmct.xyz

## 推荐图床

1. s3.pterclub.net（站内图床）
2. pixhost.to
3. imgbox.com

## 简介要求

### 影视类（必须）

1. **海报** — 高清无水印
2. **简介** — 使用 PT-Gen 获取
3. **技术信息** — 原盘用 BDInfo，其他用 MediaInfo
4. **截图** — 强烈推荐

顺序：海报 → 简介 → MediaInfo/BDInfo → 截图

### 音乐类（必须）

1. 海报/封面
2. 简介（含曲目列表）
3. Log 或 频谱（至少一个，Log 优先）
4. 来源信息

### 体育类

- 技术信息必须
- 截图至少 3 张（不能含比赛结果）
- 海报/简介非必须

### BBCode 工具

WYSIBB 编辑器支持: `bold, underline, justifycenter, table, fontcolor, fontsize, fontfamily, img, video, link, code, hide, quote, hidemediainfo, hidebdinfo, comparison`

## 种子检查脚本逆向分析摘要

PterClub 使用 Greasyfork 脚本 "pterclub-torrent-checker" v1.0.22 进行种子质量检查。该脚本在 `details.php` 页面运行，执行以下检查：

### 检查项目（23 项通过条件）

1. 标题含来源（source）
2. 标题含视频编码（非 DVD）
3. 标题含分辨率（非 DVD）
4. 标题无 BDRip/BDMV/非 ASCII 字符
5. 标题无多余点号
6. 标题无连续空格
7. 标题片名不为空
8. 电影类标题含年份
9. 有 MediaInfo 或 BDInfo
10. 标题分辨率与 MI 一致
11. 标题视频编码与 MI 一致
12. 标题音频编码与 MI 一致
13. 标题音频通道与 MI 一致
14. 分类选择正确
15. 质量选择正确
16. 地区选择正确
17. 语言标签正确（国语/粤语）
18. 字幕标签正确（中字/英字）
19. DIY 标签正确
20. IMDb 链接非空且一致
21. 豆瓣链接非空且一致
22. 无黑名单图床
23. 无多余文件

### 制作组白名单（免部分文件检查）

FRDS, CMCT, EPiC, WiKi, TTG, QHstudIo, DBTV, CHD, HDH, PbK, MTeam, HDChina, Dream, TLF, BMDru, PuTao, GodDramas, OPS

### 编码组（Blu-ray 来源强制判为 Encode）

FRDS, beAst, WScode, Dream, WiKi, CMCT, ANK-Raws, TLF, HDH, HDS

### 合作组（标记提示）

AdBlue, AREY, BdC, BMDru, CatEDU, c0kE, Dave, doraemon, iFT, JKCT, KMX, Lislander, MZABI, nLiBRA, RO, Telesto, XPcl, ZTR, GodDramas

## 转载发布自动填写优化方案

### 1. 标题 (name) 自动构造

```
输入: 源站标题 + MediaInfo
输出: 0DAY 英文标题

规则:
1. 提取英文片名（去除中文）
2. 提取年份
3. 提取/从 MI 获取: 分辨率、来源、编码、音频
4. 判定编码名:
   - 原盘/REMUX → AVC/HEVC/MPEG-2/VC-1
   - WEB-DL/HDTV → H264/x264/H265/x265（查 MI Writing library 判 x/H）
   - Encode → x264/x265/AV1/Xvid
5. 格式:
   电影: {EnglishName} {Year} {Resolution} {Source} {VideoCodec} {AudioCodec} {AudioCh}-{Group}
   电视: {EnglishName} {Year} S{SS}E{EE}-E{EE} {Resolution} {Source} {VideoCodec} {AudioCodec} {AudioCh}-{Group}
   综艺: {Station} {EnglishName} {YYYYMMDD} {Resolution} {Source} {VideoCodec} {AudioCodec}-{Group}
   音乐: {ArtistEN} - {AlbumEN} {Year} - {Format} {BitDepth}bit {SampleRate}kHz -{Group}
6. 注意:
   - 空格分隔，不用点号
   - BDRip → BluRay
   - BDMV/BDISO → BluRay
   - DVDISO → DVD
```

### 2. 副标题 (small_descr) 自动构造

```
格式: {中文名} {季/集信息} {音轨信息} {字幕信息}
示例: 垫底辣妹 | 导演:土井裕泰 主演:有村架纯 [日语] [简繁英字+章节]
注意: 不使用全角标点
```

### 3. IMDb/豆瓣链接自动填写

```
IMDb: 从源站提取 → url 字段
豆瓣: 从源站提取 → douban 字段（独立字段！）
检查脚本会验证: 表格链接 == 简介中的链接
```

### 4. 简介 (descr) 自动构造

```
模板（影视类）:
[img]{海报URL}[/img]

[b]◎简　　介[/b]
{剧情简介}

[b]◎影片信息[/b]
{PT-Gen 生成的内容}

[hide=MediaInfo]{MediaInfo文本}[/hide]

[img]{截图1}[/img]
[img]{截图2}[/img]
[img]{截图3}[/img]

注意:
- 图床必须使用推荐图床，禁用黑名单图床
- MediaInfo 用 [hide=MediaInfo] 包裹
- BDInfo 用 [hide=BDInfo] 包裹
- 至少一个 IMDb 或豆瓣链接
```

### 5. 分类 (type) 自动选择

```
判定逻辑（按优先级）:
1. 简介类型含"纪录片" → 402(纪录片)
2. 副标题含"演唱会" → 418(舞台演出)
3. 简介类型含"动画" → 403(动画)
4. 简介类型含"综艺/真人秀/脱口秀" → 405(综艺)
5. 有集数 或 副标题含"短剧" → 404(电视剧)
6. 默认 → 401(电影)
```

### 6. 质量 (source_sel) 自动选择

```
从标题+MI 判定:
- UHD 原盘(BDMV+2160p+HEVC) → 1(UHD Discs)
- BD 原盘(BDMV+1080p+AVC) → 2(BD Discs)
- REMUX → 3(Remux)
- HDTV → 4(HDTV)
- WEB-DL → 5(WEB-DL)
- Encode(BluRay x264/x265/WEBRip/DVDRip) → 6(Encode)
- DVD 原盘(VOB/ISO) → 7(DVD Discs)
- 音乐 FLAC → 8(FLAC)
- 音乐 WAV → 9(WAV)
- 电子书 PDF → 11(PDF)
- 电子书 EPUB → 12(PUB)
- 电子书 AZW3 → 13(AZW)
- 电子书 MOBI → 14(MOBI)
```

### 7. 地区 (team_sel) 自动选择

```
从简介"制片/产地/国家/地区"字段匹配:
- 大陆/中国/China → 1(大陆)
- 香港/Hong Kong → 2(香港)
- 台湾/Taiwan → 3(台湾)
- 美国/US/Europe/Australia/... → 4(欧美) [80+国家]
- 韩国/Korean → 5(韩国)
- 日本/Japan → 6(日本)
- 印度/India → 7(印度)
- 其他 → 8(其它)
注意: 按制片地区选择，不按语言
```

### 8. 标签自动选择

```
从 MediaInfo 智能检测:
IF MI Audio 有 Chinese/Mandarin → 勾选 guoyu(国语)
IF MI Audio 有 Cantonese → 勾选 yueyu(粤语)
IF MI Text 有 Chinese → 勾选 zhongzi(中字)
IF MI Text 有 English → 可选勾选 ensub(英字)（非必须）
IF 原盘 DIY → 勾选 diy(DIY原盘)
转载时:
- 不勾选 jinzhuan(禁转) — 非原创
- 不勾选 pr(原创) — 转载
- 不勾选 bim(自购) — 非自购

地区+标签交叉验证:
- 香港地区 + 无国语/粤语标签 → WARNING
- 大陆/台湾地区 + 无国语标签 → WARNING
```

---

## 审核脚本完整逆向分析

### 脚本信息

| 项目 | 内容 |
|------|------|
| 名称 | PTerClub Torrent Checker |
| 来源 | Greasyfork #522428 |
| 版本 | 1.0.22 |
| 作者 | PTerClub-Helpers |
| 大小 | 2245 行 / 141KB |
| 运行页面 | `details.php?id=*`（详情页，支持 pterclub.com/net） |
| 权限 | GM_xmlhttpRequest / GM_setValue / GM_getValue |
| 外部连接 | greasyfork.org（版本检查） |

> **注意**：这是目前分析过的**最大审核脚本**（141KB），也是架构最独特的 — 使用结构化 TORRENT_INFO 对象存储所有解析数据，而非其他站的简单变量对比。

### 架构设计（与其他站完全不同）

```
TORRENT_INFO = {
    titleinfo:  { /* 从标题解析的所有字段 */ },
    tableinfo:  { /* 从页面表格提取的所有字段 */ },
    descrinfo:  { /* 从简介提取的所有字段 */ },
    mediainfo:  { /* 从 MediaInfo 解析的所有字段 */ },
    bdinfo:     { /* 从 BDInfo 解析的所有字段 */ },
    results:    { /* 综合判断后的最终结果 */ }
}
```

**核心差异**：不使用常量映射表（cat_constant/type_constant 等），而是通过 MediaInfo/BDInfo 深度解析 + 标题正则提取 + 简介豆瓣信息 三方交叉验证来确定质量/分类/地区。

### 白名单制作组

```
FRDS, CMCT, EPiC, WiKi, TTG, QHstudIo, DBTV, CHD, HDH, PbK, MTeam,
HDChina, Dream, TLF, BMDru, PuTao, GodDramas, OPS
```

### 禁止图床（15+ 个）

```
imgur.com, loli.net, ibb.co, ax1x.com, picgd.com, p.sda1.dev,
gifyu.com, i.duan.red, z4a.net, helloimg.com, chdbits.co,
ubitspho.top, ik.jcwsr.top, stonestudio2015.com, img.m-team.cc, cmct.xyz
```

> **gifyu 限制**：首图禁止使用 gifyu 图床（其他位置可以）。

### 标题解析算法（最复杂）

```
1. 获取 h1#top 文本，分离主标题和免费信息
2. 台标检测：CCTV-4K/8K, CHC, CWJDTV, Jade(粤语标签时)
3. REMUX 检测
4. 媒介(Source)检测（优先级）：
   Blu-ray → WEBRip → WEB-DL/WEB → HDTVRip → U?HDTV → DVDRip
   → DVD+PAL/NTSC → DVD+Remux
5. 视频编码检测：HEVC/AVC/x264/x265/H.264/H.265/Xvid/VC-1/MPEG-2/AV1/VP9/AVS2/AVS3/AVS+
6. 分辨率检测：480p-4320p → 8K→4K → 480i/576i/1080i
7. 音频对象检测：Atmos/DDPA
8. 标题拆分（以 Source 为界）：
   title[0] = 片名+年份+季数+集数+日期
   title[1] = 制作组+音频编码+音频通道+HDR+HQ+FPS
9. 音频编码检测（从 title[1]）：DTS-HD MA/HR/DDP/LPCM/DTS:X/MP2/EAC3/FLAC/TrueHD/AAC/OPUS → DTS/DD/PCM/AC3
10. 音频通道检测：X.Y 格式
11. 制作组检测：从 title[1] 以 - 分隔取最后段，特殊处理 ￡FRDS
12. 日期/季数/集数/片名/年份 逐步提取
13. 后置媒介检测：片名中含 WEB → WEB-DL
14. FPS/HDR(HDR10+/HDR Vivid/HDR10/HLG)/DV/10bit/MiniBD/3D 检测
```

### 质量判定算法（核心逻辑）

```
BDInfo 存在时：
  MiniBD → Encode
  BDInfo 2160p → UHD (Blu-ray)
  BDInfo 1080p → BD (Blu-ray)

MediaInfo 存在时（多级判断）：
  Remux → REMUX
  Blu-ray + x264/x265/AV1 → Encode
  Blu-ray + 白名单组(FRDS/beAst/WScode/Dream/WiKi/CMCT/...) → Encode
  WEB-DL + FRDS → Encode
  WEB-DL → WEB-DL
  WEBRip → Encode
  HDTVRip → Encode
  HDTV → HDTV
  DVDRip / Xvid/DivX → Encode
  DVD + VOB/ISO → DVD
```

> **关键差异**：猫站通过制作组白名单判断 Encode，而非简单依赖编码关键词。FRDS 等组即使标题写 Blu-ray 也判定为 Encode。

### 分类判定算法（从简介豆瓣信息）

```
1. 简介"类型"含"纪录片" → 纪录片
2. 副标题含"演唱会" → 舞台演出
3. 简介"类型"含"动画" → 动画
4. 简介"类型"含"综艺/真人秀/脱口秀" → 综艺
5. 简介有集数 / 副标题含"短剧" / 有分集 → 电视剧
6. 其他 → 电影
```

### 地区判定算法（从简介产地 vs 页面选择交叉验证）

```
从简介"制片/产地/国家/地区"字段提取产地，与页面"地区"下拉选择交叉验证：
- 大陆 ← 中国/中国大陆/China
- 香港 ← 香港/Hong Kong
- 台湾 ← 台湾/Taiwan
- 欧美 ← 60+欧美国家名
- 日本 ← 日本/Japan
- 韩国 ← 韩国/Korean
- 印度 ← 印度/India
- 其它 ← 阿联酋/约旦/泰国/苏联/南非/埃及/马来西亚/新加坡等
```

### MediaInfo 深度解析

#### 视频解析
```
Format → AVC/HEVC/AV1/VP9/VC-1/MPEG-2/AVS2/AVS3/CAVS
HDR Format → DV/HDR10+/HDR Vivid/HDR10/HLG
Transfer characteristics → PQ=HDR10, HLG
Bit rate → kbps 转换
Frame rate → 24/25/30/60/120 FPS
Width/Height → 像素级分辨率
Bit depth → 8/10 bit
Scan type → Interlaced/MBAFF → i 后缀
Writing library → x264/x265/XviD/DivX
Standard → NTSC/PAL
```

#### 分辨率推断（从宽高差值）
```
width - height > (4096-1248) → 4320p
width - height > (1920-672) 或 height==2160 → 2160p
width - height > (1280-480) 或 height==1080 → 1080p
width - height > (1024-520) 或 width∈(1260,1280] 或 height==720 → 720p
height ∈ (480,576] → 576p
height ∈ (350,480] → 480p
+ 扫描类型 → p/i 后缀
```

#### 音频解析（完整流解析，支持多音轨）
```
MLP FBA 16-ch → TrueHD Atmos
DTS XLL X → DTS:X 7.1
MLP FBA → TrueHD
DTS XLL/ES XLL → DTS-HD MA
DTS XBR → DTS-HD HR
DTS LBR → DTSE
E-AC-3 JOC → DDP Atmos
E-AC-3 → DDP
AC-3 → DD
PCM → LPCM
AV3A → AV3A
Opus → Opus
FLAC → FLAC
AAC → AAC
DTS → DTS
MPEG Audio + Layer 2/3 → MP2/MP3

Channel layout → 逐步计数 (L/R/C/LFE/Ls/Rs/Lb/Rb/Cb/Lss/Rss) → X.Y
音轨语言 Title/Language → 国语/粤语/Chinese/Cantonese/Mandarin
```

#### 字幕解析
```
Text Language Chinese/Mandarin → 中字
Text Language English → 英字
Title 含 cht&eng/中英/chs&eng/简*双语/繁*双语 → 中字+英字
```

### BDInfo 深度解析

```
Video 行 → AVC/HEVC/VC-1/MPEG-2 + kbps + resolution + HDR/HDR10+
DV 行 → Dolby Vision + kbps
Subtitle 行 → Chinese/Mandarin/English
Audio 行 → TrueHD Atmos/DTS-HD MA/DTS-HD HR/DTS/DDP/DD/LPCM
DIY 检测 → 副标题含 "DIY"
```

### 简介信息提取

```
片名/名字 → moviename
译名/又名/别名 → moviename（追加）
IMDb 链接 → imdburl
豆瓣链接 → doubanurl
制片/产地/国家/地区 → area（<30字符）
语言 → lang
集数 → chapters（纯数字）
类型/类别 → categorys（所有类别）
首映/上映日期/年代/年份 → publishdate（提取4位年份）
```

### 校验规则 — 共 40+ 项

#### 标题完整性校验

| # | 规则 | 检测方式 | 错误等级 |
|---|------|---------|---------|
| 1 | 主标题缺少来源 | `titleinfo.source == ''` | 错误 |
| 2 | 主标题缺少视频编码 | `titleinfo.vcodec == ''`（DVD 豁免） | 错误 |
| 3 | 主标题缺少分辨率 | `titleinfo.resolution == ''`（DVD 豁免） | 错误 |
| 4 | 首图是 gifyu 图床 | 首图 URL 匹配 | 错误 |

#### 类型/质量/地区校验（"必有"系列）

| # | 规则 | 检测方式 | 错误等级 |
|---|------|---------|---------|
| 5 | 必有 1：类型选择错误 | 豆瓣推断 vs 页面选择 | 错误 |
| 6 | 必有 2：质量选择错误 | MI/BDInfo 推断 vs 页面选择 | 错误 |
| 7 | 必有 3：地区不一致 | 简介产地 vs 页面选择 | 错误 |

#### 标题命名规范校验

| # | 规则 | 检测方式 | 错误等级 |
|---|------|---------|---------|
| 8 | 标题含 BDRip/BDMV/中文 | 正则匹配（排除制作组） | 错误 |
| 9 | 标题含多余点号 | `.` in 残余标题 | 错误 |
| 10 | 音频通道错误 | 2.05.1 | 错误 |
| 11 | 音频对象错误 | TrueHD 非 7.1 + Atmos | 错误 |
| 12 | 制作组含空格 | 疑似含扩展名 | 错误 |
| 13 | 标题含多余括号 | `(.*?)` | 错误 |
| 14 | 主标题含连续空格 | `\s{2,}` | 错误 |
| 15 | 片名与简介不匹配 | 简介片名 vs 标题片名 | 错误 |
| 16 | 标题缺少年份（电影） | 电影 + `!year` | 错误 |
| 17 | 年份/季数/日期至少缺一个 | 全空 | 错误 |
| 18 | 季数不一致 | 标题 vs 副标题 | 错误 |
| 19 | 集数不一致 | 标题 vs 副标题 | 错误 |

#### MI/BDInfo 交叉验证

| # | 规则 | 检测方式 | 错误等级 |
|---|------|---------|---------|
| 20 | 分辨率不一致 | 标题 vs MI/BDInfo | 错误 |
| 21 | 视频编码不一致 | 标题 vs MI/BDInfo | 错误 |
| 22 | 音频编码不一致 | 标题 vs MI/BDInfo | 错误 |
| 23 | 音频通道不一致 | 标题 vs MI/BDInfo | 错误 |
| 24 | HDR 不一致 | 标题 vs MI | 错误 |
| 25 | DV 信息缺失 | 标题有 DV 但 MI 无 | 错误 |
| 26 | 10bit 不一致 | 标题 vs MI | 错误 |
| 27 | FPS 不一致 | 标题 vs MI | 错误 |
| 28 | DVD 制式不一致 | 标题 vs MI Standard | 错误 |
| 29 | 媒介与质量不匹配 | Source vs Quality 交叉验证 | 错误 |
| 30 | 缺少 MediaInfo/BDInfo | 两者+infosp 全空 | 错误 |
| 31 | Info 中含有图片 | img 标签检测 | 错误 |

#### 标签交叉验证

| # | 规则 | 检测方式 | 错误等级 |
|---|------|---------|---------|
| 32 | 粤语标签错误 | MI 粤语 vs 标签 | 错误 |
| 33 | 缺少粤语标签 | MI 有粤语但无标签 | 错误 |
| 34 | 港产片缺国语/粤语标签 | 地区=香港 | 错误 |
| 35 | 国语标签错误 | MI 国语 vs 标签 | 错误 |
| 36 | 缺少国语标签 | MI 有国语或地区=大陆/台湾 | 错误 |
| 37 | 缺少语言标签 | 地区=大陆/港/台但无国语/粤语 | 错误 |
| 38 | 中字标签缺失/错误 | MI 字幕 vs 标签（区分原盘/非原盘） | 错误 |
| 39 | 英字标签检查 | MI 英字 vs 标签 | 警告 |
| 40 | DIY 标签缺失/错误 | BDInfo DIY vs 标签 | 错误 |

#### 链接与内容校验

| # | 规则 | 检测方式 | 错误等级 |
|---|------|---------|---------|
| 41 | IMDb 链接为空（非华语） | 非大陆/港/台地区 | 错误 |
| 42 | IMDb 链接不一致 | 页面 vs 简介 | 错误 |
| 43 | 豆瓣链接为空 | 页面为空 | 错误 |
| 44 | 豆瓣链接不一致 | 页面 vs 简介 | 错误 |

#### 文件与重复校验

| # | 规则 | 检测方式 | 错误等级 |
|---|------|---------|---------|
| 45 | 错误文件数量 | 文件数 vs 集数（非原盘/非GodDramas） | 错误 |
| 46 | 包含多余文件 | 原盘:非clpi/mpls/m2ts/pad; DVD:非vob/iso/ifo/bup; 其他:非mkv/mp4等 | 错误 |
| 47 | 重复种子 | 相关资源表:大小+制作组+3D格式 | 错误 |
| 48 | BDInfo 码率为 0 | BDInfo video bitrates | 错误 |
| 49 | REPACK 种子 | 标题含 REPACK | 提示 |
| 50 | 黑名单图床 | 简介图片 URL 匹配 | 错误 |

### 合作组提示

```
AdBlue, AREY, BdC, BMDru, CatEDU, c0kE, Dave, doraemon, iFT, JKCT,
KMX, Lislander, MZABI, nLiBRA, RO, Telesto, XPcl, ZTR, GodDramas
```

> 这些组发布时脚本会显示"合作组"提示，但不一定报错。

### 单集豁免

```
副标题含"第X集/话/期"（非范围）→ error.push("不审核单集") → 脚本直接 return
```

### CatEDU 豁免规则（脚本第 1649/2113/2187 行）

CatEDU 组在以下检查中享有豁免：

| 检查项 | 豁免内容 |
|--------|---------|
| 分类选择错误 | 不报错（第 1649 行） |
| DUPE 检测 | 排除大小+3D 格式的重复判定（第 2187 行） |

> GodDramas 豁免豆瓣链接为空不报错（第 2113 行），CatEDU 无此豁免。

### 台标分离逻辑（脚本第 946-954 行）

标题中的**电视台标**会被单独提取并前置，不参与后续技术参数解析：

| 台标模式 | 匹配条件 |
|---------|---------|
| `CCTV-4K` / `CCTV8K` / `CCTV-8K` | 正则 `^(CCTV-?[48]K\|CHC\|CWJDTV)` |
| `CHC` | 同上 |
| `CWJDTV` | 同上 |
| `Jade` | 仅当页面标签勾选了粤语（`hasTagCantonese == true`）时匹配 |

> **对 PT-Forward 的影响**：体育/综艺类标题生成时，如果源标题包含上述台标，需将其前置到标题最前方，与片名分离。标题解析引擎（§31.10.18）当前没有台标处理步骤，需在 Step 0 格式检测后增加台标分离。

### AV1 特殊质量判定（脚本第 1309-1317 行）

AV1 编码在以下条件下会额外判定质量：

| 条件 | 判定 |
|------|------|
| AV1 + 来源=Blu-ray 且无其他质量判定 | Encode |
| AV1 + 来源=WEBRip 且无其他质量判定 | Encode |
| AV1 + 来源=WEB-DL 且无其他质量判定 | WEB-DL |

### 分辨率推断 — 差值法（脚本第 1400-1433 行）

脚本**不用像素高度直接匹配**，而用 `width - height` 差值范围推断分辨率：

| 条件 | 分辨率 |
|------|--------|
| `width - height > 2848`（即 4096-1248） | 4320p |
| `width - height > 1248`（即 1920-672）或 `height == 2160` | 2160p |
| `width - height > 800`（即 1280-480）或 `height == 1080` | 1080p |
| `width - height > 504`（即 1024-520）或 `width∈(1260,1280]` 或 `height == 720` | 720p |
| `height ∈ (480, 576]` | 576p |
| `height ∈ (350, 480]` | 480p |

**p/i 后缀判定**：
- 有 MediaInfo 时：Scan type 含 Interlaced/MBAFF/隔行扫描 → `i`，否则 `p`
- 无 MediaInfo 时：**HDTV 且非 2160 → 默认 `i`**（隔行），否则 `p`

> **与 §31 决策 #43 的差异**：决策 #43 使用"相邻标准宽度的算术平均值"作为中位点。猫站脚本使用固定差值阈值。两者逻辑相似但具体数值不同，PT-Forward 标题解析引擎应在通用层用中位点法，Publisher 层按猫站阈值做站内验证。
>
> **兼容性确认（决策 #82）**：已明确两层分离方案——通用层（§20.5）统一使用中位点最近匹配法，猫站 Publisher 层覆盖为差值法阈值。两层不互相干扰，无兼容性问题。

### HDTV 隔行扫描默认规则（脚本第 1428-1429 行）

```
if (source == 'HDTV' && resolution != '2160') → 加 'i' 后缀
```

**HDTV 非 4K 资源默认判定为隔行扫描**，即使 MI 没有明确的 Scan type 信息。这是一个隐含规则——猫站认为 HDTV 资源（非 UHDTV）通常是 1080i 隔行。

> **对 PT-Forward 的影响**：猫站 Publisher 在生成标题时，如果来源=HDTV 且分辨率非 2160p，应强制使用 `i` 后缀（如 `1080i`），不依赖 MI Scan type。

### FPS 归一化映射（脚本第 571-583 行）

MediaInfo 返回的精确帧率需归一化为整数档位：

| MediaInfo 帧率 | 归一化 |
|---------------|--------|
| 23.976 | 24FPS |
| 24.975 | 25FPS |
| 29.970 | 30FPS |
| 59.x | 60FPS |
| 119.x | 120FPS |
| 其他 | 保留原始数值（去 `.000`） |

> **对 PT-Forward 的影响**：体育类标题常含 FPS（如 `60fps`），猫站要求归一化。标题解析引擎 Step 12 提取 FPS 后，Publisher 层需按此表归一化。

### 副标题季数提取 + 默认 S01（脚本第 1464-1516 行）

脚本从**副标题**的"第X季"提取季数，支持中文数字 1-25：

```
正则: 第?\s?0?(1|一)\s?季 → S01
      第?\s?0?(2|二)\s?季 → S02
      ...
      第?\s?0?(25|二十五)\s?季 → S25
```

**关键规则**：如果副标题**没有匹配到任何季数**，默认为 **S01**。

> **对 PT-Forward 的影响**：季数判断不能仅依赖标题中的 `S01` 标记，还需检查副标题的"第X季"。如果标题有 `S01` 但副标题明确写了"第二季"，以副标题为准（S02）。如果两者都没有季数信息且是剧集类，默认 S01。

### 文件扩展名白名单（脚本第 1519-1577 行）

| 质量类型 | 允许的扩展名 | 特殊豁免 |
|---------|-------------|---------|
| BD/UHD 原盘 | `.clpi` `.mpls` `.m2ts`（仅 BDMV 目录内） | 动画/MiniBD 跳过检查 |
| DVD | `.vob` `.iso` `.ifo` `.bup` | — |
| 其他 | `.mkv` `.mp4` `.vob` `.m2ts` `.ts` `.avi` `.mov` `.nfo` `.md5` | 动画/MiniBD 跳过检查 |
| 白名单组额外 | `.jpg` `.png` `.txt` `.ass` | 白名单组：FRDS, CMCT, EPiC, WiKi, TTG 等 18 组 |

**禁止的文件**：
- 原盘内禁止 `.pad` 文件
- 原盘 BDMV 目录外禁止非标准文件
- 白名单组的 `.jpg/.png/.txt/.ass` 不报错，其他组报错

> 文件数量须与集数匹配（非原盘/非动画/非 GodDramas 组）。

### 竖屏视频处理（脚本第 1372-1375 行）

```
if (width < height) {
    minusresult = 0 - minusresult;  // 翻转差值
    // 竖屏短剧：宽小于高
}
```

当视频宽 < 高时（竖屏短剧），差值翻转为负值再取绝对值，确保分辨率推断正确。

> **对 PT-Forward 的影响**：标题解析引擎的分辨率推断（§31.10.18 Step 6 + §31 决策 #43）需处理竖屏情况——先确保 width >= height 再做差值计算。

### REPACK 提示级别（脚本第 2213-2217 行）

REPACK 在猫站是**提示级别**（不视为错误）：

```
if (标题含 REPACK) → 提示 "REPACK / FIX / 有更好的版本"
```

> 转载时检测到 REPACK 应正常发布，不跳过。

### 外挂字幕国旗检测（脚本第 320-330 行）

猫站通过字幕行的**国旗图片**检测外挂字幕，这是猫站特有的页面结构：

| 图片 src | 检测结果 |
|---------|---------|
| `pic/flag/hongkong.gif` / `pic/flag/china.gif` | 外挂中字 |
| `pic/flag/uk.gif` | 外挂英字 |
| 无图片 + 文本不含"该种子暂无字幕" | 无外挂字幕 |

> **对 PT-Forward 的影响**：转载发布时 PT-Forward 不需要处理国旗图片，但需要知道：猫站的外挂中字标签可能由页面自动检测，非手动勾选。转载时如果 MI 检测到中文字幕，勾选 `zhongzi` 即可。

## 转载发布自动填写优化方案

### 标题自动处理

```
1. 确保标题无中文、无 BDRip/BDMV、无全角字符
2. 确保标题以空格分隔（非点号）
3. 确保包含来源(Blu-ray/WEB-DL/HDTV等)
4. 确保包含视频编码（DVD 豁免）
5. 确保包含分辨率（DVD 豁免）
6. 电影标题必须包含年份
7. 剧集标题必须包含季数（S01）或日期
8. REMUX 必须大写
9. Atmos 须配合 7.1
10. 4K→2160p, 8K→4320p
11. 移除多余括号、连续空格、多余点号
12. 制作组后缀不含空格
13. 台标前置：CCTV-4K/8K/CHC/CWJDTV/Jade(粤语)
14. 检测 REPACK 标记
```

### 副标题自动处理

```
1. 禁止为空（必填）
2. 副标题含集数范围 → 须在标题体现
3. 副标题含"演唱会" → 分类为舞台演出
4. 副标题含"短剧" → 分类为电视剧
5. 季数从副标题"第X季"提取（支持中文数字 1-25）
6. 优先从 PT-Gen/豆瓣获取中文名
```

### 质量字段自动选择

```
通过 MI/BDInfo 深度解析确定（非简单标题匹配）：
1. 质量(zhiliang)：
   UHD(BDInfo 2160p) → BD(BDInfo 1080p) → Encode(MiniBD/Blu-ray+x264/x265)
   → Encode(Blu-ray+白名单组) → Encode(WEB-DL+FRDS) → WEB-DL
   → Encode(WEBRip) → Encode(HDTVRip) → HDTV → Encode(DVDRip) → DVD
   → REMUX(Remux标记)
2. 来源(source)：
   Blu-ray → WEBRip → WEB-DL → HDTVRip → HDTV → DVDRip → DVD
3. 编码(vcodec)：
   原盘: AVC/HEVC/VC-1/MPEG-2
   Encode: x264/x265/AV1/VP9/VC-1/AVS2/AVS3/AVS+/XviD
   特殊: MPEG-2/AV1/VP9/VC-1 直接用格式名
4. 分辨率：从 MI width-height 差值推断 + scan type → p/i
5. 音频：从 MI Audio 流逐一解析 format+channels+object+language
```

### 标签自动选择

```
1. 国语：MI/BDInfo 音频含 Chinese/Mandarin 或标题含国配/普通话 + 非大陆地区
2. 粤语：MI/BDInfo 音频含 Cantonese 或标题含粤语/粤配
3. 中字：MI 字幕含 Chinese + 非原盘时地区=大陆/港/台也触发
4. 英字：MI 字幕含 English
5. DIY：副标题含 DIY + 原盘
6. 语言标签必选：地区=大陆/港/台 必须有国语或粤语
7. 字幕检查：无任何字幕信息时提示检查
```

### MediaInfo/BDInfo 处理

```
1. 原盘用 BDInfo，非原盘用 MediaInfo（强制）
2. 两者+infosp 全空 → 错误
3. Info 中禁止包含图片
4. BDInfo 码率不能为 0
5. 支持多种 MediaInfo 格式：标准/中文/FRDS NFO/CMCT NFO/TLF NFO 等
6. 支持多种 BDInfo 格式：Disc Title/Disc Label/DISC INFO
7. 支持非标准 info（infosp）：小组发布信息/General Information 等
```

### 链接处理

```
1. IMDb 链接：非华语片必填，页面与简介须一致
2. 豆瓣链接：必填（GodDramas 豁免），页面与简介须一致
3. 两者都为空时 → 错误
4. IMDb 豁免条件：地区=大陆/台湾/香港
```

### 文件结构检查

```
原盘(BD/UHD)：仅允许 .clpi/.mpls/.m2ts（BDMV 目录内）
DVD：仅允许 .vob/.iso/.ifo/.bup
其他：仅允许 .mkv/.mp4/.vob/.m2ts/.ts/.avi/.mov/.nfo/.md5
白名单组额外允许：.jpg/.png/.txt/.ass
文件数量须与集数匹配（非原盘/非GodDramas）
```

---

## 官方 Wiki 上传规则（完整采集 2026-04-22）

> 来源：https://wiki.pterclub.net/wiki/上传规则（含标题命名及内容编辑指南）
> 通过 CookieCloud 认证后抓取，535 行原始 wiki 标记。

### W.1 基本原则

- 除非特别说明，不要在主标题中间添加中文
- 不要转载正处于禁转期或标明禁止转载的资源
- 不要上传带密码的压缩包
- 尽量不要在副标题中添加全角标点

### W.2 片名来源规则（关键）

> **片名**：影片的国际公认英文名称。通常按照 **IMDb** 上的命名填写，除非它不正确或不存在。对于中文内容，可在豆瓣找到，但中文名请置于副标题开头。**片名中所有标点符号必须包括在内，包括冒号、撇号和逗号等**，同时应参照 IMDb 名称的大小写。如果为非英语的拼音文字如法语、德语等，也可以填写原名而忽略 AKA 原名。对于日本资源，同样建议按照 IMDb 英文名片名填写，其次才是罗马音片名。

**对 PT-Forward 的影响**：
- `EnglishTitle` 变量应优先使用 PTGen/IMDb 英文名，而非标题解析引擎截取的残片
- 片名中的 `:` `'` `,` 等标点必须保留（规则 #49 EnglishTitle 标点保护 + #50 全角半角归一化）
- 片名大小写参照 IMDb（不是全大写或全小写）

### W.3 主标题格式（按来源类型区分）

**原盘和 REMUX**：
```
片名 AKA原名 年份 S##E## 剪辑 比例 HYBRID REPACK PROPER 分辨率 地区 介质 HDR DV Hi10P 视频编码 配音 音频编码 音频通道 音频对象 -制作组
```

**Encode、WEB-DL、WEBRip、HDTV（外站常用——视频编码后置）**：
```
片名 AKA原名 年份 S##E## 剪辑 比例 HYBRID REPACK PROPER 分辨率 介质 HDR DV Hi10P 配音 音频编码 音频通道 音频对象 视频编码 -制作组
```

**Encode、WEB-DL、WEBRip、HDTV（内站常用——与原盘顺序一致）**：
```
片名 AKA原名 年份 S##E## 剪辑 比例 HYBRID REPACK PROPER 分辨率 介质 HDR DV Hi10P 视频编码 配音 音频编码 音频通道 音频对象 -制作组
```

> 两种情况均可。年份对于剧集为可选要求，对于电影为必须填写。

### W.4 各分类标题+副标题模板（9 类）

#### 电影类

| 项目 | 格式 |
|------|------|
| **标题** | `英文名 年份 分辨率 介质 视频编码 音频编码（可选）-制作组` |
| **副标题** | `中文名 演员（可选） 音轨字幕信息（可选） 点评（可选）` |
| 示例标题 | `Flying Colors 2015 1080p BluRay x265 10bit DTS 5.1-PTer` |
| 示例副标题 | `垫底辣妹 \| 导演:土井裕泰 主演:有村架纯 [日语] [简繁英字+章节]` |

#### 剧集类

| 项目 | 格式 |
|------|------|
| **标题** | `电视台名（可选） 英文名 年代（可选） 季数/集数 分辨率 介质 视频编码 音频编码（可选）-制作组` |
| **副标题** | `中文名 季数/集数 演员（可选） 音轨字幕信息（可选） 点评（可选）` |
| 示例标题 | `The Learning Curve Of A Warlord 2018 S01E01-E25 1080p WEB-DL H264 AAC 2Audios-PTer` |
| 示例副标题 | `大帅哥 第01-25集 \| 主演: 张卫健 蔡思贝 [国粤双语] [内嵌简体中字]` |

#### 动漫类特别指导

- U2、Nyaa 通用的动漫命名规则**不属于 0day 命名**，需要变更
- BDRip 必须改为 BluRay（0day 命名下 BDRip 代表二压）
- 非英文名（中文/日文）→ 放入副标题
- 资源额外信息（如 Blue-ray BOX Discx3 Fin）→ 放入副标题
- 发布人 tagging → 放入主标题制作组（如 `-boboqiu82@U2`）

示例转换（U2→猫站）：
```
U2: [机动战士高达0080：口袋里的战争][Mobile Suit Gundam 0080 War In The Pocket][機動戦士ガンダム0080 ポケットの中の戦争][BDMV][1080p][Blue-ray BOX Discx3 Fin][Rev][boboqiu82]

猫站标题: Mobile Suit Gundam 0080 War In The Pocket 1989 1080p Blu-ray AVC LPCM 2.0-boboqiu82@U2
猫站副标题: 机动战士高达0080：口袋里的战争 Blue-ray BOX Discx3 Fin 40周年版本 官方中字 自购自抓自扫 败家计划第3弹Rev 转自U2
```

#### 纪录片类

| 项目 | 格式 |
|------|------|
| **标题** | `英文名 年代 集数 分辨率 介质 视频编码 音频编码（可选）-制作组` |
| **副标题** | `中文名 演员（可选） 音轨字幕信息（可选） 点评（可选）` |
| 示例标题 | `Maleika 2017 1080p BluRay DDP7.1 x264-PTer` |
| 示例副标题 | `非洲：动物乐园 \| 导演: 马托·巴尔福斯 \| 主演: 麦克斯·摩尔 莫瑞兹·布伦德尔 [德语][章节]` |

#### 综艺类

| 项目 | 格式 |
|------|------|
| **标题** | `电视台名（可选） 英文名 播出日期 集数 分辨率 介质 视频编码 音频编码（可选）-制作组` |
| **副标题** | `中文名 参与人员（可选） 音轨字幕信息（可选） 点评（可选）` |
| 示例标题 | `BTV New Year's Concert 20181231 1080p WEB-DL H264 AAC-PTerWEB` |
| 示例副标题 | `北京卫视2019环球跨年冰雪盛典 \| 腾格尔版硬核日不落` |

#### MV 类

| 项目 | 格式 |
|------|------|
| **标题** | `歌手A(英文) & 歌手B(英文) - 歌曲(英文) 年代 分辨率 介质 编码 音频编码-制作组` |
| **副标题** | `歌手(中/日/韩文) & 歌手B(中/日/韩文) - 歌曲(中/日/韩文) 版本、MV信息 点评（可选）` |
| 示例标题 | `Fang Wu & Kevin Hsieh - Precious 2017 2160p WEB-DL VP9 Opus-PTerMV` |
| 示例副标题 | `吴汶芳 & 谢震廷 - 美好 (Acoustic Version) (电影《欢迎来到奇幻城堡》宣传曲)` |

#### 音乐类

| 项目 | 格式 |
|------|------|
| **标题** | `艺术家英文名 - 专辑英文名 发行年份 - 文件格式 采样位深 采样频率 - 制作组` |
| **副标题** | `艺术家本国名 - 专辑本国名 \| 发行类别 \| 厂牌（可选） 目录号（可选） 版本等其他信息（可选） \| 转载信息（可选）` |
| 示例 1 标题 | `JJ Lin - Lost N Found 2011 - FLAC 16bit 44.1kHz - PTerMUSIC` |
| 示例 1 副标题 | `林俊杰 - 学不会 \| 专辑 \| Warner Music CD / Lossless / Log (100%) / Cue` |
| 示例 2 标题 | `Taylor Swift - Lover 2019 - WAV 16bit 44.1khz` |
| 示例 2 副标题 | `专辑 \| Republic Records / 602577928222 / Deluxe Edition` |
| 示例 3 标题 | `Various Artists - Twenty Something 1994 - WAV 16bit 44.1kHz` |
| 示例 3 副标题 | `群星 - 晚九朝五 \| 原声 \| 滾石唱片 4710149608246 CD / Lossless / Log (80%) / Cue` |

> 注：主副标题的英文名和本国名可以交换，即可以直接在主标题中填写中文等，但仍强烈推荐主标题填写英文名。

#### DVD 原盘

| 项目 | 格式 |
|------|------|
| **标题** | `英文名 年代 制式 DVD5/DVD9-制作组` |
| **副标题** | `中文名 演员（可选） 音轨字幕信息（可选） 点评（可选）` |
| 示例标题 | `The Dream of the Red Chamber 1962 NTSC DVD9` |
| 示例副标题 | `红楼梦 \| 主演: 乐蒂 任洁 丁宁 丁红 杜娟 [国语/中英字幕] *邵氏出品*` |

#### DVD 压制

| 项目 | 格式 |
|------|------|
| **标题** | `英文名 年代 DVDRip 视频编码 音频编码（可选）-制作组` |
| 示例标题 | `Mirage 1987 DVDRip x264 AC3-PTer` |
| 示例副标题 | `海市蜃楼 \| 导演: 徐小明 \| 主演: 于荣光 / 徐小明 / 帕夏·乌买尔 [国语] [日文硬字幕] [英文SUB字幕]` |

#### 体育类

| 项目 | 格式 |
|------|------|
| **标题** | `电视台名（可选） 比赛英文名 赛季年代（可选） 比赛轮次（可选） 比赛日期 比赛队伍 分辨率 介质 视频编码 音频编码（可选）-制作组（可选）` |
| **副标题** | `中文名 比赛日期 比赛队伍 解说音轨（可选） 字幕信息（可选） 点评（可选）` |
| 示例 1 | `ESPN NBA Playoffs 2020-2021 R1G1 20210524 LAL VS PHX 720p WEB-DL 60fps H264 AAC-PTer` |
| 示例 2 | `CBA Playoffs 2020-2021 20210924 SDLN VS SHSH 1080i HDTV H264 AAC` |

### W.5 编码区分规则（官方 Wiki 原文）

**视频编码**：
- 蓝光原盘及其 REMUX：AVC、HEVC、MPEG-2、VC-1
- WEB-DL 和 HDTV：H264、H265、x264、x265、MPEG-2、VP9、AV1、AVS+、AVS3
- Encode、WEBRip、HDTVRip：x264、x265、MPEG-2、VP9、AV1、Xvid、DivX
- MV 资源：使用 AVC/HEVC 命名（例外）
- x264/H264 区分：查 MediaInfo `Writing library` 含 `x264` → 用 x264，否则 H264（x265/H265 同理）
- 区分大小写：1080p 非 1080P、HEVC 非 hevc、x264 非 X264

**音频编码**：
- 无损：TrueHD、DTS:X、DTS-HD MA、LPCM(PCM)、FLAC
- 有损：DTS-HD HR、AAC、AC3/DD、E-AC3/DD+/DDP、DTS、MP3、MP2、Opus
- **DD=AC3、DDP=EAC3**（猫站两种写法均接受）
- 多音轨以最主要音轨为准（默认、原音、更多声道、更好编码、无损优先）

**音频通道**：
- 通常为：1.0、2.0、3.0、4.0、5.0、5.1、5.1.4、6.1、7.1、9.1、11.1
- 为 2.0 时可省略
- 部分小组（如 CMCT）命名时不标注音频通道，不做强制变更

**音频对象**：
- Atmos、Auro3D
- DTS:X 既是编码也是对象，写在编码部分即可

### W.6 标点符号规则（官方 Wiki 原文）

> 主标题中只能用**空格**作为分隔符，其他英文字符除非为小组名称的一部分或者英文标题的一部分，否则不应出现在主标题中。但视频编码参数（如 H.264）需要使用"."，音频通道参数（如 5.1）需要使用"."，小组名前（如 -PTerWEB）通常需要使用"-"。

### W.7 介质命名规则

- 不要出现 BDMV、BDISO、BDBOX、DVDISO → 替换为 Blu-ray / BluRay / DVD
- REMUX 来源标记：BluRay / 3D BluRay / UHD BluRay + 空格 + REMUX
- Encode 来源标记：BluRay / UHD BluRay / DVDRip
- WEB-DL："[平台缩写] WEB-DL"（NF WEB-DL, AMZN WEB-DL 等），平台缩写仅建议标明
- WEBRip："[平台缩写] WEBRip"

### W.8 剧集/动漫特殊规则

- 已完结剧集/动漫，主标题**可以加 Complete** 但**不可以加 TV1-27Fin** 之类的集数字样，此类字样放到副标题
- 尚未完结的剧集只能发布"增量包"
- 剧集完结、单季度打包发布后禁止发布单集或其他非完整合集

### W.9 简介内容要求（按分类）

| 分类 | 必须 | 建议 |
|------|------|------|
| 影视 | 海报、简介、Info（MI/BDInfo）| 截图；IMDb/豆瓣链接至少填一个 |
| MV | 海报、简介、Info、截图 | — |
| 音乐 | 海报、简介、曲目列表；Log 与频谱图至少一项 | Info（非强制）|
| 体育 | Info | 海报、简介、≥3 张截图（不含最终比分）|

简介排列顺序：**海报 → 简介 → Info → 截图**

### W.10 地区选择标准

- 选择**资源制作方**对应的地区（与语言无关）
- 大陆 / 香港 / 台湾 / 欧美 / 韩国 / 日本 / 印度 / 其它

### W.11 标签完整定义（Wiki 补充）

| 标签 | 说明 |
|------|------|
| 禁转 | 官方组资源或发布者自制资源 |
| 官方 | 官方组成员发布（**disabled**，仅管理组）|
| 国语 | 含国语音轨（含国语音乐）|
| 粤语 | 含粤语音轨（含粤语音乐）|
| 中字 | 内嵌硬字幕/内封软字幕/外挂中文字幕。**发种人另行上传字幕区的也适用** |
| 英字 | 内嵌/内封/外挂英文字幕（非强制，可不勾；但勾了必须确认有）|
| 应求 | 完成求种区悬赏 |
| DIY原盘 | 仅限自制原盘（Custom Disc）|
| 原创 | 上传者原创（官组均为原创，**勿重复勾选**）|
| 自购 | 自购正版实体/WEB 资源（购买于付费论坛等非正规渠道不可勾；转载他人自购也不勾）|
| MV母盘 | MV 母盘资源 |

### W.12 盒子及独立主机特别说明

> 来源：https://wiki.pterclub.net/wiki/盒子及独立主机特别说明（2026-04-22 CookieCloud 认证抓取）

#### 上传速度限制规则

- 猫站**不限制上传速度**
- 盒子用户如担心意外可前往报备（非强制）
- 强烈建议盒子用户开启 2FA（爬虫行为会被认为是网站登录进而触发异国登录保护）

#### 盒子(SeedBox)规则

核心原则：**盒子的合法性和正当性在于帮助分发**。任何"不能帮助分发"而"获取上传量"的盒子行为都属于滥用。

| 规则 | 说明 |
|------|------|
| 账号控制权 | 只能使用本人具有完全控制权的盒子；提供账号密码/passkey 属于共享账号 |
| 禁止 partial seeding | 禁止以刷流为目的的自动化"partial seeding"/"拆包" |
| 禁止滥用云服务器 | 被滥用的云服务器会被禁用（tracker 提示 forbidden） |
| 留存时间建议 | 不建议"秒删"，推荐保持 **24h 以上**留存时间 |
| 留存处罚 | 留存低于 1/6/12 小时的海量刷流，保留合并处罚权（口头警告/账号清空/封禁） |
| 留存认可 | 24h 以上留存的刷流用户会被认可社区贡献 |

#### 盒子(SeedBox)禁用列表

常见被滥用的云服务器，包括但不限于 **AWS、甲骨文(Oracle)** 等。盒子客户端 tracker 提示 `forbidden` 即说明被禁用。

> 尝试使用发现被禁用不会有处罚，但任何试图绕过的行为（无论成败）都被视为作弊。

#### 常见盒子(SeedBox)举例

| 类型 | 举例 |
|------|------|
| 独立服务器 | Hetzner, OneProvider, Ikoula, OVH, Kimsufi, Soyoustart, Hosthatch, Contabo, Netcup, Virmach, LeaseWeb, Walkerservers, Andy10Gbit |
| 共享盒子 | FeralHosting, Seedhost.eu, Ultraseedbox |

> 该名单仅作为合规举例，未进入列表不代表属于黑名单。

> **对 PT-Forward 的影响**：PT-Forward 的转发行为本质是"上传新种子"而非"盒子做种"，不受盒子规则直接约束。但如果 PT-Forward 部署在盒子服务器上做种，需确保不被视为 partial seeding。转发后应保持正常做种，不做秒删。

---

*数据来源: upload.php (92140字节) + Wiki上传规则 (12281字节) + Wiki DUPE规则 (11334字节) + Wiki盒子规则 + 种子检查脚本 PTerClub Torrent Checker v1.0.22 (2245行/141KB) + 论坛规则 (112756字节)*
*文档更新: 2026-04-22 — 补充官方 Wiki 上传规则完整采集 + 种子检查脚本深度复查补充 11 项遗漏 + Wiki盒子及独立主机特别说明（W.12）*

---

## 种审脚本规则（实抓分析 2026-09-03）

> 来源：用户提供站方种审脚本全文分析（PTerClub Torrent Checker v1.0.22 油猴 JS，/tmp/0 归档）。与 docs/38 共性矩阵的站特例部分。
> 脚本架构：详情页抓取 TORRENT_INFO 六块（titleinfo/tableinfo/descrinfo/mediainfo/bdinfo/results）→ 主标题按模板占位符逐段提取重组（`##Logo## ##Name## ##Year## ##Season## ##Chapters## ##Date## ##REMUX## ##Resolution## ##Source## ##Vcodec## ##BitDepth## ##FPS## ##HDR## ##DoVi## ##Acodec## ##Channels## ##Atmos## ##Group##`，docs/38 记为 16 段模板，实际占位 18 段）→ 与 MediaInfo/BDInfo/简介逐词重组比对 → error 数组汇总判定。

### 错误级（阻断通过）

| 判定条件 | 错误消息 |
|---------|---------|
| 副标题含单集模式（`第?N集/N话/N期` 或 `N-M集`） | 不审核单集（直接终止返回） |
| 页面存在"猫站帮帮组徽章" | 有 Helper 意见（终止，以帮帮组意见为准） |
| 主标题无来源词（Blu-ray/WEB-DL/WEBRip/HDTV/U?HDTV/DVDRip/DVD+PAL|NTSC；音乐类 `bit.*khz` 标题豁免） | 主标题缺少来源 |
| 无视频编码（质量非 DVD） | 主标题缺少视频编码 |
| 无分辨率（非 DVD 来源） | 主标题缺少分辨率 |
| 重组后片名为空 | 如有：主标题不符合命名规范（片名） |
| 电影类无年份 | 如有：标题缺少年份 |
| 年份/季数/播出日期全无 | 如有：主标题不符合命名规范（季数） |
| 标题去除组名后含 BDRip/BDMV/非 ASCII 字符（中文） | 如有：主标题不符合命名规范（其他） |
| 重组标题含 `.` | 如有：标题中有多余的点需要删除 |
| 标题含 `2.05.1` | 如有：音频通道错误 |
| TrueHD + 通道非 7.1 + 标 Atmos | 如有：音频对象错误 |
| 组名含空格 | 如有：标题中有扩展名等需要删除 |
| 重组标题含 `(...)` | 如有：标题中有多余括号需要删除 |
| 标题含连续空格 `\s{2,}` | 主标题含连续多个空格 |
| 标题含 REPACK | REPACK / FIX / 有更好的版本 |
| 标题含日期 YYYYMMDD | 播出日期需要人工确认 |
| MediaInfo/BDInfo/解析 NFO 全无 | 缺少 MediaInfo 或 BDInfo |
| 标题分辨率 vs MI 分辨率不一致（MI 宽高差值法：差>4096-1248→4320；>1920-672 或横屏高 2160→2160；>1280-480 或高 1080→1080；>1024-520/宽 1260-1280/高 720→720；高 481-576→576；高 351-480→480；隔行扫描加 i） | 红色标题//判断：分辨率 |
| 标题视频编码 vs MI 不一致（H.264/H264、H.265/H265 互认同价；MPEG-2 特判） | 红色标题//判断：视频编码 |
| MI 视频编码无法识别（非 AVC/HEVC/VC-1/AV1/VP9/AVS 系/x264/x265/XviD） | MediaInfo 视频编码为 X |
| 单音轨：音频编码不一致（EAC3/DD+→DDP、AC-3→DD 归一后比对） | 红色主标题//编码 |
| 单音轨：通道不一致 | 红色主标题//通道 |
| BDInfo 路径：分辨率/视频编码/音频编码/通道不一致 | 红色主标题//判断：分辨率/视频编码/音频编码 |
| 标题年份 vs 简介年份（首映/上映日期/年代/年份行）差 >1 | 红色主标题//判断：标题年份（电视剧/综艺豁免） |
| 标题季数 vs 副标题"第N季"推断不一致 | 红色主标题//判断：标题季数 |
| 标题集数 vs 副标题集数不一致 | 红色主标题//判断：标题集数 |
| 标题媒介：质量 WEB-DL 但来源词非 WEB-DL；或质量-媒介组合矩阵不匹配（如质量 DVD 但来源 Blu-ray） | 红色主标题//判断：标题媒介 |
| 标题含 DV 但 MI/BDInfo 无 Dolby Vision | 缺少 DV 信息 |
| 标题 HDR 与 MI/BDInfo HDR 不一致 | 红色主标题//判断：HDR |
| 类型推断（简介类型行：纪录片/动画/综艺(真人秀/脱口秀)/演唱会→舞台演出/有集数或短剧→电视剧/默认电影）vs 表格类型 | 必有 1：类型选择错误，类型应为 X（未判断时：类型未判断） |
| 质量推断（MI/BDInfo→Encode/REMUX/WEB-DL/HDTV/DVD/UHD/BD）vs 表格质量 | 必有 2：质量选择错误，应为 X（未判断时：质量未判断） |
| 表格地区 vs 简介产地不一致（大陆/香港/台湾/欧美 70+ 国列表/日本/韩国/印度/其它 20+ 国列表） | 必有 3：地区不一致，应为 X（产地缺失时：地区未判断） |
| MI 无粤语但标签有"粤语" | 没有 粤语 |
| 简介产地香港且无国语/粤语标签 | 缺少 粤语 标签（缺语言标签） |
| MI 有粤语但无"粤语"标签 | 缺少 粤语 标签 |
| MI 无国语但标签有"国语"（仅非大陆产计 error） | 没有 国语 |
| MI 有国语、或产地大陆/台湾，但无"国语"标签 | 缺少 国语 标签 |
| 产地大陆/香港/台湾且国语粤语标签均无 | 缺少语言标签 |
| 无字幕轨且无中字/英字标签 | 检查是否有字幕 |
| 产地中文区/MI 中字轨/外挂中字，但无"中字"标签 | 缺少 中字 标签 |
| 原盘（BD/UHD）：MI 无中字且无外挂中字但标签有"中字"；非原盘同类情形降为提示 | 没有 中字（非原盘：检查是否有硬中字字幕） |
| MI 无英字轨且无外挂英字但标签有"英字" | 检查是否有硬英字字幕 |
| 副标题含 DIY（BDInfo 路径）但无"DIY原盘"标签 / 反之 | 缺少 DIY 标签 / 非 DIY 原盘 |
| IMDb 空（非中文产区且豆瓣也空才计 error） | IMDb 链接为空 |
| 表格 IMDb 与简介 IMDb 不一致 | IMDb 链接不一致 |
| 豆瓣空（IMDb 也空且组非 GodDramas 才计 error） | 豆瓣链接为空 |
| 表格豆瓣与简介豆瓣不一致 | 豆瓣链接不一致 |
| 简介首图（#kdescr 首个 img）为 gifyu 图床 | 第一张图片不能是 gifyu 图床 |
| 简介图片命中图床黑名单（见下） | 黑名单内的图床 |
| 文件数 vs 集数不符（非 BD/UHD/DVD 质量、非 GodDramas：区间集 files=chapter2-chapter1+1；全集 files=简介集数；单集 files=1） | 错误的文件数量 |
| 多余文件（白名单组豁免见下） | 包含多余文件 (.xxx) |
| BDInfo 视频码率为 0 | BDInfo 码率为 0 |
| 其他版本列表存在同容量+同制作组+同 3D 格式种子 | 重复的种子！ |

文件列表白名单/黑名单（按质量分支）：
- BD/UHD：BDMV 目录（stream/clipinf/playlist/backup）外出现非 `.clpi/.mpls/.m2ts` 文件、或任何 `.pad` 文件 → 多余文件
- DVD：只允许 `.vob/.iso/.ifo/.bup`
- 其它（Encode/REMUX/WEB 等）：只允许 `.mkv/.mp4/.vob/.m2ts/.ts/.avi/.mov/.nfo/.md5`

### 警告级（提示不阻断）

| 判定条件 | 警告/提示消息 |
|---------|---------|
| 无 MediaInfo 但识别到制作组解析 NFO（FRDS/TLF/BMDru/NGB/HDCTV/QHstudIo 等特征） | 如有：通过 XX 的解析 Info 进行分析 |
| MI 缺字段致分辨率/视频编码/年份无法判断 | 橙色标注对应段（不进 error） |
| MediaInfo/BDInfo 折叠栏内含图片 | Info 中含有图片（红字提示，不进 error） |
| 制作组命中合作组名单（AdBlue/AREY/BdC/BMDru/CatEDU/c0kE/Dave/doraemon/iFT/JKCT/KMX/Lislander/MZABI/nLiBRA/RO/Telesto/XPcl/ZTR/GodDramas） | 合作组 |
| 非当前季（非 S01）但其他版本列表出现 S01 种子 | 此种不为第一季但其他列表出现第一季！（标黄） |
| 其他版本列表同容量但不同组（非 CatEDU） | 可能重复（标黄，不进 error） |

### 豁免/特殊逻辑

- **单集不审核**：副标题命中单集/区间集模式直接 return "不审核单集"。
- **Helper 徽章优先**：存在"猫站帮帮组徽章"直接 return "有 Helper 意见"。
- **多余文件白名单组**：FRDS/CMCT/EPiC/WiKi/TTG/QHstudIo/DBTV/CHD/HDH/PbK/MTeam/HDChina/Dream/TLF/BMDru/PuTao/GodDramas/OPS——仅当多余文件**全部**为 `.jpg/.png/.txt/.ass` 时豁免 error。
- **TLF + MiniSD**：分辨率不一致豁免。
- **CatEDU**：类型选择错误豁免、同容量"可能重复"豁免。
- **GodDramas**：豆瓣链接为空豁免、文件数量校验豁免。
- **大陆产"没有国语"**：页面红字但不计 error（国产国语由标签覆盖面推定）。
- **电视剧/综艺**：标题年份与简介年份不一致豁免（连载跨年）。
- **音乐类标题**（`.*bit.*khz`）：跳过来源/编码/分辨率检查，提示模板"歌手 - 歌曲名 发行年份 - 格式 位深 频率 - 制作组"。
- **台标提取**：标题开头 CCTV-4K/CCTV-8K/CHC/CWJDTV；Jade（须粤语标签）。
- **质量判定特例**：标题 Blu-ray + x264/x265/AV1（Writing library）→ Encode；组名 FRDS/beAst/WScode/Dream/WiKi/CMCT/ANK-Raws/TLF/HDH/HDS + Blu-ray → Encode；FRDS + WEB-DL → Encode；MiniBD → Encode；BDInfo 2160p→UHD、1080p→BD。
- **季数推断**：副标题"第 1~25 季"（支持中文数字）映射 S01-S25，匹配不到默认 S01。
- **图床黑名单**（jpg/png/gif 直链正则）：imgur.com、loli.net、ibb.co、ax1x.com、picgd.com、p.sda1.dev、gifyu.com、i.duan.red（图床关闭）、z4a.net（图床关闭）、helloimg.com、chdbits.co、ubitspho.top、ik.jcwsr.top、stonestudio2015.com、img.m-team.cc、cmct.xyz。
- **外挂字幕识别**：字幕行香港/中国旗标→外挂中字、uk 旗标→外挂英字。

### 标题词形规范

- 模板：`[台标]片名 [年份|Sxx|Exx-Eyy|YYYYMMDD] [REMUX] 分辨率 媒介 视频编码 [10bit] [xxFPS] [HDR|HDR10|HDR10+|HDR Vivid|HLG] [DV|DoVi|Dolby Vision] 音频编码 通道 [Atmos] - 制作组`（段间单空格，" - "接组名）。
- 分辨率归一：`4K`→按 2160p 识别、`8K`→4320p（识别层归一）；480i/576i/1080i 隔行词形合法。
- 音频归一：EAC3/DD+→DDP、AC-3→DD（比对层归一）。
- 视频编码归一：H.264/H264、H.265/H265 视为等价。
- HDR 归一：HDR10 比对时按 HDR 处理、HDR10P→HDR10+。
- 禁：主标题中文/全角字符、BDRip/BDMV 字样、多余点、多余括号、连续空格（≥2）、组名内空格、`2.05.1` 通道写法。

### 附：发布适配记录（v0.0.1291 §59.435）

- **form_config**：migration118 分发（三槽 36 项——type 13/medium 15/
  team 8 占位）。实时 HTML（89.7KB 直连）vs 资产 vs 文档全槽一致
  （零漂移站）。**极简三下拉站**（type/source_sel/team_sel——无
  medium/codec/standard/audiocodec 四槽，质量信息靠标题+简介 MI）。
- type 13 非标值集（**404=电视剧/403=动画/405=综艺错位**+402=纪录片）：
  418 舞台演出=[concert]（演唱会同族单键——我堡 419/熊猫 413 同款）
  +411 学习=[education]+408 电子书/413/406 双键。
- **medium→source_sel 槽位特化第四站**（财神/壹吧/青蛙后）：source_sel
  15=质量槽（媒介+文档格式混合）——**FLAC/WAV/ISO/PDF/AZW/MOBI
  extended 活键六项首配齐**+PUB 唯一 label-only+Remux=[remux,
  uhd_remux] 双键归并+WEB-DL=[webdl,webrip]。
- **team_sel=字段名陷阱（name=team_sel 实为地区槽 8 区）**：产区语义
  不投递——**首版 formdiff 抓出整域假差异 8 条 added**（字段名被域
  启发命中 team 域 vs 配置无 team 域）——修正=team 域映射+**8 项
  label-only 占位**（无 standard_keys 永不命中→零投递行为不变+diff
  归零——时光 424 特化独占同款）；DryRun ① team_sel=None 零投递
  实证 ✓。
- **tags 不配（独立 checkbox 形态首见——非 tags[] 数组**：11 标签各自
  独立 name jinzhuan/guoyu/zhongzi 等，发布链 tags 域数组投递机制
  不适用——全标签预览人工；guanfang 官方 disabled 仅管理员（绝不配
  双保险）+pr 原创/bim 自购/jinzhuan 禁转官方专属本就不配。
  §59.560 追记二（2026-11-23 用户权威定义·升格系统级）：**禁转标签=
  系统级定义非猫站专属**——「这个资源只在本站发布，不允许转载发布到
  其它站点」是站点/原发布者专属权力声明，转载者在任何目标站都无权
  勾选（与采集侧「禁转标志」同名不同物：标志=输入信号由拦截链消费
  §59.369+§59.548·标签=投递动作永不投——四层防线代码实证见 docs/31
  §59.560 追记二·行为铁律正文见 AGENTS.md）。**diy DIY原盘=资源属性
  （客观事实）·转载者有权有义务勾**——catTagCheckboxFields
  补 diy 块（双门：标题/副标 DIY/自制关键词 + SourceType 含 blu/dvd
  碟形态）·guoyu/yueyu/zhongzi/ensub/diy 五键自动投递；yingqiu 应求/
  mp MV母盘无自动判据（零案例按需生长不预实施）。
- 字段：url（IMDb text input）+**douban 独立豆瓣字段（dburl 域第五站）**
  +uplver+anonymous:true；referid（转载引用）/offer/has_allowed_offer
  （候选 hidden）不配；无 pt_gen/nfo/technical_info（简介粘贴
  [hide=MediaInfo] 包裹）。
- **站方检查脚本交叉校验对齐**（脚本逆向 §266）：分类判定顺序（纪录
  片>舞台演出>动画>综艺>电视剧>电影默认）与 canonical 同向；质量
  判定（标题 REMUX→Remux/Blu-ray+x264→Encode/**WEB-DL+FRDS→Encode**
  /WEBRip→Encode）与 §59.380 压制联动语义同构零冲突。
- **验证**：裸对全槽一致+formdiff 0 条（team 占位修正后归零）+
  DryRun 四形态（① WEB-DL→401+5+**team_sel=None 零投递** ✓/② UHD
  原盘→401+1 UHD Discs ✓/③ 电视剧→**404 非标值集** ✓/④ 演唱会→
  418+2 BD Discs ✓）+48 包。
- 站规人工把关：0DAY 英文命名+副标题中文名+Dupe 同组同分辨率禁+
  死种重发 45 天+6 月+禁 SD 拉伸/CAM/RMVB/无 CUE 整盘/成人。
- 遗留：首颗真实发布。

## WEBRip 媒介映射修正（v0.0.2073 §59.829·2026-12-28）

- **站方规则**：upload 表单 `source_sel` 无 WEBRip 独立槽（5=WEB-DL / 6=Encode；Encode 适用说明含 WEBRip/DVDRip/HDTVRip）；审核脚本质量判定 `WEBRip → Encode`，规则 #6「质量选择错误」、#29「媒介与质量不匹配」均错误级。
- **根因**：配置 `WEB-DL(5)` 槽错挂 `[medium.webdl, medium.webrip]`，源 WEBRip 经 §59.549 源保真命中 `medium.webrip` 投 WEB-DL(5)，与站方判定 Encode(6) 冲突。
- **修正**：migration237 摘掉 `WEB-DL(5)` 的 `medium.webrip` 键（保留 `medium.webdl`）；WEBRip 源回退 `medium.encode` → 投 Encode(6)。
