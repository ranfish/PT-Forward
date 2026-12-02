import { describe, it, expect } from 'vitest'
import { ref } from 'vue'
import seedingHistorySrc from './SeedingHistory.vue?raw'

// ============ 审计 38 刀2 · A 层静态形态锚（S1-S4·§59.614） ============
// S1：fetchData 存在请求序号自增与最新请求判断。
// S2：records/total/sites/clients 回写受最新请求门闩保护。
// S3：catch 的 message.error 与 finally 的 loading=false 受最新请求门闩保护。
// S4：不引入 usePagination 强绑改造（本篇最小组件内门闩）。

describe('SeedingHistory 竞态门闩静态锚（审计 38 刀2·§59.614）', () => {
  it('S1：请求序号自增与最新请求判断存在', () => {
    expect(seedingHistorySrc.includes('let requestSeq = 0'), 'S1: 缺请求序号闭包变量').toBe(true)
    expect(seedingHistorySrc.includes('const seq = ++requestSeq'), 'S1: 缺入口自增捕获').toBe(true)
    expect(seedingHistorySrc.includes('if (seq !== requestSeq) return'), 'S1: 缺成功回写前门闩').toBe(true)
  })

  it('S2：records/total/sites/clients 回写全部在门闩之后', () => {
    // 门闩 return 之后到 catch 之间的回写段
    const gated = seedingHistorySrc.match(/if \(seq !== requestSeq\) return([\s\S]*?)\} catch/)
    expect(gated, 'S2: 找不到门闩到 catch 的回写段').toBeTruthy()
    const body = gated![1]
    expect(body.includes('records.value ='), 'S2: records 回写不在门闩保护内').toBe(true)
    expect(body.includes('total.value ='), 'S2: total 回写不在门闩保护内').toBe(true)
    expect(body.includes('sites.value ='), 'S2: sites（派生筛选项）回写不在门闩保护内').toBe(true)
    expect(body.includes('clients.value ='), 'S2: clients（派生筛选项）回写不在门闩保护内').toBe(true)
    // 门闩之前不得有业务回写
    const before = seedingHistorySrc.slice(0, seedingHistorySrc.indexOf('if (seq !== requestSeq) return'))
    const lastFetch = before.slice(before.lastIndexOf('async function fetchData'))
    expect(lastFetch.includes('records.value ='), 'S2: 门闩前存在裸 records 回写').toBe(false)
    expect(lastFetch.includes('sites.value ='), 'S2: 门闩前存在裸 sites 回写').toBe(false)
  })

  it('S3：catch message.error 与 finally loading 受门闩保护', () => {
    const catchMatch = seedingHistorySrc.match(/} catch \{([\s\S]*?)\} finally/)
    expect(catchMatch, 'S3: 缺 catch 块').toBeTruthy()
    expect(catchMatch![1].includes('if (seq === requestSeq)'), 'S3: catch 的 message.error 缺门闩').toBe(true)
    const finallyMatch = seedingHistorySrc.match(/} finally \{([\s\S]*?)\n {2}\}/)
    expect(finallyMatch, 'S3: 缺 finally 块').toBeTruthy()
    expect(finallyMatch![1].includes('if (seq === requestSeq)'), 'S3: finally 的 loading=false 缺门闩').toBe(true)
    expect(finallyMatch![1].includes('loading.value = false'), 'S3: finally 缺 loading 归位').toBe(true)
  })

  it('S4：最小门闩形态——未引入公共分页 composable 强绑改造', () => {
    expect(/import\s*\{[^}]*usePagination/.test(seedingHistorySrc), 'S4: 引入了公共分页 composable 强绑改造（超出本篇最小修复）').toBe(false)
    expect(seedingHistorySrc.includes('usePagination'), 'S4: 源码残留公共分页 composable 引用').toBe(false)
  })

  it('A3 注入自证：基线（无门闩）形态被检出·门闩形态转绿', () => {
    const baseline = `async function fetchData() {
  loading.value = true
  try {
    const { data } = await seedingApi.getHistory({})
    records.value = data.data?.items || []
    total.value = data.data?.total || 0
  } catch {
    message.error('加载历史失败')
  } finally {
    loading.value = false
  }
}`
    expect(baseline.includes('let requestSeq = 0'), '基线确无序号变量').toBe(false)
    expect(baseline.includes('if (seq !== requestSeq) return'), '基线确无回写门闩').toBe(false)
    const fixed = `let requestSeq = 0
async function fetchData() {
  const seq = ++requestSeq
  loading.value = true
  try {
    const { data } = await seedingApi.getHistory({})
    if (seq !== requestSeq) return
    records.value = data.data?.items || []
  } catch {
    if (seq === requestSeq) message.error('加载历史失败')
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}`
    expect(fixed.includes('let requestSeq = 0')).toBe(true)
    expect(fixed.includes('if (seq !== requestSeq) return')).toBe(true)
  })
})

// ============ 审计 38 刀2 · B 层行为锚（B1-B4·同构机制） ============
// 复刻 fetchData 门闩机制（同形态）+ 可控 Promise 编排响应顺序。

interface Deferred {
  resolve: (v: any) => void
  reject: (e: any) => void
}

function makePage() {
  const loading = ref(false)
  const records = ref<any[]>([])
  const total = ref(0)
  const sites = ref<string[]>([])
  const clients = ref<any[]>([])
  const errors: string[] = []
  const deferreds: Deferred[] = []
  const api = {
    getHistory: (_params: any): Promise<any> =>
      new Promise((resolve, reject) => {
        deferreds.push({ resolve, reject })
      }),
  }
  let requestSeq = 0 // 同形态：与 SeedingHistory.vue 刀1 一致
  async function fetchData() {
    const seq = ++requestSeq
    loading.value = true
    try {
      const { data } = await api.getHistory({} as any)
      if (seq !== requestSeq) return
      records.value = data?.items || []
      total.value = data?.total || 0
      const siteSet = new Set<string>()
      const clientSet = new Set<number>()
      records.value.forEach((r: any) => {
        if (r.site_name) siteSet.add(r.site_name)
        if (r.client_uid) clientSet.add(r.client_uid)
      })
      sites.value = [...siteSet].sort()
      clients.value = [...clientSet].sort((a, b) => a - b).map((uid) => ({ client_uid: uid }))
    } catch {
      if (seq === requestSeq) errors.push('加载历史失败')
    } finally {
      if (seq === requestSeq) loading.value = false
    }
  }
  return { loading, records, total, sites, clients, errors, deferreds, fetchData }
}

const pageA = () => ({ items: [{ site_name: 'siteA', client_uid: 1 }], total: 100 })
const pageB = () => ({ items: [{ site_name: 'siteB', client_uid: 2 }], total: 1 })

// 阴案对照（刀3 三阴性内置自证）：无门闩变异体——验证缺陷机制确实被锚检出
function makeUngatedPage() {
  const state = makePage()
  const api = {
    getHistory: (_params: any): Promise<any> =>
      new Promise((resolve, reject) => {
        state.deferreds.push({ resolve, reject })
      }),
  }
  async function fetchData() {
    state.loading.value = true
    try {
      const { data } = await api.getHistory({} as any)
      state.records.value = data?.items || [] // 无门闩：无条件回写
      state.total.value = data?.total || 0
      const siteSet = new Set<string>()
      state.records.value.forEach((r: any) => {
        if (r.site_name) siteSet.add(r.site_name)
        if (r.client_uid) (state.clients.value as any[]).push({ client_uid: r.client_uid })
      })
      state.sites.value = [...siteSet].sort()
    } catch {
      state.errors.push('加载历史失败') // 无门闩：陈旧失败照弹
    } finally {
      state.loading.value = false // 无门闩：提前归位
    }
  }
  return { state, fetchData }
}

describe('SeedingHistory 竞态门闩行为锚（审计 38 刀2·机制层）', () => {
  it('B1：旧页慢新页快——最终显示新页 records/total/sites/clients', async () => {
    const p = makePage()
    const old = p.fetchData() // 旧请求（第 1 页·慢）
    const fresh = p.fetchData() // 新请求（第 2 页·快）
    p.deferreds[1].resolve({ data: pageB() }) // 新页先返回
    await fresh
    p.deferreds[0].resolve({ data: pageA() }) // 旧页后返回
    await old
    expect(p.records.value.map((r) => r.site_name)).toEqual(['siteB']) // B1: 旧响应未覆盖
    expect(p.total.value).toBe(1) // B1: total 为新页
    expect(p.sites.value).toEqual(['siteB']) // B1: 派生筛选项未被旧响应污染
    expect(p.clients.value).toEqual([{ client_uid: 2 }])
  })

  it('B2：旧筛选慢新筛选快——旧筛选结果不覆盖新筛选', async () => {
    const p = makePage()
    const old = p.fetchData() // 筛选 A（慢）
    const fresh = p.fetchData() // 筛选 B（快）
    p.deferreds[1].resolve({ data: pageB() })
    await fresh
    p.deferreds[0].resolve({ data: pageA() }) // 旧筛选后返回
    await old
    expect(p.records.value.map((r) => r.site_name)).toEqual(['siteB']) // B2: 新筛选结果保持
  })

  it('B3：旧请求先 settle——loading 不提前归零·最新请求 settle 后才归位', async () => {
    const p = makePage()
    const old = p.fetchData()
    const fresh = p.fetchData()
    expect(p.loading.value).toBe(true) // 两请求在途
    p.deferreds[0].resolve({ data: pageA() }) // 旧请求先返回
    await old
    expect(p.loading.value).toBe(true) // B3: 旧请求 settle 后 loading 仍 true（新请求在途）
    p.deferreds[1].resolve({ data: pageB() })
    await fresh
    expect(p.loading.value).toBe(false) // B3: 最新请求 settle 后才归位
  })

  it('B4：旧请求失败晚于新请求成功——不弹陈旧错误不污染新状态', async () => {
    const p = makePage()
    const old = p.fetchData()
    const fresh = p.fetchData()
    p.deferreds[1].resolve({ data: pageB() }) // 新请求成功
    await fresh
    p.deferreds[0].reject(new Error('stale network error')) // 旧请求失败（晚到）
    await old.catch(() => {}) // 吸收未处理 rejection
    expect(p.errors.length).toBe(0) // B4: 无陈旧错误提示
    expect(p.records.value.map((r) => r.site_name)).toEqual(['siteB']) // B4: 新状态未被污染
    expect(p.loading.value).toBe(false)
  })

  it('B5 阴案对照（三阴性 A/B）：无门闩变异体——旧响应覆盖新响应（红态机制自证）', async () => {
    const u = makeUngatedPage()
    const old = u.fetchData()
    const fresh = u.fetchData()
    u.state.deferreds[1].resolve({ data: pageB() })
    await fresh
    u.state.deferreds[0].resolve({ data: pageA() })
    await old
    // 无门闩时旧响应覆盖（缺陷机制确实存在——锚的检出能力自证）
    expect(u.state.records.value.map((r) => r.site_name)).toEqual(['siteA'])
    expect(u.state.total.value).toBe(100)
    expect(u.state.sites.value).toEqual(['siteA'])
  })

  it('B6 阴案对照（三阴性 C）：无门闩变异体——陈旧失败照弹+loading 提前归位（红态机制自证）', async () => {
    const u = makeUngatedPage()
    const old = u.fetchData()
    const fresh = u.fetchData()
    u.state.deferreds[1].resolve({ data: pageB() })
    await fresh
    u.state.deferreds[0].reject(new Error('stale'))
    await old.catch(() => {})
    expect(u.state.errors.length).toBe(1) // 阴案：陈旧错误弹出
    // loading 提前归位：旧请求（第 1 个）在两请求在途期间先 settle
    const u2 = makeUngatedPage()
    const o2 = u2.fetchData()
    const f2 = u2.fetchData()
    u2.state.deferreds[0].resolve({ data: pageA() })
    await o2
    expect(u2.state.loading.value).toBe(false) // 阴案：旧请求 settle 即归位（新请求仍在途）
    u2.state.deferreds[1].resolve({ data: pageB() })
    await f2
  })
})
