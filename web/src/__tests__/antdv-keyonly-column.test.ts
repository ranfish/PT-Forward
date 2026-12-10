import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import Table from 'ant-design-vue/es/table'

// §59.663 支线锚：antdv Table 列 text 解析契约（DownloadTaskList/
// SeedingDashboard 的 customRender 列依赖）。
//
// 案由：任务表「范围」列只有 key 无 dataIndex → customRender 的 text
// 是【整个 record 对象】（getPathValue(record, undefined) 返回 record）
// → text === 'all' 恒 false → 恒显「仅推送」——与「管理范围」选择器
// 不同步。修复=补 dataIndex；本锚锁定该契约防回归（删 dataIndex 必红）。

const ScopeCol = defineComponent({
  props: { withDataIndex: { type: Boolean, required: true }, received: { type: Object, required: true } },
  setup(props) {
    const column: Record<string, unknown> = {
      title: '范围',
      key: 'scope',
      customRender: ({ text }: { text: unknown }) => {
        ;(props.received as Record<string, unknown>).text = text
        return typeof text === 'object' ? '[OBJECT]' : String(text)
      },
    }
    if (props.withDataIndex) {
      column.dataIndex = 'scope'
    }
    return () =>
      h(Table as never, {
        columns: [column],
        dataSource: [{ id: 1, scope: 'all' }],
        pagination: false as never,
      })
  },
})

describe('antdv 列 text 解析契约（§59.663 支线）', () => {
  it('反例：key-only 列（无 dataIndex）text=整个 record——原缺陷形态', async () => {
    const received: Record<string, unknown> = {}
    const wrapper = mount(ScopeCol, { props: { withDataIndex: false, received } })
    await new Promise((r) => setTimeout(r, 50))
    expect(typeof received.text).toBe('object') // record 对象（含 scope 字段）
    expect(received.text).not.toBe('all') // 决不等同字段字符串——恒走默认分支
    wrapper.unmount()
  })

  it('正例：带 dataIndex 的列 text=字段值——scope=all 渲染为可判等字符串', async () => {
    const received: Record<string, unknown> = {}
    const wrapper = mount(ScopeCol, { props: { withDataIndex: true, received } })
    await new Promise((r) => setTimeout(r, 50))
    expect(received.text).toBe('all') // 字段字符串——判等分支可达
    expect(wrapper.text()).toContain('all')
    wrapper.unmount()
  })
})
