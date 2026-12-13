// §59.680 自动发布站级超时 UX 收敛：站级分类/摘要/截断 helper。
// 从 AutoPublish.vue 提取为独立模块——组件与测试共用。
import { parseSiteDetail } from '@/api/autoPublish'

export function classifySiteDetail(d: { site: string; status: string; reason?: string }): string {
  if (d.status === 'pushed' || d.status === 'pushed_existing' || d.status === 'existing') return 'success'
  // §59.693: skipped_* 前缀族+deferred_interval 统一归跳过——原只认裸 'skipped'，
  // skipped_disabled/covered/banned_group/exclusion 四形态全落兜底 'error' 计入
  // 失败汇总（disabled 被计成失败的口径 bug·比明细噪音更深一层）。
  if (d.status === 'skipped' || d.status.startsWith('skipped_') || d.status === 'deferred_interval' || d.status === 'duplicate') return 'skipped'
  const r = d.reason || ''
  if (r.includes('context deadline') || r.includes('Client.Timeout') || r.includes('上传超时')) return 'timeout'
  if (r.includes('403') || r.includes('authentication')) return 'auth'
  if (r.includes('已存在') || r.includes('duplicate')) return 'dup'
  return 'error'
}

// siteDetailSummary：站级摘要统计（成功/超时/失败——跳过族不计）。
// §59.693 复审核 V-1887-01 修复：跳过判断统一走 classifySiteDetail 单源
// 〔原两处 status 列举〔classifier+summary 各一份〕——duplicate 在
// summary 侧漏列→分类 'skipped' 落计数 else 分支计 failed——列举漂移
// 被复审实证〕。
// §59.696: 先按站取最新行再统计（detail=累积数组〔§59.689 R 段的
// 重试历史数据源〕——同站多行〔第一轮+重试轮〕全量统计会双计）。
export function siteDetailSummary(detail: string): { success: number; timeout: number; failed: number; total: number } {
  const items = latestSiteDetail(detail)
  const summary = { success: 0, timeout: 0, failed: 0, total: 0 }
  for (const d of items) {
    const cat = classifySiteDetail(d)
    if (cat === 'skipped') continue
    summary.total++
    if (cat === 'success') summary.success++
    else if (cat === 'timeout') summary.timeout++
    else summary.failed++
  }
  return summary
}

// latestSiteDetail §59.696: 按站取最新行（后行覆盖——与后端
// filterRetryTargetSites 的「数组顺序遍历=后者覆盖=最新」同口径）。
// detail 是累积 append 数组（recordSiteDetail）——同站多行=多轮执行
// 轨迹（第一轮+R 段重试轮）——展示/汇总消费「当前态」：每站一行
// （最新）。簇级行（site=""）同规则取最新。轮次历史轨迹由发布日志
// 页承载（明细 popover 不再展示多轮叠加）。
export function latestSiteDetail(detail: string): Array<{ site: string; status: string; reason?: string }> {
  const items = parseSiteDetail(detail)
  const latest = new Map<string, { site: string; status: string; reason?: string }>()
  for (const d of items) {
    latest.set(d.site, d)
  }
  return [...latest.values()]
}

// truncateReason：长错误截断（>80 字符——tooltip 已含全文）。
export function truncateReason(reason?: string): string {
  if (!reason) return ''
  if (reason.length <= 80) return reason
  return reason.slice(0, 80) + '…'
}

