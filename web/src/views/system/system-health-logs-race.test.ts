import { describe, it, expect } from 'vitest'
import { ref } from 'vue'
import systemHealthSrc from './SystemHealth.vue?raw'

// ============ 审计 45 刀2 · A 层静态形态锚（S1-S3·§59.614） ============

function fetchLogsBody(src: string): string {
  const start = src.indexOf('async function fetchLogs')
  const next = src.indexOf('async function', start + 10)
  return src.slice(start, next > 0 ? next : undefined)
}

describe('SystemHealth fetchLogs 竞态门闩静态锚（审计 45 刀2·§59.614）', () => {
  it('S1：请求序号自增与最新请求判断存在', () => {
    expect(systemHealthSrc.includes('let logsRequestSeq = 0'), 'S1: 缺请求序号闭包变量').toBe(true)
    expect(systemHealthSrc.includes('const seq = ++logsRequestSeq'), 'S1: 缺入口自增捕获').toBe(true)
    expect(systemHealthSrc.includes('if (seq !== logsRequestSeq) return'), 'S1: 缺成功回写前门闩').toBe(true)
  })

  it('S2：logEntries 回写（含 _index 派生链）受门闩保护', () => {
    const body = fetchLogsBody(systemHealthSrc)
    const gated = body.match(/if \(seq !== logsRequestSeq\) return([\s\S]*?)\} catch/)
    expect(gated, 'S2: 找不到门闩到 catch 的回写段').toBeTruthy()
    expect(gated![1].includes('logEntries.value ='), 'S2: logEntries 回写不在门闩保护内').toBe(true)
    const before = body.slice(0, body.indexOf('if (seq !== logsRequestSeq) return'))
    expect(before.includes('logEntries.value ='), 'S2: 门闩前存在裸 logEntries 回写').toBe(false)
  })

  it('S3：catch message.error 与 finally logsLoading 受门闩保护', () => {
    const body = fetchLogsBody(systemHealthSrc)
    const catchMatch = body.match(/} catch \(e: unknown\) \{([\s\S]*?)\} finally/)
    expect(catchMatch, 'S3: 缺 catch 块').toBeTruthy()
    expect(catchMatch![1].includes('if (seq === logsRequestSeq)'), 'S3: catch 的 message.error 缺门闩').toBe(true)
    const finallyMatch = body.match(/} finally \{([\s\S]*?)\n\}/)
    expect(finallyMatch, 'S3: 缺 finally 块').toBeTruthy()
    expect(finallyMatch![1].includes('if (seq === logsRequestSeq)'), 'S3: finally 的 logsLoading=false 缺门闩').toBe(true)
    expect(finallyMatch![1].includes('logsLoading.value = false'), 'S3: finally 缺 logsLoading 归位').toBe(true)
  })

  it('S4 回归锚：fetchHealth/fetchInfo（fetchAll 链）与 clearLogs 不被误改', () => {
    const body = fetchLogsBody(systemHealthSrc)
    expect(systemHealthSrc.includes('async function fetchAll'), 'S4: fetchAll 被误删').toBeTruthy()
    const fa = systemHealthSrc.match(/async function fetchAll\(\)\s*\{([\s\S]*?)\n\}/)
    expect(fa, 'S4: 找不到 fetchAll').toBeTruthy()
    expect(fa![1].includes('Promise.all([fetchHealth(), fetchInfo()])'), 'S4: fetchAll 语义被改').toBe(true)
    expect(body.includes('logsRequestSeq'), 'S4: 函数体提取越界（fetchLogs 体内应含自身门闩标识）').toBe(true)
    const cl = systemHealthSrc.match(/async function clearLogs\(\)\s*\{([\s\S]*?)\n\}/)
    expect(cl, 'S4: 找不到 clearLogs').toBeTruthy()
    expect(cl![1].includes('logsRequestSeq'), 'S4: clearLogs 被误加门闩').toBe(false)
  })

  it('A3 注入自证：基线（无门闩）形态被检出', () => {
    const baseline = `async function fetchLogs() {
  logsLoading.value = true
  try {
    const resp = await systemApi.listLogs({})
    logEntries.value = items.map((item, idx) => ({ ...item, _index: idx }))
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    logsLoading.value = false
  }
}`
    expect(baseline.includes('let logsRequestSeq = 0'), '基线确无序号变量').toBe(false)
    expect(baseline.includes('if (seq !== logsRequestSeq) return'), '基线确无回写门闩').toBe(false)
  })
})

// ============ 审计 45 刀2 · B 层行为锚（B1-B3·同构机制） ============

function makePage() {
  const logsLoading = ref(false)
  const logEntries = ref<Record<string, unknown>[]>([])
  const errors: string[] = []
  const deferreds: Array<{ resolve: (v: any) => void; reject: (e: any) => void }> = []
  const api = {
    listLogs: (_params: any): Promise<any> =>
      new Promise((resolve, reject) => {
        deferreds.push({ resolve, reject })
      }),
  }
  let logsRequestSeq = 0 // 同形态：与 SystemHealth.vue 刀1 一致
  async function fetchLogs() {
    const seq = ++logsRequestSeq
    logsLoading.value = true
    try {
      const resp = await api.listLogs({} as any)
      if (seq !== logsRequestSeq) return
      const data = resp.data?.data
      const items = (data?.items || []) as Record<string, unknown>[]
      logEntries.value = items.map((item, idx) => ({ ...item, _index: idx })) // 同形态：_index 派生
    } catch {
      if (seq === logsRequestSeq) errors.push('加载失败')
    } finally {
      if (seq === logsRequestSeq) logsLoading.value = false
    }
  }
  return { logsLoading, logEntries, errors, deferreds, fetchLogs }
}

const respWarn = () => ({ data: { data: { items: [{ level: 'warn' }] } } })
const respError = () => ({ data: { data: { items: [{ level: 'error' }, { level: 'error' }] } } })

describe('SystemHealth fetchLogs 竞态门闩行为锚（审计 45 刀2·机制层）', () => {
  it('B1：旧筛选慢新筛选快——最终显示新筛选日志（含 _index 派生重编）', async () => {
    const p = makePage()
    const old = p.fetchLogs() // warn 筛选（慢）
    const fresh = p.fetchLogs() // error 筛选（快）
    p.deferreds[1].resolve(respError())
    await fresh
    p.deferreds[0].resolve(respWarn())
    await old
    expect(p.logEntries.value.map((l) => l.level)).toEqual(['error', 'error'])
    expect(p.logEntries.value.map((l) => l._index)).toEqual([0, 1]) // _index 按最新响应重编
  })

  it('B2：旧请求先 settle——loading 不提前归零', async () => {
    const p = makePage()
    const old = p.fetchLogs()
    const fresh = p.fetchLogs()
    p.deferreds[0].resolve(respWarn())
    await old
    expect(p.logsLoading.value).toBe(true)
    p.deferreds[1].resolve(respError())
    await fresh
    expect(p.logsLoading.value).toBe(false)
  })

  it('B3：旧请求失败晚于新请求成功——不弹陈旧错误不污染新状态', async () => {
    const p = makePage()
    const old = p.fetchLogs()
    const fresh = p.fetchLogs()
    p.deferreds[1].resolve(respError())
    await fresh
    p.deferreds[0].reject(new Error('stale'))
    await old.catch(() => {})
    expect(p.errors.length).toBe(0)
    expect(p.logEntries.value.map((l) => l.level)).toEqual(['error', 'error'])
  })

  it('B4 阴案对照（三阴性 A/B）：无门闩变异体——旧响应覆盖', async () => {
    const logsLoading = ref(false)
    const logEntries = ref<Record<string, unknown>[]>([])
    const deferreds: Array<{ resolve: (v: any) => void }> = []
    async function ungatedFetch() {
      logsLoading.value = true
      try {
        const resp = await new Promise<any>((resolve) => {
          deferreds.push({ resolve })
        })
        const items = (resp.data?.data?.items || []) as Record<string, unknown>[]
        logEntries.value = items.map((item, idx) => ({ ...item, _index: idx })) // 无门闩
      } finally {
        logsLoading.value = false
      }
    }
    const old = ungatedFetch() // deferreds[0] warn
    const fresh = ungatedFetch() // deferreds[1] error
    deferreds[1].resolve(respError())
    await fresh
    deferreds[0].resolve(respWarn())
    await old
    expect(logEntries.value.map((l) => l.level)).toEqual(['warn']) // 阴案：旧覆盖
  })
})
