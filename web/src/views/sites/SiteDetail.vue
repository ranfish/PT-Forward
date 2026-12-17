<template>
  <div>
    <a-page-header :title="site.name || maskDomain(site.domain)" @back="$router.push('/sites')">
      <template #tags>
        <a-tag v-if="needsCookie && site.hasCookie" color="green">{{ t('site.cookieValid') }}</a-tag>
        <a-tag v-else-if="needsCookie" color="red">{{ t('site.cookieNotConfigured') }}</a-tag>
        <a-tag v-if="needsApiKey && site.hasApiKey" color="green">{{ t('site.apiKeyValid') }}</a-tag>
        <a-tag v-else-if="needsApiKey" color="red">{{ t('site.apiKeyNotConfigured') }}</a-tag>
        <a-tag v-if="needsPasskey && site.hasPasskey" color="green">{{ t('site.passkeyValid') }}</a-tag>
        <a-tag v-else-if="needsPasskey" color="red">{{ t('site.passkeyNotConfigured') }}</a-tag>
        <a-tag v-if="showAuthKey && site.hasAuthKey" color="green">{{ t('site.authKeyValid') }}</a-tag>
        <a-tag v-if="showRssKey && site.hasRssKey" color="green">{{ t('site.rssKeyValid') }}</a-tag>
      </template>
      <template #extra>
        <a-tag color="blue">{{ frameworkLabels[site.framework as string] || site.framework }}</a-tag>
      </template>
    </a-page-header>

    <a-spin :spinning="loading">
      <div style="margin-bottom: 16px; display: flex; gap: 8px; align-items: center;">
        <a-button v-if="siteFrozen" type="primary" danger size="small" :loading="freezeLoading" @click="handleUnfreeze">{{ t('site.unfreeze') }}</a-button>
        <a-button v-else size="small" :loading="freezeLoading" @click="showFreezeModal = true">{{ t('site.freeze') }}</a-button>
        <a-tag v-if="siteFrozen" color="red">{{ t('site.frozen') }}</a-tag>
      </div>

      <a-modal v-model:open="showFreezeModal" :title="t('site.freezeTitle')" @ok="handleFreeze">
        <a-form layout="vertical">
          <a-form-item :label="t('site.freezeDuration')">
            <a-input v-model:value="freezeForm.duration" placeholder="1h / 30m / 2d" />
          </a-form-item>
          <a-form-item :label="t('site.freezeReason')">
            <a-textarea v-model:value="freezeForm.reason" :rows="2" />
          </a-form-item>
        </a-form>
      </a-modal>

      <a-descriptions bordered :column="2" style="margin-bottom: 24px">
        <a-descriptions-item :label="t('common.name')">{{ site.name }}</a-descriptions-item>
        <a-descriptions-item :label="t('site.framework')">
          <a-tag :color="frameworkColors[site.framework as string] || 'default'">
            {{ frameworkLabels[site.framework as string] || site.framework }}
          </a-tag>
        </a-descriptions-item>
        <a-descriptions-item :label="t('site.authType')">{{ authLabel }}</a-descriptions-item>
        <a-descriptions-item v-if="needsCookie" :label="t('sites.cookie')">{{ site.hasCookie ? t('common.configured') : t('common.notConfigured') }}</a-descriptions-item>
        <a-descriptions-item v-if="needsApiKey" :label="apiKeyLabel">{{ site.hasApiKey ? t('common.configured') : t('common.notConfigured') }}</a-descriptions-item>
        <a-descriptions-item v-if="needsPasskey" :label="t('sites.passkey')">{{ site.hasPasskey ? t('common.configured') : t('common.notConfigured') }}</a-descriptions-item>
        <a-descriptions-item v-if="showAuthKey && site.hasAuthKey" :label="t('sites.authKey')">{{ t('common.configured') }}</a-descriptions-item>
        <a-descriptions-item v-if="showRssKey && site.hasRssKey" :label="rssKeyLabel">{{ t('common.configured') }}</a-descriptions-item>
        <a-descriptions-item :label="t('site.enabledLabel')"><a-badge :status="site.enabled ? 'success' : 'default'" :text="site.enabled ? t('common.yes') : t('common.no')" /></a-descriptions-item>
        <a-descriptions-item :label="t('site.role')">{{ formatRoles(site.isSource, site.isTarget) }}</a-descriptions-item>
        <a-descriptions-item :label="t('site.participateAutoPublishLabel')">{{ site.participateAutoPublish ? t('common.yes') : t('common.no') }}</a-descriptions-item>
        <a-descriptions-item :label="t('site.assumeFreeLabel')">
          <a-badge v-if="site.assumeFree" status="warning" :text="t('common.yes')" />
          <span v-else>{{ t('common.no') }}</span>
        </a-descriptions-item>
        <a-descriptions-item v-if="needsCookie" :label="t('site.cookieCloudSyncLabel')">{{ site.cookieCloudSync ? t('common.yes') : t('common.no') }}</a-descriptions-item>
        <a-descriptions-item :label="t('site.proxyAddress')">{{ site.proxyUrl || '-' }}</a-descriptions-item>
        <a-descriptions-item :label="t('site.skipSslVerify')">{{ site.skipSslVerify ? t('common.yes') : t('common.no') }}</a-descriptions-item>
        <a-descriptions-item :label="t('site.maxConcurrent')">{{ site.maxConcurrent || 2 }}</a-descriptions-item>
        <a-descriptions-item :label="t('common.createdAt')">{{ formatTime(site.createdAt) }}</a-descriptions-item>
      </a-descriptions>

      <a-card :title="t('site.siteStats')" style="margin-bottom: 24px">
        <template #extra>
          <a-button size="small" :loading="statsSyncing" @click="syncStats">{{ t('site.syncStats') }}</a-button>
        </template>
        <a-spin :spinning="statsLoading">
          <a-row :gutter="16">
            <a-col :span="4"><a-statistic :title="t('site.uploadBytes')" :value="formatBytes(stats.uploadBytes)" /></a-col>
            <a-col :span="4"><a-statistic :title="t('site.downloadBytes')" :value="formatBytes(stats.downloadBytes)" /></a-col>
            <a-col :span="4"><a-statistic :title="t('site.ratio')" :value="Number(stats.uploadBytes ?? 0) > 0 && Number(stats.downloadBytes ?? 0) === 0 ? '∞' : (Number.isFinite(stats.ratio) ? stats.ratio!.toFixed(2) : '-')" /></a-col>
            <a-col :span="4"><a-statistic :title="t('site.seedingCount')" :value="stats.seedingCount ?? '-'" /></a-col>
            <a-col :span="4"><a-statistic :title="t('site.seedingPoints')" :value="stats.seedingPoints ?? '-'" /></a-col>
            <a-col :span="4"><a-statistic :title="t('site.bonusPoints')" :value="stats.bonusPoints ?? '-'" /></a-col>
          </a-row>
          <a-row :gutter="16" style="margin-top: 12px">
            <a-col :span="4"><a-statistic :title="t('site.seedingSize')" :value="formatBytes(stats.seedingSize)" /></a-col>
            <a-col :span="4"><a-statistic :title="t('site.userClass')" :value="stats.userClass || '-'" /></a-col>
            <a-col :span="8"><a-statistic :title="t('site.statsSyncedAt')" :value="formatTime(stats.statsSyncedAt)" /></a-col>
          </a-row>
        </a-spin>
      </a-card>

      <a-card :title="t('site.siteSettings')" style="margin-bottom: 24px">
        <a-form :model="settingsForm" layout="vertical">
          <div class="section-title">{{ t('site.basicInfo') }}</div>
          <a-row :gutter="24">
            <a-col :span="8">
              <a-form-item :label="t('common.name')">
                <a-input v-model:value="settingsForm.name" />
              </a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item :label="t('site.baseUrl')">
                <a-input :value="maskDomain(settingsForm.baseUrl)" disabled />
              </a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item :label="t('site.alternativeDomains')">
                <a-input v-model:value="settingsForm.alternativeDomains" :placeholder="t('site.alternativeDomainsPlaceholder')" />
              </a-form-item>
            </a-col>
          </a-row>

          <div class="section-title">{{ t('site.roleAndPublish') }}</div>
          <a-row :gutter="24">
            <a-col :span="6">
              <a-form-item :label="t('site.enabledLabel')">
                <a-switch v-model:checked="settingsForm.enabled" />
              </a-form-item>
            </a-col>
            <a-col :span="6">
              <a-form-item :label="t('site.participateAutoPublishLabel')">
                <a-switch v-model:checked="settingsForm.participateAutoPublish" />
              </a-form-item>
            </a-col>
            <a-col :span="6">
              <a-form-item :label="t('site.asSource')">
                <!-- §59.736 刀0: 官组映射门（对齐弹窗——无映射站不能开源站） -->
                <a-tooltip :title="sourceGateBlocked ? '该站点无官组映射，不能作为源站' : ''">
                  <a-switch v-model:checked="settingsForm.isSource" :disabled="sourceGateBlocked" />
                </a-tooltip>
              </a-form-item>
            </a-col>
            <a-col :span="6">
              <a-form-item :label="t('site.asTarget')">
                <!-- §59.736 刀0: isTarget 开关补位（弹窗精简前置——disabled 同弹窗 publishSupported 门） -->
                <a-switch v-model:checked="settingsForm.isTarget" :disabled="!site.publishSupported && !site.isTarget" />
              </a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="24">
            <a-col :span="12">
              <a-form-item :label="t('site.reseedTarget')">
                <a-switch v-model:checked="settingsForm.isReseedTarget" />
              </a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="24">
            <a-col :span="24">
              <a-form-item :label="t('site.assumeFreeLabel')">
                <a-switch v-model:checked="settingsForm.assumeFree" />
                <span style="font-size: 12px; color: #999; margin-left: 12px;">{{ t('site.assumeFreeHint') }}</span>
              </a-form-item>
            </a-col>
          </a-row>

          <div v-if="needsCookie" class="section-title">{{ t('site.cookieCloudSyncLabel') }}</div>
          <a-row v-if="needsCookie" :gutter="24">
            <a-col :span="6">
              <a-form-item :label="t('site.cookieCloudSyncLabel')">
                <a-switch v-model:checked="settingsForm.cookieCloudSync" />
              </a-form-item>
            </a-col>
          </a-row>

          <div class="section-title">{{ t('site.network') }}</div>
          <a-row :gutter="24">
            <a-col :span="8">
              <a-form-item :label="t('site.proxyAddress')">
                <a-input v-model:value="settingsForm.proxyUrl" :placeholder="t('site.proxyPlaceholder')" />
              </a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item :label="t('site.skipSslVerify')">
                <a-switch v-model:checked="settingsForm.skipSslVerify" />
              </a-form-item>
            </a-col>
            <a-col :span="8">
              <!-- §59.736 刀0: useGlobalProxy 开关补位（弹窗精简前置——原仅弹窗有） -->
              <a-form-item label="使用全局代理">
                <a-switch v-model:checked="settingsForm.useGlobalProxy" />
                <div style="font-size: 11px; color: #999; margin-top: 2px">勾选后使用 /settings 中配置的全局代理</div>
              </a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item :label="t('site.maxConcurrent')">
                <a-input-number v-model:value="settingsForm.maxConcurrent" :min="1" :max="100" style="width: 100%" />
                <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('site.maxConcurrentHint') }}</div>
              </a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item :label="t('site.downloadHourlyLimit')">
                <a-input-number v-model:value="settingsForm.downloadHourlyLimit" :min="0" :max="100000" style="width: 100%" />
                <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('site.downloadHourlyLimitHint') }}</div>
              </a-form-item>
            </a-col>
          </a-row>

          <div class="section-title">{{ t('site.hrStrategy') }}</div>
          <a-form-item :label="t('site.hrStrategy')">
            <a-select v-model:value="settingsForm.hrStrategy" allow-clear :placeholder="t('site.hrStrategyPlaceholder')" style="max-width: 400px">
              <a-select-option value="protect">{{ t('site.hrProtect') }}</a-select-option>
              <a-select-option value="ignore">{{ t('site.hrIgnore') }}</a-select-option>
              <a-select-option value="skip">{{ t('site.hrStrict') }}</a-select-option>
            </a-select>
          </a-form-item>

          <div v-if="settingsForm.isReseedTarget" class="section-title">{{ t('site.seedFeatureRateLimit') }}</div>
          <a-row v-if="settingsForm.isReseedTarget" :gutter="24">
            <a-col :span="8">
              <a-form-item :label="t('site.reseedLimitCount')">
                <a-input-number v-model:value="settingsForm.reseedLimitCount" :min="0" :max="10000" style="width: 100%" />
                <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('site.reseedLimitCountHint') }}</div>
              </a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item :label="t('site.reseedLimitInterval')">
                <a-input-number v-model:value="settingsForm.reseedLimitInterval" :min="0" :max="3600" style="width: 100%" />
                <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('site.reseedLimitIntervalHint') }}</div>
              </a-form-item>
            </a-col>
          </a-row>

          <div v-if="settingsForm.isReseedTarget" class="section-title">{{ t('site.iyuuRateLimit') }}</div>
          <a-row v-if="settingsForm.isReseedTarget" :gutter="24">
            <a-col :span="8">
              <a-form-item :label="t('site.iyuuLimitCount')">
                <a-input-number v-model:value="settingsForm.iyuuLimitCount" :min="0" :max="10000" style="width: 100%" />
                <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('site.reseedLimitCountHint') }}</div>
              </a-form-item>
            </a-col>
            <a-col :span="8">
              <a-form-item :label="t('site.iyuuLimitInterval')">
                <a-input-number v-model:value="settingsForm.iyuuLimitInterval" :min="0" :max="3600" style="width: 100%" />
                <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('site.reseedLimitIntervalHint') }}</div>
              </a-form-item>
            </a-col>
          </a-row>

          <a-form-item>
            <a-button type="primary" @click="updateSettings">{{ t('site.saveSettings') }}</a-button>
          </a-form-item>
        </a-form>
      </a-card>

      <a-card :title="needsCookie ? t('site.credentialManagementHint') : t('site.credentialManagement')" style="margin-bottom: 24px">
        <a-form :model="credForm" layout="vertical">
          <div class="section-title">{{ t('site.basicCredentials') }}</div>
          <a-row :gutter="24">
            <a-col v-if="needsCookie" :span="24">
              <a-form-item :label="t('sites.cookie')">
                <a-textarea v-model:value="credForm.cookie" :rows="3" :placeholder="site.cookieMasked || t('site.inputCookie')" />
              </a-form-item>
            </a-col>
          </a-row>
          <a-row :gutter="24">
            <a-col v-if="needsApiKey" :span="12">
              <a-form-item :label="apiKeyLabel">
                <a-input v-model:value="credForm.apiKey" :placeholder="apiKeyHint" />
              </a-form-item>
            </a-col>
            <a-col v-if="showPasskeyField" :span="12">
              <a-form-item :label="site.passkeyAlias || t('sites.passkey')">
                <template v-if="site.passkeyHint" #extra>
                  <span style="color: rgba(0,0,0,0.45); font-size: 12px;">{{ site.passkeyHint }}</span>
                </template>
                <a-input
                  v-model:value="credForm.passkey"
                  :placeholder="site.passkeyMasked || (site.passkeyAlias ? `${t('site.inputPasskey')}${site.passkeyAlias}` : t('site.inputPasskey'))"
                />
              </a-form-item>
            </a-col>
            <!-- §59.501: 临时上传 Basic Auth（好多油临时措施·站点放开后请清空）。
                 首版误置于 needsApiKey 列内被 cookie 站隐藏（好多油 auth_type=cookie）。
                 显示条件=好多油域 或 已配置（放开后可编辑/清空） -->
            <a-col v-if="site.domain?.includes('hdupt.com') || site.hasUploadAuth" :span="12">
              <a-form-item label="上传凭证（临时）">
                <a-input-password v-model:value="credForm.uploadAuth" :placeholder="site.hasUploadAuth ? '已配置（user:pass·可修改或清空）' : '站点临时要求上传凭证时填写（user:pass）'" />
              </a-form-item>
            </a-col>
          </a-row>

          <template v-if="showAdvancedCredentials">
            <div class="section-title">{{ t('site.advancedCredentials') }}</div>
            <a-row :gutter="24">
              <a-col v-if="showBearerToken" :span="12">
                <a-form-item :label="t('site.bearerToken')">
                  <a-input v-model:value="credForm.bearerToken" :placeholder="t('site.bearerTokenPlaceholder')" />
                </a-form-item>
              </a-col>
              <a-col v-if="showAuthKey" :span="6">
                <a-form-item :label="t('site.authKey')">
                  <a-input v-model:value="credForm.authKey" :placeholder="site.authKeyMasked || t('site.authKeyPlaceholder')" />
                </a-form-item>
              </a-col>
              <a-col v-if="showAuthHash" :span="6">
                <a-form-item :label="t('site.authHash')">
                  <a-input v-model:value="credForm.authHash" :placeholder="t('site.authHashPlaceholder')" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="24">
              <a-col v-if="showUserId" :span="6">
                <a-form-item :label="t('site.userId')">
                  <a-input-number v-model:value="credForm.userId" :placeholder="t('site.userIdPlaceholder')" style="width: 100%" />
                </a-form-item>
              </a-col>
              <a-col v-if="showRssKey" :span="6">
                <a-form-item :label="rssKeyLabel">
                  <a-input v-model:value="credForm.rssKey" :placeholder="site.rssKeyMasked || rssKeyHint" />
                </a-form-item>
              </a-col>
            </a-row>
          </template>

          <a-form-item>
            <a-button type="primary" @click="updateCredentials">{{ t('site.saveCredentials') }}</a-button>
          </a-form-item>
        </a-form>
      </a-card>

      <!-- §59.157+§59.318 回归审核修复: 发布表单配置卡改挂 publishSupported——原
           v-if="site.isTarget" 在新语义下死锁（无配置站 is_target=false → 卡片
           隐藏 → 无法首次配置 → 永远无法启用）。适配站恒可见（配置/暂停/启用
           三态均可编辑）；未适配站正确隐藏。 -->
      <a-card v-if="site.publishSupported || site.isTarget" title="发布配置">
        <FormConfigPanel :site-name="site.name" />
      </a-card>
    </a-spin>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { message } from 'ant-design-vue'
import FormConfigPanel from '@/views/publish/FormConfigPanel.vue'
import { useI18n } from 'vue-i18n'
import { sitesApi } from '@/api/sites'
import { publishTorrentsApi } from '@/api/publish'
import { ensureSupportedSitesCache, getSiteFieldOverride } from '@/api/supported-sites'
import type { Site, SiteCredentials } from '@/api/types'

interface SiteStatsData {
  uploadBytes?: number
  downloadBytes?: number
  ratio?: number
  seedingCount?: number
  seedingPoints?: number
  bonusPoints?: number
  seedingSize?: number
  userClass?: string
  statsSyncedAt?: string
}

const { t } = useI18n()

const route = useRoute()
const siteId = Number(route.params.id)

// §59.736 刀0: 官组映射集（isSource 禁用门数据源——与站点列表弹窗同源同 API）
const groupedSites = ref<Set<string>>(new Set())
const sourceGateBlocked = computed(() => !groupedSites.value.has(site.value.name || ''))

async function fetchGroupedSites() {
  try {
    const resp = await publishTorrentsApi.listGroupedSiteNames()
    groupedSites.value = new Set(resp.data?.data?.sites || [])
  } catch { /* ignore */ }
}

const loading = ref(false)
const site = ref<Partial<Site>>({})
const credForm = reactive({ cookie: '', passkey: '', apiKey: '', bearerToken: '', authKey: '', authHash: '', userId: undefined as number | undefined, rssKey: '', uploadAuth: '' })

// §59.318: 角色显示（语义拆分后两参——辅种探测开关独立列展示）
function formatRoles(isSource?: boolean, isTarget?: boolean): string {
  const roles: string[] = []
  if (isSource) roles.push(t('site.roleSource'))
  if (isTarget) roles.push(t('site.roleTarget'))
  return roles.length > 0 ? roles.join(' / ') : '-'
}

const settingsForm = reactive({
  name: '',
  baseUrl: '',
  alternativeDomains: '',
  enabled: true,
  isSource: false,
  isTarget: false,
  participateAutoPublish: true,
  assumeFree: false,
  cookieCloudSync: false,
  proxyUrl: '',
  useGlobalProxy: false,
  skipSslVerify: false,
  maxConcurrent: 2,
  downloadHourlyLimit: 95,
  hrStrategy: '',
  isReseedTarget: false,
  reseedLimitCount: 0,
  reseedLimitInterval: 0,
  iyuuLimitCount: 0,
  iyuuLimitInterval: 0,
})

const authTypeLabels: Record<string, string> = {
  cookie: 'Cookie',
  apikey: 'API Key',
  passkey: 'Passkey',
}

const fw = computed(() => site.value.framework as string)
const supportedSitesLoaded = ref(false)
const override = computed(() => {
  if (!supportedSitesLoaded.value) return undefined
  return getSiteFieldOverride(site.value.domain as string)
})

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
const showPasskeyField = computed(() => {
  if (override.value?.showPasskey !== undefined) return override.value.showPasskey
  const f = site.value.framework as string
  return needsPasskey.value || (f === 'nexusphp' || f === 'generic' || f === 'unit3d')
})
const authLabel = computed(() => authTypeLabels[site.value.authType as string] || 'Cookie')

const apiKeyLabel = computed(() => override.value?.apiKeyLabel || t('sites.apiKey'))
const apiKeyHint = computed(() => site.value.apiKeyMasked || (override.value?.apiKeyHint || t('site.inputApiKey')))
const rssKeyLabel = computed(() => override.value?.rssKeyLabel || t('site.rssKey'))
const rssKeyHint = computed(() => override.value?.rssKeyHint || t('site.rssKeyPlaceholder'))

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
  return fw.value === 'gazelle' || fw.value === 'tnode' || fw.value === 'unit3d'
})
const showAdvancedCredentials = computed(() => showBearerToken.value || showAuthKey.value || showAuthHash.value || showUserId.value || showRssKey.value)

const statsLoading = ref(false)
const statsSyncing = ref(false)
const stats = ref<SiteStatsData>({})

import { formatBytes, formatTime, maskDomain } from '@/utils/format'
const frameworkColors: Record<string, string> = {
  nexusphp: 'blue', unit3d: 'green', gazelle: 'purple',
  mteam: 'orange', rousi: 'pink', tnode: 'cyan', luminance: 'magenta', generic: 'default',
}

const frameworkLabels: Record<string, string> = {
  nexusphp: 'NexusPHP', unit3d: 'UNIT3D', gazelle: 'Gazelle',
  mteam: 'M-Team', cola: 'Cola (ReelCore)', hdarea: 'HDArea API', rousi: 'Rousi', tnode: 'TNode', luminance: 'Luminance', generic: 'Generic',
  hxpt: 'Hxpt API',
}

const siteFrozen = ref(false)
const freezeLoading = ref(false)
const showFreezeModal = ref(false)
const freezeForm = reactive({ duration: '1h', reason: '' })

async function checkFreezeStatus() {
  try {
    const resp = await sitesApi.getFreezeStatus(siteId)
    siteFrozen.value = resp.data.data?.frozen ?? false
  } catch {
    siteFrozen.value = false
  }
}

async function handleFreeze() {
  freezeLoading.value = true
  try {
    await sitesApi.freezeSite(siteId, freezeForm)
    message.success(t('site.freezeSuccess'))
    siteFrozen.value = true
    showFreezeModal.value = false
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    freezeLoading.value = false
  }
}

async function handleUnfreeze() {
  freezeLoading.value = true
  try {
    await sitesApi.unfreezeSite(siteId)
    message.success(t('site.unfreezeSuccess'))
    siteFrozen.value = false
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    freezeLoading.value = false
  }
}

async function fetchSite() {
  loading.value = true
  try {
    const resp = await sitesApi.get(siteId)
    site.value = resp.data.data || {}
    Object.assign(settingsForm, {
      name: site.value.name || '',
      baseUrl: site.value.baseUrl || '',
      alternativeDomains: altDomainsToText(site.value.alternativeDomains),
      enabled: site.value.enabled !== undefined ? site.value.enabled : true,
      isSource: site.value.isSource || false,
      isTarget: site.value.isTarget || false,
      participateAutoPublish: site.value.participateAutoPublish !== undefined ? site.value.participateAutoPublish : true,
      assumeFree: site.value.assumeFree || false,
      cookieCloudSync: site.value.cookieCloudSync || false,
      proxyUrl: site.value.proxyUrl || '',
      useGlobalProxy: site.value.useGlobalProxy || false,
      skipSslVerify: site.value.skipSslVerify || false,
      maxConcurrent: site.value.maxConcurrent || 2,
      downloadHourlyLimit: site.value.downloadHourlyLimit !== undefined ? site.value.downloadHourlyLimit : 95,
      hrStrategy: site.value.hrStrategy || '',
      isReseedTarget: site.value.isReseedTarget || false,
      reseedLimitCount: site.value.reseedLimitCount || 0,
      reseedLimitInterval: site.value.reseedLimitInterval || 0,
      iyuuLimitCount: site.value.iyuuLimitCount || 0,
      iyuuLimitInterval: site.value.iyuuLimitInterval || 0,
    })
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    loading.value = false
  }
}

async function updateCredentials() {
  try {
    const payload: SiteCredentials = {}
    if (credForm.passkey) payload.passkey = credForm.passkey
    if (credForm.apiKey) payload.apiKey = credForm.apiKey
    if (credForm.uploadAuth !== undefined && credForm.uploadAuth !== '') payload.uploadAuth = credForm.uploadAuth
    if (credForm.bearerToken) payload.bearerToken = credForm.bearerToken
    if (credForm.authKey) payload.authKey = credForm.authKey
    if (credForm.authHash) payload.authHash = credForm.authHash
    if (credForm.userId) payload.userId = credForm.userId
    if (credForm.rssKey) payload.rssKey = credForm.rssKey
    if (credForm.cookie) payload.cookie = credForm.cookie
    await sitesApi.updateCredentials(siteId, payload)
    message.success(t('site.credentialsUpdated'))
    credForm.cookie = ''
    credForm.passkey = ''
    credForm.apiKey = ''
    credForm.bearerToken = ''
    credForm.authKey = ''
    credForm.authHash = ''
    credForm.userId = undefined
    credForm.rssKey = ''
    fetchSite()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function updateSettings() {
  try {
    await sitesApi.update(siteId, {
      enabled: settingsForm.enabled,
      isSource: settingsForm.isSource,
      isTarget: settingsForm.isTarget,
      participateAutoPublish: settingsForm.participateAutoPublish,
      assumeFree: settingsForm.assumeFree,
      cookieCloudSync: settingsForm.cookieCloudSync,
      proxyUrl: settingsForm.proxyUrl,
      useGlobalProxy: settingsForm.useGlobalProxy,
      skipSslVerify: settingsForm.skipSslVerify,
      maxConcurrent: settingsForm.maxConcurrent,
      downloadHourlyLimit: settingsForm.downloadHourlyLimit,
      hrStrategy: settingsForm.hrStrategy,
      name: settingsForm.name,
      baseUrl: settingsForm.baseUrl,
      alternativeDomains: altDomainsToJson(settingsForm.alternativeDomains),
      isReseedTarget: settingsForm.isReseedTarget,
      reseedLimitCount: settingsForm.reseedLimitCount,
      reseedLimitInterval: settingsForm.reseedLimitInterval,
      iyuuLimitCount: settingsForm.iyuuLimitCount,
      iyuuLimitInterval: settingsForm.iyuuLimitInterval,
    })
    message.success(t('common.configSaved'))
    fetchSite()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function fetchStats() {
  statsLoading.value = true
  try {
    const resp = await sitesApi.getStats(siteId)
    stats.value = resp.data.data || {}
  } catch {
    stats.value = {}
  } finally {
    statsLoading.value = false
  }
}

async function syncStats() {
  statsSyncing.value = true
  try {
    await sitesApi.syncSiteStats(siteId)
    message.success(t('site.statsSynced'))
    fetchStats()
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    statsSyncing.value = false
  }
}

function altDomainsToText(val: string | undefined): string {
  if (!val) return ''
  try {
    const arr: string[] = JSON.parse(val)
    if (Array.isArray(arr)) return arr.join(', ')
  } catch { /* not JSON, return as-is */ }
  return val
}

function altDomainsToJson(val: string): string {
  const trimmed = val.trim()
  if (!trimmed) return ''
  const items = trimmed.split(/[,，\s]+/).map(s => s.trim()).filter(Boolean)
  if (items.length === 0) return ''
  return JSON.stringify(items)
}





onMounted(() => {
  fetchSite()
  fetchStats()
  checkFreezeStatus()
  ensureSupportedSitesCache()
    .then(() => { supportedSitesLoaded.value = true })
    .catch(() => {})
  fetchGroupedSites()
})
</script>

<style scoped>
.section-title {
  font-size: 14px;
  font-weight: 500;
  color: #595959;
  padding-bottom: 10px;
  margin: 32px 0 18px;
  border-bottom: 1px solid #d9d9d9;
}
.section-title:first-child {
  margin-top: 0;
}
.section-title::before {
  content: '';
  display: inline-block;
  width: 3px;
  height: 14px;
  background: #1890ff;
  margin-right: 8px;
  vertical-align: middle;
  border-radius: 2px;
}
</style>
