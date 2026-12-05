<template>
  <div>
    <div style="margin-bottom: 16px; display: flex; justify-content: space-between">
      <a-space wrap>
        <a-input
          v-model:value="searchText"
          :placeholder="t('common.search')"
          style="width: 200px"
          allow-clear
        />
        <a-select v-model:value="filters.enabled" placeholder="状态" style="width: 120px" allow-clear>
          <a-select-option value="true">我的站点</a-select-option>
          <a-select-option value="false">未启用</a-select-option>
        </a-select>
        <a-select v-model:value="filters.isSource" :placeholder="t('site.filterSource')" style="width: 110px" allow-clear>
          <a-select-option value="true">{{ t('site.filterYes') }}</a-select-option>
          <a-select-option value="false">{{ t('site.filterNo') }}</a-select-option>
        </a-select>
        <a-select v-model:value="filters.isTarget" :placeholder="t('site.filterTarget')" style="width: 110px" allow-clear>
          <a-select-option value="true">{{ t('site.filterYes') }}</a-select-option>
          <a-select-option value="false">{{ t('site.filterNo') }}</a-select-option>
        </a-select>
        <a-divider type="vertical" />
        <a-button @click="resetFilters">{{ t('common.resetFilters') }}</a-button>
        <a-button :loading="syncing" @click="syncAllStats">{{ t('site.syncAllStats') }}</a-button>
        <template v-if="selectedRowKeys.length > 0">
          <a-divider type="vertical" />
          <a-tag color="blue" closable @close="selectedRowKeys = []">{{ t('site.selectedCount', { count: selectedRowKeys.length }) }}</a-tag>
          <a-button size="small" :loading="batchSyncing" @click="batchSyncSelected">{{ t('site.batchSync') }}</a-button>
          <a-button size="small" @click="batchUpdate('enabled', true)">{{ t('site.batchEnable') }}</a-button>
          <a-button size="small" @click="batchUpdate('enabled', false)">{{ t('site.batchDisable') }}</a-button>
          <a-button size="small" @click="batchUpdate('is_source', true)">{{ t('site.batchSetSource') }}</a-button>
          <a-button size="small" @click="batchUpdate('is_source', false)">{{ t('site.batchUnsetSource') }}</a-button>
          <a-button size="small" @click="batchUpdate('is_target', true)">{{ t('site.batchSetTarget') }}</a-button>
          <a-button size="small" @click="batchUpdate('is_target', false)">{{ t('site.batchUnsetTarget') }}</a-button>
          <a-button size="small" @click="batchUpdate('participate_auto_publish', true)">{{ t('site.batchSetPublish') }}</a-button>
          <a-button size="small" @click="batchUpdate('participate_auto_publish', false)">{{ t('site.batchUnsetPublish') }}</a-button>
          <a-button size="small" @click="batchUpdate('assume_free', true)">{{ t('site.batchSetAssumeFree') }}</a-button>
          <a-button size="small" @click="batchUpdate('assume_free', false)">{{ t('site.batchUnsetAssumeFree') }}</a-button>
        </template>
      </a-space>
      <a-space>
        <a-button :loading="exporting" @click="exportModalVisible = true">导出配置</a-button>
        <a-upload :show-upload-list="false" :before-upload="handleImportFile" accept=".json">
          <a-button :loading="importing">导入配置</a-button>
        </a-upload>
        <!-- §59.647: 加密导入口令 Modal -->
        <a-modal
          v-model:open="importPassphraseModalVisible"
          :title="t('sites.importPassphraseTitle')"
          :ok-text="t('common.confirm')"
          :cancel-text="t('common.cancel')"
          :confirm-loading="importing"
          @ok="doEncryptedImport"
        >
          <a-input-password
            v-model:value="importPassphrase"
            :placeholder="t('sites.importPassphrasePlaceholder')"
          />
          <div style="color: #999; font-size: 12px; margin-top: 4px">{{ t('sites.importPassphraseHint') }}</div>
        </a-modal>
        <!-- §59.647: 导出形态选择 Modal（口令加密默认/明文警示） -->
        <a-modal
          v-model:open="exportModalVisible"
          :title="t('sites.exportModalTitle')"
          :ok-text="t('common.confirm')"
          :cancel-text="t('common.cancel')"
          :confirm-loading="exporting"
          @ok="handleExport"
        >
          <a-form layout="vertical">
            <a-form-item>
              <a-radio-group v-model:value="exportMode">
                <a-radio value="encrypted">{{ t('sites.exportModeEncrypted') }}</a-radio>
                <a-radio value="plain">{{ t('sites.exportModePlain') }}</a-radio>
              </a-radio-group>
            </a-form-item>
            <a-form-item v-if="exportMode === 'encrypted'">
              <a-input-password
                v-model:value="exportPassphrase"
                :placeholder="t('sites.exportPassphrasePlaceholder')"
              />
              <div style="color: #999; font-size: 12px; margin-top: 4px">{{ t('sites.exportPassphraseHint') }}</div>
            </a-form-item>
            <div v-else style="color: #d46b08; font-size: 12px">{{ t('sites.exportPlainWarning') }}</div>
          </a-form>
        </a-modal>
      </a-space>
    </div>

    <a-table
      :columns="columns"
      :data-source="filteredData"
      :loading="loading"
      :row-selection="{ selectedRowKeys, onChange: onSelectionChange }"
      :pagination="{
        current: currentPage,
        pageSize: pageSize,
        total: filteredData.length,
        showSizeChanger: true,
        showTotal: (total: number) => t('common.totalCount', { count: total }),
      }"
      row-key="id"
      @change="(pag: { current: number; pageSize: number }) => { currentPage = pag.current; pageSize = pag.pageSize }"
    >
      <template #emptyText>
        <div style="padding: 40px; text-align: center;">
          <p style="color: #999; margin-bottom: 12px;">{{ filteredData.length === 0 && filters.enabled === 'true' ? '还没有启用的站点，清除"我的站点"筛选可浏览全部站点并启用' : '暂无数据' }}</p>
          <a-button v-if="filteredData.length === 0 && filters.enabled === 'true'" type="link" @click="filters.enabled = undefined">浏览全部站点</a-button>
        </div>
      </template>
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'enabled'">
          <a-switch :checked="record.enabled" size="small" @change="(v: boolean) => toggleField(record, 'enabled', v)" />
        </template>
        <template v-if="column.key === 'participateAutoPublish'">
          <a-switch :checked="record.participateAutoPublish" size="small" @change="(v: boolean) => toggleField(record, 'participateAutoPublish', v)" />
        </template>
        <template v-if="column.key === 'isSource'">
          <a-tooltip :title="groupedSites.has(record.name) ? '' : '无官组映射，不能作为源站'">
            <a-switch
              :checked="record.isSource"
              size="small"
              :disabled="!groupedSites.has(record.name)"
              @change="(v: boolean) => toggleField(record, 'isSource', v)"
            />
          </a-tooltip>
        </template>
        <template v-if="column.key === 'isTarget'">
          <a-tooltip :title="record.publishSupported ? '' : t('site.publishUnsupported')">
            <a-switch
              :checked="record.isTarget"
              size="small"
              :disabled="!record.publishSupported"
              @change="(v: boolean) => toggleField(record, 'isTarget', v)"
            />
          </a-tooltip>
        </template>
        <template v-if="column.key === 'isReseedTarget'">
          <a-switch :checked="record.isReseedTarget" size="small" @change="(v: boolean) => toggleField(record, 'isReseedTarget', v)" />
        </template>
        <template v-if="column.key === 'assumeFree'">
          <a-switch :checked="record.assumeFree" size="small" @change="(v: boolean) => toggleField(record, 'assumeFree', v)" />
        </template>
        <template v-if="column.key === 'useGlobalProxy'">
          <a-switch :checked="record.useGlobalProxy" size="small" @change="(v: boolean) => toggleField(record, 'useGlobalProxy', v)" />
        </template>
        <template v-if="column.key === 'hasCookie'">
          <a-badge
            :status="hasAnyCredential(record) ? 'success' : 'default'"
            :text="hasAnyCredential(record) ? t('common.configured') : t('common.notConfigured')"
            style="white-space: nowrap"
          />
        </template>
        <template v-if="column.key === 'username'">
          <span>{{ record.username || '-' }}</span>
        </template>
        <template v-if="column.key === 'userClass'">
          <span>{{ record.userClass || '-' }}</span>
        </template>
        <template v-if="column.key === 'uploadBytes'">
          <span>{{ formatBytes(Number(record.uploadBytes)) }}</span>
        </template>
        <template v-if="column.key === 'downloadBytes'">
          <span>{{ formatBytes(Number(record.downloadBytes)) }}</span>
        </template>
        <template v-if="column.key === 'ratio'">
          <span>{{ Number(record.uploadBytes) > 0 && Number(record.downloadBytes) === 0 ? '∞' : (record.ratio ? record.ratio.toFixed(2) : '-') }}</span>
        </template>
        <template v-if="column.key === 'seedingCount'">
          <span>{{ record.seedingCount || '-' }}</span>
        </template>
        <template v-if="column.key === 'seedingSize'">
          <span>{{ record.seedingSize ? formatBytes(Number(record.seedingSize)) : '-' }}</span>
        </template>
        <template v-if="column.key === 'bonusPoints'">
          <span>{{ record.bonusPoints ? Number(record.bonusPoints).toLocaleString('en', { maximumFractionDigits: 0 }) : '-' }}</span>
        </template>
        <template v-if="column.key === 'syncTime'">
          <span>{{ formatTime(record.statsSyncedAt) }}</span>
        </template>
        <template v-if="column.key === 'actions'">
          <a-space>
            <a-button type="link" size="small" @click="$router.push(`/sites/${record.id}`)">{{ t('common.detail') }}</a-button>
            <a-button type="link" size="small" @click="openModal(record)">{{ t('common.edit') }}</a-button>
            <a-button type="link" size="small" :loading="syncingSingleId === record.id" @click="syncSingleStats(record.id)">{{ t('site.syncStats') }}</a-button>
            <a-button type="link" size="small" @click="testConnection(record.id)">{{ t('common.test') }}</a-button>
            <a-button type="link" size="small" :loading="dlTestingId === record.id" @click="downloadTest(record.id)">下载测试</a-button>
          </a-space>
        </template>
      </template>
    </a-table>

    <a-modal
      v-model:open="modalVisible"
      :title="t('site.editSite')"
      :confirm-loading="submitting"
      width="640px"
      @ok="handleSubmit"
    >
      <a-form :model="form" layout="vertical">
        <template v-if="editingSite">
          <a-form-item :label="t('site.framework')">
            <a-input :value="editingSite.framework" disabled />
          </a-form-item>
          <a-form-item :label="t('site.authType')">
            <a-input :value="editingSite.authType" disabled />
          </a-form-item>
        </template>

        <a-form-item v-if="showCookieField" :label="t('sites.cookie')" name="cookie">
          <a-textarea v-model:value="form.cookie" :rows="3" :placeholder="editingSite?.hasCookie ? t('site.placeholderConfigured') : t('site.placeholderCookie')" />
        </a-form-item>
        <a-form-item v-if="showPasskeyField" :label="t('sites.passkey')" name="passkey">
          <a-input v-model:value="form.passkey" :placeholder="editingSite?.hasPasskey ? t('site.placeholderConfigured') : t('site.placeholderPasskey')" />
        </a-form-item>
        <a-form-item v-if="showApiKeyField" :label="t('sites.apiKey')" name="apiKey">
          <a-input v-model:value="form.apiKey" :placeholder="editingSite?.hasApiKey ? t('site.placeholderConfigured') : t('site.placeholderApiKey')" />
        </a-form-item>

        <a-divider>{{ t('site.roleAndPublish') }}</a-divider>
        <a-form-item :label="t('site.enabledLabel')" name="enabled">
          <a-switch v-model:checked="form.enabled" />
        </a-form-item>
        <a-form-item :label="t('site.asSource')" name="isSource">
          <a-tooltip :title="!editingSite || groupedSites.has(editingSite.name) ? '' : '该站点无官组映射，不能作为源站'">
            <a-switch
              v-model:checked="form.isSource"
              :disabled="editingSite ? !groupedSites.has(editingSite.name) : false"
            />
          </a-tooltip>
        </a-form-item>
        <a-form-item :label="t('site.asTarget')" name="isTarget">
          <a-switch v-model:checked="form.isTarget" :disabled="editingSite ? !editingSite.publishSupported : true" />
        </a-form-item>
        <a-form-item :label="t('site.reseedTarget')" name="isReseedTarget">
          <a-switch v-model:checked="form.isReseedTarget" />
        </a-form-item>
        <a-form-item :label="t('site.participateAutoPublishLabel')" name="participateAutoPublish">
          <a-switch v-model:checked="form.participateAutoPublish" />
        </a-form-item>
        <a-form-item :label="t('site.assumeFreeLabel')" name="assumeFree">
          <a-switch v-model:checked="form.assumeFree" />
          <div style="font-size: 12px; color: #999; margin-top: 4px;">{{ t('site.assumeFreeHint') }}</div>
        </a-form-item>

        <a-divider v-if="isCookieAuth">{{ t('site.cookieCloudSyncLabel') }}</a-divider>
        <template v-if="isCookieAuth">
          <a-form-item :label="t('site.cookieCloudSyncLabel')" name="cookieCloudSync">
            <a-switch v-model:checked="form.cookieCloudSync" />
          </a-form-item>
        </template>

        <a-divider>{{ t('site.network') }}</a-divider>
        <a-form-item :label="t('site.proxyAddress')" name="proxyUrl">
          <a-input v-model:value="form.proxyUrl" :placeholder="t('site.proxyPlaceholder')" />
        </a-form-item>
        <a-form-item label="使用全局代理">
          <a-switch v-model:checked="form.useGlobalProxy" />
          <span style="margin-left: 8px; color: #999; font-size: 12px;">勾选后使用 /settings 中配置的全局代理</span>
        </a-form-item>
        <a-form-item :label="t('site.skipSslVerify')" name="skipSslVerify">
          <a-switch v-model:checked="form.skipSslVerify" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted } from 'vue'
import { message, Modal } from 'ant-design-vue'
import type { UploadProps } from 'ant-design-vue'
import { useI18n } from 'vue-i18n'
import { sitesApi } from '@/api/sites'
import { ensureSupportedSitesCache, type SupportedSite } from '@/api/supported-sites'
import { publishTorrentsApi } from '@/api/publish'
import { formatBytes, formatDateForFilename, formatTime } from '@/utils/format'
import { downloadBlob } from '@/utils/download'

const { t } = useI18n()

interface SiteListItem {
  [key: string]: string | number | boolean
  id: number
  name: string
  enabled: boolean
  participateAutoPublish: boolean
  isSource: boolean
  isTarget: boolean
  assumeFree: boolean
  useGlobalProxy: boolean
  hasCookie: boolean
  hasPasskey: boolean
  hasApiKey: boolean
  authType: string
  cookieCloudSync: boolean
  proxyUrl: string
  skipSslVerify: boolean
  username: string
  userClass: string
  uploadBytes: string | number
  downloadBytes: string | number
  ratio: number
  bonusPoints: number
  seedingCount: number
  statsSyncedAt: string
  framework: string
  domain: string
}

const allSites = ref<SiteListItem[]>([])
const loading = ref(false)
const searchText = ref('')
const modalVisible = ref(false)
const submitting = ref(false)
const syncing = ref(false)
const batchSyncing = ref(false)
const syncingSingleId = ref<number | null>(null)
const dlTestingId = ref<number | null>(null)
const exporting = ref(false)
const importing = ref(false)
const editingSite = ref<SiteListItem | null>(null)
const selectedRowKeys = ref<number[]>([])
const currentPage = ref(1)
const pageSize = ref(20)

// 白名单站点列表（go:embed seed 数据，懒加载 + 缓存）
const supportedSites = ref<SupportedSite[]>([])
const loadingSupportedSites = ref(false)

// a-select 过滤函数：按 domain 或 name_cn 模糊匹配


// 选中支持站点后，从 seed 同步 authType 到 form（仅前端展示，后端会强制覆盖）
const showCookieOverride = ref(false)


async function fetchSupportedSites() {
  loadingSupportedSites.value = true
  try {
    const byDomain = await ensureSupportedSitesCache()
    supportedSites.value = Array.from(byDomain.values()).filter(s => s.verification_status === 'verified')
  } catch {
    supportedSites.value = []
  } finally {
    loadingSupportedSites.value = false
  }
}

const filters = reactive({
  enabled: 'true' as string | undefined,
  isSource: undefined as string | undefined,
  isTarget: undefined as string | undefined,
})

function resetFilters() {
  searchText.value = ''
  filters.enabled = undefined
  filters.isSource = undefined
  filters.isTarget = undefined
}

const filteredData = computed(() => {
  let data = allSites.value
  const q = searchText.value.trim().toLowerCase()
  if (q) {
    data = data.filter(s => {
      const name = (s.name || '').toLowerCase()
      const domain = (s.domain || '').toLowerCase()
      const username = (s.username || '').toLowerCase()
      return name.includes(q) || domain.includes(q) || username.includes(q)
    })
  }
  if (filters.enabled === 'true') data = data.filter(s => s.enabled)
  else if (filters.enabled === 'false') data = data.filter(s => !s.enabled)
  if (filters.isSource === 'true') data = data.filter(s => s.isSource)
  else if (filters.isSource === 'false') data = data.filter(s => !s.isSource)
  if (filters.isTarget === 'true') data = data.filter(s => s.isTarget)
  else if (filters.isTarget === 'false') data = data.filter(s => !s.isTarget)
  return data
})

const form = reactive({
  name: '',
  domain: '',
  baseUrl: '',
  framework: '',
  authType: 'cookie',
  cookie: '',
  passkey: '',
  apiKey: '',
  isSource: false,
  isTarget: false,
  isReseedTarget: false,
  participateAutoPublish: true,
  assumeFree: false,
  enabled: true,
  cookieCloudSync: false,
  proxyUrl: '',
  useGlobalProxy: false,
  skipSslVerify: false,
})

const showCookieField = computed(() => form.authType === 'cookie' || showCookieOverride.value)
const showPasskeyField = computed(() => form.authType === 'passkey')
const showApiKeyField = computed(() => form.authType === 'apikey')
const isCookieAuth = computed(() => form.authType === 'cookie')

function hasAnyCredential(record: SiteListItem): boolean {
  return record.hasCookie || record.hasApiKey || record.hasPasskey
}

const columns = [
  { title: t('common.name'), dataIndex: 'name', key: 'name', width: 100 },
  { title: t('site.enabledLabel'), key: 'enabled', width: 70, align: 'center' as const },
  { title: t('site.participateAutoPublishLabel'), key: 'participateAutoPublish', width: 120, align: 'center' as const },
  { title: t('site.asSource'), key: 'isSource', width: 80, align: 'center' as const },
  { title: t('site.asTarget'), key: 'isTarget', width: 80, align: 'center' as const },
  { title: t('site.reseedTarget'), key: 'isReseedTarget', width: 90, align: 'center' as const },
  { title: t('site.assumeFreeLabel'), key: 'assumeFree', width: 100, align: 'center' as const },
  { title: '代理', key: 'useGlobalProxy', width: 60, align: 'center' as const },
  { title: t('site.credentialStatus'), key: 'hasCookie', width: 130 },
  { title: t('site.username'), key: 'username', width: 90 },
  { title: t('site.userClass'), key: 'userClass', width: 90 },
  { title: t('site.uploadBytes'), key: 'uploadBytes', width: 100 },
  { title: t('site.downloadBytes'), key: 'downloadBytes', width: 100 },
  { title: t('site.ratio'), key: 'ratio', width: 70 },
  { title: t('site.seedingCount'), key: 'seedingCount', width: 80 },
  { title: t('site.seedingSize'), key: 'seedingSize', width: 100 },
  { title: t('site.bonusPoints'), key: 'bonusPoints', width: 100 },
  { title: t('site.syncTime'), key: 'syncTime', width: 120 },
  { title: t('common.actions'), key: 'actions', width: 240 },
]

async function fetchAll() {
  loading.value = true
  try {
    const resp = await sitesApi.list(1, 200)
    allSites.value = (resp.data?.data?.items || []) as unknown as SiteListItem[]
  } catch {
    allSites.value = []
  } finally {
    loading.value = false
  }
}

function onSelectionChange(keys: number[]) {
  selectedRowKeys.value = keys
}

async function batchUpdate(field: string, value: boolean) {
  if (selectedRowKeys.value.length === 0) return
  // 批量设为源站时，排除无官组的站
  if (field === 'is_source' && value === true) {
    const blocked = selectedRowKeys.value.filter(id => {
      const site = allSites.value.find(s => s.id === id)
      return site && !groupedSites.value.has(site.name)
    })
    if (blocked.length > 0) {
      const ok = selectedRowKeys.value.filter(id => !blocked.includes(id))
      if (ok.length === 0) {
        message.warning('选中的站点均无官组映射，不能作为源站')
        return
      }
      message.warning(`已跳过 ${blocked.length} 个无官组映射的站点`)
      selectedRowKeys.value = ok
    }
  }
  try {
    const resp = await sitesApi.batchUpdate(selectedRowKeys.value, { [field]: value })
    const updated = resp.data?.data?.updated ?? 0
    message.success(t('site.batchUpdateSuccess', { count: updated }))
    selectedRowKeys.value = []
    await fetchAll()
  } catch (e: unknown) {
    message.error(t('site.batchUpdateFailed', { error: e instanceof Error ? e.message : String(e) }))
  }
}

async function toggleField(record: SiteListItem, field: string, value: boolean) {
  try {
    await sitesApi.update(record.id, { [field]: value })
    record[field] = value
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  }
}

function openModal(record: SiteListItem) {
  editingSite.value = record
  if (supportedSites.value.length === 0) fetchSupportedSites() // §59.318: show_cookie override 元信息懒加载
  // §野马OpenAPI: 编辑时也检查 show_cookie override
  const ss = supportedSites.value.find(s => s.domain === record.domain)
  showCookieOverride.value = ss?.show_cookie === true && (record.authType || 'cookie') !== 'cookie'
  Object.assign(form, {
    name: record.name || '',
    domain: record.domain || '',
    baseUrl: (record as Record<string, string | number | boolean>).baseUrl as string || '',
    framework: record.framework || '',
        authType: record.authType || 'cookie',
    cookie: '',
    passkey: '',
    apiKey: '',
    isSource: record.isSource || false,
    isTarget: record.isTarget || false,
    isReseedTarget: record.isReseedTarget || false,
    participateAutoPublish: record.participateAutoPublish !== undefined ? record.participateAutoPublish : true,
    assumeFree: record.assumeFree || false,
    enabled: record.enabled !== undefined ? record.enabled : true,
    cookieCloudSync: record.cookieCloudSync || false,
    proxyUrl: record.proxyUrl || '',
    useGlobalProxy: record.useGlobalProxy || false,
    skipSslVerify: record.skipSslVerify || false,
  })
  modalVisible.value = true
}



async function handleSubmit() {
  submitting.value = true
  try {
    if (editingSite.value) {
      const payload: Record<string, unknown> = {}
      const skipFields = ['name', 'domain', 'baseUrl', 'framework']
      for (const [key, value] of Object.entries(form)) {
        if (skipFields.includes(key)) continue
        payload[key] = value
      }
      await sitesApi.update(editingSite.value.id, payload)
    }
    message.success(t('common.operationSuccess'))
    modalVisible.value = false
    await fetchAll()
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  } finally {
    submitting.value = false
  }
}



async function testConnection(id: number) {
  try {
    const resp = await sitesApi.testConnection(id)
    const data = resp.data?.data
    if (data?.success) {
      message.success(data.message || t('site.connectionTestSuccess'))
    } else {
      message.warning(data?.message || t('common.operationFailed'))
    }
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  }
}

async function downloadTest(id: number) {
  dlTestingId.value = id
  try {
    const resp = await sitesApi.downloadTest(id)
    const data = resp.data?.data
    if (data?.success) {
      message.success(`下载测试成功: ${data.info_hash?.substring(0, 12) || ''} (${data.size ? formatBytes(data.size) : ''})`)
    } else {
      message.warning(data?.message || '下载测试失败')
    }
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  } finally {
    dlTestingId.value = null
  }
}

async function syncAllStats() {
  syncing.value = true
  try {
    const resp = await sitesApi.syncAllStats()
    const data = resp.data?.data as Record<string, unknown>
    const synced = (data?.synced as number) ?? 0
    const failed = (data?.failed as number) ?? 0
    const failedSites = (data?.failedSites as string[]) ?? []
    if (failed > 0) {
      message.warning(`${t('site.syncAllStatsSuccess', { synced, failed })} ${failedSites.join(', ')}`)
    } else {
      message.success(t('site.syncAllStatsSuccess', { synced, failed }))
    }
    await fetchAll()
  } catch (e: unknown) {
    message.error(t('site.syncAllStatsFailed', { error: e instanceof Error ? e.message : String(e) }))
  } finally {
    syncing.value = false
  }
}

async function batchSyncSelected() {
  if (selectedRowKeys.value.length === 0) return
  batchSyncing.value = true
  try {
    const resp = await sitesApi.batchSyncStats(selectedRowKeys.value)
    const data = resp.data?.data
    const synced = data?.synced ?? 0
    const failed = data?.failed ?? 0
    const failedSites = data?.failedSites ?? []
    if (failed > 0) {
      message.warning(`${t('site.batchSyncSuccess', { synced, failed })} ${failedSites.join(', ')}`)
    } else {
      message.success(t('site.batchSyncSuccess', { synced, failed }))
    }
    selectedRowKeys.value = []
    await fetchAll()
  } catch (e: unknown) {
    message.error(t('site.batchSyncFailed', { error: e instanceof Error ? e.message : String(e) }))
  } finally {
    batchSyncing.value = false
  }
}

async function syncSingleStats(id: number) {
  syncingSingleId.value = id
  try {
    await sitesApi.syncSiteStats(id)
    message.success(t('site.syncSingleSuccess'))
    await fetchAll()
  } catch (e: unknown) {
    message.error(t('site.syncSingleFailed', { error: e instanceof Error ? e.message : String(e) }))
  } finally {
    syncingSingleId.value = null
  }
}

// §59.647: 导出形态选择（口令加密=默认推荐·明文=二次红色警示确认）
const exportModalVisible = ref(false)
const exportMode = ref<'encrypted' | 'plain'>('encrypted')
const exportPassphrase = ref('')

async function handleExport() {
  if (exportMode.value === 'plain') {
    // 明文：二次确认（红色警示）——onOk 异步干活
    Modal.confirm({
      title: t('sites.exportPlainConfirmTitle'),
      content: t('sites.exportPlainConfirmContent'),
      okText: t('sites.exportPlainConfirmOk'),
      okType: 'danger',
      cancelText: t('common.cancel'),
      onOk: () => doExport('plain'),
    })
    return
  }
  // 口令加密：口令前置校验
  if (!exportPassphrase.value) {
    message.warning(t('sites.exportPassphraseRequired'))
    return
  }
  if (exportPassphrase.value.length < 8) {
    message.warning(t('sites.exportPassphraseWeak'))
  }
  await doExport('encrypted')
}

async function doExport(mode: 'encrypted' | 'plain') {
  exporting.value = true
  try {
    let payload: unknown
    let filename: string
    if (mode === 'encrypted') {
      const { data } = await sitesApi.exportConfigEncrypted(exportPassphrase.value)
      payload = data.data
      filename = `pt-forward-sites-encrypted-${formatDateForFilename()}.json`
    } else {
      const { data } = await sitesApi.exportConfig()
      payload = data.data
      filename = `pt-forward-sites-${formatDateForFilename()}.json`
    }
    const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json' })
    downloadBlob(blob, filename)
    message.success(mode === 'encrypted' ? t('sites.exportEncryptedDone') : t('sites.exportPlainDone'))
    exportModalVisible.value = false
    exportPassphrase.value = ''
  } catch (e: unknown) {
    message.error('导出失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    exporting.value = false
  }
}

const handleImportFile: UploadProps['beforeUpload'] = (file) => {
  Modal.confirm({
    title: '确认导入站点配置',
    content: '导入会用导出文件的凭证（除 Cookie）和用户配置覆盖本机已存在的同名站点，本机的 Cookie 和开发者预设字段不受影响。仅本机已存在的站点会被更新，不存在的会被跳过。是否继续？',
    okText: '确认导入',
    okType: 'danger',
    cancelText: '取消',
    onOk: () => doImport(file),
  })
  return false
}

// §59.647: 加密文件探测+口令输入状态
const importPassphraseModalVisible = ref(false)
const importPassphrase = ref('')
let pendingImportFile: File | null = null

async function doImport(file: File) {
  importing.value = true
  try {
    const text = await file.text()
    const parsed = JSON.parse(text) as { sites?: unknown[]; format?: string; ciphertext?: string }
    // §59.647: 加密信封探测（format:"encrypted"）→ 口令输入 Modal
    if (parsed.format === 'encrypted' && parsed.ciphertext) {
      pendingImportFile = file
      importPassphrase.value = ''
      importPassphraseModalVisible.value = true
      return
    }
    if (!parsed.sites || !Array.isArray(parsed.sites)) {
      message.error('文件格式错误：缺少 sites 数组')
      return
    }
    const { data } = await sitesApi.importConfig({ sites: parsed.sites })
    const r = data.data
    const parts = [`更新 ${r.updated} 个`]
    if (r.skipped.length > 0) parts.push(`跳过 ${r.skipped.length} 个（${r.skipped.join(', ')}）`)
    if (r.warnings.length > 0) parts.push(`降级 ${r.warnings.length} 个`)
    if (r.errors.length > 0) parts.push(`失败 ${r.errors.length} 个`)
    const summary = `导入完成：${parts.join('，')}`
    if (r.errors.length > 0) message.error(summary)
    else if (r.warnings.length > 0) message.warning(summary)
    else message.success(summary)
    await fetchAll()
  } catch (e: unknown) {
    message.error('导入失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    importing.value = false
  }
}

// §59.647: 加密导入执行（口令 Modal 确认）——原样转发完整信封+口令
async function doEncryptedImport() {
  if (!pendingImportFile) return
  if (!importPassphrase.value) {
    message.warning(t('sites.importPassphraseRequired'))
    return
  }
  importing.value = true
  try {
    const text = await pendingImportFile.text()
    const parsed = JSON.parse(text) as Record<string, unknown>
    const { data } = await sitesApi.importConfigRaw({ ...parsed, passphrase: importPassphrase.value })
    const r = data.data
    const parts = [`更新 ${r.updated} 个`]
    if (r.skipped.length > 0) parts.push(`跳过 ${r.skipped.length} 个（${r.skipped.join(', ')}）`)
    if (r.warnings.length > 0) parts.push(`降级 ${r.warnings.length} 个`)
    if (r.errors.length > 0) parts.push(`失败 ${r.errors.length} 个`)
    const summary = `导入完成：${parts.join('，')}`
    if (r.errors.length > 0) message.error(summary)
    else if (r.warnings.length > 0) message.warning(summary)
    else message.success(summary)
    importPassphraseModalVisible.value = false
    pendingImportFile = null
    await fetchAll()
  } catch (e: unknown) {
    message.error('导入失败：' + (e instanceof Error ? e.message : String(e)))
  } finally {
    importing.value = false
  }
}

const groupedSites = ref<Set<string>>(new Set())

async function fetchGroupedSites() {
  try {
    const resp = await publishTorrentsApi.listGroupedSiteNames()
    groupedSites.value = new Set(resp.data?.data?.sites || [])
  } catch { /* ignore */ }
}

onMounted(() => {
  fetchAll()
  fetchGroupedSites()
})
</script>
