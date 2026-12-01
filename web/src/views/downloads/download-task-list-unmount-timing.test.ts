import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, defineComponent, ref, onMounted, onUnmounted } from 'vue'
import downloadTaskListSrc from './DownloadTaskList.vue?raw'

// ============ §59.624（审计 36 刀2·§59.32）A 层静态形态锚 ============
// A1：onUnmounted 注册必须在 onMounted 外（setup 顶层）且在任何 await 之前。
// A2：setInterval + clearInterval 配对骨架不被误删。
// A3：注入自证（顶层注册形态后 A1 转绿）。
// A4：句柄同一性锚——清理闭包引用的变量与 setInterval 赋值目标为同一标识符。

function analyzeHookTiming(src: string) {
  // 提取 onMounted(async ...) 的完整函数体
  const mountedMatch = src.match(/onMounted\((async\s*)?\(\)\s*=>\s*\{([\s\S]*?)\n\}\)/)
  const mountedBody = mountedMatch ? mountedMatch[2] : ''
  const unmountInsideMounted = mountedBody.includes('onUnmounted(')
  const awaitInMounted = /await /.test(mountedBody)
  const setIntervalInsideMounted = mountedBody.includes('setInterval(')

  // 顶层 onUnmounted（不在 onMounted 体内）
  const allUnmountIdx = [...src.matchAll(/onUnmounted\(/g)].map((m) => m.index ?? -1)
  const mountedRange = mountedMatch ? [mountedMatch.index ?? 0, (mountedMatch.index ?? 0) + mountedMatch[0].length] : [-1, -1]
  const topLevelUnmount = allUnmountIdx.some((i) => i >= 0 && !(i >= mountedRange[0] && i < mountedRange[1]))

  return { unmountInsideMounted, awaitInMounted, setIntervalInsideMounted, topLevelUnmount }
}

function handleIdentity(src: string): { sameHandle: boolean; intervalTarget: string; cleanupRef: string } {
  // setInterval 赋值目标（refreshTimer = setInterval vs const refreshTimer = setInterval）
  const intervalTarget = (/(\w+)\s*=\s*setInterval\(/.exec(src)?.[1] ?? '')
  // onUnmounted 体内 clearInterval 引用
  const unmountMatch = src.match(/onUnmounted\(\(\)\s*=>\s*\{([\s\S]*?)\n\}\)/)
  const cleanupRef = unmountMatch ? (/clearInterval\((\w+)\)/.exec(unmountMatch[1])?.[1] ?? '') : ''
  const sameHandle = intervalTarget !== '' && cleanupRef !== '' && intervalTarget === cleanupRef
  return { sameHandle, intervalTarget, cleanupRef }
}

describe('DownloadTaskList 卸载钩子注册时机静态锚（审计 36 刀2·§59.624）', () => {
  it('A1：onUnmounted 在 setup 顶层（不在 async onMounted 体内）', () => {
    const cur = analyzeHookTiming(downloadTaskListSrc)
    expect(cur.unmountInsideMounted, 'A1: onUnmounted 仍在 async onMounted 体内（await 后注册失败·Vue 框架契约）').toBe(false)
    expect(cur.topLevelUnmount, 'A1: setup 顶层无 onUnmounted 注册').toBe(true)
  })

  it('A2：setInterval + clearInterval 配对骨架不被误删', () => {
    const cur = analyzeHookTiming(downloadTaskListSrc)
    expect(cur.setIntervalInsideMounted, 'A2: setInterval 骨架被误删').toBe(true)
    expect(downloadTaskListSrc.includes('clearInterval('), 'A2: clearInterval 被误删').toBe(true)
  })

  it('A4：句柄同一性——setInterval 赋值目标 === 清理闭包引用', () => {
    const h = handleIdentity(downloadTaskListSrc)
    expect(h.sameHandle, `A4: 句柄不同一（interval→${h.intervalTarget} vs cleanup→${h.cleanupRef}——遮蔽假绿）`).toBe(true)
  })

  it('A3：注入自证——基线（体内注册）检出红·顶层注册转绿', () => {
    const baseline = `onMounted(async () => {
  await init()
  const refreshTimer = setInterval(fn, 30000)
  onUnmounted(() => {
    clearInterval(refreshTimer)
  })
})`
    const curB = analyzeHookTiming(baseline)
    expect(curB.unmountInsideMounted).toBe(true) // 基线确实红
    expect(curB.topLevelUnmount).toBe(false)
    const hB = handleIdentity(baseline)
    expect(hB.sameHandle).toBe(true) // 基线句柄局部同一名（但注册时机错——A1/A4 正交）
    const fixed = `let refreshTimer
onUnmounted(() => {
  if (refreshTimer !== undefined) clearInterval(refreshTimer)
})
onMounted(async () => {
  await init()
  refreshTimer = setInterval(fn, 30000)
})`
    const curF = analyzeHookTiming(fixed)
    expect(curF.unmountInsideMounted).toBe(false)
    expect(curF.topLevelUnmount).toBe(true)
    const hF = handleIdentity(fixed)
    expect(hF.sameHandle).toBe(true)
  })
})

// ============ B 层行为阴阳（机制层·同构最小组件 + fake timers） ============
// B1 阴案：async onMounted 内 await 后注册 → Vue warn + 卸载后 ticks>0。
// B2 阳案：setup 顶层注册 → 零 warn + ticks=0。

function makeComponent(topLevel: boolean, ticks: number[]) {
  let refreshTimer: ReturnType<typeof setInterval> | undefined
  const start = () => {
    refreshTimer = setInterval(() => {
      ticks.push(ticks.length + 1)
    }, 30000)
  }
  return defineComponent({
    setup() {
      if (topLevel) {
        onUnmounted(() => {
          if (refreshTimer !== undefined) clearInterval(refreshTimer)
          refreshTimer = undefined
        })
      }
      onMounted(async () => {
        await Promise.resolve() // 模拟 :611 await
        start()
        if (!topLevel) {
          // B1 形态：await 之后注册（Vue 框架层拒绝——warn）
          onUnmounted(() => {
            if (refreshTimer !== undefined) clearInterval(refreshTimer)
          })
        }
      })
      return {}
    },
  })
}

describe('DownloadTaskList 卸载钩子时机行为阴阳（审计 36 刀2·机制层）', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('B2：阳案（顶层注册）——卸载后 ticks=0', async () => {
    const ticks: number[] = []
    const app = createApp(makeComponent(true, ticks))
    const host = document.createElement('div')
    app.mount(host)
    await vi.advanceTimersByTimeAsync(100) // mounted 内 await 完成+interval 注册
    app.unmount()
    vi.advanceTimersByTime(120000)
    expect(ticks.length).toBe(0) // 顶层注册清理生效
  })

  it('B1：阴案（await 后注册）——卸载后 ticks>0（红态自证·机制对照）', async () => {
    const ticks: number[] = []
    const app = createApp(makeComponent(false, ticks))
    const host = document.createElement('div')
    app.mount(host)
    await vi.advanceTimersByTimeAsync(100)
    app.unmount() // await 后注册的 onUnmounted 被框架拒绝——interval 无清理
    vi.advanceTimersByTime(120000)
    expect(ticks.length).toBeGreaterThanOrEqual(4) // 原缺陷机制：悬挂 interval 持续触发
  })

  it('B3：存活期行为不变——组件在位时 interval 正常触发（回归锚）', async () => {
    const ticks: number[] = []
    const app = createApp(makeComponent(true, ticks))
    const host = document.createElement('div')
    app.mount(host)
    await vi.advanceTimersByTimeAsync(100)
    vi.advanceTimersByTime(90000)
    expect(ticks.length).toBe(3) // 30s×3 次触发——刷新语义保持
    app.unmount()
    vi.advanceTimersByTime(60000)
    expect(ticks.length).toBe(3) // 卸载后停止
  })
})
