import { describe, it, expect } from 'vitest'
import { ref } from 'vue'
import downloaderDetailSrc from './DownloaderDetail.vue?raw'

// ============ 审计 44 刀2 · A 层静态形态锚（S1-S3·§59.614） ============
// 44 特有：同文件多 fetch（fetchTorrents/fetchMaindata/fetchPublishTargets）——
// 序号变量独立命名 torrentsRequestSeq；S4 锁同文件其它 fetch 不被误加。

describe('DownloaderDetail fetchTorrents 竞态门闩静态锚（审计 44 刀2·§59.614）', () => {
  it('S1：请求序号自增与最新请求判断存在', () => {
    expect(downloaderDetailSrc.includes('let torrentsRequestSeq = 0'), 'S1: 缺请求序号闭包变量').toBe(true)
    expect(downloaderDetailSrc.includes('const seq = ++torrentsRequestSeq'), 'S1: 缺入口自增捕获').toBe(true)
    expect(downloaderDetailSrc.includes('if (seq !== torrentsRequestSeq) return'), 'S1: 缺成功回写前门闩').toBe(true)
  })

  it('S2：torrents 回写受门闩保护', () => {
    const gated = downloaderDetailSrc.match(/if \(seq !== torrentsRequestSeq\) return([\s\S]*?)\} catch/)
    expect(gated, 'S2: 找不到门闩到 catch 的回写段').toBeTruthy()
    expect(gated![1].includes('torrents.value ='), 'S2: torrents 回写不在门闩保护内').toBe(true)
    const before = downloaderDetailSrc.slice(0, downloaderDetailSrc.indexOf('if (seq !== torrentsRequestSeq) return'))
    const lastFetch = before.slice(before.lastIndexOf('async function fetchTorrents'))
    expect(lastFetch.includes('torrents.value ='), 'S2: 门闩前存在裸 torrents 回写').toBe(false)
  })

  it('S3：catch message.error 与 finally torrentsLoading 受门闩保护', () => {
    // 锚定 fetchTorrents 函数体内匹配（同文件多 catch (e: unknown)——防跨函数误配）
    const fnBody = downloaderDetailSrc.slice(downloaderDetailSrc.indexOf('async function fetchTorrents'))
    const fnEnd = fnBody.indexOf('async function') > 0 ? fnBody.indexOf('async function', 10) : fnBody.length
    const fetchTorrentsBody = fnBody.slice(0, fnEnd)
    const catchMatch = fetchTorrentsBody.match(/} catch \(e: unknown\) \{([\s\S]*?)\} finally/)
    expect(catchMatch, 'S3: 缺 catch 块').toBeTruthy()
    expect(catchMatch![1].includes('if (seq === torrentsRequestSeq)'), 'S3: catch 的 message.error 缺门闩').toBe(true)
    const finallyMatch = fetchTorrentsBody.match(/} finally \{([\s\S]*?)\n\}/)
    expect(finallyMatch, 'S3: 缺 finally 块').toBeTruthy()
    expect(finallyMatch![1].includes('if (seq === torrentsRequestSeq)'), 'S3: finally 的 torrentsLoading=false 缺门闩').toBe(true)
    expect(finallyMatch![1].includes('torrentsLoading.value = false'), 'S3: finally 缺 torrentsLoading 归位').toBe(true)
  })

  it('S4：同文件其它 fetch 不被误加门闩（审计 44/46 范围隔离）', () => {
    const fm = downloaderDetailSrc.match(/async function fetchMaindata\(\)\s*\{([\s\S]*?)\n\}/)
    expect(fm, 'S4: 找不到 fetchMaindata').toBeTruthy()
    expect(fm![1].includes('torrentsRequestSeq'), 'S4: fetchMaindata 被误加门闩').toBe(false)
    // fetchPublishTargets 的门闩属审计 46（未实施时不得误加）
    const fp = downloaderDetailSrc.match(/async function fetchPublishTargets\(\)\s*\{([\s\S]*?)\n\}/)
    if (fp) {
      expect(fp![1].includes('torrentsRequestSeq'), 'S4: fetchPublishTargets 被误加 torrents 门闩').toBe(false)
    }
  })

  it('A3 注入自证：基线（无门闩）形态被检出', () => {
    const baseline = `async function fetchTorrents() {
  torrentsLoading.value = true
  try {
    const resp = await downloadersApi.getTorrents(id)
    torrents.value = body?.items ?? []
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    torrentsLoading.value = false
  }
}`
    expect(baseline.includes('let torrentsRequestSeq = 0'), '基线确无序号变量').toBe(false)
    expect(baseline.includes('if (seq !== torrentsRequestSeq) return'), '基线确无回写门闩').toBe(false)
  })
})

// ============ 审计 44 刀2 · B 层行为锚（B1-B4·同构机制） ============

function makePage() {
  const torrentsLoading = ref(false)
  const torrents = ref<any[]>([])
  const errors: string[] = []
  const deferreds: Array<{ resolve: (v: any) => void; reject: (e: any) => void }> = []
  const api = {
    getTorrents: (_id: number): Promise<any> =>
      new Promise((resolve, reject) => {
        deferreds.push({ resolve, reject })
      }),
  }
  let torrentsRequestSeq = 0 // 同形态：与 DownloaderDetail.vue 刀1 一致
  async function fetchTorrents() {
    const seq = ++torrentsRequestSeq
    torrentsLoading.value = true
    try {
      const resp = await api.getTorrents(1)
      if (seq !== torrentsRequestSeq) return
      torrents.value = resp.data.data?.items ?? []
    } catch {
      if (seq === torrentsRequestSeq) errors.push('加载种子失败')
    } finally {
      if (seq === torrentsRequestSeq) torrentsLoading.value = false
    }
  }
  return { torrentsLoading, torrents, errors, deferreds, fetchTorrents }
}

const respOld = () => ({ data: { data: { items: [{ hash: 'old', status: 'paused' }] } } })
const respNew = () => ({ data: { data: { items: [{ hash: 'new', status: 'seeding' }] } } })

describe('DownloaderDetail fetchTorrents 竞态门闩行为锚（审计 44 刀2·机制层）', () => {
  it('B1：旧刷新慢新刷新快——最终显示新种子列表', async () => {
    const p = makePage()
    const old = p.fetchTorrents()
    const fresh = p.fetchTorrents()
    p.deferreds[1].resolve(respNew())
    await fresh
    p.deferreds[0].resolve(respOld())
    await old
    expect(p.torrents.value.map((t) => t.hash)).toEqual(['new'])
  })

  it('B2：操作后刷新与手动刷新并发——旧响应不覆盖最新列表', async () => {
    const p = makePage()
    const opRefresh = p.fetchTorrents() // 暂停操作成功后自动刷新（慢）
    const manual = p.fetchTorrents() // 手动刷新（快）
    p.deferreds[1].resolve(respNew())
    await manual
    p.deferreds[0].resolve(respOld())
    await opRefresh
    expect(p.torrents.value.map((t) => t.status)).toEqual(['seeding'])
  })

  it('B3：旧请求先 settle——loading 不提前归零', async () => {
    const p = makePage()
    const old = p.fetchTorrents()
    const fresh = p.fetchTorrents()
    p.deferreds[0].resolve(respOld())
    await old
    expect(p.torrentsLoading.value).toBe(true)
    p.deferreds[1].resolve(respNew())
    await fresh
    expect(p.torrentsLoading.value).toBe(false)
  })

  it('B4：旧请求失败晚于新请求成功——不弹陈旧错误不污染新状态', async () => {
    const p = makePage()
    const old = p.fetchTorrents()
    const fresh = p.fetchTorrents()
    p.deferreds[1].resolve(respNew())
    await fresh
    p.deferreds[0].reject(new Error('stale'))
    await old.catch(() => {})
    expect(p.errors.length).toBe(0)
    expect(p.torrents.value.map((t) => t.hash)).toEqual(['new'])
  })

  it('B5 阴案对照（三阴性 A/B）：无门闩变异体——旧响应覆盖', async () => {
    const torrentsLoading = ref(false)
    const torrents = ref<any[]>([])
    const deferreds: Array<{ resolve: (v: any) => void }> = []
    async function ungatedFetch() {
      torrentsLoading.value = true
      try {
        const resp = await new Promise<any>((resolve) => {
          deferreds.push({ resolve })
        })
        torrents.value = resp.data.data?.items ?? [] // 无门闩
      } finally {
        torrentsLoading.value = false
      }
    }
    const old = ungatedFetch() // deferreds[0]
    const fresh = ungatedFetch() // deferreds[1]
    deferreds[1].resolve(respNew())
    await fresh
    deferreds[0].resolve(respOld())
    await old
    expect(torrents.value.map((t) => t.hash)).toEqual(['old']) // 阴案：旧覆盖
  })
})
