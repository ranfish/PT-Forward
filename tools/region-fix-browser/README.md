# region-fix-browser：浏览器控制台批量修正存量种子地区

> §59.823/824 实战沉淀——与发布链 `regionMappingOf` 同构的存量修正工具
> （拆词首国优先 → 98 键词表 → 站桶 → Other 兜底）。熊猫验证版 +
> 其它站点移植指南。

## 使用方式（熊猫）

1. pandapt.net 任意页 → F12 → Console 粘贴 `pandapt.js` 全文回车
   （Console 粘贴报 token 错时用 **Sources → Snippets** 通道——更稳）
2. 自包含·**幂等可重跑**（一致的全秒过，只改 diff 的）
3. ~30 分钟（2106 颗 × 0.7s 限速），每 100 颗打进度
4. 输出：统计 + 修正清单（table + JSON：id/原值/改后/产地）+ 失败 ID

## 判定链（与发布链同构）

```
编辑页描述「◎产地」行
  → 拆词（6 分隔符 / 、 ， , ； | 保序 = 首国优先）
  → 首词起逐词查 WORD2VAL（dict region.json 98 键词表 × 熊猫桶分配
    的预计算映射——231 词条）
  → miss 兜底 Other(6)
vs 编辑页 source_sel[4] 当前 selected（selBlock 截取法）
  → 不一致才修：form[name="edittorrent"] 全字段 FormData
    + set source_sel[4]=期望值 → POST takeedit.php
```

## 移植指南（其它站点）

定制 5 点（其余逻辑通用）：

| # | 定制点 | 熊猫值 | 移植注意 |
|---|--------|--------|---------|
| 1 | 列表端点+userid | `getusertorrentlistajax.php?userid=100226&type=uploaded`（22 页） | NexusPHP 通用形态；非 NP 站（TNode 等）需改列表方式 |
| 2 | region 字段名 | `source_sel[4]` | **字段名复用陷阱**（§59.824）——同名字段各站实义不同，先实测 upload.php 确认（tools/siteprobe `-fetch "upload.php"`） |
| 3 | 表单名 | `form[name="edittorrent"]` | NP 标准形态 |
| 4 | 提交端点 | `takeedit.php` | NP 标准形态 |
| 5 | WORD2VAL 桶映射 | 熊猫 8 桶（migration217 终态） | **每站重算**：站 value_mappings.region 的 standard_keys → dict region.json variants 展开 → 词→站值 预计算表嵌入脚本 |

WORD2VAL 生成方法（参考）：站桶键集（DB `sites.publish_form_config`）×
`internal/titleparser/dict/region.json` 的 variants 全集——每词映射到
含其 standard_key 的桶值。

## 已知坑（实战沉淀——三版迭代）

| 坑 | 修法 | 版本 |
|----|------|------|
| 澳单字误伤（`/港\|台\|澳/` 匹配「澳大利亚」误改 2） | 词表精确匹配替换正则盲扫 | v1 起废弃旧逻辑 |
| 跨 select 误匹配（selected 正则跨越整个页面） | **selBlock 截取法**：先截 `<select name="source_sel[4]">…</select>` 块再找 selected | v1 |
| Console 粘贴超长行 token 错（WORD2VAL 4.6KB 单行） | 多行化（每行 6 词条）+ Snippets 备用通道 | v2 |
| **逗号分隔产地**（「美国，英国」——拆词只按 `/` → 整串 miss → 期望值兜底成 Other=当前值 → 判一致跳过） | **6 分隔符拆词**（/ 、 ， , ； \|）——注意：PTGen JSON 数组全斜杠（摸底实证，发布链 `/` 够用），但**描述行分隔符形态多样**（读描述的修正脚本必须宽拆） | v3 |
| **英文国名**（`South Korea, United States`/`united states` 小写——词表只有中文+缩写代码，英文全名 miss → 兜底 Other 误判「一致」） | 词表补 84 英文全名（小写键）+ expectOf 英文 token **toLowerCase 查表**（CI）。**来源认知（用户定案）**：英文形态=豆影 PTGen 无豆瓣时 IMDb 反查 TMDb 路径的极少数产物（摸底 201,911 次仅 1 例实证）——**发布链正常零改动**，仅修正脚本（读描述行）需要宽形态 | v4 |
| HTTP 200 ≠ 登录态（7-15KB 登录页 vs 30KB+ 表单页） | title 判定 | siteprobe 同款 |
| 锁定种（无 source_sel） | 跳过（已审核锁定无编辑权） | v1 |

## 关联

- 词表/拆词/桶语义：`docs/31` §59.823/§59.824
- 摸底方法论：12 环境聚合（201,911 次/116 原子词/18.5% 斜杠复合串）
- 站点实测通道：`tools/siteprobe`（§59.338 真实组件离线驱动）
