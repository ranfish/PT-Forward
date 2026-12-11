import { describe, it, expect } from 'vitest'
// @ts-expect-error — SFC 单文件组件导入（vitest 环境已配置 vue 插件）
import { siteDetailSummary, classifySiteDetail, truncateReason } from '../AutoPublish.helpers'

// §59.680 锚：自动发布站级超时 UX 收敛——分类+摘要+截断。

describe('classifySiteDetail', () => {
  const base = { site: 'test', status: '' }

  it('pushed/pushed_existing/existing → success', () => {
    expect(classifySiteDetail({ ...base, status: 'pushed' })).toBe('success')
    expect(classifySiteDetail({ ...base, status: 'pushed_existing' })).toBe('success')
    expect(classifySiteDetail({ ...base, status: 'existing' })).toBe('success')
  })

  it('timeout keywords → timeout', () => {
    expect(classifySiteDetail({ ...base, status: 'failed', reason: '上传超时且站方复查不可用' })).toBe('timeout')
    expect(classifySiteDetail({ ...base, status: 'failed', reason: 'context deadline exceeded (Client.Timeout' })).toBe('timeout')
    expect(classifySiteDetail({ ...base, status: 'failed', reason: 'Client.Timeout exceeded while awaiting headers' })).toBe('timeout')
  })

  it('auth → auth', () => {
    expect(classifySiteDetail({ ...base, status: 'failed', reason: 'authentication failed (HTTP 403)' })).toBe('auth')
  })

  it('其它 → error', () => {
    expect(classifySiteDetail({ ...base, status: 'failed', reason: 'EOF' })).toBe('error')
    expect(classifySiteDetail({ ...base, status: 'failed', reason: 'circuit open' })).toBe('error')
  })

  it('skipped/duplicate → skipped', () => {
    expect(classifySiteDetail({ ...base, status: 'skipped', reason: 'forbidden' })).toBe('skipped')
    expect(classifySiteDetail({ ...base, status: 'duplicate' })).toBe('skipped')
  })
})

describe('siteDetailSummary', () => {
  it('统计成功/超时/失败（skipped 排除）', () => {
    const detail = JSON.stringify([
      { site: 'A', status: 'pushed' },
      { site: 'B', status: 'pushed' },
      { site: 'C', status: 'failed', reason: 'context deadline exceeded' },
      { site: 'D', status: 'failed', reason: '403' },
      { site: 'E', status: 'skipped', reason: 'forbidden' },
    ])
    const s = siteDetailSummary(detail)
    expect(s.success).toBe(2)
    expect(s.timeout).toBe(1)
    expect(s.failed).toBe(1)
    expect(s.total).toBe(4) // 5 - 1 skipped
  })

  it('空 detail → 全零', () => {
    const s = siteDetailSummary('')
    expect(s.total).toBe(0)
  })
})

describe('truncateReason', () => {
  it('≤80 保留原文', () => {
    expect(truncateReason('short error')).toBe('short error')
  })

  it('>80 截断加省略号', () => {
    const long = 'a'.repeat(100)
    const result = truncateReason(long)
    expect(result.length).toBe(81) // 80 + …
    expect(result.endsWith('…')).toBe(true)
  })

  it('空/undefined → 空串', () => {
    expect(truncateReason('')).toBe('')
    expect(truncateReason(undefined)).toBe('')
  })
})
