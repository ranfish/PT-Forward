# 阳光 站点适配器设计

> **2026-12-18 改版摸站（用户定案重写）**：阳光已从 NexusPHP 改版为 **Next.js 前后端分离 + 独立 REST API** 架构。本文档协议部分为当日实测（API Key 实测通过）；「改版前调研」章节为 2026-05 NexusPHP 时代内容——**规则是否变化未验证**（主域全拦无法抓 rules）。

## 站点信息（改版后·2026-12-18 实测）

| 项目 | 值 |
|------|-----|
| 站点名称 | 阳光 |
| 主域 | sunnypt.top（Next.js/NextAuth——未认证一律 307 跳 `/auth/sign-in`） |
| **API 域** | **api.sunnypt.top**（独立子域·REST JSON） |
| **API 基址** | `https://api.sunnypt.top/api/v1/mp` |
| **认证** | **`X-API-Key` header**（43 位 token·页面名「API Key 供 MoviePilot 等外部应用使用」） |
| 认证来源 | 站点个人页生成（`X-API-Key` 不走主域 cookie——NextAuth session 与 API Key 双轨） |
| 站点角色 | 仅源站（改版后待复评——下载权限实测 `download_allowed: true`） |
| 种子规模 | total=325（2026-12-18） |
| 探测破案 | examples/MoviePilot spider（`app/modules/indexer/spider/sunnypt.py`）——12+ 形态盲试失败后由该参考实现揭晓协议 |

## API 协议（实测通过）

### 端点族

| 端点 | 方法 | 说明 |
|------|------|------|
| `/profile` | GET | 用户信息：id/username/class/level/uploaded/downloaded/ratio/bonus/seeding/leeching/unread_messages/**download_allowed** |
| `/torrents` | GET | 种子列表：分页 `page`/`page_size`（实测 100）+ 筛选 `keyword`/`media_type`/`categories` |
| `/categories` | GET | 分类清单（实测 9 项） |
| `/torrents/{id}/download-token` | GET | 下载令牌（响应 `data.download_url`——MoviePilot 配置形态消费） |

### 请求头

```
X-API-Key: <43位token>
Accept: application/json
```

### 响应格式

```json
{"code": 0, "data": {...}, "msg": "ok"}
```

### torrents 字段（实测 id=453）

| 字段 | 示例 | 说明 |
|------|------|------|
| id | 453 | 种子 ID |
| title | `Spider-Man: Brand New Day 2026 2160p iT WEB-DL H.265 DV HDR DDP5.1 Atmos-Nimbus@Sunny` | 主标题（组后缀 `@Sunny` 形态） |
| subtitle | `蜘蛛侠：崭新之日 / ... /【简繁双语字幕】` | 中文副标题（多名并列 + 尾部标注） |
| media_type | movie | movie/tv |
| category | {id: 401, name: "Movies"} | 嵌套对象 |
| size | 27285864698 | 字节 |
| created_at | 2026-10-07T09:42:42+08:00 | ISO8601 |
| seeders/leechers/completed | 62/0/143 | 做种数据 |
| imdb_id / tmdb_id | tt22084616 / 969681 | 外部 ID |
| tags | ["官方","中字","Dolby Vision","HDR"] | **中文/品牌混合值域** |
| hit_and_run | false | **逐种 H&R 布尔**（改版后有 H&R——旧调研「无 H&R」过时） |
| promotion | {is_active, up_multiplier, down_multiplier, until} | 促销结构 |
| details_url | `https://sunnypt.top/torrent/453` | 主域浏览器页（NextAuth 保护） |

### categories 值域（实测）

| id | name | media_types |
|----|------|-------------|
| 401 | Movies | movie |
| 402 | TV Series | tv |
| 403 | TV Shows | tv |
| 405 | Animations | movie, tv |
| 404 | Documentaries | unknown |
| 407 | Sports | unknown |
| 406 | Music Videos | unknown |
| 410 | HQ Audio | unknown |
| 409 | Misc | unknown |

### tags 值域（全库 325 种·普查 100 条·2026-12-18）

| 值 | 出现 | 映射建议（standard_key） |
|----|------|--------------------------|
| 官方 | 73 | official/first_release 族 |
| 中字 | 60 | chinese_subtitle |
| Dolby Vision | 34 | dolby_vision |
| HDR | 26 | hdr10（品牌词泛指 HDR 族） |
| 完结 | 22 | complete/ended |
| 特效 | 15 | effect/feature（站特色） |
| 国语 | 15 | chinese_audio |
| 动画 | 7 | animation |

**禁转调研结论**：值域**无禁转/谢绝转载标记**——325 种小站禁转机制待后续观察（改版后规则页在 NextAuth 后无法抓取）。§59.369 源站禁转必检对阳光暂以「值域无此标记」+ title/subtitle 文本扫描兜底。

## 与旧采集架构的冲突（适配工程范围）

| 旧链路 | 现状 |
|--------|------|
| RSS（torrentrss.php） | **死路**——主域全 307 |
| 详情页（details.php） | **死路**——details_url 是 NextAuth 保护页 |
| 通用 NexusPHP 引擎 | 对阳光失效（框架标记过时） |
| MI 铁证通道 | **无 MI 数据**（API 列表级）——tag_inferer 只能标题推断 |
| 描述/简介 | API 无此字段 |

**适配工程件**（用户已定启动）：
1. supported_sites.json 重建（framework=api·auth=X-API-Key·模板字段全换）
2. **API poll 采集器**（新采集形态：轮询 /torrents 增量拉取——现有 RSS+详情页双链无此形态）
3. 标签中文值域映射（官方/中字/DV/HDR/完结/特效/国语/动画）
4. 标题推断适配（无 MI——`@Sunny` 组后缀 titleparser 兼容性验证）
5. hit_and_run 逐种标记消费（H&R 判定新通道）

## 改版前调研（2026-05·NexusPHP 时代——规则现状未验证）

> 主域 rules 页已随改版不可达。以下规则是否仍然有效未知（供历史参考）。

### 站点信息（旧）

| 项目 | 值 |
|------|-----|
| 框架 | NexusPHP（已过时） |
| 建站 | 2024 年 |
| 候选制 | User 等级需走候选区（改版后未验） |
| H&R | 无（**改版后 API 有逐种 hit_and_run——过时**） |
| 认领系统 | 无 |

### 促销规则（旧调研）

- 随机促销 + >20GB 自动 Free + 蓝光原盘自动 Free + 1 个月后永久 2X
- 发布者双倍上传量
- 改版后 promotion 结构化字段在位（up/down multiplier + until）——机制可能保留

### 标题命名规范（旧调研）

- 电影类：`[中文名] 英文名 年份 分辨率 来源 编码-发布组`（中文前缀形态）
- 副标题：中文信息（多名并列——改版后实测一致）

### 发布规则（旧调研）

- 禁止：总体积 <100MB / 标清 upscale / CAM 族 / RMVB / 有损音频 / RAR / 硬盘版游戏
- Dupe：Blu-ray > HDTV > DVD > TV；断种 45 日或 18 个月可重发
- 打包规则与学校站一致（同一模板族）

### 与学校站的旧差异

无 H&R〔过时〕/无认领/有管理组退休待遇/标题含中文前缀
