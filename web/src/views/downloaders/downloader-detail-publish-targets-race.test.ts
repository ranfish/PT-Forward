import { describe, it, expect } from 'vitest'
import { ref } from 'vue'
import downloaderDetailSrc from './DownloaderDetail.vue?raw'

// ============ 审计 46 刀2 · A 层静态形态锚（S1-S3·§59.614） ============
// 46 特有：与 44 同文件不同状态链——序号独立命名 publishTargetsRequestSeq；
// S4 锁 44 已落地的 fetchTorrents 门闩不被回退。

function fetchPublishTargetsBody(src: string): string {
  const start = src.indexOf('async function fetchPublishTargets')
  const next = src.indexOf('async function', start + 10)
  return src.slice(start, next > 0 ? next : undefined)
}

describe('DownloaderDetail fetchPublishTargets 竞态门闩静态锚（审计 46 刀2·§59.614）', () => {
  it('S1：请求序号自增与最新请求判断存在', () => {
    expect(downloaderDetailSrc.includes('let publishTargetsRequestSeq = 0'), 'S1: 缺请求序号闭包变量').toBe(true)
    expect(downloaderDetailSrc.includes('const seq = ++publishTargetsRequestSeq'), 'S1: 缺入口自增捕获').toBe(true)
    expect(downloaderDetailSrc.includes('if (seq !== publishTargetsRequestSeq) return'), 'S1: 缺成功回写前门闩').toBe(true)
  })

  it('S2：publishTargets 回写（含 filter 过滤链）受门闩保护', () => {
    const body = fetchPublishTargetsBody(downloaderDetailSrc)
    const gated = body.match(/if \(seq !== publishTargetsRequestSeq\) return([\s\S]*?)\} catch/)
    expect(gated, 'S2: 找不到门闩到 catch 的回写段').toBeTruthy()
    expect(gated![1].includes('publishTargets.value ='), 'S2: publishTargets 回写不在门闩保护内').toBe(true)
    const before = body.slice(0, body.indexOf('if (seq !== publishTargetsRequestSeq) return'))
    expect(before.includes('publishTargets.value ='), 'S2: 门闩前存在裸 publishTargets 回写').toBe(false)
  })

  it('S3：catch message.error 与 finally targetsLoading 受门闩保护', () => {
    const body = fetchPublishTargetsBody(downloaderDetailSrc)
    const catchMatch = body.match(/} catch \(e: unknown\) \{([\s\S]*?)\} finally/)
    expect(catchMatch, 'S3: 缺 catch 块').toBeTruthy()
    expect(catchMatch![1].includes('if (seq === publishTargetsRequestSeq)'), 'S3: catch 的 message.error 缺门闩').toBe(true)
    const finallyMatch = body.match(/} finally \{([\s\S]*?)\n\}/)
    expect(finallyMatch, 'S3: 缺 finally 块').toBeTruthy()
    expect(finallyMatch![1].includes('if (seq === publishTargetsRequestSeq)'), 'S3: finally 的 targetsLoading=false 缺门闩').toBe(true)
    expect(finallyMatch![1].includes('targetsLoading.value = false'), 'S3: finally 缺 targetsLoading 归位').toBe(true)
  })

  it('S4 回归锚：44 的 fetchTorrents 门闩不被回退·fetchMaindata 不被误加', () => {
    expect(downloaderDetailSrc.includes('let torrentsRequestSeq = 0'), 'S4: 44 的 torrentsRequestSeq 被回退删除').toBe(true)
    const ft = downloaderDetailSrc.match(/async function fetchTorrents\(\)\s*\{([\s\S]*?)\n\}/)
    expect(ft, 'S4: 找不到 fetchTorrents').toBeTruthy()
    expect(ft![1].includes('torrentsRequestSeq'), 'S4: 44 的 fetchTorrents 门闩被回退').toBe(true)
    expect(ft![1].includes('publishTargetsRequestSeq'), 'S4: fetchTorrents 被误加 46 的门闩（串扰）').toBe(false)
    const fm = downloaderDetailSrc.match(/async function fetchMaindata\(\)\s*\{([\s\S]*?)\n\}/)
    expect(fm, 'S4: 找不到 fetchMaindata').toBeTruthy()
    expect(fm![1].includes('RequestSeq'), 'S4: fetchMaindata 被误加门闩').toBe(false)
  })

  it('A3 注入自证：基线（无门闩）形态被检出', () => {
    const baseline = `async function fetchPublishTargets() {
  targetsLoading.value = true
  try {
    const resp = await downloadersApi.listPublishTargets()
    publishTargets.value = all.filter((item: any) => item.client_uid === id)
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    targetsLoading.value = false
  }
}`
    expect(baseline.includes('let publishTargetsRequestSeq = 0'), '基线确无序号变量').toBe(false)
    expect(baseline.includes('if (seq !== publishTargetsRequestSeq) return'), '基线确无回写门闩').toBe(false)
  })
})

// ============ 审计 46 刀2 · B 层行为锚（B1-B4·同构机制·filter 过滤链形态） ============

function makePage(id: number) {
  const targetsLoading = ref(false)
  const publishTargets = ref<any[]>([])
  const errors: string[] = []
  const deferreds: Array<{ resolve: (v: any) => void; reject: (e: any) => void }> = []
  const api = {
    listPublishTargets: (): Promise<any> =>
      new Promise((resolve, reject) => {
        deferreds.push({ resolve, reject })
      }),
  }
  let publishTargetsRequestSeq = 0 // 同形态：与 DownloaderDetail.vue 刀1 一致
  async function fetchPublishTargets() {
    const seq = ++publishTargetsRequestSeq
    targetsLoading.value = true
    try {
      const resp = await api.listPublishTargets()
      if (seq !== publishTargetsRequestSeq) return
      const all = resp.data.data || []
      publishTargets.value = all.filter((item: any) => item.client_uid === id) // 同形态：filter 过滤链
    } catch {
      if (seq === publishTargetsRequestSeq) errors.push('加载发布目标失败')
    } finally {
      if (seq === publishTargetsRequestSeq) targetsLoading.value = false
    }
  }
  return { targetsLoading, publishTargets, errors, deferreds, fetchPublishTargets }
}

const respOld = () => ({ data: { data: [{ client_uid: 1, name: 'old' }, { client_uid: 2, name: 'other' }] } })
const respNew = () => ({ data: { data: [{ client_uid: 1, name: 'new' }] } })

describe('DownloaderDetail fetchPublishTargets 竞态门闩行为锚（审计 46 刀2·机制层）', () => {
  it('B1：旧刷新慢新刷新快——最终显示新发布目标列表（filter 链正确）', async () => {
    const p = makePage(1)
    const old = p.fetchPublishTargets()
    const fresh = p.fetchPublishTargets()
    p.deferreds[1].resolve(respNew())
    await fresh
    p.deferreds[0].resolve(respOld())
    await old
    expect(p.publishTargets.value.map((t) => t.name)).toEqual(['new']) // B1+filter: 只留 client_uid=1 且新数据
  })

  it('B2：增改删启停后刷新与 Tab 切换并发——旧响应不覆盖最新列表', async () => {
    const p = makePage(1)
    const opRefresh = p.fetchPublishTargets() // 启停操作后刷新（慢）
    const tabSwitch = p.fetchPublishTargets() // Tab 切换触发（快）
    p.deferreds[1].resolve(respNew())
    await tabSwitch
    p.deferreds[0].resolve(respOld())
    await opRefresh
    expect(p.publishTargets.value.map((t) => t.name)).toEqual(['new'])
  })

  it('B3：旧请求先 settle——loading 不提前归零', async () => {
    const p = makePage(1)
    const old = p.fetchPublishTargets()
    const fresh = p.fetchPublishTargets()
    p.deferreds[0].resolve(respOld())
    await old
    expect(p.targetsLoading.value).toBe(true)
    p.deferreds[1].resolve(respNew())
    await fresh
    expect(p.targetsLoading.value).toBe(false)
  })

  it('B4：旧请求失败晚于新请求成功——不弹陈旧错误不污染新状态', async () => {
    const p = makePage(1)
    const old = p.fetchPublishTargets()
    const fresh = p.fetchPublishTargets()
    p.deferreds[1].resolve(respNew())
    await fresh
    p.deferreds[0].reject(new Error('stale'))
    await old.catch(() => {})
    expect(p.errors.length).toBe(0)
    expect(p.publishTargets.value.map((t) => t.name)).toEqual(['new'])
  })

  it('B5 阴案对照（三阴性 A/B）：无门闩变异体——旧响应覆盖（filter 链同污染）', async () => {
    const targetsLoading = ref(false)
    const publishTargets = ref<any[]>([])
    const deferreds: Array<{ resolve: (v: any) => void }> = []
    async function ungatedFetch() {
      targetsLoading.value = true
      try {
        const resp = await new Promise<any>((resolve) => {
          deferreds.push({ resolve })
        })
        const all = resp.data.data || []
        publishTargets.value = all.filter((item: any) => item.client_uid === 1) // 无门闩
      } finally {
        targetsLoading.value = false
      }
    }
    const old = ungatedFetch() // deferreds[0]
    const fresh = ungatedFetch() // deferreds[1]
    deferreds[1].resolve(respNew())
    await fresh
    deferreds[0].resolve(respOld())
    await old
    expect(publishTargets.value.map((t) => t.name)).toEqual(['old']) // 阴案：旧覆盖
  })
})
