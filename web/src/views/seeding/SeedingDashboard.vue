<template>
  <div>
    <a-row :gutter="16" style="margin-bottom: 24px">
      <a-col :span="6">
        <a-card>
          <a-statistic :title="t('seeding.activeTorrents')" :value="status.overview?.activeTorrents || 0" :value-style="{ color: '#1890ff' }">
            <template #prefix><ThunderboltOutlined /></template>
          </a-statistic>
        </a-card>
      </a-col>
      <a-col :span="6">
        <a-card>
          <a-statistic :title="t('seeding.pausedTorrents')" :value="status.overview?.pausedTorrents || 0" :value-style="{ color: '#faad14' }">
            <template #prefix><CloudDownloadOutlined /></template>
          </a-statistic>
        </a-card>
      </a-col>
      <a-col :span="6">
        <a-card>
          <a-statistic :title="t('seeding.totalTorrents')" :value="status.overview?.totalTorrents || 0" :value-style="{ color: '#52c41a' }">
            <template #prefix><CloudUploadOutlined /></template>
          </a-statistic>
        </a-card>
      </a-col>
      <a-col :span="6">
        <a-card>
          <a-statistic :title="t('seeding.uptime')" :value="formatDurationSec(status.uptimeSeconds || 0)" :value-style="{ color: '#722ed1' }">
            <template #prefix><TrophyOutlined /></template>
          </a-statistic>
        </a-card>
      </a-col>
    </a-row>

    <a-card :title="t('seeding.configs')" style="margin-bottom: 24px">
      <div style="margin-bottom: 12px; display: flex; justify-content: flex-end">
        <a-button type="primary" @click="openConfigModal()">
          <template #icon><PlusOutlined /></template>
          {{ t('seeding.addConfig') }}
        </a-button>
      </div>
      <a-table
        :columns="configColumns"
        :data-source="configs"
        :loading="configsLoading"
        :pagination="false"
        row-key="id"
        size="small"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'enabled'">
            <a-switch :checked="record.enabled" @change="(v: boolean) => toggleConfig(record, v)" />
          </template>
          <template v-if="column.key === 'disk_protect_enabled'">
            <a-tag :color="record.disk_protect_enabled ? 'green' : 'default'">{{ record.disk_protect_enabled ? t('common.on') : t('common.off') }}</a-tag>
          </template>
          <template v-if="column.key === 'delete_rule_ids'">
            <template v-if="record.delete_rule_ids">
              <div v-for="id in record.delete_rule_ids.split(',').map(Number).filter((n: number) => !isNaN(n))" :key="id" style="line-height: 22px">
                <a-tag size="small">{{ deleteRuleMap.get(id) || ('#' + id) }}</a-tag>
              </div>
            </template>
            <span v-else style="color: #999">-</span>
          </template>
          <template v-if="column.key === 'actions'">
            <a-space>
              <a-button type="link" size="small" @click="openConfigModal(record)">{{ t('common.edit') }}</a-button>
              <a-popconfirm :title="t('seeding.deleteConfigConfirm')" @confirm="handleDeleteConfig(record.id)">
                <a-button type="link" danger size="small">{{ t('common.delete') }}</a-button>
              </a-popconfirm>
            </a-space>
          </template>
        </template>
      </a-table>
    </a-card>

    <a-card :title="t('seeding.activeTorrents')">
      <a-table
        :columns="columns"
        :data-source="torrents"
        :loading="loading"
        :pagination="{ pageSize: 20, showSizeChanger: true }"
        row-key="id"
        size="small"
      />
    </a-card>

    <a-modal
      v-model:open="configModalVisible"
      :title="editingConfig ? t('seeding.editConfig') : t('seeding.addConfig')"
      :confirm-loading="configSubmitting"
      width="560px"
      @ok="handleConfigSubmit"
    >
      <a-form :model="configForm" layout="vertical">
        <a-form-item :label="t('seeding.downloaderId')">
          <a-select
            v-model:value="configForm.clientId"
            :placeholder="t('seeding.pleaseInputDownloaderId')"
            :disabled="!!editingConfig"
            :options="downloaderOptions"
            show-search
            :filter-option="(input: string, option: { label: string }) => option.label.toLowerCase().includes(input.toLowerCase())"
          />
        </a-form-item>
        <a-form-item :label="t('common.enable')">
          <a-switch v-model:checked="configForm.enabled" />
        </a-form-item>
        <!-- §59.655 刀3：autoDeleteCron 输入删除（③甲：刷流域评估节奏跟
             全局 30min·配置行该字段零消费实证——防「设了不生效」假绿） -->
        <a-form-item :label="t('seeding.mainDataCron')">
          <a-input v-model:value="configForm.mainDataCron" placeholder="*/10 * * * *" />
        </a-form-item>
        <a-form-item :label="t('seeding.diskProtect')">
          <a-switch v-model:checked="configForm.diskProtectEnabled" />
        </a-form-item>
        <a-form-item v-if="configForm.diskProtectEnabled" :label="t('seeding.minDiskSpaceGB')">
          <a-input-number v-model:value="configForm.minDiskSpaceGB" :min="1" style="width: 100%" />
        </a-form-item>
        <a-form-item :label="t('seeding.maxActiveSeeding')">
          <a-input-number v-model:value="configForm.maxActiveSeeding" :min="-1" style="width: 100%" />
          <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('seeding.maxActiveSeedingHint') }}</div>
        </a-form-item>
        <a-form-item :label="t('seeding.superSeedingDefault')">
          <a-switch v-model:checked="configForm.superSeedingDefault" />
        </a-form-item>
        <a-collapse :bordered="false" style="margin-top: 8px; background: transparent">
          <a-collapse-panel key="advanced" header="高级选项">
            <a-form-item label="下载规则全局生效" :label-col="{ span: 4 }">
              <a-switch v-model:checked="deleteRulesGlobal" @change="onDeleteRulesGlobalChange" />
              <span style="margin-left: 8px; color: #999; font-size: 12px;">开启后所有启用的下载规则自动对所有刷流下载器生效，无需逐个配置</span>
            </a-form-item>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item label="拒绝规则 ID 列表">
                  <a-input v-model:value="configForm.rejectRuleIds" placeholder="1,2,3" />
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item label="下载规则">
                  <div style="display: flex; align-items: center; gap: 8px;">
                    <span v-if="deleteRulesGlobal" style="color: #52c41a; font-size: 12px;">全局模式：所有启用的下载规则自动生效</span>
                    <span v-else style="color: #999; font-size: 12px;">规则绑定已迁「规则任务」区（同一下载器可建多任务各绑各的规则）</span>
                  </div>
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item label="管理范围">
                  <a-select v-model:value="configForm.scope">
                    <a-select-option value="managed">仅刷流种子</a-select-option>
                    <a-select-option value="all">全部种子</a-select-option>
                    <a-select-option value="custom">自定义</a-select-option>
                  </a-select>
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item label="FitTime 检查间隔(ms)">
                  <a-input-number v-model:value="configForm.fitTimeCheckMs" :min="0" style="width: 100%" />
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item label="紧急缓冲比例">
                  <a-input-number v-model:value="configForm.emergencyBuffer" :min="0" :max="1" :step="0.05" style="width: 100%" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item label="预过滤">
                  <a-switch v-model:checked="configForm.preFilterEnabled" />
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item label="最低磁盘百分比">
                  <a-input-number v-model:value="configForm.minDiskSpacePercent" :min="0" :max="100" style="width: 100%" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item label="空间告警">
                  <a-switch v-model:checked="configForm.spaceAlarmEnabled" />
                </a-form-item>
              </a-col>
              <a-col v-if="configForm.spaceAlarmEnabled" :span="12">
                <a-form-item label="告警阈值(GB)">
                  <a-input-number v-model:value="configForm.spaceAlarmGb" :min="1" style="width: 100%" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item label="增强批次大小">
                  <a-input-number v-model:value="configForm.enhancementBatchSize" :min="1" style="width: 100%" />
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item label="增强缓存 TTL(秒)">
                  <a-input-number v-model:value="configForm.enhancementCacheTtl" :min="0" style="width: 100%" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item label="EMA 平滑系数">
                  <a-input-number v-model:value="configForm.emaAlpha" :min="0" :max="1" :step="0.05" style="width: 100%" />
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item label="活跃时间窗口">
                  <a-input v-model:value="configForm.activeTimeWindows" placeholder="08:00-22:00" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item label="归档粒度">
                  <a-select v-model:value="configForm.archiveGranularity">
                    <a-select-option value="daily">按天</a-select-option>
                    <a-select-option value="hourly">按小时</a-select-option>
                    <a-select-option value="weekly">按周</a-select-option>
                  </a-select>
                </a-form-item>
              </a-col>
            </a-row>
            <a-row :gutter="12">
              <a-col :span="8">
                <a-form-item label="低分阈值">
                  <a-input-number v-model:value="configForm.cleanupMinScore" :min="0" :max="1" :step="0.05" style="width: 100%" placeholder="默认 0.3" />
                </a-form-item>
              </a-col>
              <a-col :span="8">
                <a-form-item label="种龄保护(小时)">
                  <DurationInput v-model:display="cleanupAgeDisplay" v-model:unit="cleanupAgeUnit" :min="0" :max="720" :step="1" />
                </a-form-item>
              </a-col>
              <a-col :span="8">
                <a-form-item label="评分清理">
                  <a-switch v-model:checked="scoreCleanupEnabled" checked-children="开" un-checked-children="关" disabled />
                </a-form-item>
              </a-col>
            </a-row>
            <a-form-item label="清理评分权重(JSON)">
              <a-textarea v-model:value="configForm.cleanupScoreWeights" :rows="2" placeholder="JSON: seed_time, ratio, ..." />
            </a-form-item>
          </a-collapse-panel>
        </a-collapse>

        <a-divider orientation="left" plain>规则任务（同一下载器可建多个·各绑各的规则）</a-divider>
        <div style="margin-bottom: 12px">
          <a-button type="primary" size="small" :disabled="!configForm.clientId" @click="openTaskModal()">
            新建任务
          </a-button>
        </div>
        <a-table
          :data-source="configTasks"
          :columns="seedingTaskColumns"
          :pagination="false"
          size="small"
          :loading="configTasksLoading"
          row-key="id"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'enabled'">
              <a-switch :checked="record.enabled" size="small" @change="(v: boolean) => toggleSeedingTask(record as RuleTask, v)" />
            </template>
            <template v-else-if="column.key === 'actions'">
              <a-button type="link" size="small" @click="openTaskModal(record as RuleTask)">编辑</a-button>
              <a-popconfirm title="删除该任务？" @confirm="removeSeedingTask(record as RuleTask)">
                <a-button type="link" size="small" danger>删除</a-button>
              </a-popconfirm>
            </template>
          </template>
        </a-table>
      </a-form>
    </a-modal>

    <!-- §59.655 刀3：刷流域任务子表单（防呆：eval_cron/scope/save_path
         不渲染——刷域引擎未消费〔③甲·任务化最小集〕·防「设了不生效」假绿） -->
    <a-modal v-model:open="seedingTaskModalVisible" :title="editingSeedingTask ? '编辑规则任务' : '新建规则任务'" :confirm-loading="seedingTaskSubmitting" width="480px" @ok="handleSeedingTaskSubmit">
      <a-form layout="vertical">
        <a-form-item label="任务名" required>
          <a-input v-model:value="seedingTaskForm.name" placeholder="如：低分清理 / HR 到期删" />
        </a-form-item>
        <a-form-item label="下载规则">
          <a-select v-model:value="seedingTaskForm.ruleIds" mode="multiple" :options="deleteRuleOptions" placeholder="选择绑定的下载规则" allow-clear />
        </a-form-item>
        <a-form-item label="启用">
          <a-switch v-model:checked="seedingTaskForm.enabled" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted } from 'vue'
import { message } from 'ant-design-vue'
import { useI18n } from 'vue-i18n'
import {
  ThunderboltOutlined,
  CloudUploadOutlined,
  CloudDownloadOutlined,
  TrophyOutlined,
  PlusOutlined,
} from '@ant-design/icons-vue'
import { seedingApi, deleteRulesApi } from '@/api/seeding'
import { settingsApi } from '@/api/settings'
import { downloadsApi, type RuleTask } from '@/api/downloads'
import DurationInput from '@/components/DurationInput.vue'
import { durationStoreValue, durationDisplayValue, smartDurationUnit } from '@/utils/duration'
import type { DurationUnit } from '@/utils/duration'
import { message as antMessage } from 'ant-design-vue'
import { downloadersApi } from '@/api/downloaders'
import { formatDurationSec } from '@/utils/format'
import { useEnumLabels } from '@/utils/enumLabels'
import { useTorrentColumns } from '@/composables/useTorrentColumns'
import { h } from 'vue'
import { Badge, Space, Button } from 'ant-design-vue'
import type { ClientConfig, SeedingClientConfig, SeedingTorrentRecord, DeleteRule } from '@/api/types'

interface SeedingStatusData {
  overview?: {
    activeTorrents?: number
    pausedTorrents?: number
    totalTorrents?: number
  }
  uptimeSeconds?: number
  running?: boolean
  lastRunAt?: string | null
  [key: string]: unknown
}

const { t } = useI18n()
const { translateSeedingStatus } = useEnumLabels()
const loading = ref(false)
const configsLoading = ref(false)
const status = ref<SeedingStatusData>({})
const torrents = ref<SeedingTorrentRecord[]>([])
const configs = ref<SeedingClientConfig[]>([])
const downloaderOptions = ref<{label: string, value: number}[]>([])

const uidNameMap = computed(() => {
  const m = new Map<number, string>()
  for (const o of downloaderOptions.value) m.set(o.value, o.label)
  return m
})
function uidLabel(uid: number): string {
  return uidNameMap.value.get(uid) || `#${uid}`
}
const deleteRuleOptions = ref<{label: string, value: number}[]>([])
const deleteRulesGlobal = ref(false)

// §59.655 刀3：刷流域规则任务（1:N·配置弹窗任务区）
const configTasks = ref<RuleTask[]>([])
const configTasksLoading = ref(false)
const seedingTaskModalVisible = ref(false)
const seedingTaskSubmitting = ref(false)
const editingSeedingTask = ref<RuleTask | null>(null)
const seedingTaskForm = reactive({
  name: '',
  ruleIds: [] as number[],
  enabled: true,
})
const seedingTaskColumns = [
  { title: '任务名', dataIndex: 'name', key: 'name', width: 140 },
  { title: '下载规则', key: 'rule_ids', customRender: ({ text }: { text: string }) => seedingRuleIdsText(text) },
  { title: '启用', key: 'enabled', width: 70 },
  { title: '操作', key: 'actions', width: 110 },
]

function parseSeedingRuleIds(raw: string): number[] {
  if (!raw) return []
  try {
    return JSON.parse(raw) as number[]
  } catch {
    return []
  }
}

function seedingRuleIdsText(raw: string): string {
  if (!raw) return '-'
  try {
    const ids = JSON.parse(raw) as number[]
    if (!ids.length) return '-'
    return ids.map(id => deleteRuleOptions.value.find(o => o.value === id)?.label || `#${id}`).join('、')
  } catch {
    return raw
  }
}

async function fetchConfigTasks() {
  if (!configForm.clientId) { configTasks.value = []; return }
  configTasksLoading.value = true
  try {
    const resp = await downloadsApi.listRuleTasks({ role: 'seeding', client_uid: configForm.clientId })
    configTasks.value = (resp.data?.data as RuleTask[]) || []
  } catch {
    configTasks.value = []
  } finally {
    configTasksLoading.value = false
  }
}

function openTaskModal(record?: RuleTask) {
  editingSeedingTask.value = record || null
  if (record) {
    Object.assign(seedingTaskForm, { name: record.name, ruleIds: parseSeedingRuleIds(record.rule_ids), enabled: record.enabled })
  } else {
    Object.assign(seedingTaskForm, { name: '', ruleIds: [], enabled: true })
  }
  seedingTaskModalVisible.value = true
}

async function handleSeedingTaskSubmit() {
  if (!configForm.clientId) return
  if (!seedingTaskForm.name.trim()) { message.warning('任务名不能为空'); return }
  seedingTaskSubmitting.value = true
  try {
    const payload = {
      client_uid: configForm.clientId,
      role: 'seeding',
      name: seedingTaskForm.name.trim(),
      rule_ids: JSON.stringify(seedingTaskForm.ruleIds),
      eval_cron: '*/30 * * * *', // ③甲：刷域不消费（表单不渲染·后端默认值兜底）
      enabled: seedingTaskForm.enabled,
      scope: 'managed',
      save_path: '',
    }
    if (editingSeedingTask.value?.id) {
      await downloadsApi.updateRuleTask(editingSeedingTask.value.id, payload)
    } else {
      await downloadsApi.createRuleTask(payload)
    }
    message.success('操作成功')
    seedingTaskModalVisible.value = false
    fetchConfigTasks()
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    seedingTaskSubmitting.value = false
  }
}

async function toggleSeedingTask(record: RuleTask, v: boolean) {
  if (!record.id) return
  try {
    await downloadsApi.updateRuleTask(record.id, { ...record, enabled: v })
    record.enabled = v
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function removeSeedingTask(record: RuleTask) {
  if (!record.id) return
  try {
    await downloadsApi.deleteRuleTask(record.id)
    message.success('操作成功')
    fetchConfigTasks()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

const deleteRuleMap = computed(() => {
  const m = new Map<number, string>()
  for (const r of deleteRuleOptions.value) {
    const alias = r.label.replace(/^#\d+\s*/, '').replace(/\s*\(.*\)$/, '')
    m.set(r.value, alias || `#${r.value}`)
  }
  return m
})

const configModalVisible = ref(false)
const configSubmitting = ref(false)
const scoreCleanupEnabled = computed(() => configForm.role !== 'download')
const editingConfig = ref<SeedingClientConfig | null>(null)
// §59.596 刀2: cleanupMinAgeHours 智能回显（底层小时不动）
const cleanupAgeDisplay = ref(48)
const cleanupAgeUnit = ref<DurationUnit>('hours')
const configForm = reactive({
  clientId: undefined as number | undefined,
  role: 'seeding' as string,
  enabled: true,
  autoDeleteCron: '*/30 * * * *',
  mainDataCron: '*/10 * * * *',
  diskProtectEnabled: false,
  minDiskSpaceGB: 50,
  maxActiveSeeding: 100,
  superSeedingDefault: false,
  rejectRuleIds: '',
  deleteRuleIds: [] as number[],
  fitTimeCheckMs: 2000,
  emergencyBuffer: 0.2,
  spaceAlarmEnabled: false,
  spaceAlarmGb: 10,
  minDiskSpacePercent: 0,
  scope: 'managed',
  preFilterEnabled: true,
  enhancementBatchSize: 20,
  enhancementCacheTtl: 600,
  activeTimeWindows: '',
  emaAlpha: 0.1,
  cleanupScoreWeights: '',
  cleanupMinScore: 0,
  cleanupMinAgeHours: 0,
  archiveGranularity: 'daily',
})

const { columns } = useTorrentColumns({
  show: ['title', 'site_name', 'torrent_id', 'discount', 'is_free', 'has_hr', 'info_hash', 'client_uid', 'source', 'status', 'flushed_at', 'actions'],
  statusRender: (record) => h(Badge, {
    status: record.status === 'seeding' ? 'success' : 'warning',
    text: translateSeedingStatus(record.status as string),
  }),
  actionsRender: (record) => h(Space, () => [
    record.status !== 'seeding'
      ? h(Button, { type: 'link', size: 'small', onClick: () => handleResumeRecord(record.id as number) }, () => t('common.resume'))
      : h(Button, { type: 'link', size: 'small', onClick: () => handlePauseRecord(record.id as number) }, () => t('common.pause')),
  ]),
})

const configColumns = [
  { title: t('seeding.downloaderId'), dataIndex: 'client_uid', key: 'client_uid', width: 120, customRender: ({ text }: { text: number }) => uidLabel(text) },
  // §59.655 刀3：删 autoDeleteCronShort 摆设列（字段零消费·防误导）
  { title: t('seeding.mainDataCronShort'), dataIndex: 'maindata_cron', key: 'maindata_cron', width: 100 },
  { title: t('seeding.diskProtectShort'), key: 'disk_protect_enabled', width: 100 },
  { title: t('seeding.minDiskSpaceGB'), dataIndex: 'min_disk_space_gb', key: 'min_disk_space_gb', width: 120 },
  { title: t('seeding.deleteRules'), key: 'delete_rule_ids', width: 260 },
  { title: t('common.enable'), key: 'enabled', width: 70 },
  { title: t('common.actions'), key: 'actions', width: 140 },
]

async function fetchData() {
  loading.value = true
  try {
    const [statusResp, torrentsResp] = await Promise.all([
      seedingApi.getStatus(),
      seedingApi.getTorrents(1, 20),
    ])
    status.value = statusResp.data.data as SeedingStatusData || {}
    torrents.value = (torrentsResp.data.data?.items || torrentsResp.data.data || []) as SeedingTorrentRecord[]
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    loading.value = false
  }
}

async function fetchConfigs() {
  configsLoading.value = true
  try {
    const resp = await seedingApi.getConfig()
    const data = resp.data.data
    configs.value = Array.isArray(data) ? data : data?.items || []
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    configsLoading.value = false
  }
}

function openConfigModal(record?: SeedingClientConfig) {
  editingConfig.value = record || null
  if (record) {
    Object.assign(configForm, {
      clientId: record.client_uid || undefined,
      enabled: record.enabled || false,
      autoDeleteCron: record.auto_delete_cron || '*/30 * * * *',
      mainDataCron: record.maindata_cron || '*/10 * * * *',
      diskProtectEnabled: record.disk_protect_enabled || false,
      minDiskSpaceGB: record.min_disk_space_gb || 50,
      maxActiveSeeding: record.max_active_seeding || 100,
      superSeedingDefault: record.super_seeding_default || false,
      rejectRuleIds: record.reject_rule_ids || '',
      deleteRuleIds: record.delete_rule_ids ? record.delete_rule_ids.split(',').map(Number).filter(n => !isNaN(n)) : [],
      fitTimeCheckMs: record.fit_time_check_ms ?? 2000,
      emergencyBuffer: record.emergency_buffer ?? 0.2,
      spaceAlarmEnabled: record.space_alarm_enabled || false,
      spaceAlarmGb: record.space_alarm_gb ?? 10,
      minDiskSpacePercent: record.min_disk_space_percent ?? 0,
      scope: record.scope || 'managed',
      role: record.role || 'seeding',
      cleanupMinScore: record.cleanup_min_score ?? 0,
      cleanupMinAgeHours: record.cleanup_min_age_hours ?? 0,
      preFilterEnabled: record.pre_filter_enabled ?? true,
      enhancementBatchSize: record.enhancement_batch_size ?? 20,
      enhancementCacheTtl: record.enhancement_cache_ttl ?? 600,
      activeTimeWindows: record.active_time_windows || '',
      emaAlpha: record.ema_alpha ?? 0.1,
      cleanupScoreWeights: record.cleanup_score_weights || '',
      archiveGranularity: record.archive_granularity || 'daily',
    })
    // §59.596 刀2: cleanupMinAgeHours 智能回显同步（底层小时→显示）
    {
      const h = record.cleanup_min_age_hours ?? 0
      cleanupAgeUnit.value = smartDurationUnit(h * 3600)
      cleanupAgeDisplay.value = durationDisplayValue(h, cleanupAgeUnit.value, 3600)
    }
  } else {
    Object.assign(configForm, {
      clientId: undefined as number | undefined,
      enabled: true,
      autoDeleteCron: '*/30 * * * *',
      mainDataCron: '*/10 * * * *',
      diskProtectEnabled: false,
      minDiskSpaceGB: 50,
      maxActiveSeeding: 100,
      superSeedingDefault: false,
      rejectRuleIds: '',
      deleteRuleIds: [] as number[],
      fitTimeCheckMs: 2000,
      emergencyBuffer: 0.2,
      spaceAlarmEnabled: false,
      spaceAlarmGb: 10,
      minDiskSpacePercent: 0,
      scope: 'managed',
      role: 'seeding' as string,
      preFilterEnabled: true,
      enhancementBatchSize: 20,
      enhancementCacheTtl: 600,
      activeTimeWindows: '',
      emaAlpha: 0.1,
      cleanupScoreWeights: '',
      cleanupMinScore: 0,
      cleanupMinAgeHours: 0,
      archiveGranularity: 'daily',
    })
    cleanupAgeUnit.value = 'hours' // §59.596 刀2: 新建默认（0 值 minutes→但配置语义小时惯例）
    cleanupAgeDisplay.value = 0
  }
  configModalVisible.value = true
  fetchConfigTasks() // §59.655 刀3：弹窗打开即拉任务
}

async function handleConfigSubmit() {
  if (!configForm.clientId) {
    message.error(t('seeding.pleaseInputDownloaderId'))
    return
  }
  configSubmitting.value = true
  try {
    const cleanupAgeStore = durationStoreValue(cleanupAgeDisplay.value, cleanupAgeUnit.value, 3600) // §59.596 刀2: 显示值换算落底层小时
    const payload = {
      ...configForm,
      cleanupMinAgeHours: cleanupAgeStore,
      deleteRuleIds: configForm.deleteRuleIds.length > 0 ? configForm.deleteRuleIds.join(',') : '',
    }
    if (editingConfig.value) {
      await seedingApi.updateConfig(editingConfig.value.id, payload)
    } else {
      await seedingApi.createConfig(payload)
    }
    message.success(t('common.operationSuccess'))
    configModalVisible.value = false
    fetchConfigs()
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    configSubmitting.value = false
  }
}

async function handleDeleteConfig(configId: number) {
  try {
    await seedingApi.deleteConfig(configId)
    message.success(t('common.deleted'))
    fetchConfigs()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function toggleConfig(record: SeedingClientConfig, checked: boolean) {
  try {
    await seedingApi.updateConfig(record.id, { enabled: checked })
    message.success(t('common.statusUpdated'))
    fetchConfigs()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function handleResumeRecord(recordId: number) {
  try {
    await seedingApi.resumeRecord(recordId)
    message.success(t('common.resumed'))
    fetchData()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function handlePauseRecord(recordId: number) {
  try {
    await seedingApi.pauseRecord(recordId)
    message.success(t('common.paused'))
    fetchData()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function fetchDownloaders() {
  try {
    const resp = await downloadersApi.listLight(1, 100)
    const items = resp.data.data?.items || resp.data.data || []
    downloaderOptions.value = items
      .filter((d: ClientConfig) => d.role === 'seeding')
      .map((d: ClientConfig) => ({
        label: d.name || `#${d.id}`,
        value: d.id,
      }))
  } catch {
  }
}

async function fetchDeleteRules() {
  try {
    const resp = await deleteRulesApi.list()
    const items = resp.data.data?.items || []
    deleteRuleOptions.value = items.map((r: DeleteRule) => ({
      label: `#${r.id} ${r.alias || r.type} (优先级:${r.priority})`,
      value: r.id,
    }))
  } catch {
  }
}

async function fetchDeleteRulesGlobal() {
  try {
    const resp = await settingsApi.get('seeding_delete_rules_global')
    deleteRulesGlobal.value = (resp.data as unknown as Record<string, string>)['seeding_delete_rules_global'] === 'true'
  } catch {
  }
}

async function onDeleteRulesGlobalChange(checked: boolean) {
  try {
    await settingsApi.update('seeding_delete_rules_global', { value: checked ? 'true' : 'false' })
    antMessage.success(checked ? '全局模式已开启' : '全局模式已关闭')
  } catch {
    antMessage.error('设置更新失败')
    deleteRulesGlobal.value = !checked
  }
}

onMounted(() => {
  fetchData()
  fetchConfigs()
  fetchDownloaders()
  fetchDeleteRules()
  fetchDeleteRulesGlobal()
})
</script>
