import { describe, expect, it } from 'vitest'
import zh from '../locales/zh-CN.json'
import en from '../locales/en.json'

// §59.777: 两刀退役域的 i18n 死键防回涨（regex 假绿教训——机制化删除）
describe('locales 退役域死键锚', () => {
  it.each([['zh-CN', zh], ['en', en]])('%s 无 event/cloudFp 命名空间与死键', (_name, d) => {
    const data = d as unknown as Record<string, Record<string, unknown>>
    expect(data.event).toBeUndefined()
    expect(data.cloudFp).toBeUndefined()
    expect(data.nav.cloudFp).toBeUndefined()
    expect(data.nav.torrentEvents).toBeUndefined()
    expect(data.dashboard.chartEvents).toBeUndefined()
    expect(data.settings.cleanupTorrentEventDays).toBeUndefined()
  })
  it.each([['zh-CN', zh], ['en', en]])('%s 趋势图三线键存在（图例引用完整性）', (_name, d) => {
    const data = d as unknown as Record<string, Record<string, Record<string, string>>>
    for (const key of ['chartRSS', 'chartPublish', 'chartReseed']) {
      expect(data.dashboard[key], `dashboard.${key} 应存在（趋势图例引用）`).toBeTruthy()
    }
  })
})
