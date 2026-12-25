import { describe, it, expect } from 'vitest'
import seedingRuleListSrc from './SeedingRuleList.vue?raw'

// §59.802: 删种关键词内置词前端锁定静态锚（243 反馈：关键词 tag 全可点 ×，
// 保存失败列表不回滚造成「可删除」假象）。
describe('SeedingRuleList 删种关键词内置锁定锚（§59.802）', () => {
  it('内置词 tag 不可关闭（closable 绑定 isBuiltinKeyword 取反）', () => {
    expect(seedingRuleListSrc.includes(':closable="!isBuiltinKeyword(kw)"')).toBe(true)
  })

  it('isBuiltinKeyword 依据 default_keywords（大小写不敏感）判定', () => {
    expect(seedingRuleListSrc.includes('defaultKeywords.value.some(')).toBe(true)
    expect(seedingRuleListSrc.includes('default_keywords')).toBe(true)
  })

  it('removeKeyword 防御性拦截内置词', () => {
    expect(seedingRuleListSrc.includes('if (kw !== undefined && isBuiltinKeyword(kw)) return')).toBe(true)
  })

  it('保存失败重新拉取回滚本地列表', () => {
    const catchBlock = seedingRuleListSrc.match(/saveKeywords[\s\S]*?catch \(e: unknown\) \{([\s\S]*?)\} finally/)
    expect(catchBlock, '缺 saveKeywords catch 块').toBeTruthy()
    expect(catchBlock![1].includes('await fetchUnregisteredKeywords()')).toBe(true)
  })
})
