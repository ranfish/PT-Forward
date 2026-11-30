import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createApp, defineComponent, ref, watch, onMounted, onUnmounted, nextTick } from 'vue'
/* eslint-disable vue/one-component-per-file -- 锚工程形态：防抖/递归轮询两组同构最小工厂组件（B 层机制实证） */
import publishTorrentsSrc from './PublishTorrents.vue?raw'
import publishDataSrc from './PublishData.vue?raw'
import seedConfigSrc from './SeedConfig.vue?raw'
import publishListSrc from './PublishList.vue?raw'

// ============ §59.612（审计 28 刀2）A 层静态形态锚：解析真实生产 .vue 源码 ============
// 断言「timer 声明全集 ⊆ 卸载钩子清理集（直清 + stop helper 间接清理）」。

function declaredTimers(src: string): string[] {
  return [...src.matchAll(/let (\w+Timer)\b/g)].map((m) => m[1])
}

function unmountHookBody(src: string): string | null {
  const m = src.match(/on(?:BeforeUnmount|Unmounted)\(\(\) => \{([\s\S]*?)\n\}\)/)
  return m ? m[1] : null
}

function clearedTimers(src: string): Set<string> {
  const hook = unmountHookBody(src)
  const cleared = new Set<string>()
  if (!hook) return cleared
  for (const m of hook.matchAll(/clear(?:Timeout|Interval)\((\w+Timer)\)/g)) cleared.add(m[1])
  // stop helper 间接清理：钩子内调用的 stop*() 函数体内清理的 timer 计入
  for (const call of hook.matchAll(/\b(stop\w+)\(\)/g)) {
    const fn = src.match(new RegExp(`function ${call[1]}\\(\\) \\{([\\s\\S]*?)\\n\\}`))
    if (fn) {
      for (const m of fn[1].matchAll(/clear(?:Timeout|Interval)\((\w+Timer)\)/g)) cleared.add(m[1])
    }
  }
  return cleared
}

function assertAllTimersCleared(src: string, file: string) {
  const hook = unmountHookBody(src)
  expect(hook, `${file} 缺卸载钩子（onUnmounted/onBeforeUnmount）`).not.toBeNull()
  const timers = declaredTimers(src)
  const cleared = clearedTimers(src)
  for (const t of timers) {
    expect(cleared.has(t), `${file} 声明的 ${t} 未在卸载钩子清理（全集⊆已清集·§59.612）`).toBe(true)
  }
}

describe('卸载 timer 静态形态锚（审计 28 刀2·§59.612）', () => {
  it('A1：PublishTorrents 声明全集在卸载钩子清理', () => {
    assertAllTimersCleared(publishTorrentsSrc, 'PublishTorrents.vue')
  })

  it('A2：PublishData 声明全集在卸载钩子清理（pollTimer+injectSearchTimer）', () => {
    assertAllTimersCleared(publishDataSrc, 'PublishData.vue')
  })

  it('A3：SeedConfig 四 timer 全集清理（recompute/ntr/declBackfill/search）', () => {
    assertAllTimersCleared(seedConfigSrc, 'SeedConfig.vue')
  })

  it('A4：PublishList 正例锚（有 onUnmounted 且经 stop helper 清理）——常绿基准', () => {
    assertAllTimersCleared(publishListSrc, 'PublishList.vue')
    const hook = unmountHookBody(publishListSrc)
    expect(hook).toContain('stopCandidatePoll()')
  })

  it('A5 解析器自证：合成坏源码检出/合成好源码通过（防恒绿虚锚）', () => {
    const badSrc = `let searchTimer: ReturnType<typeof setTimeout> | undefined\nwatch(x, () => { searchTimer = setTimeout(f, 400) })\n`
    expect(unmountHookBody(badSrc)).toBeNull()
    expect(declaredTimers(badSrc)).toEqual(['searchTimer'])
    expect(clearedTimers(badSrc).has('searchTimer')).toBe(false)

    const goodSrc = `let searchTimer: ReturnType<typeof setTimeout> | undefined\nonUnmounted(() => {\n  if (searchTimer) clearTimeout(searchTimer)\n})\n`
    expect(clearedTimers(goodSrc).has('searchTimer')).toBe(true)

    // helper 间接清理形态自证
    const helperSrc = `let pollTimer: ReturnType<typeof setTimeout> | undefined\nfunction stopPoll() {\n  if (pollTimer) {\n    clearTimeout(pollTimer)\n    pollTimer = undefined\n  }\n}\nonUnmounted(() => {\n  stopPoll()\n})\n`
    expect(clearedTimers(helperSrc).has('pollTimer')).toBe(true)
  })

  it('续期竞态静态锚：SeedConfig 两个递归轮询的停机门闩守卫形态在场', () => {
    // 门闩声明 + 置位 + await 后守卫（≥2 处 return：轮询入口+在途回调）
    for (const flag of ['recomputeStopped', 'declBackfillStopped']) {
      expect((seedConfigSrc.match(new RegExp(`let ${flag} = false`, 'g')) ?? []).length).toBe(1)
      expect((seedConfigSrc.match(new RegExp(`${flag} = true`, 'g')) ?? []).length).toBe(1)
      expect((seedConfigSrc.match(new RegExp(`if \\(${flag}\\) return`, 'g')) ?? []).length).toBeGreaterThanOrEqual(2)
    }
    // 钩子调用两个 stop helper（句柄清理+门闩置位经由同一路径）
    const hook = unmountHookBody(seedConfigSrc)
    expect(hook).toContain('stopRecomputePoll()')
    expect(hook).toContain('stopDeclBackfillPoll()')
  })
})

// ============ §59.612（审计 28 刀2）B 层行为阴阳：机制层同构最小组件 ============
// 生产源码确凿结论以 A 层静态锚为准；B 层证因果机制与整改形态有效性（28 篇 §6 诚实边界）。

function makeDebounceComponent(calls: string[], withCleanup: boolean) {
  return defineComponent({
    setup() {
      const searchText = ref('')
      let searchTimer: ReturnType<typeof setTimeout> | undefined
      watch(searchText, () => {
        if (searchTimer) clearTimeout(searchTimer)
        searchTimer = setTimeout(() => calls.push('fetchList'), 400)
      })
      if (withCleanup) {
        onUnmounted(() => {
          if (searchTimer) clearTimeout(searchTimer)
        })
      }
      onMounted(() => {
        searchText.value = 'kw'
      })
      return () => null
    },
  })
}

function mountApp(comp: ReturnType<typeof defineComponent>) {
  const app = createApp(comp)
  const host = document.createElement('div')
  app.mount(host)
  return app
}

describe('防抖 timer 卸载行为锚（审计 28 刀2·§59.612）', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('B 机制层：无清理的防抖组件卸载后回调仍悬挂触发（实证危害机制）', async () => {
    const calls: string[] = []
    const app = mountApp(makeDebounceComponent(calls, false))
    await nextTick()
    app.unmount()
    vi.advanceTimersByTime(400)
    expect(calls).toEqual(['fetchList'])
  })

  it('B 阳案：补 onUnmounted 清理后卸载归零（整改形态有效）', async () => {
    const calls: string[] = []
    const app = mountApp(makeDebounceComponent(calls, true))
    await nextTick()
    app.unmount()
    vi.advanceTimersByTime(400)
    expect(calls).toEqual([])
  })
})

function makeRecursivePollComponent(
  counter: { fetches: number; renews: number },
  gate: { release: (() => void) | null },
  withLatch: boolean,
) {
  return defineComponent({
    setup() {
      let pollTimer: ReturnType<typeof setTimeout> | undefined
      let stopped = false
      function stop() {
        if (withLatch) stopped = true
        if (pollTimer) {
          clearTimeout(pollTimer)
          pollTimer = undefined
        }
      }
      function poll() {
        if (withLatch && stopped) return
        pollTimer = setTimeout(async () => {
          counter.fetches++
          await new Promise<void>((r) => {
            gate.release = r
          })
          if (withLatch && stopped) return
          counter.renews++
          poll()
        }, 3000)
      }
      onMounted(() => poll())
      onUnmounted(() => stop())
      return () => null
    },
  })
}

describe('递归轮询续期竞态行为锚（审计 28 刀2·§59.612）', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('B 机制层：无停机门闩（仅清句柄）——在途回调 await 后仍续上新句柄（实证竞态）', async () => {
    const counter = { fetches: 0, renews: 0 }
    const gate: { release: (() => void) | null } = { release: null }
    const app = mountApp(makeRecursivePollComponent(counter, gate, false))
    vi.advanceTimersByTime(3000)
    expect(counter.fetches).toBe(1)
    app.unmount()
    gate.release!()
    await Promise.resolve()
    expect(counter.renews).toBe(1)
    vi.advanceTimersByTime(3000)
    expect(counter.fetches).toBe(2)
  })

  it('B 阳案：停机门闩后卸载——在途回调丢弃结果不续期（请求计数恒定·§5 特审锚）', async () => {
    const counter = { fetches: 0, renews: 0 }
    const gate: { release: (() => void) | null } = { release: null }
    const app = mountApp(makeRecursivePollComponent(counter, gate, true))
    vi.advanceTimersByTime(3000)
    expect(counter.fetches).toBe(1)
    app.unmount()
    gate.release!()
    await Promise.resolve()
    vi.advanceTimersByTime(30000)
    expect(counter.fetches).toBe(1)
    expect(counter.renews).toBe(0)
  })
})
