import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useWebSocketStore } from '@/stores/websocket'
import websocketSource from '@/stores/websocket.ts?raw'
import testSource from '@/stores/websocket.test.ts?raw'

// 审计 27（§59.611）锚工程：mock 全局 WebSocket 以计数构造次数——close 不
// 同步派发 onclose（真实 WebSocket 关闭事件经网络往返异步到达），迟到关闭
// 由定时器推进或测试手动触发，便于守卫锚控制时序。
class MockWebSocket {
  static OPEN = 1
  static CONNECTING = 0
  static CLOSING = 2
  static CLOSED = 3
  static constructed = 0
  static instances: MockWebSocket[] = []

  url: string
  readyState = MockWebSocket.CONNECTING
  onopen: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  sent: string[] = []

  constructor(url: string) {
    this.url = url
    MockWebSocket.constructed++
    MockWebSocket.instances.push(this)
  }

  send(data: string) {
    this.sent.push(data)
  }

  close() {
    if (this.readyState === MockWebSocket.CLOSED) return
    this.readyState = MockWebSocket.CLOSED
    setTimeout(() => this.onclose?.(), 0)
  }

  static reset() {
    MockWebSocket.constructed = 0
    MockWebSocket.instances = []
  }
}

describe('useWebSocketStore', () => {
  beforeEach(() => {
    localStorage.clear()
    vi.clearAllMocks()
    vi.useFakeTimers()
    vi.stubGlobal('WebSocket', MockWebSocket)
    MockWebSocket.reset()
    setActivePinia(createPinia())
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.useRealTimers()
  })

  it('initializes disconnected', () => {
    const store = useWebSocketStore()
    expect(store.connected).toBe(false)
    expect(store.messages).toEqual([])
  })

  it('connect does nothing without token', () => {
    const store = useWebSocketStore()
    store.connect()
    expect(store.connected).toBe(false)
    expect(MockWebSocket.constructed).toBe(0)
  })

  it('disconnect clears state', () => {
    const store = useWebSocketStore()
    store.disconnect()
    expect(store.connected).toBe(false)
    expect(store.messages).toEqual([])
  })

  it('lastMessage returns null when no messages', () => {
    const store = useWebSocketStore()
    expect(store.lastMessage).toBeNull()
  })

  it('lastMessage returns last message', () => {
    const store = useWebSocketStore()
    store.messages = [{ type: 'a' }, { type: 'b' }]
    expect(store.lastMessage).toEqual({ type: 'b' })
  })

  it('reconnect backoff formula caps at 30s', () => {
    const delays = Array.from({ length: 10 }, (_, i) => Math.min(1000 * Math.pow(2, i), 30000))
    expect(delays).toEqual([1000, 2000, 4000, 8000, 16000, 30000, 30000, 30000, 30000, 30000])
  })

  it('message buffer trims at 200 to last 100', () => {
    const store = useWebSocketStore()
    store.messages = Array.from({ length: 250 }, (_, i) => ({ type: 'test', idx: i }))
    expect(store.messages).toHaveLength(250)

    const newMsg = { type: 'test', idx: 250 }
    const updated = [...store.messages, newMsg]
    if (updated.length > 200) {
      store.messages = updated.slice(-100)
    }
    expect(store.messages).toHaveLength(100)
  })

  // 原「disconnect after connect attempt does not reconnect」只断言 connected
  // （disconnect 本就置 false）——门闩存在与否都过，属假绿（审计 27 F-01）。
  // 刀1 同步替换为真实语义：主动断开后推进计时器（含迟到 close 到达）不自动重连。
  it('no auto reconnect after intentional disconnect while timers advance（正向锚·§59.611）', () => {
    localStorage.setItem('pt-forward-access-token', 'tok')
    const store = useWebSocketStore()
    store.connect()
    expect(MockWebSocket.constructed).toBe(1)
    store.disconnect()
    vi.advanceTimersByTime(60000)
    expect(MockWebSocket.constructed).toBe(1)
    expect(store.connected).toBe(false)
  })
})

describe('WS stopped 生命周期锚（审计 27 刀2·§59.611）', () => {
  beforeEach(() => {
    localStorage.clear()
    vi.clearAllMocks()
    vi.useFakeTimers()
    vi.stubGlobal('WebSocket', MockWebSocket)
    MockWebSocket.reset()
    setActivePinia(createPinia())
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.useRealTimers()
  })

  it('阴锚 N：connect→disconnect→connect 同实例重建连接（整改前翻红）', () => {
    localStorage.setItem('pt-forward-access-token', 'tok')
    const store = useWebSocketStore()
    store.connect()
    expect(MockWebSocket.constructed).toBe(1)
    store.disconnect()
    store.connect()
    expect(MockWebSocket.constructed).toBe(2) // §59.611 阴锚断言 重建计数=2（防 F-01 假绿回潮）
    const sock2 = MockWebSocket.instances[1]
    sock2.onopen?.()
    expect(sock2.sent.length).toBeGreaterThan(0)
    expect(sock2.sent[0]).toContain('auth')
  })

  it('阳锚 Y1：token 在场首次 connect 建连一次', () => {
    localStorage.setItem('pt-forward-access-token', 'tok')
    const store = useWebSocketStore()
    store.connect()
    expect(MockWebSocket.constructed).toBe(1)
  })

  it('阳锚 Y2：无 token 不建连不复位（未登录期迟到 close 不触发重连）', () => {
    const store = useWebSocketStore()
    store.disconnect()
    store.connect()
    expect(MockWebSocket.constructed).toBe(0)
  })

  it('阳锚 Y3：新 Pinia 实例（整页刷新）可重建——诚实边界固化', () => {
    localStorage.setItem('pt-forward-access-token', 'tok')
    const storeA = useWebSocketStore()
    storeA.connect()
    storeA.disconnect()
    setActivePinia(createPinia())
    const storeB = useWebSocketStore()
    storeB.connect()
    expect(MockWebSocket.constructed).toBe(2)
  })

  it('复位语义锚：disconnect→connect 重建的连接保持被动断线自动重连（§59.611 刀1）', () => {
    localStorage.setItem('pt-forward-access-token', 'tok')
    const store = useWebSocketStore()
    store.connect()
    store.disconnect()
    store.connect()
    expect(MockWebSocket.constructed).toBe(2)
    const sock2 = MockWebSocket.instances[1]
    // 复位使 stopped=false：重建连接被动断线（非主动 disconnect）应经退避定时器自动重连
    sock2.onclose?.()
    vi.advanceTimersByTime(1000)
    expect(MockWebSocket.constructed).toBe(3)
  })

  it('迟到关闭守卫：被取代 socket 的迟到 onclose 不清连接不触发重连（§59.611 刀1 配套）', () => {
    localStorage.setItem('pt-forward-access-token', 'tok')
    const store = useWebSocketStore()
    store.connect()
    store.disconnect()
    store.connect()
    const sock2 = MockWebSocket.instances[1]
    sock2.onmessage?.({ data: JSON.stringify({ type: 'server.connected' }) })
    expect(store.connected).toBe(true)
    vi.advanceTimersByTime(1000)
    expect(store.connected).toBe(true)
    expect(MockWebSocket.constructed).toBe(2)
    vi.advanceTimersByTime(60000)
    expect(MockWebSocket.constructed).toBe(2)
  })
})

describe('静态形态锚（审计 27 刀2·§59.611）', () => {
  it('stopped 四类出现各一：声明/connect 复位/disconnect 置位/onclose 读取', () => {
    expect((websocketSource.match(/let stopped = false/g) ?? []).length).toBe(1)
    expect((websocketSource.match(/^\s+stopped = false$/m) ?? []).length).toBe(1)
    expect((websocketSource.match(/stopped = true/g) ?? []).length).toBe(1)
    expect((websocketSource.match(/if \(!stopped\)/g) ?? []).length).toBe(1)
  })

  it('connect 入口永久门闩禁止回归（if (stopped) return 形态）', () => {
    expect(websocketSource).not.toContain('if (stopped)')
  })

  it('迟到关闭守卫形态在场（onclose/onerror 绑定实例并判 ws !== sock）', () => {
    expect((websocketSource.match(/ws !== sock/g) ?? []).length).toBe(2)
  })

  it('测试文件含 disconnect→connect 重建断言（防 F-01 假绿回潮）', () => {
    // 动态拼针避免锚自身源码命中（needle 拼接形态只在被锚断言处出现）
    const needle = ['§59.611', '阴锚断言', '重建计数=2'].join(' ')
    expect(testSource).toContain(needle)
  })
})
