import { describe, expect, it } from 'vitest'
import { extractSyncWarning } from './syncStatsWarning'

// §59.830: 单站统计同步失败时后端降级返回 { site, syncWarning }（HTTP 200）——
// 前端不得吞掉 syncWarning 而无条件提示「同步成功」。
describe('extractSyncWarning §59.830', () => {
  it('降级响应 { site, syncWarning } → 提取警告文本', () => {
    expect(extractSyncWarning({ site: { id: 1, name: '猫' }, syncWarning: 'cookie 已失效' })).toBe('cookie 已失效')
  })
  it('正常站点响应（无 syncWarning 字段）→ 空串（调用方走成功提示）', () => {
    expect(extractSyncWarning({ id: 1, name: '猫', domain: 'pterclub.net' })).toBe('')
  })
  it('异常/空输入与非字符串警告 → 空串且不抛错', () => {
    const cases: unknown[] = [null, undefined, 'x', 1, [], {}, { syncWarning: 123 }, { syncWarning: null }, { syncWarning: '' }]
    for (const v of cases) {
      expect(extractSyncWarning(v)).toBe('')
    }
  })
})
