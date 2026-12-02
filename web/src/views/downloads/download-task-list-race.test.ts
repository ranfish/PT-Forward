import { describe, it, expect } from 'vitest'
import { ref } from 'vue'
import downloadTaskListSrc from './DownloadTaskList.vue?raw'

// ============ 审计 43 刀2 · A 层静态形态锚（S1-S3·§59.614） ============
// 43 特有形态：catch 吞错（无 message.error）——S3 只锚 finally。

describe('DownloadTaskList 竞态门闩静态锚（审计 43 刀2·§59.614）', () => {
  it('S1：请求序号自增与最新请求判断存在', () => {
    expect(downloadTaskListSrc.includes('let requestSeq = 0'), 'S1: 缺请求序号闭包变量').toBe(true)
    expect(downloadTaskListSrc.includes('const seq = ++requestSeq'), 'S1: 缺入口自增捕获').toBe(true)
    expect(downloadTaskListSrc.includes('if (seq !== requestSeq) return'), 'S1: 缺成功回写前门闩').toBe(true)
  })

  it('S2：tasks 与 total 回写受门闩保护', () => {
    const gated = downloadTaskListSrc.match(/if \(seq !== requestSeq\) return([\s\S]*?)\} catch/)
    expect(gated, 'S2: 找不到门闩到 catch 的回写段').toBeTruthy()
    expect(gated![1].includes('tasks.value ='), 'S2: tasks 回写不在门闩保护内').toBe(true)
    expect(gated![1].includes('total.value ='), 'S2: total 回写不在门闩保护内').toBe(true)
    const before = downloadTaskListSrc.slice(0, downloadTaskListSrc.indexOf('if (seq !== requestSeq) return'))
    const lastFetch = before.slice(before.lastIndexOf('async function fetchData'))
    expect(lastFetch.includes('tasks.value ='), 'S2: 门闩前存在裸 tasks 回写').toBe(false)
  })

  it('S3：finally loading 受门闩保护（catch 保持吞错语义）', () => {
    // 43 特有：catch 块吞错无 message.error——只锚 finally
    const catchMatch = downloadTaskListSrc.match(/async function fetchData\(\)[\s\S]*?\} catch \{([\s\S]*?)\} finally/)
    expect(catchMatch, 'S3: 缺 catch 块').toBeTruthy()
    expect(catchMatch![1].includes('message.error'), 'S3: catch 被误加报错（超出吞错保持语义）').toBe(false)
    const finallyMatch = downloadTaskListSrc.match(/async function fetchData\(\)[\s\S]*?\} finally \{([\s\S]*?)\n\}/)
    expect(finallyMatch, 'S3: 缺 finally 块').toBeTruthy()
    expect(finallyMatch![1].includes('if (seq === requestSeq)'), 'S3: finally 的 loading=false 缺门闩').toBe(true)
    expect(finallyMatch![1].includes('loading.value = false'), 'S3: finally 缺 loading 归位').toBe(true)
  })

  it('S4 回归锚：fetchSpaceStats 与 refreshTimer 清理骨架不被误改', () => {
    expect(downloadTaskListSrc.includes('async function fetchSpaceStats'), 'S4: fetchSpaceStats 被误删').toBe(true)
    const fss = downloadTaskListSrc.match(/async function fetchSpaceStats\(\)\s*\{([\s\S]*?)\n\}/)
    expect(fss, 'S4: 找不到 fetchSpaceStats').toBeTruthy()
    expect(fss![1].includes('requestSeq'), 'S4: fetchSpaceStats 被误加门闩（超出本篇范围）').toBe(false)
    // 审计 36 的 timer 清理骨架保持（本文件无 resize 监听——那是 SeedingStats 形态）
    expect(downloadTaskListSrc.includes('clearInterval('), 'S4: refreshTimer 清理被误删（审计 36 成果）').toBe(true)
  })

  it('A3 注入自证：基线（无门闩）形态被检出', () => {
    const baseline = `async function fetchData() {
  loading.value = true
  try {
    const resp = await downloadsApi.list({})
    const data = resp.data.data
    tasks.value = data.items || []
    total.value = data.total || 0
  } catch {
    // ignore
  } finally {
    loading.value = false
  }
}`
    expect(baseline.includes('let requestSeq = 0'), '基线确无序号变量').toBe(false)
    expect(baseline.includes('if (seq !== requestSeq) return'), '基线确无回写门闩').toBe(false)
  })
})

// ============ 审计 43 刀2 · B 层行为锚（B1-B4·同构机制） ============

function makePage() {
  const loading = ref(false)
  const tasks = ref<any[]>([])
  const total = ref(0)
  const deferreds: Array<{ resolve: (v: any) => void; reject: (e: any) => void }> = []
  const api = {
    list: (_params: any): Promise<any> =>
      new Promise((resolve, reject) => {
        deferreds.push({ resolve, reject })
      }),
  }
  let requestSeq = 0 // 同形态：与 DownloadTaskList.vue 刀1 一致（catch 吞错）
  async function fetchData() {
    const seq = ++requestSeq
    loading.value = true
    try {
      const resp = await api.list({} as any)
      if (seq !== requestSeq) return
      const data = resp.data.data
      tasks.value = data.items || []
      total.value = data.total || 0
    } catch {
      // 吞错语义保持
    } finally {
      if (seq === requestSeq) loading.value = false
    }
  }
  return { loading, tasks, total, deferreds, fetchData }
}

const respOld = () => ({ data: { data: { items: [{ id: 1, status: 'downloading' }], total: 100 } } })
const respNew = () => ({ data: { data: { items: [{ id: 2, status: 'completed' }], total: 1 } } })

describe('DownloadTaskList 竞态门闩行为锚（审计 43 刀2·机制层）', () => {
  it('B1：旧筛选慢新筛选快——最终显示新筛选结果', async () => {
    const p = makePage()
    const old = p.fetchData()
    const fresh = p.fetchData()
    p.deferreds[1].resolve(respNew())
    await fresh
    p.deferreds[0].resolve(respOld())
    await old
    expect(p.tasks.value.map((t) => t.id)).toEqual([2])
    expect(p.total.value).toBe(1)
  })

  it('B2：旧页慢新页快——旧页不覆盖新页', async () => {
    const p = makePage()
    const old = p.fetchData()
    const fresh = p.fetchData()
    p.deferreds[1].resolve(respNew())
    await fresh
    p.deferreds[0].resolve(respOld())
    await old
    expect(p.total.value).toBe(1)
  })

  it('B3（43 特有）：轮询旧响应晚于手动刷新新响应——不覆盖新列表', async () => {
    const p = makePage()
    const pollTick = p.fetchData() // 30s 轮询先发起（慢返回）
    const manual = p.fetchData() // 手动刷新后发起（快返回）
    p.deferreds[1].resolve(respNew()) // 手动刷新先返回（用户看到新状态）
    await manual
    p.deferreds[0].resolve(respOld()) // 轮询旧响应晚返回
    await pollTick
    expect(p.tasks.value.map((t) => t.status)).toEqual(['completed']) // B3: 旧轮询响应被丢弃
  })

  it('B4：旧请求先 settle——loading 不提前归零', async () => {
    const p = makePage()
    const old = p.fetchData()
    const fresh = p.fetchData()
    p.deferreds[0].resolve(respOld())
    await old
    expect(p.loading.value).toBe(true)
    p.deferreds[1].resolve(respNew())
    await fresh
    expect(p.loading.value).toBe(false)
  })

  it('B5 阴案对照（三阴性 A/B）：无门闩变异体——轮询旧响应覆盖手动刷新结果', async () => {
    const loading = ref(false)
    const tasks = ref<any[]>([])
    const total = ref(0)
    const deferreds: Array<{ resolve: (v: any) => void }> = []
    async function ungatedFetch() {
      loading.value = true
      try {
        const resp = await new Promise<any>((resolve) => {
          deferreds.push({ resolve })
        })
        const data = resp.data.data
        tasks.value = data.items || [] // 无门闩
        total.value = data.total || 0
      } finally {
        loading.value = false
      }
    }
    const pollTick = ungatedFetch() // deferreds[0]
    const manual = ungatedFetch() // deferreds[1]
    deferreds[1].resolve(respNew())
    await manual
    deferreds[0].resolve(respOld())
    await pollTick
    expect(tasks.value.map((t) => t.status)).toEqual(['downloading']) // 阴案：旧轮询覆盖
    expect(total.value).toBe(100)
  })
})
