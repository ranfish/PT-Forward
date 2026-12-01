import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, defineComponent, ref, onUnmounted } from 'vue'
import orphanFilesSrc from './OrphanFiles.vue?raw'

// ============ §59.621（审计 33 刀2·§59.32 #6 原始点名）A 层静态形态锚 ============
// 断言真实生产 OrphanFiles.vue 源码：卸载钩子在位 + 延迟刷新 timer 全部
// 收进单一句柄（裸 setTimeout(() => fetchOrphans()) 计数=0）+ setInterval
// 正例保持 + 注入自证非虚锚。

function countBareRefreshTimers(src: string): number {
  const re = /setTimeout\(\s*\(\s*\)\s*=>\s*fetchOrphans\(\)\s*,\s*\d+\s*\)/g
  const calls = [...src.matchAll(/setTimeout\(/g)].length
  const bare = [...src.matchAll(re)].length
  return bare
}

function hasUnmountHook(src: string): boolean {
  return /on(Unmounted|BeforeUnmount)\(/.test(src)
}

function scheduleRefreshCleanupCovers(src: string): boolean {
  // 单一句柄形态：scheduleRefresh 捕获句柄 + 卸载钩子内 clearTimeout 同句柄
  const declares = /let refreshTimer/.test(src)
  const schedules = /function scheduleRefresh\(\)/.test(src)
  const unmountClear = /onUnmounted\(\(\) => \{[\s\S]*?clearTimeout\(refreshTimer\)/.test(src)
  return declares && schedules && unmountClear
}

function intervalPositivePresent(src: string): boolean {
  // A3 正例（:430/:461）：timer 声明含 setInterval（三元 onProgress 形态）
  // + finally clearInterval(timer) 共存
  const declares = /const timer = [\s\S]{0,30}setInterval\(/.test(src)
  return declares && /clearInterval\(timer\)/.test(src)
}

describe('OrphanFiles 卸载 timer 静态形态锚（审计 33 刀2·§59.621）', () => {
  it('A1：卸载钩子存在（onUnmounted/onBeforeUnmount）', () => {
    expect(hasUnmountHook(orphanFilesSrc), 'A1: OrphanFiles.vue 缺卸载钩子（§59.32 #6 原始点名对象）').toBe(true)
  })

  it('A2：裸 setTimeout(() => fetchOrphans()) 计数=0（全部收进单一句柄）', () => {
    expect(countBareRefreshTimers(orphanFilesSrc), 'A2: 存在裸延迟刷新 timer（须 scheduleRefresh 收编）').toBe(0)
    expect(scheduleRefreshCleanupCovers(orphanFilesSrc), 'A2: 单一句柄形态不完整（声明+调度+卸载清理三件）').toBe(true)
  })

  it('A3：setInterval 正例保持（:430/:461 不被误伤）', () => {
    expect(intervalPositivePresent(orphanFilesSrc), 'A3: 恢复进度轮询正例（setInterval+finally clearInterval）被破坏').toBe(true)
  })

  it('A4：注入自证——基线（裸 timer 无钩子）注入修复形态后 A1/A2 转绿（非恒红虚锚）', () => {
    const baseline = `import { ref, onMounted } from 'vue'
async function fetchOrphans() {}
function recover() {
  setTimeout(() => fetchOrphans(), 2000)
}
onMounted(() => { fetchOrphans() })`
    expect(hasUnmountHook(baseline)).toBe(false) // 基线确实红
    expect(countBareRefreshTimers(baseline)).toBe(1)
    const injected = `import { ref, onMounted, onUnmounted } from 'vue'
let refreshTimer
function scheduleRefresh() {
  if (refreshTimer) clearTimeout(refreshTimer)
  refreshTimer = setTimeout(() => { refreshTimer = undefined; fetchOrphans() }, 2000)
}
function recover() {
  scheduleRefresh()
}
onMounted(() => { fetchOrphans() })
onUnmounted(() => {
  if (refreshTimer) clearTimeout(refreshTimer)
  refreshTimer = undefined
})`
    expect(hasUnmountHook(injected)).toBe(true)
    expect(countBareRefreshTimers(injected)).toBe(0)
    expect(scheduleRefreshCleanupCovers(injected)).toBe(true)
  })
})

// ============ B 层行为阴阳（机制层·同构最小组件 + fake timers） ============
// B1 阴案（未清）：卸载后到点仍触发 fetchOrphans。
// B2 阳案（补清理）：卸载后到点归零 calls=[]。

function makeComponent(withCleanup: boolean, calls: string[]) {
  let refreshTimer: ReturnType<typeof setTimeout> | undefined
  function fetchOrphans() {
    calls.push('fetchOrphans')
  }
  function scheduleRefresh() {
    if (refreshTimer) clearTimeout(refreshTimer)
    refreshTimer = setTimeout(() => {
      refreshTimer = undefined
      fetchOrphans()
    }, 2000)
  }
  return defineComponent({
    setup() {
      if (withCleanup) {
        onUnmounted(() => {
          if (refreshTimer) clearTimeout(refreshTimer)
          refreshTimer = undefined
        })
      }
      scheduleRefresh() // 模拟恢复成功后的延迟刷新触发
      return { scheduleRefresh }
    },
  })
}

describe('OrphanFiles 卸载 timer 行为阴阳（审计 33 刀2·机制层）', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('B2：阳案（补 onUnmounted 清理）——卸载后推进 2s 零触发', () => {
    const calls: string[] = []
    const app = createApp(makeComponent(true, calls))
    const host = document.createElement('div')
    app.mount(host)
    app.unmount()
    vi.advanceTimersByTime(2500)
    expect(calls).toEqual([]) // 清理生效——到点前卸载即取消
  })

  it('B1：阴案（未清理形态）——卸载后推进 2s 仍触发（红态自证）', () => {
    const calls: string[] = []
    const app = createApp(makeComponent(false, calls))
    const host = document.createElement('div')
    app.mount(host)
    app.unmount()
    vi.advanceTimersByTime(2500)
    expect(calls).toEqual(['fetchOrphans']) // 原缺陷机制：卸载后悬挂回调仍执行
  })

  it('B3：存活期行为不变——组件在位时到点正常触发一次（回归锚）', () => {
    const calls: string[] = []
    const app = createApp(makeComponent(true, calls))
    const host = document.createElement('div')
    app.mount(host)
    vi.advanceTimersByTime(2500)
    expect(calls).toEqual(['fetchOrphans']) // 2s 延迟刷新语义保持
    app.unmount()
  })
})
