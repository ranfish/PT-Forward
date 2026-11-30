import { describe, it, expect, vi } from 'vitest'
import { ref } from 'vue'
// §59.614（审计 29 刀2）：仅 mock i18n 文案分支（useI18n 依赖 localStorage·node 环境不可达——catch 文案不参与行为断言）
vi.mock('@/composables/useI18n', () => ({
  default: { global: { t: (k: string) => k } },
}))
import { usePagination } from './usePagination'
import type { ApiResponse, PaginatedData } from '@/api/types'
import paginationSrc from './usePagination.ts?raw'
// S3 六页面覆盖锁定（?raw 文本——不经 fs·类型安全）
import reseedSrc from '../views/reseed/ReseedTaskList.vue?raw'
import fingerprintSrc from '../views/fingerprints/FingerprintList.vue?raw'
import downloaderSrc from '../views/downloaders/DownloaderList.vue?raw'
import subscriptionSrc from '../views/subscriptions/SubscriptionList.vue?raw'
import filterRuleSrc from '../views/settings/FilterRuleList.vue?raw'
import seedingSrc from '../views/seeding/SeedingTorrentList.vue?raw'

// ============ 可控 deferred：精确编排两个请求的 settle 顺序（竞态定义性条件） ============

type Resp<T> = { data: ApiResponse<PaginatedData<T>> }

function ok<T>(items: T[], total: number): Resp<T> {
  return { data: { code: 0, message: 'ok', data: { items, total, page: 1, size: 20 } } }
}

function deferred<T>() {
  let resolveFn!: (v: T) => void
  let rejectFn!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolveFn = res
    rejectFn = rej
  })
  return { promise, resolve: resolveFn, reject: rejectFn }
}

// ============ A 层：行为阴阳锚——直测真实生产 usePagination（A1-A3 整改前红·整改后绿） ============

describe('usePagination 并发回写门闩（审计 29 刀2·§59.614）', () => {
  it('A1：旧请求晚返回不得覆盖新页 data/total（V-01 根）', async () => {
    const calls: number[] = []
    const d1 = deferred<Resp<string>>()
    const d3 = deferred<Resp<string>>()
    const fetchFn = (page: number) => {
      calls.push(page)
      return page === 1 ? d1.promise : d3.promise
    }
    const { data, total, fetch } = usePagination<string>(fetchFn)
    const p1 = fetch(1)
    const p3 = fetch(3)
    // 先 settle 新请求（page3）后 settle 旧请求（page1）——旧请求晚返回
    d3.resolve(ok(['page3-data'], 30))
    await p3
    d1.resolve(ok(['page1-data'], 10))
    await p1
    expect(calls).toEqual([1, 3]) // 两请求确实都发出（竞态前提成立）
    expect(data.value).toEqual(['page3-data']) // 旧响应回写被门闩丢弃
    expect(total.value).toBe(30)
  })

  it('A2：旧请求先 settle 时最新在途——loading 不得提前归位（V-02-a）', async () => {
    const d1 = deferred<Resp<string>>()
    const d3 = deferred<Resp<string>>()
    const fetchFn = (page: number) => (page === 1 ? d1.promise : d3.promise)
    const { loading, fetch } = usePagination<string>(fetchFn)
    const p1 = fetch(1)
    fetch(3)
    d1.resolve(ok(['page1-data'], 10))
    await p1
    expect(loading.value).toBe(true) // 最新请求（page3）仍在途——loading 保持
    d3.resolve(ok(['page3-data'], 30))
    await Promise.resolve()
    expect(loading.value).toBe(false) // 最新 settle 后归位
  })

  it('A3：陈旧请求抛错不得污染最新请求的 error（V-02-b）', async () => {
    const d1 = deferred<Resp<string>>()
    const d3 = deferred<Resp<string>>()
    const fetchFn = (page: number) => (page === 1 ? d1.promise : d3.promise)
    const { error, fetch } = usePagination<string>(fetchFn)
    const p1 = fetch(1)
    fetch(3)
    d1.reject(new Error('stale-error'))
    await p1.catch(() => {})
    expect(error.value).toBeNull() // 陈旧失败被门闩丢弃——不污染最新请求
    d3.resolve(ok(['page3-data'], 30))
    await Promise.resolve()
  })

  it('A4：串行请求（无并发）行为不变（回归锚——门闩不改变串行语义）', async () => {
    const { data, total, loading, fetch } = usePagination<string>(async (page) => ok([`p${page}-d`], page * 10))
    await fetch(2)
    expect(data.value).toEqual(['p2-d'])
    expect(total.value).toBe(20)
    expect(loading.value).toBe(false)
    await fetch(5)
    expect(data.value).toEqual(['p5-d'])
  })

  it('A5：最新请求自身的失败仍正常写 error（门闩不吞真错误）', async () => {
    const { error, fetch } = usePagination<string>(async () => {
      throw new Error('real-error')
    })
    await fetch(1)
    expect(error.value).toBe('real-error')
  })
})

// ============ B 层：阳案——同构门闩形态标杆（测试内独立实现·语义锁定） ============

describe('B 层：同构门闩形态标杆（B1-B3 常绿）', () => {
  function gatedPagination<T>(fetchFn: (page: number, size: number) => Promise<Resp<T>>) {
    const loading = ref(false)
    const error = ref<string | null>(null)
    const data = ref<T[]>([])
    const total = ref(0)
    let requestSeq = 0
    async function fetch(page?: number) {
      const seq = ++requestSeq
      loading.value = true
      try {
        const resp = await fetchFn(page ?? 1, 20)
        if (seq !== requestSeq) return
        data.value = resp.data.data.items
        total.value = resp.data.data.total
      } catch (e) {
        if (seq !== requestSeq) return
        error.value = e instanceof Error ? e.message : 'req-failed'
      } finally {
        if (seq === requestSeq) loading.value = false
      }
    }
    return { loading, error, data, total, fetch }
  }

  it('B1：门闩版旧请求晚返回不覆盖', async () => {
    const d1 = deferred<Resp<string>>()
    const d3 = deferred<Resp<string>>()
    const fetchFn = (page: number) => (page === 1 ? d1.promise : d3.promise)
    const { data, fetch } = gatedPagination<string>(fetchFn)
    const p1 = fetch(1)
    const p3 = fetch(3)
    d3.resolve(ok(['page3-data'], 30))
    await p3
    d1.resolve(ok(['page1-data'], 10))
    await p1
    expect(data.value).toEqual(['page3-data'])
  })

  it('B2：门闩版 loading 随最新 settle 归位', async () => {
    const d1 = deferred<Resp<string>>()
    const d3 = deferred<Resp<string>>()
    const fetchFn = (page: number) => (page === 1 ? d1.promise : d3.promise)
    const { loading, fetch } = gatedPagination<string>(fetchFn)
    const p1 = fetch(1)
    fetch(3)
    d1.resolve(ok(['p1'], 10))
    await p1
    expect(loading.value).toBe(true)
    d3.resolve(ok(['p3'], 30))
    await Promise.resolve()
    expect(loading.value).toBe(false)
  })

  it('B3：门闩版陈旧失败被丢弃', async () => {
    const d1 = deferred<Resp<string>>()
    const d3 = deferred<Resp<string>>()
    const fetchFn = (page: number) => (page === 1 ? d1.promise : d3.promise)
    const { error, fetch } = gatedPagination<string>(fetchFn)
    const p1 = fetch(1)
    fetch(3)
    d1.reject(new Error('stale'))
    await p1.catch(() => {})
    expect(error.value).toBeNull()
  })
})

// ============ S 层：静态形态锚——?raw 解析真实源码文本 ============

function parseGateForms(src: string) {
  return {
    hasSeqDecl: /let requestSeq = 0/.test(src),
    hasIncrement: /const seq = \+\+requestSeq/.test(src),
    guardCount: (src.match(/if \(seq !== requestSeq\) return/g) || []).length,
    hasConditionalFinally: /if \(seq === requestSeq\) loading\.value = false/.test(src),
  }
}

describe('S 层：usePagination 源码静态形态锚（审计 29 刀2）', () => {
  it('S1：真实源码含门闩三形态（序号自增+回写/catch 双门+finally 条件清）', () => {
    const forms = parseGateForms(paginationSrc)
    expect(forms.hasSeqDecl, '缺 requestSeq 声明（闭包实例计数）').toBe(true)
    expect(forms.hasIncrement, '缺 seq 自增（const seq = ++requestSeq）').toBe(true)
    expect(forms.guardCount, '回写/catch 门闩应为 2 处（成功回写+catch 写 error 前）').toBeGreaterThanOrEqual(2)
    expect(forms.hasConditionalFinally, 'finally 应条件清 loading（防旧请求提前归位）').toBe(true)
  })

  it('S2：注入自证——基线（无门闩）文本经注入门闩后解析转绿（锚非恒红虚锚）', () => {
    // 基线形态（审计 29 取证时 :16-29 原文——无任何门闩）
    const baseline = `async function fetch(page?: number) {
    if (page !== undefined) currentPage.value = page
    loading.value = true
    try {
      const resp = await fetchFn(currentPage.value, pageSize.value)
      data.value = body.data?.items || []
    } catch (e) {
      error.value = 'x'
    } finally {
      loading.value = false
    }
  }`
    expect(parseGateForms(baseline).hasIncrement).toBe(false) // 基线确实无门闩（红态自证）
    const injected = baseline
      .replace('if (page !== undefined) currentPage.value = page', 'if (page !== undefined) currentPage.value = page\n    const seq = ++requestSeq')
      .replace('data.value = body.data?.items || []', 'if (seq !== requestSeq) return\n      data.value = body.data?.items || []')
      .replace("error.value = 'x'", "if (seq !== requestSeq) return\n      error.value = 'x'")
      .replace('loading.value = false', 'if (seq === requestSeq) loading.value = false')
    const forms = parseGateForms(injected)
    expect(forms.hasIncrement).toBe(true)
    expect(forms.guardCount).toBeGreaterThanOrEqual(2)
    expect(forms.hasConditionalFinally).toBe(true)
  })

  it('S3：六消费页面覆盖锁定（防「改 composable 漏页面独立路径」误判）', () => {
    const pages: Array<[string, string]> = [
      ['ReseedTaskList.vue', reseedSrc],
      ['FingerprintList.vue', fingerprintSrc],
      ['DownloaderList.vue', downloaderSrc],
      ['SubscriptionList.vue', subscriptionSrc],
      ['FilterRuleList.vue', filterRuleSrc],
      ['SeedingTorrentList.vue', seedingSrc],
    ]
    for (const [name, src] of pages) {
      expect(src.includes('usePagination'), `${name} 应消费 usePagination（覆盖面锁定）`).toBe(true)
    }
  })
})
