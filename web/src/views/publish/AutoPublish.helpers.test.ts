import { describe, expect, it } from 'vitest'
import { classifySiteDetail, siteDetailSummary } from './AutoPublish.helpers'

// §59.693: skipped_* 前缀族+deferred_interval 统一归跳过——原只认裸 'skipped'
// （disabled/covered/banned_group/exclusion 落兜底 error 计入失败汇总）。
describe('classifySiteDetail §59.693 前缀族归类', () => {
  it('skipped_* 四形态+顺延归跳过（不再计失败）', () => {
    // 修复前：skipped_disabled/covered/banned_group/exclusion → 'error'
    expect(classifySiteDetail({ site: 's', status: 'skipped_disabled' })).toBe('skipped')
    expect(classifySiteDetail({ site: 's', status: 'skipped_covered' })).toBe('skipped')
    expect(classifySiteDetail({ site: 's', status: 'skipped_banned_group' })).toBe('skipped')
    expect(classifySiteDetail({ site: 's', status: 'skipped_exclusion' })).toBe('skipped')
    expect(classifySiteDetail({ site: 's', status: 'deferred_interval' })).toBe('skipped')
  })
  it('既有归类不回归', () => {
    expect(classifySiteDetail({ site: 's', status: 'pushed' })).toBe('success')
    expect(classifySiteDetail({ site: 's', status: 'skipped' })).toBe('skipped')
    expect(classifySiteDetail({ site: 's', status: 'duplicate' })).toBe('skipped')
    expect(classifySiteDetail({ site: 's', status: 'failed', reason: 'x' })).toBe('error')
  })
})

describe('siteDetailSummary §59.693 失败汇总剔除配置态', () => {
  it('disabled/covered 不进失败统计', () => {
    const detail = JSON.stringify([
      { site: 'A站', status: 'skipped_disabled', reason: '站未启用发布配置' },
      { site: 'B站', status: 'skipped_covered', reason: '已有' },
      { site: 'C站', status: 'pushed' },
    ])
    const s = siteDetailSummary(detail)
    expect(s.total).toBe(1)
    expect(s.success).toBe(1)
    expect(s.failed).toBe(0)
  })
  it('deferred_interval 不进失败统计', () => {
    const detail = JSON.stringify([{ site: 'A站', status: 'deferred_interval', reason: '间隔未到' }])
    const s = siteDetailSummary(detail)
    expect(s.total).toBe(0)
  })
})
