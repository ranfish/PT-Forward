import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import PublishProgressPanel from '../PublishProgressPanel.vue'

// §59.778 锚：一种多站并行态（rowMode=site）的头部契约——
// 不得渲染串行颗语境「正在发布 N+1/M」（并行全站在途无颗间推进概念），
// 直显 currentTitle。删本分支必红（回到视觉矛盾形态）。
// 另锁 stopRequested 不传=停止按钮不显示（一种多站无停止需求·§59.513 设计）。
describe('PublishProgressPanel site 行模式', () => {
  const results = [] as never[]

  it('site 模式直显 currentTitle，不渲染「正在发布 1/N」', () => {
    const w = mount(PublishProgressPanel, {
      props: {
        progress: { done: 0, total: 5, currentTitle: '并行发布 5 站·等待结果' },
        results,
        rowMode: 'site',
      },
    })
    const text = w.find('.pp-current').text()
    expect(text).toContain('并行发布 5 站·等待结果')
    expect(text).not.toContain('正在发布 1/5')
  })

  it('seed 模式保留串行「正在发布 N+1/M」形态', () => {
    const w = mount(PublishProgressPanel, {
      props: {
        progress: { done: 2, total: 5, currentTitle: '标题X' },
        results,
        rowMode: 'seed',
      },
    })
    const text = w.find('.pp-current').text()
    expect(text).toContain('正在发布 3/5')
  })

  it('stopRequested 不传=停止按钮不显示（§59.513/§59.778 设计契约）', () => {
    const w = mount(PublishProgressPanel, {
      props: {
        progress: { done: 0, total: 5, currentTitle: '并行发布 5 站·等待结果' },
        results,
        rowMode: 'site',
      },
    })
    expect(w.text()).not.toContain('停止批量发布')
  })
})
