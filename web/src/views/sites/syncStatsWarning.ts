// §59.830: 单站统计同步失败时后端降级返回 { site, syncWarning }（HTTP 200）——
// 前端必须提取 syncWarning 展示，不能无条件提示成功。
export function extractSyncWarning(data: unknown): string {
  if (!data || typeof data !== 'object' || Array.isArray(data)) return ''
  const warning = (data as { syncWarning?: unknown }).syncWarning
  return typeof warning === 'string' ? warning : ''
}
