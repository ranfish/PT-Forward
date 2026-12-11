// §59.680 自动发布站级超时 UX 收敛：站级分类/摘要/截断 helper。
// 从 AutoPublish.vue 提取为独立模块——组件与测试共用。
import { parseSiteDetail } from '@/api/autoPublish'

export function classifySiteDetail(d: { site: string; status: string; reason?: string }): string {
  if (d.status === 'pushed' || d.status === 'pushed_existing' || d.status === 'existing') return 'success'
  if (d.status === 'skipped' || d.status === 'duplicate') return 'skipped'
  const r = d.reason || ''
  if (r.includes('context deadline') || r.includes('Client.Timeout') || r.includes('上传超时')) return 'timeout'
  if (r.includes('403') || r.includes('authentication')) return 'auth'
  if (r.includes('已存在') || r.includes('duplicate')) return 'dup'
  return 'error'
}

// siteDetailSummary：站级摘要统计（成功/超时/失败——仅统计非 skipped）。
export function siteDetailSummary(detail: string): { success: number; timeout: number; failed: number; total: number } {
  const items = parseSiteDetail(detail)
  const summary = { success: 0, timeout: 0, failed: 0, total: 0 }
  for (const d of items) {
    if (d.status === 'skipped') continue
    summary.total++
    const cat = classifySiteDetail(d)
    if (cat === 'success') summary.success++
    else if (cat === 'timeout') summary.timeout++
    else summary.failed++
  }
  return summary
}

// truncateReason：长错误截断（>80 字符——tooltip 已含全文）。
export function truncateReason(reason?: string): string {
  if (!reason) return ''
  if (reason.length <= 80) return reason
  return reason.slice(0, 80) + '…'
}

