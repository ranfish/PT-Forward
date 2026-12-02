import { describe, it, expect } from 'vitest'
import { ref } from 'vue'
import schedulerTaskListSrc from './SchedulerTaskList.vue?raw'

// ============ 审计 42 刀2 · A 层静态形态锚（S1-S3·§59.614） ============

describe('SchedulerTaskList 竞态门闩静态锚（审计 42 刀2·§59.614）', () => {
  it('S1：请求序号自增与最新请求判断存在', () => {
    expect(schedulerTaskListSrc.includes('let requestSeq = 0'), 'S1: 缺请求序号闭包变量').toBe(true)
    expect(schedulerTaskListSrc.includes('const seq = ++requestSeq'), 'S1: 缺入口自增捕获').toBe(true)
    expect(schedulerTaskListSrc.includes('if (seq !== requestSeq) return'), 'S1: 缺成功回写前门闩').toBe(true)
  })

  it('S2：tasks 回写受门闩保护', () => {
    const gated = schedulerTaskListSrc.match(/if \(seq !== requestSeq\) return([\s\S]*?)\} catch/)
    expect(gated, 'S2: 找不到门闩到 catch 的回写段').toBeTruthy()
    expect(gated![1].includes('tasks.value ='), 'S2: tasks 回写不在门闩保护内').toBe(true)
    const before = schedulerTaskListSrc.slice(0, schedulerTaskListSrc.indexOf('if (seq !== requestSeq) return'))
    const lastFetch = before.slice(before.lastIndexOf('async function fetchTasks'))
    expect(lastFetch.includes('tasks.value ='), 'S2: 门闩前存在裸 tasks 回写').toBe(false)
  })

  it('S3：catch message.error 与 finally loading 受门闩保护', () => {
    const catchMatch = schedulerTaskListSrc.match(/} catch \{([\s\S]*?)\} finally/)
    expect(catchMatch, 'S3: 缺 catch 块').toBeTruthy()
    expect(catchMatch![1].includes('if (seq === requestSeq)'), 'S3: catch 的 message.error 缺门闩').toBe(true)
    const finallyMatch = schedulerTaskListSrc.match(/} finally \{([\s\S]*?)\n\}/)
    expect(finallyMatch, 'S3: 缺 finally 块').toBeTruthy()
    expect(finallyMatch![1].includes('if (seq === requestSeq)'), 'S3: finally 的 loading=false 缺门闩').toBe(true)
    expect(finallyMatch![1].includes('loading.value = false'), 'S3: finally 缺 loading 归位').toBe(true)
  })

  it('S4 回归锚：viewDetail 独立详情加载不被误改', () => {
    const vd = schedulerTaskListSrc.match(/async function viewDetail\(task: SchedulerTask\)\s*\{([\s\S]*?)\n\}/)
    expect(vd, 'S4: 找不到 viewDetail').toBeTruthy()
    expect(vd![1].includes('detailData.value'), 'S4: viewDetail 回写被误改').toBe(true)
    expect(vd![1].includes('requestSeq'), 'S4: viewDetail 被误加门闩（超出本篇范围）').toBe(false)
  })

  it('A3 注入自证：基线（无门闩）形态被检出', () => {
    const baseline = `async function fetchTasks() {
  loading.value = true
  try {
    const resp = await schedulerApi.list()
    tasks.value = resp.data?.data?.items || []
  } catch {
    message.error(t('scheduler.fetchTaskListFailed'))
  } finally {
    loading.value = false
  }
}`
    expect(baseline.includes('let requestSeq = 0'), '基线确无序号变量').toBe(false)
    expect(baseline.includes('if (seq !== requestSeq) return'), '基线确无回写门闩').toBe(false)
  })
})

// ============ 审计 42 刀2 · B 层行为锚（B1-B4·同构机制） ============

function makePage() {
  const loading = ref(false)
  const tasks = ref<any[]>([])
  const errors: string[] = []
  const deferreds: Array<{ resolve: (v: any) => void; reject: (e: any) => void }> = []
  const api = {
    list: (): Promise<any> =>
      new Promise((resolve, reject) => {
        deferreds.push({ resolve, reject })
      }),
  }
  let requestSeq = 0 // 同形态：与 SchedulerTaskList.vue 刀1 一致
  async function fetchTasks() {
    const seq = ++requestSeq
    loading.value = true
    try {
      const resp = await api.list()
      if (seq !== requestSeq) return
      tasks.value = resp.data?.data?.items || []
    } catch {
      if (seq === requestSeq) errors.push('拉取任务列表失败')
    } finally {
      if (seq === requestSeq) loading.value = false
    }
  }
  return { loading, tasks, errors, deferreds, fetchTasks }
}

const respOld = () => ({ data: { data: { items: [{ name: 'old', running: true }] } } })
const respNew = () => ({ data: { data: { items: [{ name: 'new', running: false }] } } })

describe('SchedulerTaskList 竞态门闩行为锚（审计 42 刀2·机制层）', () => {
  it('B1：旧刷新慢新刷新快——最终显示新任务列表', async () => {
    const p = makePage()
    const old = p.fetchTasks()
    const fresh = p.fetchTasks()
    p.deferreds[1].resolve(respNew())
    await fresh
    p.deferreds[0].resolve(respOld())
    await old
    expect(p.tasks.value.map((t) => t.name)).toEqual(['new'])
  })

  it('B2：操作后刷新与手动刷新并发——旧响应不覆盖最新列表', async () => {
    const p = makePage()
    const opRefresh = p.fetchTasks() // 操作（暂停）成功后自动刷新
    const manual = p.fetchTasks() // 手动刷新（晚触发但快返回）
    p.deferreds[1].resolve(respNew()) // 手动刷新先返回（暂停已生效）
    await manual
    p.deferreds[0].resolve(respOld()) // 操作后刷新慢返回（暂停前的旧态）
    await opRefresh
    expect(p.tasks.value.map((t) => t.running)).toEqual([false]) // B2: 旧运行态不回跳
  })

  it('B3：旧请求先 settle——loading 不提前归零', async () => {
    const p = makePage()
    const old = p.fetchTasks()
    const fresh = p.fetchTasks()
    p.deferreds[0].resolve(respOld())
    await old
    expect(p.loading.value).toBe(true)
    p.deferreds[1].resolve(respNew())
    await fresh
    expect(p.loading.value).toBe(false)
  })

  it('B4：旧请求失败晚于新请求成功——不弹陈旧错误不污染新状态', async () => {
    const p = makePage()
    const old = p.fetchTasks()
    const fresh = p.fetchTasks()
    p.deferreds[1].resolve(respNew())
    await fresh
    p.deferreds[0].reject(new Error('stale'))
    await old.catch(() => {})
    expect(p.errors.length).toBe(0)
    expect(p.tasks.value.map((t) => t.name)).toEqual(['new'])
  })

  it('B5 阴案对照（三阴性 A/B）：无门闩变异体——旧响应覆盖（运行态回跳）', async () => {
    const loading = ref(false)
    const tasks = ref<any[]>([])
    const deferreds: Array<{ resolve: (v: any) => void }> = []
    async function ungatedFetch() {
      loading.value = true
      try {
        const resp = await new Promise<any>((resolve) => {
          deferreds.push({ resolve })
        })
        tasks.value = resp.data?.data?.items || [] // 无门闩
      } finally {
        loading.value = false
      }
    }
    const opRefresh = ungatedFetch() // deferreds[0] 暂停前旧态
    const manual = ungatedFetch() // deferreds[1] 暂停后新态
    deferreds[1].resolve(respNew())
    await manual
    deferreds[0].resolve(respOld())
    await opRefresh
    expect(tasks.value.map((t) => t.running)).toEqual([true]) // 阴案：旧运行态回跳
  })
})
