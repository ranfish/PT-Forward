// §59.609 专项锚（审计 25 案·刀2 三层锚）：401 刷新排队请求的 Promise 落地。
// 案源：docs/代码质量审计/25-前端Token刷新排队挂起.md——排队 Promise 原只
// resolve（无 reject/无超时），refresh 失败 catch（:69-75）与无 refreshToken
// else（:76-82）两路径只 refreshSubscribers=[] 裸清空不通知 → 排队请求永久
// pending、loading 永转无报错。刀1=排队带 reject+failRefreshQueue 单点通知。
// 姿势沿用取证（evidence/token-refresh-queue-repro.txt）：自定义 axios
// adapter 双通道（axios.defaults.adapter=刷新端点·client.defaults.adapter=
// 业务请求）离线驱动生产 client 拦截器——仅 mock router/i18n 副作用·client
// 本体真实 import。阴阳两锚+静态形态锚+设计锚（docs/31 §34.12.8）。

import { describe, it, expect, vi } from 'vitest'
import axios from 'axios'
import clientSrc from './client.ts?raw'

vi.mock('@/router', () => ({ default: { push: vi.fn() } }))
vi.mock('@/composables/useI18n', () => ({
  default: { global: { t: (k: string) => k } },
}))

import client from '@/api/client'

type Cfg = Record<string, unknown> & { url?: string; headers?: Record<string, string> }

// scenario25：两并发请求先后撞 401（p2 晚 5ms——时序保证 p1 成为刷新者、p2 入队）。
// refreshFails=true：刷新端点 40ms 后 500（阴案）；false：成功换 token（阳案）。
function scenario25(refreshFails: boolean) {
  const calls: string[] = []
  const bizAdapter = (config: Cfg) => {
    calls.push(`biz:${config.url}`)
    if ((config as unknown as { _retry?: boolean })._retry) {
      return Promise.resolve({ data: { code: 0, data: { ok: true } }, status: 200, config })
    }
    return Promise.reject({
      config,
      response: { status: 401, data: { message: 'unauthorized' } },
      message: 'unauthorized',
      isAxiosError: true,
    })
  }
  const refreshAdapter = (config: Cfg) => {
    calls.push('refresh')
    return new Promise((resolve, reject) => {
      setTimeout(() => {
        if (refreshFails) {
          reject({
            config,
            response: { status: 500, data: { message: 'refresh failed' } },
            message: 'refresh failed',
            isAxiosError: true,
          })
        } else {
          resolve({
            data: { data: { accessToken: 'new-access-token', refreshToken: 'new-refresh-token' } },
            status: 200,
            config,
          })
        }
      }, 40)
    })
  }
  axios.defaults.adapter = refreshAdapter as unknown as typeof axios.defaults.adapter
  client.defaults.adapter = bizAdapter as unknown as typeof client.defaults.adapter
  localStorage.setItem('pt-forward-access-token', 'old-access-token')
  localStorage.setItem('pt-forward-refresh-token', 'old-refresh-token')
  const p1 = client.get('/things')
  const p2 = new Promise<void>((resolve) => setTimeout(resolve, 5)).then(() => client.get('/things'))
  return { p1, p2, calls }
}

function verdictOf(p: Promise<unknown>): Promise<string> {
  return Promise.race([
    p.then(
      () => 'settled',
      () => 'settled-rejected',
    ),
    new Promise<string>((r) => setTimeout(() => r('pending'), 300)),
  ])
}

// 阴案锚：并发 401 + refresh 失败 → 排队请求必须 settle（原基线 pending 永挂）
// 且以刷新失败 err reject（保真归因——resolve-only 回退形态会以 replay 401 落地·可判别）。
describe('refresh queue failure settlement（§59.609 阴案锚）', () => {
  it('失败路径通知队列：排队请求 settle 且 reject 携带刷新失败 err', async () => {
    const { p1, p2, calls } = scenario25(true)
    await expect(p1).rejects.toThrow('unauthorized')
    const v2 = await verdictOf(p2)
    expect(v2).toBe('settled-rejected')
    await expect(p2).rejects.toThrow('refresh failed')
    // 失败路径零 replay（无 _retry 二次请求）
    expect(calls.filter((c) => c.startsWith('biz:')).length).toBe(2)
  })
})

// 阳案锚：并发 401 + refresh 成功 → 排队请求被 replay 并 settle（成功通知正例不回潮）。
describe('refresh queue success replay（§59.609 阳案锚）', () => {
  it('成功路径通知队列：排队请求 replay 后 settle', async () => {
    const calls = await (async () => {
      const s = scenario25(false)
      const [r1, r2] = await Promise.all([s.p1, s.p2])
      expect((r1 as unknown as { data: { data: { ok: boolean } } }).data.data.ok).toBe(true)
      expect((r2 as unknown as { data: { data: { ok: boolean } } }).data.data.ok).toBe(true)
      return s.calls
    })()
    // 两请求首撞 401 + 两 replay = 4 次 biz 调用（成功通知未删·阴性 C 红）
    expect(calls.filter((c) => c.startsWith('biz:')).length).toBe(4)
  })
})

// 静态形态锚：client.ts 源码形态锁定（注入回退形态逐条可红）。
// 注：源码经 vite ?raw 导入（transform 期读取）——tsconfig types 含
// vite/client 提供 '*?raw' 声明；node:fs 形态在 vue-tsc 下报 TS2591 不可用。
describe('client.ts queue shape anchors（§59.609 静态形态锚）', () => {
  const src = clientSrc

  it('排队 Promise 构造含 reject 通道', () => {
    expect(src.includes('new Promise((resolve, reject)')).toBe(true)
  })

  it('failRefreshQueue 单点：定义+两失败路径调用（≥3 处）', () => {
    expect((src.match(/failRefreshQueue\(/g) || []).length).toBeGreaterThanOrEqual(3)
  })

  it('裸清空 refreshSubscribers = [] 只允许出现在两个通知 helper 内（恰 2 处）', () => {
    expect((src.match(/refreshSubscribers = \[\]/g) || []).length).toBe(2)
  })

  it('成功路径保留 onTokenRefreshed 通知（定义+调用 ≥2 处）', () => {
    expect((src.match(/onTokenRefreshed\(/g) || []).length).toBeGreaterThanOrEqual(2)
    expect(src.includes('refreshSubscribers.forEach((cb) => cb(token))')).toBe(true)
  })
})

// 设计锚（docs/31 §34.12.8 伪代码形态）驻 Go 测试侧：vite fs.allow 拒绝 web 根
// 外的 ?raw 导入（实施中实证「Denied ID」），Go 侧读 docs/31 为 16-18 篇静态锚
// 先例形态——见 internal/api/token_refresh_design_anchor_test.go。
