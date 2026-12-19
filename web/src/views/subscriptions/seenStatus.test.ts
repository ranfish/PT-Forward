import { describe, expect, it } from 'vitest'
import zhCN from '../../locales/zh-CN.json'
import en from '../../locales/en.json'

// §59.752/V-1958-01/V-1965-05 锚：seenStatusLabel 对象节点完整性
// （t() 返回 key 字符串的回归防线——对象结构是 tm() 取回的前提）。
describe('seenStatusLabel locale 对象', () => {
  it('zh-CN 对象节点含五值', () => {
    const labels = (zhCN as unknown as Record<string, Record<string, Record<string, string>>>).subscription?.seenStatusLabel
    expect(labels).toBeDefined()
    expect(labels!.seen).toBe('已见')
    expect(labels!.pushed).toBe('已推送')
    expect(labels!.expired).toBe('已过期')
    expect(labels!['skipped_rule']).toBe('规则跳过')
    expect(labels!.blocked).toBe('已拦截')
  })
  it('en 对象节点同构', () => {
    const labels = (en as unknown as Record<string, Record<string, Record<string, string>>>).subscription?.seenStatusLabel
    expect(labels).toBeDefined()
    expect(Object.keys(labels!).sort()).toEqual(['blocked', 'expired', 'pushed', 'seen', 'skipped_rule'])
  })
})
