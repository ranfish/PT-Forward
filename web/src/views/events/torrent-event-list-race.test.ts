import { describe, it, expect } from 'vitest'
import { ref } from 'vue'
import torrentEventListSrc from './TorrentEventList.vue?raw'

// ============ 审计 41 刀2 · A 层静态形态锚（S1-S3·§59.614） ============

describe('TorrentEventList 竞态门闩静态锚（审计 41 刀2·§59.614）', () => {
  it('S1：请求序号自增与最新请求判断存在', () => {
    expect(torrentEventListSrc.includes('let requestSeq = 0'), 'S1: 缺请求序号闭包变量').toBe(true)
    expect(torrentEventListSrc.includes('const seq = ++requestSeq'), 'S1: 缺入口自增捕获').toBe(true)
    expect(torrentEventListSrc.includes('if (seq !== requestSeq) return'), 'S1: 缺成功回写前门闩').toBe(true)
  })

  it('S2：events 与 siteNames 首填回写受门闩保护', () => {
    const gated = torrentEventListSrc.match(/if \(seq !== requestSeq\) return([\s\S]*?)\} catch/)
    expect(gated, 'S2: 找不到门闩到 catch 的回写段').toBeTruthy()
    const body = gated![1]
    expect(body.includes('events.value ='), 'S2: events 回写不在门闩保护内').toBe(true)
    expect(body.includes('siteNames.value ='), 'S2: siteNames 首填不在门闩保护内').toBe(true)
    // 门闩之前不得有业务回写
    const before = torrentEventListSrc.slice(0, torrentEventListSrc.indexOf('if (seq !== requestSeq) return'))
    const lastFetch = before.slice(before.lastIndexOf('async function fetchEvents'))
    expect(lastFetch.includes('events.value ='), 'S2: 门闩前存在裸 events 回写').toBe(false)
    expect(lastFetch.includes('siteNames.value ='), 'S2: 门闩前存在裸 siteNames 回写').toBe(false)
  })

  it('S3：catch message.error 与 finally loading 受门闩保护', () => {
    const catchMatch = torrentEventListSrc.match(/} catch \(e: unknown\) \{([\s\S]*?)\} finally/)
    expect(catchMatch, 'S3: 缺 catch 块').toBeTruthy()
    expect(catchMatch![1].includes('if (seq === requestSeq)'), 'S3: catch 的 message.error 缺门闩').toBe(true)
    const finallyMatch = torrentEventListSrc.match(/} finally \{([\s\S]*?)\n\}/)
    expect(finallyMatch, 'S3: 缺 finally 块').toBeTruthy()
    expect(finallyMatch![1].includes('if (seq === requestSeq)'), 'S3: finally 的 loading=false 缺门闩').toBe(true)
    expect(finallyMatch![1].includes('loading.value = false'), 'S3: finally 缺 loading 归位').toBe(true)
  })

  it('S4 回归锚：cleanup 成功后刷新链未被误改', () => {
    expect(torrentEventListSrc.includes('message.success(t(\'event.cleanupCompleted\''), 'S4: cleanup 成功提示被误删').toBe(true)
    const cleanup = torrentEventListSrc.match(/async function handleCleanup\(\)\s*\{([\s\S]*?)\n\}/)
    expect(cleanup, 'S4: 找不到 handleCleanup').toBeTruthy()
    expect(cleanup![1].includes('fetchEvents()'), 'S4: cleanup 后刷新链被误删').toBe(true)
  })

  it('A3 注入自证：基线（无门闩）形态被检出', () => {
    const baseline = `async function fetchEvents() {
  loading.value = true
  try {
    const resp = await torrentEventsApi.list(params)
    events.value = (body?.items || [])
    if (!siteNames.value.length) {
      siteNames.value = Array.from(names).sort()
    }
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    loading.value = false
  }
}`
    expect(baseline.includes('let requestSeq = 0'), '基线确无序号变量').toBe(false)
    expect(baseline.includes('if (seq !== requestSeq) return'), '基线确无回写门闩').toBe(false)
  })
})

// ============ 审计 41 刀2 · B 层行为锚（B1-B4·同构机制·siteNames 首填形态） ============

function makePage() {
  const loading = ref(false)
  const events = ref<Record<string, unknown>[]>([])
  const siteNames = ref<string[]>([])
  const errors: string[] = []
  const deferreds: Array<{ resolve: (v: any) => void; reject: (e: any) => void }> = []
  const api = {
    list: (_params: any): Promise<any> =>
      new Promise((resolve, reject) => {
        deferreds.push({ resolve, reject })
      }),
  }
  let requestSeq = 0 // 同形态：与 TorrentEventList.vue 刀1 一致
  async function fetchEvents() {
    const seq = ++requestSeq
    loading.value = true
    try {
      const resp = await api.list({} as any)
      if (seq !== requestSeq) return
      const body = resp.data.data
      events.value = (body?.items || []) as Record<string, unknown>[]
      if (!siteNames.value.length) {
        const names = new Set<string>()
        events.value.forEach((e: Record<string, unknown>) => { if (e.site_name) names.add(e.site_name as string) })
        siteNames.value = Array.from(names).sort()
      }
    } catch {
      if (seq === requestSeq) errors.push('加载失败')
    } finally {
      if (seq === requestSeq) loading.value = false
    }
  }
  return { loading, events, siteNames, errors, deferreds, fetchEvents }
}

const respA = () => ({ data: { data: { items: [{ site_name: 'siteA' }] } } })
const respB = () => ({ data: { data: { items: [{ site_name: 'siteB' }] } } })

describe('TorrentEventList 竞态门闩行为锚（审计 41 刀2·机制层）', () => {
  it('B1：旧筛选慢新筛选快——最终显示新筛选事件', async () => {
    const p = makePage()
    const old = p.fetchEvents()
    const fresh = p.fetchEvents()
    p.deferreds[1].resolve(respB())
    await fresh
    p.deferreds[0].resolve(respA())
    await old
    expect(p.events.value.map((e) => e.site_name)).toEqual(['siteB'])
  })

  it('B2：旧请求先 settle——loading 不提前归零', async () => {
    const p = makePage()
    const old = p.fetchEvents()
    const fresh = p.fetchEvents()
    p.deferreds[0].resolve(respA())
    await old
    expect(p.loading.value).toBe(true)
    p.deferreds[1].resolve(respB())
    await fresh
    expect(p.loading.value).toBe(false)
  })

  it('B3：旧请求失败晚于新请求成功——不弹陈旧错误不污染新状态', async () => {
    const p = makePage()
    const old = p.fetchEvents()
    const fresh = p.fetchEvents()
    p.deferreds[1].resolve(respB())
    await fresh
    p.deferreds[0].reject(new Error('stale'))
    await old.catch(() => {})
    expect(p.errors.length).toBe(0)
    expect(p.events.value.map((e) => e.site_name)).toEqual(['siteB'])
  })

  it('B4：首屏 siteNames 首填——旧响应不填充错误首屏选项（清理后刷新与手动刷新并发）', async () => {
    const p = makePage()
    const old = p.fetchEvents() // 清理后自动刷新（慢）
    const fresh = p.fetchEvents() // 手动刷新（快）
    p.deferreds[1].resolve(respB())
    await fresh
    p.deferreds[0].resolve(respA()) // 旧响应含 siteA——不得污染首屏选项
    await old
    expect(p.siteNames.value).toEqual(['siteB']) // B4: 首填只认最新响应
  })

  it('B5 阴案对照（三阴性 A/B）：无门闩变异体——旧响应覆盖+污染首填', async () => {
    const loading = ref(false)
    const events = ref<Record<string, unknown>[]>([])
    const siteNames = ref<string[]>([])
    const deferreds: Array<{ resolve: (v: any) => void }> = []
    async function ungatedFetch() {
      loading.value = true
      try {
        const resp = await new Promise<any>((resolve) => {
          deferreds.push({ resolve })
        })
        const body = resp.data.data
        events.value = (body?.items || []) as Record<string, unknown>[] // 无门闩
        if (!siteNames.value.length) {
          const names = new Set<string>()
          events.value.forEach((e: Record<string, unknown>) => { if (e.site_name) names.add(e.site_name as string) })
          siteNames.value = Array.from(names).sort()
        }
      } finally {
        loading.value = false
      }
    }
    const old = ungatedFetch() // deferreds[0]
    const fresh = ungatedFetch() // deferreds[1]
    deferreds[1].resolve(respB())
    await fresh
    deferreds[0].resolve(respA())
    await old
    expect(events.value.map((e) => e.site_name)).toEqual(['siteA']) // 阴案：旧覆盖（缺陷核心）
    expect(siteNames.value).toEqual(['siteB']) // 首填幂等性（仅空时填充）——阴案下也不污染（审计「污染面有限」实证）
  })
})
