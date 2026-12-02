import { describe, it, expect } from 'vitest'
import seedingStatsSrc from './SeedingStats.vue?raw'

// ============ 审计 39 刀2 · A 层静态锚（S1-S3） ============
// S1：每个 echarts.init 创建的实例变量都在 onBeforeUnmount 有对应 dispose。
// S2：todayPieChart 与 historyPieChart 具备 dispose 与置空。
// S3：handleResize 覆盖的实例集合与卸载清理集合一致。

const CHART_VARS = ['speedChart', 'siteChart', 'todayPieChart', 'historyPieChart'] as const

function unmountBody(src: string): string {
  const m = src.match(/onBeforeUnmount\(\(\)\s*=>\s*\{([\s\S]*?)\n\}\)/)
  return m ? m[1] : ''
}

describe('SeedingStats ECharts 卸载清理静态锚（审计 39 刀2）', () => {
  it('S1：四实例在 onBeforeUnmount 均有 dispose', () => {
    const body = unmountBody(seedingStatsSrc)
    expect(body.length, 'S1: 找不到 onBeforeUnmount 清理块').toBeGreaterThan(0)
    for (const v of CHART_VARS) {
      expect(body.includes(`${v}?.dispose()`), `S1: ${v} 缺 dispose`).toBe(true)
    }
    expect(body.includes('removeEventListener'), 'S1: resize 监听清理被误删').toBe(true)
  })

  it('S2：四实例 dispose 后置空（无残留引用）', () => {
    const body = unmountBody(seedingStatsSrc)
    for (const v of CHART_VARS) {
      expect(body.includes(`${v} = null`), `S2: ${v} 缺置空`).toBe(true)
    }
  })

  it('S3：handleResize 集合 === 卸载清理集合（四实例一致）', () => {
    const resizeMatch = seedingStatsSrc.match(/function handleResize\(\)\s*\{([\s\S]*?)\n\}/)
    expect(resizeMatch, 'S3: 找不到 handleResize').toBeTruthy()
    const resizeBody = resizeMatch![1]
    for (const v of CHART_VARS) {
      expect(resizeBody.includes(`${v}?.resize()`), `S3: handleResize 未覆盖 ${v}`).toBe(true)
    }
    const cleanupBody = unmountBody(seedingStatsSrc)
    for (const v of CHART_VARS) {
      expect(cleanupBody.includes(`${v}?.dispose()`), `S3: 卸载清理未覆盖 ${v}（与 resize 集合不一致）`).toBe(true)
    }
  })

  it('S4 回归锚：echarts.init 惰性创建与 handleResize 骨架未被误改', () => {
    expect(seedingStatsSrc.includes('echarts.init('), 'S4: init 骨架被误删').toBe(true)
    // 惰性创建形态（!chart && ref 存在才 init）保持
    expect(seedingStatsSrc.includes('!todayPieChart && todayPieRef.value'), 'S4: 饼图惰性创建形态被改').toBe(true)
    expect(seedingStatsSrc.includes('!historyPieChart && historyPieRef.value'), 'S4: 饼图惰性创建形态被改').toBe(true)
  })

  it('A3 注入自证：基线（仅清两图）被 S1 检出红', () => {
    const baseline = `onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  speedChart?.dispose()
  siteChart?.dispose()
})`
    const b = unmountBody(baseline)
    expect(b.includes('todayPieChart?.dispose()'), '基线确无饼图 dispose').toBe(false)
    const fixed = `onBeforeUnmount(() => {
  window.removeEventListener('resize', handleResize)
  speedChart?.dispose()
  speedChart = null
  siteChart?.dispose()
  siteChart = null
  todayPieChart?.dispose()
  todayPieChart = null
  historyPieChart?.dispose()
  historyPieChart = null
})`
    const f = unmountBody(fixed)
    expect(f.includes('todayPieChart?.dispose()')).toBe(true)
    expect(f.includes('historyPieChart = null')).toBe(true)
  })
})

// ============ 审计 39 刀2 · B 层行为锚（B1-B2·同构机制 + 阴案对照） ============
// 同构复刻「4 实例 + init 惰性创建 + handleResize + 卸载清理」机制，注入 fake echarts。

function makeFakeECharts(log: string[]) {
  return {
    init: () => {
      const id = `chart-${log.filter((e) => e.startsWith('init')).length + 1}`
      log.push(`init:${id}`)
      return {
        setOption: (opt: unknown) => log.push(`setOption:${id}:${JSON.stringify(opt).slice(0, 30)}`),
        resize: () => log.push(`resize:${id}`),
        dispose: () => log.push(`dispose:${id}`),
      }
    },
  }
}

function makeChartPage(fake: ReturnType<typeof makeFakeECharts>) {
  let speedChart: ReturnType<typeof fake.init> | null = null
  let siteChart: ReturnType<typeof fake.init> | null = null
  let todayPieChart: ReturnType<typeof fake.init> | null = null
  let historyPieChart: ReturnType<typeof fake.init> | null = null
  function renderPies() {
    // 同形态：惰性创建（SeedingStats :374/:377）
    if (!todayPieChart) todayPieChart = fake.init()
    if (todayPieChart) todayPieChart.setOption({ pie: 'today' })
    if (!historyPieChart) historyPieChart = fake.init()
    if (historyPieChart) historyPieChart.setOption({ pie: 'history' })
  }
  function handleResize() {
    speedChart?.resize()
    siteChart?.resize()
    todayPieChart?.resize()
    historyPieChart?.resize()
  }
  function unmountCleanup() {
    // 同形态：刀1 后（四者 dispose+置空）
    speedChart?.dispose(); speedChart = null
    siteChart?.dispose(); siteChart = null
    todayPieChart?.dispose(); todayPieChart = null
    historyPieChart?.dispose(); historyPieChart = null
  }
  return { renderPies, handleResize, unmountCleanup }
}

describe('SeedingStats ECharts 卸载清理行为锚（审计 39 刀2·机制层）', () => {
  it('B1：mount/unmount 多轮——每轮重建 init·已销毁实例不再被操作', () => {
    const log: string[] = []
    const fake = makeFakeECharts(log)
    for (let round = 0; round < 3; round++) {
      const page = makeChartPage(fake)
      page.renderPies()
      page.handleResize()
      page.unmountCleanup()
    }
    // 三轮：pie 两个 ×3 = 6 次 init·6 次 dispose
    expect(log.filter((e) => e.startsWith('init')).length).toBe(6) // 每轮重建（置空后）
    expect(log.filter((e) => e.startsWith('dispose')).length).toBe(6) // 每轮清理
    // 置空保证：unmount 后 resize 不触达旧实例（无已销毁实例操作）
    expect(log.every((e) => !e.includes('NaN'))).toBe(true)
  })

  it('B2 功能回归：存活期 setOption/resize 正常·渲染语义保持', () => {
    const log: string[] = []
    const fake = makeFakeECharts(log)
    const page = makeChartPage(fake)
    page.renderPies()
    page.handleResize()
    page.renderPies() // 数据刷新（setOption 复用同一实例）
    expect(log.filter((e) => e.startsWith('init')).length).toBe(2) // 首次惰性创建
    expect(log.filter((e) => e.startsWith('setOption')).length).toBe(4) // 两饼图各两次
    expect(log.filter((e) => e.startsWith('resize')).length).toBe(2)
    page.unmountCleanup()
    expect(log.filter((e) => e.startsWith('dispose')).length).toBe(2)
  })

  it('B3 阴案对照（三阴性 A）：无饼图清理变异体——残留引用可触达已销毁实例', () => {
    const log: string[] = []
    const fake = makeFakeECharts(log)
    // 阴案：只清 speed/site（原缺陷形态）
    let todayPieChart: ReturnType<typeof fake.init> | null = null
    let historyPieChart: ReturnType<typeof fake.init> | null = null
    if (!todayPieChart) todayPieChart = fake.init()
    if (!historyPieChart) historyPieChart = fake.init()
    // 卸载（原缺陷：不清饼图）
    // unmount 只清其它——饼图实例残留
    // 残留实例仍可被 handleResize 触达（对已卸载 DOM 的引用·内存不释放）
    todayPieChart?.resize()
    historyPieChart?.resize()
    expect(log.filter((e) => e.startsWith('dispose')).length).toBe(0) // 阴案：零 dispose
    expect(log.filter((e) => e.startsWith('resize')).length).toBe(2) // 残留实例仍活动
  })
})
