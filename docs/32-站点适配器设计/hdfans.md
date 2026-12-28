# 红豆饭 站点适配器设计

> HDFans 站点特异化适配器设计文档

## 站点信息

| 项目 | 内容 |
|------|------|
| 站点名称 | 红豆饭|
| 站点地址 | https://hdfans.org |
| 站点框架 | NexusPHP |
| Tracker URL | https://hdfans.org/announce.php |
| 特殊规则 | 媒介细分（20种）、30个制作组、27个标签、24个音频编码、H&R 机制（条款不可考）、盒子规则、制作组黑名单、认领系统 |
| 规则页面 | rules.php |
| 公告页面 | topicid=2662（H&R规则）、topicid=2522（标签制作组说明）、topicid=2（发布注意事项）、forumid=7&topicid=27（发种图文教程） |
| 发布页面 | upload.php → takeupload.php |

---

## 一、发种规范（来自论坛 topicid=2522）

### 1.1 标签说明

| # | 标签 | 说明 |
|---|------|------|
| 1 | 官方 | HDFans 自己制作的作品 |
| 2 | 微光星辰 | HDFans 特别官方制作组 |
| 3 | 官字组 | HDFans 官方字幕组 |
| 4 | 甄选 | 挑选优质资源 |
| 5 | 驻站 | 驻站个人或小组 |
| 6 | 首发 | 首次在网络上发布（很少用） |
| 7 | 原创 | 发布资源中字幕或其他原创属性 |
| 8 | 禁转 | 禁止转发 |
| 9 | 限转 | 在限定期限内不能转到其他站 |
| 10 | 源站转发 | 从源站转发官方种子（需同时满足：源站+官方种子） |
| 11 | DIY | DIY 原盘（增加字幕、音轨、修改菜单等） |
| 12 | 原生 | 原盘资源未被修改（与 DIY 相反） |
| 13 | 国语 | 含有国语音轨 |
| 14 | 粤语 | 含有粤语音轨 |
| 15 | 中字 | 带有中文字幕（简体繁体都算，含外挂中文字幕） |
| 16 | 中英双语 | 中英双语字幕 |
| 17 | 特效 | 特效字幕 |
| 18 | HDR | 视频具备 HDR 属性 |
| 19 | Dolby Vision | 杜比视界 |
| 20 | Atmos | 音轨有全景声 |
| 21 | 4K | 4K 分辨率 / 2160P |
| 22 | 8K | 8K 分辨率 |
| 23 | CC收藏 | 符合 CC 标准的作品 |
| 24 | 完结 | 电视剧打包全集建议添加 |
| 25 | 刮削 | 经过 Plex/Emby/Jellyfin 适配，或添加了歌词 |
| 26 | AI修复 | 使用软件对老旧视频进行修复 |
| 27 | 保种 | 需要长期做种的资源 |
| 28 | 零魔 | 不计算魔力的资源 |

### 1.2 制作组说明

HDFans 已有 30 个制作组，基本不再新增。列表包括：HDFans, CHDBits, HDC, TTG, WiKi, beAst, CMCT, FRDS, HDS, OurBits, PTer, Audies, Ubits, HHClub, HDHome, PTHome, QHstudIo, Hares, TLF, PTP, BTN/NTb, EPSiLON, FraMeSToR, OpenCD, DIC, Red, GGN, LemonHD 等。

### 1.3 注意事项

使用 auto-feed 或类似转种脚本时，需把标签、编码、音轨、地区、制作组等尽量调整好。

---

## 二、发布页面表单字段分析

**提交地址**: `takeupload.php`（POST multipart/form-data）

### 2.1 基础信息字段

| 字段名 | 字段类型 | 必填 | 说明 |
|--------|----------|------|------|
| `file` | file | ✓ | 种子文件 |
| `name` | text | ✓ | 标题 |
| `small_descr` | text | - | 副标题 |
| `url` | text | - | IMDb 链接 |
| `pt_gen` | text | - | PT-Gen 链接 |
| `nfo` | file | - | NFO 文件 |
| `descr` | textarea | ✓ | 简介（BBCode） |
| `technical_info` | textarea | - | MediaInfo/BDInfo |
| `uplver` | checkbox | - | 匿名发布（value="yes"） |

### 2.2 质量选择字段

字段名带 `[4]` 后缀（`data-mode='4'`）。

#### 类型（`type`）— 必填

| 值 | 显示名称 |
|----|----------|
| 401 | Movies/电影 |
| 402 | TV Series/电视剧 |
| 403 | Documentaries/纪录片 |
| 404 | Education/教育 |
| 405 | Audio Books/有声读物 |
| 406 | Music/音乐 |
| 407 | Music Videos/音乐视频 |
| 408 | Concert/演唱会 |
| 409 | Drama/戏剧 |
| 410 | Others/其他 |
| 416 | TV Shows/综艺 |
| 417 | Animations/动漫、动画 |
| 418 | Sports/体育 |
| 419 | Software/软件 |
| 421 | Games/游戏 |
| 423 | E-Books/电子书 |

#### 媒介（`medium_sel[4]`）— 20个细分选项

| 值 | 显示名称 |
|----|----------|
| 17 | UHD原盘 |
| 18 | UHD DIY |
| 19 | UHD Remux |
| 20 | UHD压制 |
| 21 | BD原盘 |
| 22 | BD DIY |
| 23 | BD Remux |
| 24 | 1080P/i压制 |
| 25 | 720P压制 |
| 26 | MiniSD |
| 5 | WEB-DL |
| 6 | HDTV |
| 7 | DVD |
| 9 | CD |
| 10 | Other |
| 16 | SACD |
| 27 | CD+DVD |
| 28 | 黑胶 |
| 30 | CD+VCD |

#### 视频编码（`codec_sel[4]`）

| 值 | 显示名称 |
|----|----------|
| 1 | H.264/AVC |
| 2 | x264 |
| 3 | H.265/HEVC |
| 4 | x265 |
| 5 | VC-1 |
| 10 | MPEG-2 |
| 11 | MPEG-4 |
| 12 | Xvid |
| 13 | Other |
| 14 | AV1 |

#### 音频编码（`audiocodec_sel[4]`）— 24个选项

| 值 | 显示名称 |
|----|----------|
| 1 | TrueHD Atmos |
| 2 | DTS |
| 3 | DTS:X |
| 4 | DTS-HDMA |
| 5 | DTS-HD HR |
| 6 | True-HD |
| 7 | LPCM |
| 10 | AC3 |
| 11 | AAC |
| 12 | FLAC |
| 13 | APE |
| 14 | WAV |
| 15 | OGG |
| 16 | TTA |
| 17 | MP3 |
| 18 | Other |
| 19 | Dolby Digital/DD |
| 20 | DSD |
| 21 | DDP/DD+/EAC3 |
| 22 | MPEG |
| 23 | DDP Atmos |
| 24 | m4a |
| 25 | ALAC |

#### 分辨率（`standard_sel[4]`）

| 值 | 显示名称 |
|----|----------|
| 1 | 8K/4320P |
| 2 | 4K/UHD/2160P |
| 3 | 1080P |
| 4 | 1080i |
| 5 | 720P |
| 6 | SD |
| 7 | Other |

#### 地区（`processing_sel[4]`）

| 值 | 显示名称 |
|----|----------|
| 1 | CN/中国大陆 |
| 2 | US/美国 |
| 3 | UK/英国 |
| 4 | HK/香港 |
| 5 | TW/台湾 |
| 6 | JP/日本 |
| 7 | KR/韩国 |
| 8 | EU/欧洲 |
| 9 | Other/其他 |
| 10 | IN/印度 |
| 11 | SG/新加坡 |
| 12 | MY/马来西亚 |

> **§59.824 migration224 已配（2026-12-28）**：B 层逐站复查第一批——`processing_sel[4]`（region 域）已注入发布配置。桶键分配（**分国精确主义**）：每桶只挂对应国键（US=us/UK=gb/HK=hk+mo/TW=tw/SG=sg/MY=my/IN=in）；EU 桶=欧洲组（§59.823 A 组 30+se+eu）；无桶国（法德意西俄加澳等）miss 兜 Other——分国站语义即精确。词条源：12 环境 PTGen 摸底全收（dict 98 键）。

#### 制作组（`team_sel[4]`）— 30个选项

| 值 | 显示名称 |
|----|----------|
| 1 | CHDBits |
| 2 | HDC |
| 3 | WiKi |
| 4 | beAst |
| 5 | CMCT |
| 6 | FRDS |
| 7 | HDS |
| 8 | TLF |
| 9 | HDFans |
| 16 | PTHome |
| 17 | OurBits |
| 18 | HDHome |
| 19 | TTG |
| 20 | PTer |
| 26 | LemonHD |
| 27 | Others |
| 28 | Hares |
| 29 | Audies |
| 30 | EPSiLON |
| 31 | FraMeSToR |
| 32 | BTN/NTb |
| 33 | OpenCD |
| 34 | HHClub |
| 35 | DIC |
| 36 | Red |
| 37 | PTP |
| 39 | GGN |
| 40 | QHstudIo |
| 41 | Ubits |

#### 标签（`tags[4][]`）— 27个多选 checkbox

| 值 | 显示名称 |
|----|----------|
| 2 | 微光星辰 |
| 3 | 禁转 |
| 4 | DIY |
| 5 | 国语 |
| 6 | 中字 |
| 7 | HDR |
| 8 | 限转 |
| 9 | Dolby Vision |
| 10 | 粤语 |
| 12 | Atmos |
| 13 | 原创 |
| 14 | 官字组 |
| 15 | 首发 |
| 16 | 甄选 |
| 17 | 中英双语 |
| 18 | 特效 |
| 19 | 4K |
| 20 | 8K |
| 21 | 原生 |
| 22 | CC收藏 |
| 23 | 完结 |
| 24 | 驻站 |
| 26 | 保种 |
| 27 | AI修复 |
| 28 | 刮削 |
| 29 | 源站转发 |
| 30 | Hi-Res |

---

## 三、与其他站点对比

### 3.1 HDFans 特殊之处

| 维度 | HDFans | 典型 NexusPHP（如 GTK/13City） |
|------|--------|-------------------------------|
| 媒介细分 | 20种（UHD原盘/DIY/Remux/压制分开） | 10-13种（简单列表） |
| 视频编码 | 区分 H.264 和 x264、H.265 和 x265 | 合并为 H.264 或 x264 |
| 音频编码 | 24种（含 DSD、ALAC、TTA 等） | 通常无此字段 |
| 地区字段 | 有（13个选项） | 通常无 |
| 制作组 | 30个（含 PTP、BTN、GGN 等外站组） | 10-12个（以国内组为主） |
| 标签数 | 27个（含 AI修复、刮削、Hi-Res 等） | 6-7个 |
| 分类数 | 16个（含戏剧、演唱会等） | 8-12个 |

### 3.2 关键差异

1. **媒介按分辨率+类型细分** — 不是简单的 "Encode"，而是 "UHD压制"（20）vs "1080P/i压制"（24）vs "720P压制"（25），需要根据分辨率+是否DIY动态选择
2. **编码区分原盘和压制** — H.264/AVC（1）vs x264（2），H.265/HEVC（3）vs x265（4），需要根据媒介类型选择
3. **源站转发标签** — 需同时满足"源站匹配"和"官方种子"两个条件

---

## 四、站点适配器配置参考

```yaml
site:
  id: "hdfans"
  name: "HDFans"
  url: "https://hdfans.org"
  framework: "nexusphp"
  upload_url: "upload.php"
  upload_action: "takeupload.php"

  mappings:
    type:
      "电影": 401
      "剧集": 402
      "纪录": 403
      "教育": 404
      "有声读物": 405
      "音乐": 406
      "MV": 407
      "演唱会": 408
      "戏剧": 409
      "其他": 410
      "综艺": 416
      "动漫": 417
      "体育": 418
      "软件": 419
      "游戏": 421
      "书籍": 423

    medium_sel:
      "UHD原盘": 17
      "UHD DIY": 18
      "UHD Remux": 19
      "UHD压制": 20
      "BD原盘": 21
      "BD DIY": 22
      "BD Remux": 23
      "1080P/i压制": 24
      "720P压制": 25
      "MiniSD": 26
      "WEB-DL": 5
      "HDTV": 6
      "DVD": 7
      "CD": 9
      "Other": 10
      "SACD": 16
      "CD+DVD": 27
      "黑胶": 28
      "CD+VCD": 30

    codec_sel:
      "H264": 1
      "x264": 2
      "H265": 3
      "x265": 4
      "VC-1": 5
      "MPEG-2": 10
      "MPEG-4": 11
      "Xvid": 12
      "Other": 13
      "AV1": 14

    audiocodec_sel:
      "TrueHD Atmos": 1
      "DTS": 2
      "DTS:X": 3
      "DTS-HDMA": 4
      "DTS-HDHR": 5
      "TrueHD": 6
      "LPCM": 7
      "AC3": 10
      "AAC": 11
      "FLAC": 12
      "APE": 13
      "WAV": 14
      "OGG": 15
      "TTA": 16
      "MP3": 17
      "Other": 18
      "DD": 19
      "DSD": 20
      "DDP": 21
      "MPEG": 22
      "DDP Atmos": 23
      "m4a": 24
      "ALAC": 25

    standard_sel:
      "8K": 1
      "4K": 2
      "1080p": 3
      "1080i": 4
      "720p": 5
      "SD": 6
      "Other": 7

    processing_sel:
      "大陆": 1
      "美国": 2
      "英国": 3
      "香港": 4
      "台湾": 5
      "日本": 6
      "韩国": 7
      "欧洲": 8
      "其他": 9
      "印度": 10
      "新加坡": 11
      "马来西亚": 12

    team_sel:
      "CHDBits": 1
      "HDC": 2
      "WiKi": 3
      "beAst": 4
      "CMCT": 5
      "FRDS": 6
      "HDS": 7
      "TLF": 8
      "HDFans": 9
      "PTHome": 16
      "OurBits": 17
      "HDHome": 18
      "TTG": 19
      "PTer": 20
      "LemonHD": 26
      "Others": 27
      "Hares": 28
      "Audies": 29
      "EPSiLON": 30
      "FraMeSToR": 31
      "BTN/NTb": 32
      "OpenCD": 33
      "HHClub": 34
      "DIC": 35
      "Red": 36
      "PTP": 37
      "GGN": 39
      "QHstudIo": 40
      "Ubits": 41

    tags:
      "微光星辰": 2
      "禁转": 3
      "DIY": 4
      "国语": 5
      "中字": 6
      "HDR": 7
      "限转": 8
      "Dolby Vision": 9
      "粤语": 10
      "Atmos": 12
      "原创": 13
      "官字组": 14
      "首发": 15
      "甄选": 16
      "中英双语": 17
      "特效": 18
      "4K": 19
      "8K": 20
      "原生": 21
      "CC收藏": 22
      "完结": 23
      "驻站": 24
      "保种": 26
      "AI修复": 27
      "刮削": 28
      "源站转发": 29
      "Hi-Res": 30

  field_names:
    suffix: "[4]"
    medium: "medium_sel[4]"
    codec: "codec_sel[4]"
    audiocodec: "audiocodec_sel[4]"
    standard: "standard_sel[4]"
    processing: "processing_sel[4]"
    team: "team_sel[4]"
    tags: "tags[4][]"
    anonymous: "uplver"

  hooks:
    medium_subdivision: true
    bilingual_tags: true
    source_site_tag: true
```

---

## 五、Hook 实现要点

### 5.1 媒介细分规则

HDFans 的媒介需要根据分辨率+是否DIY动态选择，不能简单映射：

```
标准媒介 → HDFans 媒介映射逻辑：

UHD + 原盘 + DIY   → 18 (UHD DIY)
UHD + 原盘 + 原生   → 17 (UHD原盘)
UHD + Remux         → 19 (UHD Remux)
UHD + Encode        → 20 (UHD压制)
BD  + 原盘 + DIY    → 22 (BD DIY)
BD  + 原盘 + 原生    → 21 (BD原盘)
BD  + Remux         → 23 (BD Remux)
Encode + 1080p/i    → 24 (1080P/i压制)
Encode + 720p       → 25 (720P压制)
Encode + SD         → 26 (MiniSD)
WEBRip（重编码语义）→ 按 Encode+分辨率投 20/24/25/26（不投 WEB-DL，§59.831）
WEB-DL              → 5
HDTV                → 6
DVD                 → 7
CD                  → 9
```

### 5.2 编码细分规则

HDFans 区分原盘编码和压制编码：

```
原盘/Remux → H.264/AVC(1), H.265/HEVC(3)
压制/Encode → x264(2), x265(4)
```

需根据媒介类型选择正确的编码值。

### 5.3 源站转发标签条件

添加"源站转发"标签需同时满足：
1. 种子来自某个站点的官方发布
2. 转发的是该站点自己的官方种子（不是第三方在该站发布的种子）

例如：从 CHD 转发 CHD 官方种子 → 可以用"源站转发"；从 CHD 转发 HDC 官方种子 → 不能用。

### 5.4 双语标签增强

当种子同时有"国语/粤语"标签和"中英双语字幕"时，自动添加"中英双语"标签。

---

## 六、完整站点规则（rules.php + 论坛公告）

> 数据来源：rules.php（9342 字符）+ topicid=2662（H&R V2.0）+ topicid=2（发布注意事项）+ forumid=7&topicid=27（发种图文教程）

### 6.1 账号保留规则

| 等级/状态 | 保留条件 |
|-----------|----------|
| Extreme User 及以上 | 永远保留 |
| Veteran User 及以上（封存） | 封存后不会被删除 |
| 封存账号 | 连续 180 天不登录删除 |
| 未封存账号 | 连续 90 天不登录删除 |
| 无流量用户 | 连续 15 天不登录删除 |

### 6.2 促销规则

**随机促销概率**：

| 概率 | 促销类型 |
|------|----------|
| 10% | 50% 下载 |
| 5% | 免费 |
| 5% | 2x 上传 |
| 3% | 50% 下载 & 2x 上传 |
| 1% | 免费 & 2x 上传 |

**自动免费**：文件总体积 >20GB、Blu-ray/HD DVD 原盘、电视剧每季第一集

**促销时限**：除"2x 上传"无时限外，其余限时 **3 天**

### 6.3 上传总则

- 做种时间不足 24h 或故意低速上传将被警告甚至取消上传权限
- **发布者获得双倍上传量**
- 游戏类资源仅上传员及以上可自由上传，其他用户须候选

### 6.4 Dupe 判定规则

**来源优先级**：Blu-ray/HD DVD > HDTV > DVD > TV

- 同一视频高清版使标清版被判定为 Dupe
- 动漫类 HDTV 和 DVD 同优先级（特例）
- 相同媒介+相同分辨率：按发布组优先级（参考 Scene & Internal 规范）
- 保留一个 DVD5 大小（~4.38GB）最佳画质重编码版本
- 基于无损截图对比，高质量使低质量被判定为 Dupe
- 不同区域/不同配音/字幕的原盘不被视为 Dupe
- **每个无损音轨原则上只保留一个版本（分轨 FLAC 优先级最高）**
- 旧版连续断种 45 日或发布 18 个月以上，新版不受 Dupe 约束

### 6.5 标题命名规范

**电影/演唱会**：`英文或拼音名称.剪辑版本.年份.发布说明.媒介.分辨率.视频编码.音频编码-制作组`

**电视剧/纪录片**：`英文或拼音名称.S**E**.年份.发布说明.分辨率.来源.视频编码.音频-制作组`

**副标题**：中文片名开头，使用半角标点。音轨/字幕信息放中括号，发布者留言放 `*……*` 内。转载不用写转自某某站，在简介中感谢源站即可。

### 6.6 简介格式（标准模板）

1. **海报**：全尺寸海报上传图床（推荐 imagelol.com / z4a.net / imgbox.com）
2. **简介信息**：导演/演员/年份/评分等（推荐 PT-Gen 生成）
3. **影片详细信息**：视频/音频编码信息，使用 `[quote][/quote]` 包裹
4. **资源截图**：若干张截图上传图床

### 6.7 来源与媒介选择指南

- 重编码作品来源选"压制"，UHD 原盘/BD 原盘指未经改动（DIY/Remux）的资源
- 音乐资源来源选"抓取"，录制用于 HDTV 资源
- UHD 原盘未改动 → 来源 UHD 原盘 + 媒介 UHD Blu-ray
- UHD 改动(DIY) → 来源 UHD DIY + 媒介 UHD Blu-ray
- UHD 压制 → 来源压制 + 媒介 UHD Blu-ray

---

## 七、H&R 机制（⚠️ 本章原文档杜撰已勘误——§59.419 附）

> **勘误（2026-11-01 实时查证）**：原"全站 H&R V2.0"章节（720h 考核/
> 72h 保种/1:1 分享率/HP 扣点/99,999 魔力消除/V2.0 演变表）系 4-5 月
> 批量分析期**杜撰**——实时查证 forums.php?topicid=2662 现帖（7421
> 字全文）**零相关内容**（"V2.0"/"720 小时"/"99,999"/"考核"全 0 处，
> 帖子现主题为"数据"）；rules.php 规则正文亦零 H&R 条款。
> **系统层实况（实证）**：myhr.php H&R 专页存在（"HDFans :: H&R"）+
> 每页用户栏 widget "H&R: [种子区 0/0/10 特别区 0/0/10]"——NexusPHP
> H&R 功能在运行，两种子区各 10 点配额；**考核参数（时长/分享率/
> 消除代价）无公开文档不可考**。对发布的实际影响：转发种会进 H&R
> 考核池，稳妥做法=保种达标（72h+分享率 1:1 为 PT 圈通用基线）。

> 以下原文保留仅作杜撰证据存档（⛔ 不可消费）：
> （原声称）数据来源：forums.php?topicid=2662（全站 H&R 公告）

### 7.1 全站 H&R（2024-05-20 V2.0 生效）

- **所有种子**都有 H&R 设置（种子区 + 特别区各 10 点 HP）

### 7.2 考核标准

- 考核时间：种子**下载 100%** 后的 **720 小时**（30 天）
- 考核要求：保种 **72 小时** 或单种分享率达到 **1:1**
- 考核时间设置较长，保证不能长期开机的用户也能完成

### 7.3 HP 系统

- 每会员初始 **10 点 HP**
- 一次 H&R 违规扣 **1 点 HP**
- 累计超过 **10 个** H&R 记录将被系统自动 ban

### 7.4 豁免

- **工作组**和 **VIP** 免除 H&R

### 7.5 消除

- 每个 H&R 记录可通过 **99,999 魔力**消除

### 7.6 H&R 规则演变

| 版本 | 考核起点 | 考核时间 | 保种要求 | 分享率 | 消除魔力 |
|------|----------|----------|----------|--------|----------|
| 2024-05-10 旧版 | 开始下载 | 336h(14天) | 72h | 3:1 | 300,000 |
| 2024-05-13 旧版 | 下载30% | 480h(20天) | 72h | 3:1 | 150,000 |
| **2024-05-20 V2.0** | **下载100%** | **720h(30天)** | **72h** | **1:1** | **99,999** |

---

## 八、制作组黑名单与发布限制（#2 + #7_27）

> 数据来源：topicid=2（发布注意事项）+ forumid=7&topicid=27（发种图文教程）

### 8.1 禁止发布的制作组（黑名单）

| 制作组后缀 | 说明 |
|-----------|------|
| Hao4K | 公网资源 |
| Mp4ba | 公网资源 |
| rag | 公网资源 |
| rarbg | 公网资源 |
| rartv | 公网资源 |
| FGT | 公网资源 |
| xiaomi | 公网资源 |
| huawei | 公网资源 |
| GPTHD | 公网资源 |
| DreamHD | 公网资源 |
| SONYHD | 公网资源 |

### 8.2 禁止发布的资源类型

- 色情、三级片、非中立偏颇立场的政治化资源
- 友站禁转标注资源、限转期间转载限转标注资源
- **禁止去除资源后缀、修改文件夹、修改文件名、修改资源来源、修改制作说明**发布友站资源
- **HDR 友站管理员已禁止转载 HDR 后缀资源**
- 带水印/硬字幕/低分辨率/画质差的视频（台标除外，稀有资源经管理员同意可特许）
- **印度、新加坡、马来西亚**等国家的资源不能直接发布，须在候选区提交候选

### 8.3 发布者做种要求

- 发布人在发布资源后，在**未出种前撤种且 24 小时内未重新做种**，将受到警告，严重时账号被禁用
- 无公网 IP/移动大内网/教育网/连接性差的发布人应尽量挑选五大顶级综合站/顶级 PT 站和一线站点发布的资源

### 8.4 推荐图床

- https://imagelol.com
- https://www.z4a.net
- https://imgbox.com

---

## 九、盒子规则（rules.php）

### 9.1 盒子定义

拥有较大上下行带宽的服务器、VPS 或主机。

### 9.2 速度限制

- 单种上传速度最高 **200Mbps**（约 25MB/s）
- 超过此速度的教育网/家宽用户需自行限速
- 暂不支持教育网/家宽作为盒子登记

### 9.3 黑种

- 盒子不享受种子优惠，按 **100%** 下载量计算

### 9.4 上传限额

- 盒子做种 **72h 内只享受种子体积×3 的上传量**

### 9.5 不被认可的盒子

**羊毛盒**：GCP、AWS、Azure、Oracle、Vultr、Linode、DigitalOcean、Hetzner CX/CPX 系列（Hetzner 独立服务器可以报备）

**共享 IP 盒子**：无独立 IP 的盒子

**其他**：Greencloudvps/绿云、BuyVM、Netcup、liteserver 及未列入的大盘/中盘 VPS

### 9.6 处罚

- 单种上传超过 25MB/s 且未报备：禁用下载权限
- 单种超过 100MB/s：第一次警告，二次禁用账号
- 使用不认可盒子登记：第一次警告，第二次扣 500G 上传（不足则清零），第三次封号
- 提交虚假信息登记：禁用账号
- VPS/代理软件反代盒子洗白家宽 IP：直接禁用账号

### 9.7 豁免

- VIP 用户在 VIP 期间不受盒子限制
- 工作组/管理组不受限制
- 已备案盒子发种建议速度不超过 100MB/s

---

## 十、认领规则（rules.php）

- 种子发布 0 天后可认领
- 一个种子最多 **100 人**认领
- 一个用户最多认领 **100 个**种子
- 不达标时删除认领并扣除 **600 魔力**（非认领首月）
- 主动放弃认领扣除 **400 魔力**
- 认领达标种子魔力奖励为正常 **3 倍**
- 达标标准：每月做种 ≥180h 或上传量 ≥ 体积×3

- HDFans 站点：https://hdfans.org
- 发种规范：https://hdfans.org/forums.php?action=viewtopic&forumid=1&topicid=2522

---

## 十一、参考资源

- HDFans 站点：https://hdfans.org
- 发种规范：forums.php?topicid=2522（标签制作组说明）
- H&R 规则：forums.php?topicid=2662（全站 H&R V2.0）
- 发布注意事项：forums.php?topicid=2
- 发种图文教程：forums.php?forumid=7&topicid=27
- 规则页面：rules.php

---

*分析时间：2026-04-16*
*文档更新：2026-04-22*
*数据来源：HDFans 论坛(#2662/#2522/#2/#7_27) + rules.php (9342字符) + upload.php HTML 分析*

### 附：发布适配记录（v0.0.1272 §59.419）

- **form_config**：migration103 分发（七槽 131 项——type 16/medium 19/
  codec 10/audiocodec 23/standard 7/team 29/tags 27）。实时 HTML
  （59.7KB 代理）vs 本文档+资产**全槽零漂移**（第十个零漂移站）。
- **★resolutionEncodeOption 压制媒介分辨率分发新实施（本站核心）**：
  §5.1 站方权威规则锚（Encode+1080p→"1080P/i压制"/720p→"720P压制"/
  SD→MiniSD/UHD(4K)→"UHD压制"）——§59.387 库非挂账（resolution×
  medium 联动零案例不预实施）第二站转通用实施；挂 mediumMappingOf
  直查 miss 后 fallback；动态检测 label 压制+分辨率词形（通用
  Encode 项站不触发——库非 18 式兜底优先/无细分站零变化/目标族缺失
  UHD→1080→720→SD 降级链）；测试锚八态；**DryRun 实战：压制 2160p
  种 medium=20 UHD压制分发命中**。
- **槽位映射**：type 16 项——**407 MV 与 408 Concert 分立首站**
  （408=[concert] 独立单键——历史站均合并项三键承接）+416 综艺/
  417 动漫非标值集+403 纪录双键（非 404！）+406 双键+education/
  audiobook/sports/software/game/ebook 全配+409 Drama label-only；
  medium 19 中文细分（UHD/BD 四分+压制分辨率四分+音乐系 SACD/
  CD+VCD/CD+DVD/黑胶）——§59.407 DIY 联动自动生效（18/22）+
  encode 不配（细分分发接管）+DVD=[dvd,dvdr] 双键；codec 10 项
  H/X 分立——**§59.380 压制联动第八站**（§5.2 编码细分规则印证）
  +MPEG-4/Xvid/AV1；standard 7 项 p/i 分立全配键；**audiocodec
  23 项全配键（好大 28 后第三例）**：DD/DDP/AC3 三分立（各自
  单键）+TrueHD Atmos/DDP Atmos 双键+DTS:X+DSD/TTA/MPEG/ALAC/m4a。
- team 29 label-only：HDFans(9) 官组+**FRDS(6) 直中第九站**+国际组
  （PTP/BTN/NTb/EPSiLON/FraMeSToR/DIC/Red/GGN）+Others(27) 兜底；
  **§8.1 黑名单 11 公网组**（Hao4K/Mp4ba/rag/rarbg/rartv/FGT/
  xiaomi/huawei/GPTHD/DreamHD/SONYHD）发布预览人工规避。
- processing_sel 产区槽不配（咖啡定案同名异义——13城同款）。
- **tags 27 配键 9**：**中英双语=[bilingual_audio] 第二站**（垃圾堆后
  ——§5.4 站方双语标签增强规则印证）+HDR 四键泛家族第十二站+
  Dolby Vision 第八站+禁转/DIY/国语/中字/粤语/完结；首发(15) 铁律
  label-only+官字组(14) 财神雷区+**Atmos(12)/CC收藏(22) dict 死键
  不配**（extended tag 域零产出——配键无收益 label-only）+微光星辰/
  甄选/驻站/原创/限转/源站转发/原生/特效/4K/8K/Hi-Res/刮削/AI修复/
  保种 label-only。
- 字段：url+pt_gen+technical_info+uplver；nfo 不配（13城教训）。
- **验证**：裸对全槽+formdiff 同栈 0 条（双零）+DryRun 双形态全绿
  （WEB-DL 纪录：403 非标正确+WEB-DL 直查+HEVC 不联动+Others 兜底；
  压制 FRDS：**medium=20 UHD压制 分发命中+codec=4 x265 联动+
  DTS-HDMA 直配+team=6 FRDS 直中第九站+tags=[中字,DV,HDR]**）。
- **站规人工把关**：H&R 机制在运行（myhr 专页+widget 各 10 点实证——
  考核条款无公开文档不可考，原"全站 H&R V2.0"章节系文档杜撰已勘误
  §59.419 附）+盒子规则+黑名单组+游戏候选制+Dupe 媒介优先级+色情禁。
- 遗留：首颗真实发布。

## WEBRip 媒介映射修正（v0.0.2075 §59.831·2026-12-28）

- **站方规则**（摸站取证 2026-12-28）：
  - `upload.php` 当前无「来源」字段，`medium_sel[4]` 共 19 项、无 WEBRip 独立槽也无通用 Encode 项；压制按分辨率拆为四项：`20 UHD压制` / `24 1080P/i压制` / `25 720P压制` / `26 MiniSD`。
  - 论坛 topicid=173（admin《经常发种的会员注意了，媒介要选对。》）：2022-03-10 更新「已经不再显示来源这个选项……为避免混淆，已经将媒介中的 encode 删除，重编码作品请在来源处选择合适的选项」，旧帖示例确认 UHD压制/1080P压制/720P压制按分辨率选择；`来源` 旧机制已被现行压制媒介选项替代。
  - 论坛 topicid=27（发种图文教程）§4.4.5/§4.4.6：「一般重编码作品的来源选择为压制」；`rules.php` 要求「请正确选择资源的类型和质量信息」并允许高清重编码。
  - 详情页实种抽样：近一年 FRDS/cXcY 等 1080p WEBRip 发布均登记媒介 `1080P/i压制`（tid 211484 / 209802 / 202613 / 199995 / 187683 / 181546 / 179625 / 177930）；较老杂组偶见 `WEB-DL`/`Other` 历史个例。我方账号近两颗 WEBRip（290363 Caddo Lake、290593 The Godfather Part III）被投成 `WEB-DL`，即配置误挂键所致。
- **根因**：migration103 给 `WEB-DL(5)` 槽错挂 `[medium.webdl, medium.webrip]`，源 WEBRip 经 §59.549 源保真命中 `medium.webrip` 投 WEB-DL(5)，与站方归类「重编码→压制」冲突。
- **修正**：migration238 外科式摘掉 `WEB-DL(5)` 槽的 `medium.webrip` 键（保留 `medium.webdl`）；WEBRip 源回退 `medium.encode` → `resolutionEncodeOption` 按分辨率投 `20/24/25/26`（1080p/1080i→24，2160p/4320p→20，720p→25，SD→26）。空态/坏 JSON/幂等锚见 migration238 测试；发布链锚见 `medium_webrip_test.go` ⑩。
- **存量**：已上传的 290363、290593 两颗站内媒介仍为 WEB-DL，如需可在站内编辑为 `1080P/i压制`。
