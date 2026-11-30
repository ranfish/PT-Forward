import { ref } from 'vue'
import type { ApiResponse, PaginatedData } from '@/api/types'
import i18n from '@/composables/useI18n'

export function usePagination<T = Record<string, unknown>>(
  fetchFn: (page: number, size: number) => Promise<{ data: ApiResponse<PaginatedData<T>> }>,
  defaultSize = 20,
) {
  const loading = ref(false)
  const error = ref<string | null>(null)
  const data = ref<T[]>([])
  const total = ref(0)
  const currentPage = ref(1)
  const pageSize = ref(defaultSize)
  // §59.614: 请求序号门闩——闭包实例独立（每次 usePagination() 调用各自计数，
  // 六消费页互不干扰）。仅最新请求可回写 loading/error/data/total。
  let requestSeq = 0

  async function fetch(page?: number) {
    if (page !== undefined) currentPage.value = page
    const seq = ++requestSeq
    loading.value = true
    error.value = null
    try {
      const resp = await fetchFn(currentPage.value, pageSize.value)
      if (seq !== requestSeq) return // §59.614: 旧请求晚返回——回写丢弃
      const body = resp.data
      data.value = body.data?.items || []
      total.value = body.data?.total || 0
    } catch (e) {
      if (seq !== requestSeq) return // §59.614: 陈旧失败不污染最新请求
      error.value = e instanceof Error ? e.message : i18n.global.t('common.requestFailed')
    } finally {
      // §59.614: 仅最新请求 settle 才归位 loading（JS finally 在 return 后
      // 仍执行——必须条件判断，防旧请求提前解除 loading 态）
      if (seq === requestSeq) loading.value = false
    }
  }

  function onPageChange(page: number, size: number) {
    currentPage.value = page
    pageSize.value = size
    fetch()
  }

  return { loading, error, data, total, currentPage, pageSize, fetch, onPageChange }
}
