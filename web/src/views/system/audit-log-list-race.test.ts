import { describe, it, expect } from 'vitest'
import { ref, reactive } from 'vue'
import auditLogListSrc from './AuditLogList.vue?raw'

// ============ 审计 40 刀2 · A 层静态形态锚（S1-S3·§59.614） ============

describe('AuditLogList 竞态门闩静态锚（审计 40 刀2·§59.614）', () => {
  it('S1：请求序号自增与最新请求判断存在', () => {
    expect(auditLogListSrc.includes('let requestSeq = 0'), 'S1: 缺请求序号闭包变量').toBe(true)
    expect(auditLogListSrc.includes('const seq = ++requestSeq'), 'S1: 缺入口自增捕获').toBe(true)
    expect(auditLogListSrc.includes('if (seq !== requestSeq) return'), 'S1: 缺成功回写前门闩').toBe(true)
  })

  it('S2：logs 与 pagination.total 回写受门闩保护', () => {
    const gated = auditLogListSrc.match(/if \(seq !== requestSeq\) return([\s\S]*?)\} catch/)
    expect(gated, 'S2: 找不到门闩到 catch 的回写段').toBeTruthy()
    const body = gated![1]
    expect(body.includes('logs.value ='), 'S2: logs 回写不在门闩保护内').toBe(true)
    expect(body.includes('pagination.total ='), 'S2: pagination.total 回写不在门闩保护内').toBe(true)
    // 门闩之前不得有业务回写
    const before = auditLogListSrc.slice(0, auditLogListSrc.indexOf('if (seq !== requestSeq) return'))
    const lastFetch = before.slice(before.lastIndexOf('async function fetchLogs'))
    expect(lastFetch.includes('logs.value ='), 'S2: 门闩前存在裸 logs 回写').toBe(false)
    expect(lastFetch.includes('pagination.total ='), 'S2: 门闩前存在裸 pagination.total 回写').toBe(false)
  })

  it('S3：catch message.error 与 finally loading 受门闩保护', () => {
    const catchMatch = auditLogListSrc.match(/} catch \(e: unknown\) \{([\s\S]*?)\} finally/)
    expect(catchMatch, 'S3: 缺 catch 块').toBeTruthy()
    expect(catchMatch![1].includes('if (seq === requestSeq)'), 'S3: catch 的 message.error 缺门闩').toBe(true)
    const finallyMatch = auditLogListSrc.match(/} finally \{([\s\S]*?)\n\}/)
    expect(finallyMatch, 'S3: 缺 finally 块').toBeTruthy()
    expect(finallyMatch![1].includes('if (seq === requestSeq)'), 'S3: finally 的 loading=false 缺门闩').toBe(true)
    expect(finallyMatch![1].includes('loading.value = false'), 'S3: finally 缺 loading 归位').toBe(true)
  })

  it('A3 注入自证：基线（无门闩）形态被检出', () => {
    const baseline = `async function fetchLogs() {
  loading.value = true
  try {
    const resp = await systemApi.listAuditLogs(params)
    logs.value = (body?.items || [])
    pagination.total = body?.total || 0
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

// ============ 审计 40 刀2 · B 层行为锚（B1-B4·同构机制·pagination reactive 形态） ============

function makePage() {
  const loading = ref(false)
  const logs = ref<Record<string, unknown>[]>([])
  const pagination = reactive({ current: 1, pageSize: 20, total: 0 }) // 同形态：reactive 分页对象
  const errors: string[] = []
  const deferreds: Array<{ resolve: (v: any) => void; reject: (e: any) => void }> = []
  const api = {
    listAuditLogs: (_params: any): Promise<any> =>
      new Promise((resolve, reject) => {
        deferreds.push({ resolve, reject })
      }),
  }
  let requestSeq = 0 // 同形态：与 AuditLogList.vue 刀1 一致
  async function fetchLogs() {
    const seq = ++requestSeq
    loading.value = true
    try {
      const resp = await api.listAuditLogs({} as any)
      if (seq !== requestSeq) return
      const body = resp.data.data
      logs.value = (body?.items || []) as Record<string, unknown>[]
      pagination.total = body?.total || 0
    } catch {
      if (seq === requestSeq) errors.push('加载失败')
    } finally {
      if (seq === requestSeq) loading.value = false
    }
  }
  return { loading, logs, pagination, errors, deferreds, fetchLogs }
}

const filterAuth = () => ({ data: { data: { items: [{ module: 'auth' }], total: 100 } } })
const filterSite = () => ({ data: { data: { items: [{ module: 'site' }], total: 1 } } })

describe('AuditLogList 竞态门闩行为锚（审计 40 刀2·机制层）', () => {
  it('B1：旧筛选慢新筛选快——最终显示新筛选日志与 total', async () => {
    const p = makePage()
    const old = p.fetchLogs() // auth 筛选（慢）
    const fresh = p.fetchLogs() // site 筛选（快）
    p.deferreds[1].resolve(filterSite())
    await fresh
    p.deferreds[0].resolve(filterAuth()) // 旧筛选后返回
    await old
    expect(p.logs.value.map((l) => l.module)).toEqual(['site']) // B1: 旧响应未覆盖
    expect(p.pagination.total).toBe(1) // B1: reactive total 为新筛选
  })

  it('B2：旧页慢新页快——旧页不覆盖新页', async () => {
    const p = makePage()
    const old = p.fetchLogs() // 页 1（慢）
    const fresh = p.fetchLogs() // 页 2（快）
    p.deferreds[1].resolve(filterSite())
    await fresh
    p.deferreds[0].resolve(filterAuth())
    await old
    expect(p.logs.value.map((l) => l.module)).toEqual(['site']) // B2: 新页结果保持
  })

  it('B3：旧请求先 settle——loading 不提前归零', async () => {
    const p = makePage()
    const old = p.fetchLogs()
    const fresh = p.fetchLogs()
    p.deferreds[0].resolve(filterAuth()) // 旧请求先返回
    await old
    expect(p.loading.value).toBe(true) // B3: loading 仍 true（新请求在途）
    p.deferreds[1].resolve(filterSite())
    await fresh
    expect(p.loading.value).toBe(false) // B3: 最新 settle 后归位
  })

  it('B4：旧请求失败晚于新请求成功——不弹陈旧错误不污染新状态', async () => {
    const p = makePage()
    const old = p.fetchLogs()
    const fresh = p.fetchLogs()
    p.deferreds[1].resolve(filterSite())
    await fresh
    p.deferreds[0].reject(new Error('stale'))
    await old.catch(() => {})
    expect(p.errors.length).toBe(0) // B4: 无陈旧错误
    expect(p.logs.value.map((l) => l.module)).toEqual(['site']) // B4: 新状态未污染
  })

  it('B5 阴案对照（三阴性 A/B）：无门闩变异体——旧响应覆盖新响应', async () => {
    const state = makePage()
    const deferreds = state.deferreds
    async function ungatedFetch() {
      state.loading.value = true
      try {
        const resp = await new Promise<any>((resolve, reject) => {
          deferreds.push({ resolve, reject })
        })
        const body = resp.data.data
        state.logs.value = (body?.items || []) as Record<string, unknown>[] // 无门闩
        state.pagination.total = body?.total || 0
      } catch {
        state.errors.push('加载失败') // 无门闩
      } finally {
        state.loading.value = false // 无门闩
      }
    }
    const old = ungatedFetch() // deferreds[0]
    const fresh = ungatedFetch() // deferreds[1]
    deferreds[1].resolve(filterSite()) // 新筛选先返回
    await fresh
    deferreds[0].resolve(filterAuth()) // 旧筛选后返回
    await old
    expect(state.logs.value.map((l) => l.module)).toEqual(['auth']) // 阴案：旧覆盖
    expect(state.pagination.total).toBe(100)
  })
})
