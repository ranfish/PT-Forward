import { computed, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SiteFieldOverride } from '@/api/supported-sites'
import type { Site } from '@/api/types'

// §59.737 刀1: 站点凭证字段显隐/alias/hint 公共组合式——两页〔详情页/弹窗〕
// 九类凭证字段集**由构造保证同源**（单源防漂移——106 站回归只需验 override 数据流）。
//
// override 外置参数：getSiteFieldOverride 依赖的 _byDomain 是普通 Map 非
// 响应式——composable 内 computed 包裹的话缓存异步加载完成不会触发重算
// 〔时序坑〕——调用方各自管加载时序后传入 Ref。
//
// 消费方：
// - SiteDetail.vue（站点详情——完整配置页）
// - SiteList.vue 编辑弹窗（纯凭证快捷入口）
export function useSiteCredentialFields(
  site: Ref<Partial<Site>>,
  override: Ref<SiteFieldOverride | undefined>,
) {
  const { t } = useI18n()

  const fw = computed(() => site.value.framework as string)

  const needsCookie = computed(() => {
    if (override.value?.showCookie !== undefined) return override.value.showCookie
    return site.value.authType === 'cookie' || !site.value.authType
  })
  const needsApiKey = computed(() => {
    if (override.value?.showApiKey !== undefined) return override.value.showApiKey
    return site.value.authType === 'apikey'
  })
  const needsPasskey = computed(() => {
    if (override.value?.showPasskey !== undefined) return override.value.showPasskey
    return site.value.authType === 'passkey'
  })
  // passkey 输入位：NP/generic/unit3d 下载凭证（含城市 cuhash——passkeyAlias 标签）
  const showPasskeyField = computed(() => {
    if (override.value?.showPasskey !== undefined) return override.value.showPasskey
    const f = fw.value
    return needsPasskey.value || f === 'nexusphp' || f === 'generic' || f === 'unit3d'
  })
  const showBearerToken = computed(() => {
    if (override.value?.showBearerToken !== undefined) return override.value.showBearerToken
    return false
  })
  const showAuthKey = computed(() => {
    if (override.value?.showAuthKey !== undefined) return override.value.showAuthKey
    return fw.value === 'gazelle'
  })
  const showAuthHash = computed(() => {
    if (override.value?.showAuthHash !== undefined) return override.value.showAuthHash
    return false
  })
  const showUserId = computed(() => {
    if (override.value?.showUserId !== undefined) return override.value.showUserId
    return false
  })
  const showRssKey = computed(() => {
    if (override.value?.showRssKey !== undefined) return override.value.showRssKey
    // §59.749: sunnypt 双凭证——API Key（认证）+ RSS Key（下载·辅种链
    // rss/download 唯一通道——download-token 主域 NextAuth 拦死路实测）
    return fw.value === 'gazelle' || fw.value === 'tnode' || fw.value === 'unit3d' || fw.value === 'sunnypt'
  })
  // §59.501: hdupt 上传凭证（临时）
  const showUploadAuth = computed(() => {
    return (site.value.domain ?? '').includes('hdupt.com') || !!site.value.hasUploadAuth
  })
  const showAdvancedCredentials = computed(
    () =>
      showBearerToken.value ||
      showAuthKey.value ||
      showAuthHash.value ||
      showUserId.value ||
      showRssKey.value,
  )

  const authTypeLabels: Record<string, string> = {
    cookie: 'Cookie',
    apikey: 'API Key',
    passkey: 'Passkey',
  }
  const authLabel = computed(() => authTypeLabels[site.value.authType as string] || 'Cookie')

  const apiKeyLabel = computed(() => override.value?.apiKeyLabel || t('sites.apiKey'))
  const apiKeyHint = computed(
    () => site.value.apiKeyMasked || override.value?.apiKeyHint || t('site.inputApiKey'),
  )
  const rssKeyLabel = computed(() => override.value?.rssKeyLabel || t('site.rssKey'))
  const rssKeyHint = computed(
    () => site.value.rssKeyMasked || override.value?.rssKeyHint || t('site.rssKeyPlaceholder'),
  )
  const passkeyAlias = computed(() => site.value.passkeyAlias || '')
  const passkeyLabel = computed(() => passkeyAlias.value || t('sites.passkey'))
  const passkeyHint = computed(() => site.value.passkeyHint || '')

  return {
    needsCookie,
    needsApiKey,
    needsPasskey,
    showPasskeyField,
    showBearerToken,
    showAuthKey,
    showAuthHash,
    showUserId,
    showRssKey,
    showUploadAuth,
    showAdvancedCredentials,
    authLabel,
    apiKeyLabel,
    apiKeyHint,
    rssKeyLabel,
    rssKeyHint,
    passkeyAlias,
    passkeyLabel,
    passkeyHint,
  }
}
