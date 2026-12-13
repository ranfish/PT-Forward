import { describe, expect, it } from 'vitest'
import { classifySiteDetail, latestSiteDetail, siteDetailSummary } from './AutoPublish.helpers'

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
  // §59.693 复审核 V-1887-01 负锚：duplicate 跳过〔原两处列举漂移——
  // summary 侧漏列→classifySiteDetail 'skipped' 落计数 else 计 failed〕。
  it('duplicate 不进失败统计（V-1887-01 负锚）', () => {
    const detail = JSON.stringify([{ site: 'D站', status: 'duplicate', reason: '站上已有' }])
    const s = siteDetailSummary(detail)
    expect(s.total).toBe(0)
    expect(s.failed).toBe(0)
  })
  // 复审核建议 3：多状态混排汇总锚——防跳过/成功终态分类漂移。
  it('多状态混排汇总（existing/duplicate/failed/pushed 混合）', () => {
    const detail = JSON.stringify([
      { site: 'A站', status: 'existing' },
      { site: 'B站', status: 'duplicate' },
      { site: 'C站', status: 'pushed_existing' },
      { site: 'D站', status: 'failed', reason: 'boom' },
      { site: 'E站', status: 'pushed' },
      { site: 'F站', status: 'deferred_interval', reason: '间隔' },
    ])
    const s = siteDetailSummary(detail)
    expect(s.total).toBe(4)
    expect(s.success).toBe(3) // existing+pushed_existing+pushed
    expect(s.failed).toBe(1)
    expect(s.timeout).toBe(0)
  })
})

// §59.696: 按站取最新行——detail 累积数组的多轮轨迹（第一轮+R 段重试轮）
// 展示/汇总消费「当前态」。
describe('latestSiteDetail §59.696 按站取最新', () => {
  it('同站多行取最新（第一轮 failed+重试轮 duplicate→一行 duplicate）', () => {
    const detail = JSON.stringify([
      { site: '站X', status: 'failed', reason: '超时误报' },
      { site: '站Y', status: 'pushed' },
      { site: '站X', status: 'duplicate' },
    ])
    const rows = latestSiteDetail(detail)
    expect(rows).toHaveLength(2)
    const x = rows.find((r) => r.site === '站X')
    expect(x?.status).toBe('duplicate')
  })
  it('summary 不双计同站多行', () => {
    const detail = JSON.stringify([
      { site: '站X', status: 'failed', reason: '超时' },
      { site: '站X', status: 'failed', reason: '超时2' },
    ])
    const s = siteDetailSummary(detail)
    expect(s.failed).toBe(1)
    expect(s.total).toBe(1)
  })
  it('簇级行〔site=""〕同规则取最新', () => {
    const detail = JSON.stringify([
      { site: '', status: 'waiting_artifacts', reason: 'missing: screenshots' },
      { site: '', status: 'skipped', reason: 'forbidden' },
    ])
    const rows = latestSiteDetail(detail)
    const flow = rows.find((r) => r.site === '')
    expect(flow?.status).toBe('skipped')
  })
})
