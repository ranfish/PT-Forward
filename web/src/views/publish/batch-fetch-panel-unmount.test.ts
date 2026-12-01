import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, defineComponent, ref, watch, onUnmounted } from 'vue'
import batchFetchSrc from './BatchFetchPanel.vue?raw'

// ============ §59.622（审计 34 刀2·§59.32 v0.0.627/628+§59.495）A/S 层静态形态锚 ============
// A 层：卸载钩子+watch false 清理+handleClose 正例+注入自证。
// S 层：递归轮询续期点停机门闩（控制流形态判定——F-02 教训：禁止按
// 变量名匹配·:321 局部 stopped 仅供消息文案选择非门闩）。

function hasUnmountHook(src: string): boolean {
  return /on(Unmounted|BeforeUnmount)\(/.test(src)
}

function watchStopsOnClose(src: string): boolean {
  // watch false 分支含 stopPolling 调用
  const m = src.match(/watch\(\(\) => props\.open[\s\S]*?\n\}\)/)
  return !!m && /stopPolling\(\)/.test(m[0]) && /else \{[\s\S]*?stopPolling\(\)/.test(m[0])
}

function handleCloseStops(src: string): boolean {
  // A3 正例：handleClose 内 stopPolling（清句柄并入统一路径）
  const m = src.match(/function handleClose\(\) \{[\s\S]*?\n\}/)
  return !!m && /stopPolling\(\)/.test(m[0])
}

function pollHasStopLatch(src: string): boolean {
  // S1 门闩：pollProgress 函数体内——await 之前+await 之后+catch 三处
  // if(标志) return 守卫（控制流形态·变量名不可作判据）。宽松形态：
  // ≥3 处 if (…Stopped…) return 且函数体含 await
  const m = src.match(/function pollProgress\(\) \{[\s\S]*?\n\}/)
  if (!m) return false
  const body = m[0]
  const latches = [...body.matchAll(/if \(\w*[Ss]topped\w*\) return/g)].length
  const hasAwait = /await /.test(body)
  const hasRecursive = /pollProgress\(\)/.test(body)
  return latches >= 3 && hasAwait && hasRecursive
}

function hasStartStopPair(src: string): boolean {
  // start/stop helper 对（28 篇 PublishList 正例同构）：stop 置 true+清
  // 句柄·start 复位 false
  const stopFn = /function stopPolling\(\) \{[\s\S]*?\n\}/.exec(src)
  const startFn = /function startPolling\(\) \{[\s\S]*?\n\}/.exec(src)
  if (!stopFn || !startFn) return false
  const stopSets = /= true/.test(stopFn[0]) && /clearTimeout\(/.test(stopFn[0])
  const startResets = /= false/.test(startFn[0])
  return stopSets && startResets
}

describe('BatchFetchPanel 递归轮询门闩与清理静态锚（审计 34 刀2·§59.622）', () => {
  it('A1：卸载钩子存在（onUnmounted/onBeforeUnmount）', () => {
    expect(hasUnmountHook(batchFetchSrc), 'A1: BatchFetchPanel 缺卸载钩子').toBe(true)
  })

  it('A2：watch(props.open) false 分支调 stopPolling（程序化关闭清理）', () => {
    expect(watchStopsOnClose(batchFetchSrc), 'A2: watch false 分支无 stop（程序化关闭漏清理）').toBe(true)
  })

  it('A3：handleClose 正例——stopPolling 并入统一路径（防误改正例）', () => {
    expect(handleCloseStops(batchFetchSrc), 'A3: handleClose 正例被破坏').toBe(true)
  })

  it('S1：pollProgress 三处门闩守卫（await 前/后+catch——控制流形态）', () => {
    expect(pollHasStopLatch(batchFetchSrc), 'S1: 递归续期点缺门闩（F-02: 按控制流非变量名判定）').toBe(true)
  })

  it('A4/S2 注入自证：基线（无钩子无门闩）注入修复形态后全转绿（非恒红虚锚）', () => {
    const baseline = `import { ref, computed, watch } from 'vue'
let pollTimer = null
function startPolling() { pollProgress() }
function pollProgress() {
  pollTimer = setTimeout(async () => {
    try {
      const resp = await api()
      const data = resp
      if (data?.active) { pollProgress() }
    } catch { if (fetching.value) pollProgress() }
  }, 1500)
}
function handleClose() {
  if (pollTimer) clearTimeout(pollTimer)
  emit('update:open', false)
}
watch(() => props.open, async (val) => {
  if (val) { startPolling() }
})`
    expect(hasUnmountHook(baseline)).toBe(false) // 基线红自证
    expect(watchStopsOnClose(baseline)).toBe(false)
    expect(pollHasStopLatch(baseline)).toBe(false)
    expect(handleCloseStops(baseline)).toBe(false)
    const injected = `import { ref, computed, watch, onUnmounted } from 'vue'
let pollTimer = null
let pollStopped = false
function stopPolling() {
  pollStopped = true
  if (pollTimer) clearTimeout(pollTimer)
  pollTimer = null
}
function startPolling() {
  pollStopped = false
  pollProgress()
}
function pollProgress() {
  pollTimer = setTimeout(async () => {
    if (pollStopped) return
    try {
      const resp = await api()
      if (pollStopped) return
      const data = resp
      if (data?.active) { pollProgress() }
    } catch {
      if (pollStopped) return
      if (fetching.value) pollProgress()
    }
  }, 1500)
}
function handleClose() {
  stopPolling()
  emit('update:open', false)
}
onUnmounted(stopPolling)
watch(() => props.open, async (val) => {
  if (val) { startPolling() } else { stopPolling() }
})`
    expect(hasUnmountHook(injected)).toBe(true)
    expect(watchStopsOnClose(injected)).toBe(true)
    expect(handleCloseStops(injected)).toBe(true)
    expect(pollHasStopLatch(injected)).toBe(true)
    expect(hasStartStopPair(injected)).toBe(true)
  })
})

// ============ B 层行为阴阳（机制层·同构最小组件 + fake timers） ============
// B1 阴案（只清当前句柄无门闩）：卸载后在途请求返回仍续期——请求计数=2。
// B2 阳案（门闩+全路径 stop）：计数=0。

function makePollComponent(withLatch: boolean, calls: number[], firstResolve: () => void) {
  const fetching = ref(true)
  let pollTimer: ReturnType<typeof setTimeout> | null = null
  let pollStopped = false
  let inFlight: { resolve: (v: { data: { active: boolean } }) => void } | null = null
  const progress = () => {
    calls.push(calls.length + 1)
    return new Promise<{ data: { active: boolean } }>((resolve) => {
      inFlight = { resolve }
      firstResolve() // 通知测试：第一轮已挂起（await 在途）
    })
  }
  const pollProgress = () => {
    pollTimer = setTimeout(async () => {
      if (withLatch && pollStopped) return
      try {
        const resp = await progress()
        if (withLatch && pollStopped) return
        if (resp.data?.active) pollProgress()
      } catch {
        if (!(withLatch && pollStopped) && fetching.value) pollProgress()
      }
    }, 1500)
  }
  return {
    component: defineComponent({
      props: { open: { type: Boolean, default: true } },
      setup(props) {
        pollStopped = false
        pollProgress()
        watch(() => props.open, (val) => {
          if (!val) {
            if (pollTimer) clearTimeout(pollTimer) // 两形态都有清理（区分面=门闩）
            if (withLatch) pollStopped = true
          }
        })
        onUnmounted(() => {
          if (pollTimer) clearTimeout(pollTimer)
          if (withLatch) pollStopped = true
        })
        return {}
      },
    }),
    resolveFirst: () => {
      if (inFlight) inFlight.resolve({ data: { active: true } })
    },
  }
}

describe('BatchFetchPanel 轮询续期竞态行为阴阳（审计 34 刀2·机制层）', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('B2：阳案（门闩+全路径 stop）——await 在途时卸载·决议后零续期', async () => {
    const calls: number[] = []
    let firstSuspended = false
    const { component, resolveFirst } = makePollComponent(true, calls, () => {
      firstSuspended = true
    })
    const app = createApp(component)
    const host = document.createElement('div')
    app.mount(host)
    // 第一轮触发·await 挂起（promise 未决）
    await vi.advanceTimersByTimeAsync(1600)
    expect(firstSuspended).toBe(true)
    app.unmount() // 卸载（stop：门闩+清句柄·await 仍在途）
    resolveFirst() // 在途请求现在返回
    await vi.advanceTimersByTimeAsync(5000)
    expect(calls.length).toBe(1) // 只有第一轮——门闩拦住续期
  })

  it('B1：阴案（只清句柄无门闩）——await 在途时卸载·决议后续期（红态自证）', async () => {
    const calls: number[] = []
    let firstSuspended = false
    const { component, resolveFirst } = makePollComponent(false, calls, () => {
      firstSuspended = true
    })
    const app = createApp(component)
    const host = document.createElement('div')
    app.mount(host)
    await vi.advanceTimersByTimeAsync(1600)
    expect(firstSuspended).toBe(true)
    app.unmount() // 只清当前句柄（无门闩·await 在途）
    resolveFirst() // 在途请求返回——无门闩：await 后无条件续期
    await vi.advanceTimersByTimeAsync(5000)
    expect(calls.length).toBeGreaterThanOrEqual(2) // 原缺陷机制：续期链复活
  })
})
