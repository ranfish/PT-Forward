import { describe, it, expect } from 'vitest'
import { ref } from 'vue'
import { createApp, defineComponent, h } from 'vue'
import { createI18n } from 'vue-i18n'
import { useSiteCredentialFields } from './useSiteCredentialFields'
import type { Site } from '@/api/types'

// §59.737 刀1 锚：凭证字段显隐矩阵——composable 单源（两页同集由构造保证）。

const i18n = createI18n({ legacy: false, messages: { zh: {} } })

// withSetup：setup 上下文包裹（useI18n 需要）
function withSetup<T>(composable: () => T): T {
  let result: T
  const app = createApp(defineComponent({
    setup() {
      result = composable()
      return () => h('div')
    },
  }))
  app.use(i18n)
  app.mount(document.createElement('div'))
  return result!
}

function setup(site: Partial<Site>, override?: Record<string, unknown>) {
  return withSetup(() => useSiteCredentialFields(ref(site) as never, ref(override as never)))
}

describe('useSiteCredentialFields §59.737', () => {
  it('cookie 型 NP 站：cookie + passkey（下载凭证）', () => {
    const f = setup({ authType: 'cookie', framework: 'nexusphp' })
    expect(f.needsCookie.value).toBe(true)
    expect(f.showPasskeyField.value).toBe(true) // NP 下载凭证
    expect(f.needsApiKey.value).toBe(false)
    expect(f.showRssKey.value).toBe(false)
    expect(f.showAdvancedCredentials.value).toBe(false)
  })

  it('apikey 型（如 M-Team）：apiKey + passkey（unit3d 族 rssKey）', () => {
    const f = setup({ authType: 'apikey', framework: 'unit3d' })
    expect(f.needsApiKey.value).toBe(true)
    expect(f.showRssKey.value).toBe(true) // unit3d
    expect(f.showPasskeyField.value).toBe(true) // unit3d passkey
  })

  it('gazelle 型（家园族）：authKey + rssKey 高级族', () => {
    const f = setup({ authType: 'cookie', framework: 'gazelle' })
    expect(f.showAuthKey.value).toBe(true)
    expect(f.showRssKey.value).toBe(true)
    expect(f.showAdvancedCredentials.value).toBe(true)
  })

  it('override 覆盖优先：showPasskey=false 压过框架默认', () => {
    const f = setup({ authType: 'cookie', framework: 'nexusphp' }, { showPasskey: false })
    expect(f.showPasskeyField.value).toBe(false)
  })

  it('hdupt 上传凭证：domain 命中', () => {
    const f = setup({ authType: 'cookie', framework: 'nexusphp', domain: 'pt.hdupt.com' })
    expect(f.showUploadAuth.value).toBe(true)
  })

  it('passkeyAlias 标签（城市 cuhash）', () => {
    const f = setup({ authType: 'cookie', framework: 'nexusphp', passkeyAlias: 'cuhash' })
    expect(f.passkeyLabel.value).toBe('cuhash')
  })
})
