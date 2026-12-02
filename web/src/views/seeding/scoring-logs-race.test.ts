import { describe, it, expect } from 'vitest'
import { ref } from 'vue'
import scoringLogsSrc from './ScoringLogs.vue?raw'

// ============ 审计 48 刀2 · A 层静态形态锚（S1-S3·§59.614） ============

describe('ScoringLogs 竞态门闩静态锚（审计 48 刀2·§59.614）', () => {
  it('S1：请求序号自增与最新请求判断存在', () => {
    expect(scoringLogsSrc.includes('let scoringLogsRequestSeq = 0'), 'S1: 缺请求序号闭包变量').toBe(true)
    expect(scoringLogsSrc.includes('const seq = ++scoringLogsRequestSeq'), 'S1: 缺入口自增捕获').toBe(true)
    expect(scoringLogsSrc.includes('if (seq !== scoringLogsRequestSeq) return'), 'S1: 缺成功回写前门闩').toBe(true)
  })

  it('S2：logs 与 total 回写受门闩保护', () => {
    const gated = scoringLogsSrc.match(/if \(seq !== scoringLogsRequestSeq\) return([\s\S]*?)\} catch/)
    expect(gated, 'S2: 找不到门闩到 catch 的回写段').toBeTruthy()
    expect(gated![1].includes('logs.value ='), 'S2: logs 回写不在门闩保护内').toBe(true)
    expect(gated![1].includes('total.value ='), 'S2: total 回写不在门闩保护内').toBe(true)
    const before = scoringLogsSrc.slice(0, scoringLogsSrc.indexOf('if (seq !== scoringLogsRequestSeq) return'))
    const lastFetch = before.slice(before.lastIndexOf('async function fetchData'))
    expect(lastFetch.includes('logs.value ='), 'S2: 门闩前存在裸 logs 回写').toBe(false)
  })

  it('S3：catch message.error 与 finally loading 受门闩保护', () => {
    const catchMatch = scoringLogsSrc.match(/} catch \{([\s\S]*?)\} finally/)
    expect(catchMatch, 'S3: 缺 catch 块').toBeTruthy()
    expect(catchMatch![1].includes('if (seq === scoringLogsRequestSeq)'), 'S3: catch 的 message.error 缺门闩').toBe(true)
    const finallyMatch = scoringLogsSrc.match(/} finally \{([\s\S]*?)\n\}/)
    expect(finallyMatch, 'S3: 缺 finally 块').toBeTruthy()
    expect(finallyMatch![1].includes('if (seq === scoringLogsRequestSeq)'), 'S3: finally 的 loading=false 缺门闩').toBe(true)
    expect(finallyMatch![1].includes('loading.value = false'), 'S3: finally 缺 loading 归位').toBe(true)
  })

  it('A3 注入自证：基线（无门闩）形态被检出', () => {
    const baseline = `async function fetchData() {
  loading.value = true
  try {
    const { data } = await seedingApi.listScoringLogs({})
    logs.value = data.data?.items || []
    total.value = data.data?.total || 0
  } catch {
    message.error('加载评分日志失败')
  } finally {
    loading.value = false
  }
}`
    expect(baseline.includes('let scoringLogsRequestSeq = 0'), '基线确无序号变量').toBe(false)
    expect(baseline.includes('if (seq !== scoringLogsRequestSeq) return'), '基线确无回写门闩').toBe(false)
  })
})

// ============ 审计 48 刀2 · B 层行为锚（B1-B4·同构机制） ============

function makePage() {
  const loading = ref(false)
  const logs = ref<any[]>([])
  const total = ref(0)
  const errors: string[] = []
  const deferreds: Array<{ resolve: (v: any) => void; reject: (e: any) => void }> = []
  const api = {
    listScoringLogs: (_params: any): Promise<any> =>
      new Promise((resolve, reject) => {
        deferreds.push({ resolve, reject })
      }),
  }
  let scoringLogsRequestSeq = 0 // 同形态：与 ScoringLogs.vue 刀1 一致
  async function fetchData() {
    const seq = ++scoringLogsRequestSeq
    loading.value = true
    try {
      const { data } = await api.listScoringLogs({} as any)
      if (seq !== scoringLogsRequestSeq) return
      logs.value = data.data?.items || []
      total.value = data.data?.total || 0
    } catch {
      if (seq === scoringLogsRequestSeq) errors.push('加载评分日志失败')
    } finally {
      if (seq === scoringLogsRequestSeq) loading.value = false
    }
  }
  return { loading, logs, total, errors, deferreds, fetchData }
}

const page1 = () => ({ data: { data: { items: [{ id: 1 }], total: 10 } } })
const page2 = () => ({ data: { data: { items: [{ id: 2 }], total: 50 } } })

describe('ScoringLogs 竞态门闩行为锚（审计 48 刀2·机制层）', () => {
  it('B1：旧页慢新页快——最终显示新页日志与总数', async () => {
    const p = makePage()
    const old = p.fetchData()
    const fresh = p.fetchData()
    p.deferreds[1].resolve(page2())
    await fresh
    p.deferreds[0].resolve(page1())
    await old
    expect(p.logs.value.map((l) => l.id)).toEqual([2])
    expect(p.total.value).toBe(50)
  })

  it('B2：快速连续翻页——旧响应不覆盖最新页', async () => {
    const p = makePage()
    const p1 = p.fetchData()
    const p2 = p.fetchData()
    const p3 = p.fetchData() // 三连翻页
    p.deferreds[2].resolve(page2())
    await p3
    p.deferreds[1].resolve(page1())
    await p2
    p.deferreds[0].resolve(page1())
    await p1
    expect(p.logs.value.map((l) => l.id)).toEqual([2]) // B2: 最终态=最新页
  })

  it('B3：旧请求先 settle——loading 不提前归零', async () => {
    const p = makePage()
    const old = p.fetchData()
    const fresh = p.fetchData()
    p.deferreds[0].resolve(page1())
    await old
    expect(p.loading.value).toBe(true)
    p.deferreds[1].resolve(page2())
    await fresh
    expect(p.loading.value).toBe(false)
  })

  it('B4：旧请求失败晚于新请求成功——不弹陈旧错误不污染新状态', async () => {
    const p = makePage()
    const old = p.fetchData()
    const fresh = p.fetchData()
    p.deferreds[1].resolve(page2())
    await fresh
    p.deferreds[0].reject(new Error('stale'))
    await old.catch(() => {})
    expect(p.errors.length).toBe(0)
    expect(p.logs.value.map((l) => l.id)).toEqual([2])
  })

  it('B5 阴案对照（三阴性 A/B）：无门闩变异体——旧页覆盖新页', async () => {
    const loading = ref(false)
    const logs = ref<any[]>([])
    const total = ref(0)
    const deferreds: Array<{ resolve: (v: any) => void }> = []
    async function ungatedFetch() {
      loading.value = true
      try {
        const { data } = await new Promise<any>((resolve) => {
          deferreds.push({ resolve })
        })
        logs.value = data.data?.items || [] // 无门闩
        total.value = data.data?.total || 0
      } finally {
        loading.value = false
      }
    }
    const old = ungatedFetch() // deferreds[0] 页 1
    const fresh = ungatedFetch() // deferreds[1] 页 2
    deferreds[1].resolve(page2())
    await fresh
    deferreds[0].resolve(page1())
    await old
    expect(logs.value.map((l) => l.id)).toEqual([1]) // 阴案：旧页覆盖
    expect(total.value).toBe(10)
  })
})
