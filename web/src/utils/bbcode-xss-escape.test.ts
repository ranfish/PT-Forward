import { describe, it, expect } from 'vitest'
import { parseBBCode } from './bbcode'
import bbcodeSrc from './bbcode.ts?raw'
import crossSeedSrc from '../views/publish/CrossSeedPanel.vue?raw'

// ============ 审计 49 刀2 · A 层静态形态锚（S1-S3） ============

describe('BBCode XSS 转义静态锚（审计 49 刀2）', () => {
  it('S1：初始转义包含双引号与单引号实体映射（在标签替换之前）', () => {
    const escapeBlock = bbcodeSrc.match(/先转义[\s\S]*?let html = text([\s\S]*?)\[quote\]/)
    expect(escapeBlock, 'S1: 找不到初始转义块（结构变化需复核）').toBeTruthy()
    const block = escapeBlock![1]
    expect(block.includes(`.replace(/"/g, '&quot;')`), 'S1: 缺双引号转义').toBe(true)
    expect(block.includes(`.replace(/'/g, '&#39;')`), 'S1: 缺单引号转义').toBe(true)
    expect(block.includes(`.replace(/&/g, '&amp;')`), 'S1: & 转义被误删').toBe(true)
    expect(block.includes(`.replace(/</g, '&lt;')`), 'S1: < 转义被误删').toBe(true)
    expect(block.includes(`.replace(/>/g, '&gt;')`), 'S1: > 转义被误删').toBe(true)
  })

  it('S2：[url]/[url=]/[img] 三替换仍存在（转义前置后属性不可逃逸）', () => {
    expect(bbcodeSrc.includes('\\[url\\](https'), 'S2: [url] 替换被误删').toBe(true)
    expect(bbcodeSrc.includes('[url=(https'), 'S2: [url=] 替换被误删').toBe(true)
    expect(bbcodeSrc.includes('\\[img\\](https'), 'S2: [img] 替换被误删').toBe(true)
    // 受限字符集标签保持（审计刀1 第 3 条）
    expect(bbcodeSrc.includes('[size=(\\d+)\\]'), 'S2: size 受限捕获被改宽').toBe(true)
    expect(bbcodeSrc.includes('[color=([#\\w]+)\\]'), 'S2: color 受限捕获被改宽').toBe(true)
    expect(bbcodeSrc.includes('[align=(center|left|right)\\]'), 'S2: align 枚举被改宽').toBe(true)
  })

  it('S3：CrossSeedPanel 仍只有一个 v-html 汇聚点且来自 parseBBCode', () => {
    const vhtmlCount = (crossSeedSrc.match(/v-html/g) || []).length
    expect(vhtmlCount, 'S3: v-html 汇聚点数量变化（新增汇聚点需评估）').toBe(1)
    expect(crossSeedSrc.includes('parseBBCode'), 'S3: 汇聚点数据不再来自 parseBBCode').toBe(true)
  })
})

// ============ 审计 49 刀2 · B 层行为锚（B1-B4） ============

describe('BBCode XSS 转义行为锚（审计 49 刀2）', () => {
  it('B1：[img] 属性注入——引号实体化·不含独立 onerror 属性', () => {
    const out = parseBBCode('[img]https://evil.example/x.png"onerror="alert(1)[/img]')
    expect(out.includes('&quot;onerror=&quot;'), 'B1: 双引号未实体化（逃逸回归）').toBe(true)
    expect(/onerror\s*=\s*"/.test(out.replace(/&quot;/g, '§')), 'B1: 存在可执行的 onerror 属性形态').toBe(false)
  })

  it('B2：[url] 与 [url=] 属性注入——不含独立 onmouseover 属性', () => {
    const out1 = parseBBCode('[url]https://evil.example/"onmouseover="alert(document.domain)[/url]')
    const out2 = parseBBCode('[url=https://evil.example/"onmouseover="alert(1)]click[/url]')
    for (const out of [out1, out2]) {
      expect(out.includes('&quot;onmouseover=&quot;'), 'B2: 双引号未实体化（逃逸回归）').toBe(true)
      expect(/onmouseover\s*=\s*"/.test(out.replace(/&quot;/g, '§')), 'B2: 存在可执行的 onmouseover 属性形态').toBe(false)
    }
  })

  it('B3：合法输入输出与整改前逐字节一致（基线固化）', () => {
    // 基线输出在整改前固化（转义 `"` 不影响无引号合法输入）
    expect(parseBBCode('[img]https://x/y.png[/img]')).toBe('<img src="https://x/y.png" style="max-width:100%;border-radius:4px;margin:4px 0" />')
    expect(parseBBCode('[url]https://x[/url]')).toBe('<a href="https://x" target="_blank" rel="noopener">https://x</a>')
    expect(parseBBCode('[url=https://x]text[/url]')).toBe('<a href="https://x" target="_blank" rel="noopener">text</a>')
    expect(parseBBCode('[b]bold[/b][i]it[/i][u]ul[/u]')).toBe('<strong>bold</strong><em>it</em><u>ul</u>')
    expect(parseBBCode('[size=5]s5[/size][color=#ff0000]red[/color]')).toBe('<span style="font-size:24px">s5</span><span style="color:#ff0000">red</span>')
    expect(parseBBCode('[align=center]a[/align]')).toBe('<div style="text-align:center">a</div>')
  })

  it('B4：普通文本 & < > 转义不回归·引号文本被转义', () => {
    expect(parseBBCode('a<b>c&d')).toBe('a&lt;b&gt;c&amp;d')
    expect(parseBBCode('say "hi"')).toBe('say &quot;hi&quot;')
    expect(parseBBCode("it's")).toBe('it&#39;s')
    // 无双重转义：输入已是实体时不再二次转义之外的破坏
    expect(parseBBCode('a &amp; b')).toBe('a &amp;amp; b') // 现有 & 先转义语义保持（双重转义为既有行为·非回归）
  })
})
