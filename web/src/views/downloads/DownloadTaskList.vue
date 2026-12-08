<template>
  <div style="padding: 24px">
    <a-page-header :title="t('downloads.title')" :subtitle="t('downloads.subtitle')">
      <template #extra>
        <a-space>
          <a-select
            v-model:value="filterClient" style="width: 180px" allow-clear
            :placeholder="t('downloads.filterClient')" @change="fetchData"
          >
            <a-select-option v-for="c in clientOptions" :key="c.id" :value="c.id">{{ c.name }}</a-select-option>
          </a-select>
          <a-select
            v-model:value="filterStatus" style="width: 140px" allow-clear
            :placeholder="t('downloads.filterStatus')" @change="fetchData"
          >
            <a-select-option value="downloading">{{ t('downloads.statusDownloading') }}</a-select-option>
            <a-select-option value="completed">{{ t('downloads.statusCompleted') }}</a-select-option>
            <a-select-option value="paused">{{ t('downloads.statusPaused') }}</a-select-option>
            <a-select-option value="error">{{ t('downloads.statusError') }}</a-select-option>
          </a-select>
          <a-button :icon="h(ReloadOutlined)" @click="fetchData">{{ t('common.refresh') }}</a-button>
        </a-space>
      </template>
    </a-page-header>

    <div v-if="spaceStats.length > 0" style="margin-bottom: 16px">
      <a-row :gutter="12">
        <a-col v-for="s in spaceStats" :key="s.clientId" :span="Math.max(6, Math.floor(24 / spaceStats.length))">
          <a-card size="small" :title="s.name || `#${s.clientId}`">
            <a-statistic title="实际可用" :value="formatBytes(s.effectiveFree)" :value-style="{ color: s.effectiveFree < 50 * 1024 * 1024 * 1024 ? '#ff4d4f' : '#52c41a', fontSize: '16px' }" />
            <div style="font-size: 12px; color: #999; margin-top: 8px">
              <div>剩余 {{ formatBytes(s.freeSpace) }}</div>
              <div>待下载 {{ formatBytes(s.pendingBytes) }}</div>
              <div>{{ s.torrentCount }} 种子 / {{ s.downloadingCount }} 下载中</div>
            </div>
          </a-card>
        </a-col>
      </a-row>
    </div>

    <a-card :title="t('downloads.configTitle')" style="margin-bottom: 16px">
      <div style="margin-bottom: 12px; display: flex; justify-content: flex-end">
        <a-button type="primary" size="small" @click="openConfigModal()">{{ t('downloads.addConfig') }}</a-button>
      </div>
      <a-table :data-source="configs" :columns="configColumns" :loading="configsLoading" :pagination="false" row-key="id" size="small">
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'enabled'">
            <a-switch :checked="record.enabled" @change="(v: boolean) => toggleConfig(record, v)" />
          </template>
          <template v-if="column.key === 'delete_rule_ids'">
            <template v-if="record.delete_rule_ids">
              <a-tag v-for="id in record.delete_rule_ids.split(',').filter(Boolean)" :key="id" size="small">
                {{ ruleMap.get(Number(id)) || '#' + id }}
              </a-tag>
            </template>
            <span v-else style="color: #999">-</span>
          </template>
          <template v-if="column.key === 'actions'">
            <a-space size="small">
              <a-button type="link" size="small" @click="openConfigModal(record)">{{ t('common.edit') }}</a-button>
              <a-popconfirm @confirm="handleDeleteConfig(record.id)">
                <a-button type="link" danger size="small">{{ t('common.delete') }}</a-button>
              </a-popconfirm>
            </a-space>
          </template>
        </template>
      </a-table>
    </a-card>

    <div style="margin-bottom: 16px">
      <a-space>
        <a-button type="primary" :icon="h(PlusOutlined)" @click="showAddModal = true">{{ t('downloads.addDownload') }}</a-button>
      </a-space>
    </div>

    <div v-if="selectedRowKeys.length > 0" style="margin-bottom: 16px">
      <a-space>
        <span>{{ selectedRowKeys.length }} {{ t('downloads.selected') }}</span>
        <a-button size="small" :disabled="!hasSelected" @click="handleBulk('pause')">{{ t('downloads.pause') }}</a-button>
        <a-button size="small" @click="handleBulk('resume')">{{ t('downloads.resume') }}</a-button>
        <a-button size="small" @click="handleBulk('recheck')">{{ t('downloads.recheck') }}</a-button>
        <a-popconfirm :title="t('downloads.bulkDeleteConfirm')" @confirm="handleBulkDelete">
          <a-button size="small" danger>{{ t('common.delete') }}</a-button>
        </a-popconfirm>
        <a-button size="small" type="text" @click="selectedRowKeys = []">{{ t('common.cancel') }}</a-button>
      </a-space>
    </div>

    <a-table
      :data-source="tasks"
      :columns="columns"
      :loading="loading"
      row-key="id"
      :row-selection="{ selectedRowKeys, onChange: onSelectChange }"
      :pagination="{
        current: page,
        pageSize: size,
        total: total,
        showSizeChanger: true,
        showTotal: (total: number) => `${total} ${t('common.items')}`,
      }"
      size="small"
      @change="onPageChange"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'torrent_name'">
          <span :title="record.torrent_name" style="display: inline-block; max-width: 350px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; vertical-align: middle;">
            {{ record.torrent_name }}
          </span>
        </template>
        <template v-else-if="column.key === 'status'">
          <a-tag :color="statusColor(record.status)">{{ statusLabel(record.status) }}</a-tag>
        </template>
        <template v-else-if="column.key === 'progress'">
          <div v-if="record.status === 'downloading' || record.status === 'paused'" style="min-width: 100px">
            <a-progress :percent="Math.round(record.progress)" size="small" :stroke-color="record.status === 'paused' ? '#faad14' : '#1890ff'" />
          </div>
          <span v-else style="color: #ccc">-</span>
        </template>
        <template v-else-if="column.key === 'speed'">
          <div v-if="record.status === 'downloading'" style="font-size: 12px; line-height: 1.4">
            <div><ArrowUpOutlined /> {{ formatSpeed(record.upload_speed) }}</div>
            <div><ArrowDownOutlined /> {{ formatSpeed(record.download_speed) }}</div>
          </div>
          <span v-else-if="record.status === 'completed'" style="font-size: 12px">
            <ArrowUpOutlined /> {{ formatSpeed(record.upload_speed) }}
          </span>
          <span v-else style="color: #ccc">-</span>
        </template>
        <template v-else-if="column.key === 'ratio'">
          <span :style="{ color: record.ratio >= 1 ? '#52c41a' : '#faad14' }">{{ record.ratio > 0 ? record.ratio.toFixed(2) : '-' }}</span>
        </template>
        <template v-else-if="column.key === 'transfer_status'">
          <a-tag v-if="record.transfer_status" :color="transferColor(record.transfer_status)">
            {{ transferLabel(record.transfer_status) }}
          </a-tag>
          <span v-else style="color: #ccc">-</span>
        </template>
        <template v-else-if="column.key === 'total_size'">
          {{ formatBytes(record.total_size) }}
        </template>
        <template v-else-if="column.key === 'created_at'">
          {{ formatTime(record.created_at) }}
        </template>
        <template v-else-if="column.key === 'action'">
          <a-space size="small">
            <a-button
              v-if="record.transfer_status === 'transfer_failed' || record.transfer_status === 'transfer_partial'"
              type="link" size="small" @click="handleRetryTransfer(record)"
            >
              {{ t('downloads.retryTransfer') }}
            </a-button>
            <a-popconfirm
              :title="t('downloads.deleteConfirm')"
              :ok-text="t('common.confirm')"
              :cancel-text="t('common.cancel')"
              @confirm="handleDelete(record)"
            >
              <template #description>
                <a-radio-group v-if="record.status !== 'deleted'" v-model:value="deleteMode" style="margin-top: 8px">
                  <a-radio :value="true">{{ t('downloads.deleteWithCompanions') }}</a-radio>
                  <a-radio :value="false">{{ t('downloads.deleteSiteOnly') }}</a-radio>
                </a-radio-group>
              </template>
              <a-button type="text" danger size="small" :disabled="record.status === 'deleted'">
                {{ t('common.delete') }}
              </a-button>
            </a-popconfirm>
          </a-space>
        </template>
      </template>
    </a-table>

    <a-modal v-model:open="showAddModal" :title="t('downloads.addDownload')" :confirm-loading="adding" width="520px" @ok="handleAdd">
      <a-form layout="vertical">
        <a-form-item label="目标下载器" required>
          <a-select v-model:value="addForm.client_id" :placeholder="t('downloads.selectClient')">
            <a-select-option v-for="c in clientOptions" :key="c.id" :value="c.id">{{ c.name }}</a-select-option>
          </a-select>
        </a-form-item>
        <a-tabs v-model:active-key="addMode">
          <a-tab-pane key="file" tab="上传 .torrent 文件">
            <a-upload :before-upload="handleFileSelect" :max-count="1" accept=".torrent">
              <a-button :icon="h(UploadOutlined)">{{ t('downloads.selectFile') }}</a-button>
            </a-upload>
            <span v-if="addForm.file" style="margin-left: 8px; color: #52c41a">{{ addForm.file.name }}</span>
          </a-tab-pane>
          <a-tab-pane key="url" tab="下载链接">
            <a-input v-model:value="addForm.url" placeholder="https://example.com/download.php?id=123&passkey=xxx" />
          </a-tab-pane>
        </a-tabs>
        <a-form-item label="分类（可选）" style="margin-top: 16px">
          <a-input v-model:value="addForm.category" placeholder="如 PT3" />
        </a-form-item>
        <a-form-item label="添加后暂停">
          <a-switch v-model:checked="addForm.paused" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="configModalVisible" :title="t('downloads.configTitle')" :confirm-loading="configSubmitting" width="680px" @ok="handleConfigSubmit">
      <a-form layout="vertical">
        <a-divider orientation="left" plain>下载器全局</a-divider>
        <a-form-item label="下载器" required>
          <a-select v-model:value="configForm.client_uid" :disabled="!!editingConfig" :placeholder="t('downloads.selectClient')" @change="onConfigClientChange">
            <a-select-option v-for="c in clientOptions" :key="c.id" :value="c.id">{{ c.name }}</a-select-option>
          </a-select>
        </a-form-item>
        <a-row :gutter="16">
          <a-col :span="8">
            <a-form-item label="启用（域总开关）">
              <a-switch v-model:checked="configForm.enabled" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item label="数据同步周期">
              <a-input v-model:value="configForm.maindata_cron" placeholder="*/20 * * * *" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item label="磁盘保护">
              <a-switch v-model:checked="configForm.disk_protect_enabled" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="最小剩余空间 GB">
              <a-input-number v-model:value="configForm.min_disk_space_gb" :min="0" style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>

        <a-divider orientation="left" plain>规则任务（同一下载器可建多个·各绑各的规则与节奏）</a-divider>
        <div style="margin-bottom: 12px">
          <a-button type="primary" size="small" :disabled="!configForm.client_uid" @click="openTaskModal()">
            <PlusOutlined /> 新建任务
          </a-button>
        </div>
        <a-table
          :data-source="configTasks"
          :columns="taskColumns"
          :pagination="false"
          size="small"
          :loading="configTasksLoading"
          row-key="id"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'enabled'">
              <a-switch :checked="record.enabled" size="small" @change="(v: boolean) => toggleTask(record as RuleTask, v)" />
            </template>
            <template v-else-if="column.key === 'actions'">
              <a-button type="link" size="small" @click="openTaskModal(record as RuleTask)">编辑</a-button>
              <a-popconfirm title="删除该任务？" @confirm="removeTask(record as RuleTask)">
                <a-button type="link" size="small" danger>删除</a-button>
              </a-popconfirm>
            </template>
          </template>
        </a-table>
      </a-form>
    </a-modal>

    <!-- §59.655 刀2：任务子表单（嵌套 Modal） -->
    <a-modal v-model:open="taskModalVisible" :title="editingTask ? '编辑规则任务' : '新建规则任务'" :confirm-loading="taskSubmitting" width="560px" @ok="handleTaskSubmit">
      <a-form layout="vertical">
        <a-form-item label="任务名" required>
          <a-input v-model:value="taskForm.name" placeholder="如：限速管理 / 删除管理" />
        </a-form-item>
        <a-form-item label="下载规则">
          <a-select v-model:value="taskForm.ruleIds" mode="multiple" :placeholder="t('downloads.selectRules')">
            <a-select-option v-for="r in allRules" :key="r.id" :value="r.id">{{ r.alias }}</a-select-option>
          </a-select>
        </a-form-item>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="下载规则评估周期">
              <a-input v-model:value="taskForm.eval_cron" placeholder="*/30 * * * *" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="启用">
              <a-switch v-model:checked="taskForm.enabled" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="管理范围">
              <a-select v-model:value="taskForm.scope">
                <a-select-option value="managed">仅 PT-Forward 推送</a-select-option>
                <a-select-option value="all">全部种子</a-select-option>
              </a-select>
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="路径过滤（可选·空=全部）">
              <a-input v-model:value="taskForm.save_path" placeholder="/downloads/xxx" />
            </a-form-item>
          </a-col>
        </a-row>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted, onUnmounted, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { message } from 'ant-design-vue'
import { ReloadOutlined, ArrowUpOutlined, ArrowDownOutlined, PlusOutlined, UploadOutlined } from '@ant-design/icons-vue'
import { downloadsApi, type DownloadTask, type DownloadClientConfig, type SpaceStat, type RuleTask } from '@/api/downloads'
import { downloadersApi } from '@/api/downloaders'
// eslint-disable-next-line @typescript-eslint/no-unused-vars
import { seedingApi, deleteRulesApi } from '@/api/seeding'
import { formatBytes, formatTime } from '@/utils/format'

const { t } = useI18n()

const tasks = ref<DownloadTask[]>([])
const loading = ref(false)
const page = ref(1)
const size = ref(20)
const total = ref(0)
const filterClient = ref<number | undefined>(undefined)
const filterStatus = ref<string>('')
const selectedRowKeys = ref<number[]>([])
const deleteMode = ref(true)
const allClients = ref<{ id: number; name: string }[]>([])
const spaceStats = ref<SpaceStat[]>([])
const configs = ref<DownloadClientConfig[]>([])
const configsLoading = ref(false)
const allRules = ref<{ id: number; alias: string }[]>([])
const ruleMap = computed(() => new Map(allRules.value.map(r => [r.id, r.alias])))
const configModalVisible = ref(false)
const configSubmitting = ref(false)
const editingConfig = ref<DownloadClientConfig | null>(null)
const configForm = reactive({
  client_uid: undefined as number | undefined,
  enabled: true,
  deleteRuleIds: [] as number[],
  auto_delete_cron: '*/30 * * * *',
  maindata_cron: '*/20 * * * *',
  disk_protect_enabled: true,
  min_disk_space_gb: 50,
  scope: 'managed',
})

// §59.655 刀2：规则任务（1:N·弹窗任务区）
const configTasks = ref<RuleTask[]>([])
const configTasksLoading = ref(false)
const taskModalVisible = ref(false)
const taskSubmitting = ref(false)
const editingTask = ref<RuleTask | null>(null)
const taskForm = reactive({
  name: '',
  ruleIds: [] as number[],
  eval_cron: '*/30 * * * *',
  enabled: true,
  scope: 'managed',
  save_path: '',
})
const taskColumns = [
  { title: '任务名', dataIndex: 'name', key: 'name', width: 130 },
  { title: '下载规则', key: 'rule_ids', customRender: ({ text }: { text: string }) => ruleIdsText(text) },
  { title: '评估周期', dataIndex: 'eval_cron', key: 'eval_cron', width: 110 },
  { title: '范围', key: 'scope', width: 100, customRender: ({ text }: { text: string }) => (text === 'all' ? '全部' : '仅推送') },
  { title: '路径', dataIndex: 'save_path', key: 'save_path', width: 120, customRender: ({ text }: { text: string }) => text || '全部' },
  { title: '启用', key: 'enabled', width: 70 },
  { title: '操作', key: 'actions', width: 110 },
]

function ruleIdsText(raw: string): string {
  if (!raw) return '-'
  try {
    const ids = JSON.parse(raw) as number[]
    if (!ids.length) return '-'
    return ids.map(id => ruleMap.value.get(id) || `#${id}`).join('、')
  } catch {
    return raw
  }
}

function onConfigClientChange() {
  fetchConfigTasks()
}

async function fetchConfigTasks() {
  if (!configForm.client_uid) { configTasks.value = []; return }
  configTasksLoading.value = true
  try {
    const resp = await downloadsApi.listRuleTasks({ role: 'download', client_uid: configForm.client_uid })
    configTasks.value = (resp.data?.data as RuleTask[]) || []
  } catch {
    configTasks.value = []
  } finally {
    configTasksLoading.value = false
  }
}

function parseRuleIds(raw: string): number[] {
  if (!raw) return []
  try {
    return JSON.parse(raw) as number[]
  } catch {
    return []
  }
}

function openTaskModal(record?: RuleTask) {
  editingTask.value = record || null
  if (record) {
    Object.assign(taskForm, {
      name: record.name,
      ruleIds: parseRuleIds(record.rule_ids),
      eval_cron: record.eval_cron || '*/30 * * * *',
      enabled: record.enabled,
      scope: record.scope || 'managed',
      save_path: record.save_path || '',
    })
  } else {
    Object.assign(taskForm, {
      name: '', ruleIds: [], eval_cron: '*/30 * * * *',
      enabled: true, scope: 'managed', save_path: '',
    })
  }
  taskModalVisible.value = true
}

async function handleTaskSubmit() {
  if (!configForm.client_uid) return
  if (!taskForm.name.trim()) { message.warning('任务名不能为空'); return }
  taskSubmitting.value = true
  try {
    const payload = {
      client_uid: configForm.client_uid,
      role: 'download',
      name: taskForm.name.trim(),
      rule_ids: JSON.stringify(taskForm.ruleIds),
      eval_cron: taskForm.eval_cron,
      enabled: taskForm.enabled,
      scope: taskForm.scope,
      save_path: taskForm.save_path.trim(),
    }
    if (editingTask.value?.id) {
      await downloadsApi.updateRuleTask(editingTask.value.id, payload)
    } else {
      await downloadsApi.createRuleTask(payload)
    }
    message.success(t('common.operationSuccess'))
    taskModalVisible.value = false
    fetchConfigTasks()
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    taskSubmitting.value = false
  }
}

async function toggleTask(record: RuleTask, v: boolean) {
  if (!record.id) return
  try {
    await downloadsApi.updateRuleTask(record.id, { ...record, enabled: v })
    record.enabled = v
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function removeTask(record: RuleTask) {
  if (!record.id) return
  try {
    await downloadsApi.deleteRuleTask(record.id)
    message.success(t('common.operationSuccess'))
    fetchConfigTasks()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

const configColumns = computed(() => [
  { title: '下载器', dataIndex: 'client_uid', key: 'client_uid', width: 120, customRender: ({ text }: { text: number }) => clientName(text) },
  { title: '启用', key: 'enabled', width: 70 },
  { title: '下载规则', key: 'delete_rule_ids' },
  { title: '范围', dataIndex: 'scope', key: 'scope', width: 180, customRender: ({ text }: { text: string }) => (text === 'all' ? '全部种子' : '仅 PT-Forward 推送') },
  { title: '操作', key: 'actions', width: 120 },
])

const showAddModal = ref(false)
const adding = ref(false)
const addMode = ref<'file' | 'url'>('file')
const addForm = reactive({
  client_id: undefined as number | undefined,
  url: '',
  category: '',
  paused: false,
  file: null as File | null,
})

const hasSelected = computed(() => selectedRowKeys.value.length > 0)

const clientOptions = computed(() => allClients.value)
const clientNameMap = computed(() => {
  const m = new Map<number, string>()
  for (const c of allClients.value) m.set(c.id, c.name)
  return m
})
function clientName(uid: number): string {
  return clientNameMap.value.get(uid) || `#${uid}`
}

const columns = computed(() => [
  { title: t('downloads.torrentName'), dataIndex: 'torrent_name', key: 'torrent_name', ellipsis: true },
  { title: t('downloads.client'), dataIndex: 'client_uid', key: 'client_uid', width: 100, customRender: ({ text }: { text: number }) => clientName(text) },
  { title: t('common.status'), key: 'status', width: 90 },
  { title: t('downloads.progress'), key: 'progress', width: 120 },
  { title: t('downloads.speed'), key: 'speed', width: 100 },
  { title: t('downloads.ratio'), key: 'ratio', width: 70 },
  { title: t('downloads.transfer'), key: 'transfer_status', width: 90 },
  { title: t('downloads.size'), key: 'total_size', width: 90 },
  { title: t('downloads.created'), key: 'created_at', width: 140 },
  { title: t('common.action'), key: 'action', width: 120 },
])

function statusColor(status: string): string {
  const map: Record<string, string> = {
    downloading: 'processing',
    completed: 'success',
    paused: 'warning',
    error: 'error',
    deleted: 'default',
    pending: 'default',
  }
  return map[status] || 'default'
}

function statusLabel(status: string): string {
  const map: Record<string, string> = {
    downloading: t('downloads.statusDownloading'),
    completed: t('downloads.statusCompleted'),
    paused: t('downloads.statusPaused'),
    error: t('downloads.statusError'),
    deleted: t('downloads.statusDeleted'),
    pending: t('downloads.statusPending'),
  }
  return map[status] || status
}

function transferColor(status: string): string {
  const map: Record<string, string> = {
    transfer_pending: 'warning',
    transferring: 'processing',
    transferred: 'success',
    transfer_failed: 'error',
    transfer_partial: 'error',
  }
  return map[status] || 'default'
}

function transferLabel(status: string): string {
  const map: Record<string, string> = {
    transfer_pending: t('downloads.transferPending'),
    transferring: t('downloads.transferTransferring'),
    transferred: t('downloads.transferTransferred'),
    transfer_failed: t('downloads.transferFailed'),
    transfer_partial: t('downloads.transferPartial'),
  }
  return map[status] || status
}

function formatSpeed(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec <= 0) return '0 B/s'
  return formatBytes(bytesPerSec) + '/s'
}

let requestSeq = 0 // §59.614: 请求序号门闩（审计 43 刀1·轮询与手动刷新并发场景）

async function fetchData() {
  const seq = ++requestSeq // §59.614: 入口自增捕获
  loading.value = true
  try {
    const resp = await downloadsApi.list({
      page: page.value,
      size: size.value,
      client_id: filterClient.value ?? undefined,
      status: filterStatus.value || undefined,
    })
    if (seq !== requestSeq) return // §59.614: 旧请求晚返回——回写丢弃（轮询旧响应不覆盖手动刷新新结果）
    const data = resp.data.data
    tasks.value = data.items || []
    total.value = data.total || 0
  } catch {
    // 保持现有吞错语义（审计 43 刀1 第 4 条）
  } finally {
    if (seq === requestSeq) loading.value = false // §59.614: 仅最新请求 settle 才归位
  }
}

function onPageChange(pag: { current: number; pageSize: number }) {
  page.value = pag.current
  size.value = pag.pageSize
  fetchData()
}

function onSelectChange(keys: number[]) {
  selectedRowKeys.value = keys
}

async function handleBulk(action: string) {
  try {
    const resp = await downloadsApi.bulkAction(selectedRowKeys.value, action)
    const d = resp.data.data
    message.success(`${d.succeeded} ${t('common.success')}, ${d.failed} ${t('common.failed')}`)
    selectedRowKeys.value = []
    fetchData()
  } catch {
    message.error(t('common.operationFailed'))
  }
}

async function handleBulkDelete() {
  try {
    const resp = await downloadsApi.bulkAction(selectedRowKeys.value, 'delete', true)
    const d = resp.data.data
    message.success(`${d.succeeded} ${t('common.success')}, ${d.failed} ${t('common.failed')}`)
    selectedRowKeys.value = []
    fetchData()
  } catch {
    message.error(t('common.operationFailed'))
  }
}

async function handleDelete(record: DownloadTask) {
  try {
    await downloadsApi.delete(record.id, deleteMode.value)
    message.success(t('common.deleted'))
    fetchData()
  } catch {
    message.error(t('common.operationFailed'))
  }
}

async function handleRetryTransfer(record: DownloadTask) {
  try {
    await downloadsApi.retryTransfer(record.id)
    message.success(t('downloads.transferRetrySent'))
    fetchData()
  } catch {
    message.error(t('common.operationFailed'))
  }
}

const handleFileSelect = (file: File) => {
  addForm.file = file
  return false
}

async function handleAdd() {
  if (!addForm.client_id) {
    message.warning(t('downloads.selectClient'))
    return
  }
  if (addMode.value === 'file' && !addForm.file) {
    message.warning(t('downloads.selectFile'))
    return
  }
  if (addMode.value === 'url' && !addForm.url) {
    message.warning(t('downloads.inputUrl'))
    return
  }

  adding.value = true
  try {
    if (addMode.value === 'file' && addForm.file) {
      const formData = new FormData()
      formData.append('torrent', addForm.file)
      formData.append('client_id', String(addForm.client_id))
      if (addForm.category) formData.append('category', addForm.category)
      if (addForm.paused) formData.append('paused', 'true')
      const { default: client } = await import('@/api/client')
      await client.post('/downloads', formData, { headers: { 'Content-Type': 'multipart/form-data' } })
    } else {
      await downloadsApi.addByUrl(addForm.client_id, addForm.url, addForm.category, addForm.paused)
    }
    message.success(t('common.operationSuccess'))
    showAddModal.value = false
    addForm.client_id = undefined
    addForm.url = ''
    addForm.category = ''
    addForm.paused = false
    addForm.file = null
    fetchData()
  } catch {
    message.error(t('common.operationFailed'))
  } finally {
    adding.value = false
  }
}

function openConfigModal(record?: DownloadClientConfig) {
  editingConfig.value = record || null
  if (record) {
    Object.assign(configForm, {
      client_uid: record.client_uid,
      enabled: record.enabled,
      deleteRuleIds: record.delete_rule_ids ? record.delete_rule_ids.split(',').filter(Boolean).map(Number) : [],
      auto_delete_cron: record.auto_delete_cron || '*/30 * * * *',
      maindata_cron: record.maindata_cron || '*/20 * * * *',
      disk_protect_enabled: record.disk_protect_enabled,
      min_disk_space_gb: record.min_disk_space_gb || 50,
      scope: record.scope || 'managed',
    })
  } else {
    Object.assign(configForm, {
      client_uid: undefined, enabled: true, deleteRuleIds: [],
      auto_delete_cron: '*/30 * * * *', maindata_cron: '*/20 * * * *',
      disk_protect_enabled: true, min_disk_space_gb: 50, scope: 'managed',
    })
  }
  configModalVisible.value = true
  fetchConfigTasks() // §59.655 刀2：弹窗打开即拉该下载器任务（编辑态/新建选完 client 后）
}

async function handleConfigSubmit() {
  if (!configForm.client_uid) {
    message.warning(t('downloads.selectClient'))
    return
  }
  configSubmitting.value = true
  try {
    const payload = {
      client_uid: configForm.client_uid,
      enabled: configForm.enabled,
      delete_rule_ids: configForm.deleteRuleIds.join(','),
      auto_delete_cron: configForm.auto_delete_cron,
      maindata_cron: configForm.maindata_cron,
      disk_protect_enabled: configForm.disk_protect_enabled,
      min_disk_space_gb: configForm.min_disk_space_gb,
      scope: configForm.scope,
    }
    if (editingConfig.value) {
      await downloadsApi.updateConfig(editingConfig.value.id, payload)
    } else {
      await downloadsApi.createConfig(payload)
    }
    message.success(t('common.operationSuccess'))
    configModalVisible.value = false
    fetchConfigs()
  } catch {
    message.error(t('common.operationFailed'))
  } finally {
    configSubmitting.value = false
  }
}

async function toggleConfig(record: DownloadClientConfig, checked: boolean) {
  try {
    await downloadsApi.updateConfig(record.id, { enabled: checked })
    record.enabled = checked
  } catch {
    message.error(t('common.operationFailed'))
  }
}

async function handleDeleteConfig(id: number) {
  try {
    await downloadsApi.deleteConfig(id)
    message.success(t('common.deleted'))
    fetchConfigs()
  } catch {
    message.error(t('common.operationFailed'))
  }
}

async function fetchConfigs() {
	configsLoading.value = true
	try {
		const resp = await downloadsApi.listConfigs()
		configs.value = resp.data.data || []
	} catch {
		// ignore
	} finally {
		configsLoading.value = false
	}
}

async function fetchSpaceStats() {
	try {
		const resp = await downloadsApi.spaceStats()
		spaceStats.value = resp.data.data || []
	} catch {
		// ignore
	}
}

onMounted(async () => {
  try {
    const resp = await downloadersApi.listLight(1, 200)
    allClients.value = (resp.data.data?.items || []).filter((c: any) => c.role && c.role !== 'seeding').map((c: { id: number; name: string }) => ({ id: c.id, name: c.name })).sort((a, b) => a.name.localeCompare(b.name))
  } catch {
    // ignore
  }
  try {
    const resp = await deleteRulesApi.list()
    allRules.value = (resp.data.data?.items || []).map((r: { id: number; alias: string }) => ({ id: r.id, alias: r.alias }))
  } catch {
    // ignore
  }
  fetchConfigs()
  fetchSpaceStats()
  fetchData()
  refreshTimer = setInterval(() => {
    fetchData()
    fetchSpaceStats()
  }, 30000)
})
// §59.624（审计 36 刀1·Vue 生命周期注入规则）：onUnmounted 注册必须在
// setup() 同步执行期（async onMounted 的 await 之后已脱离 active instance·
// 注册失败=清理钩子悬挂）。refreshTimer 提升到 setup 顶层（清理闭包引用
// 同一句柄——防局部 const 遮蔽假绿）。
let refreshTimer: ReturnType<typeof setInterval> | undefined
onUnmounted(() => {
  if (refreshTimer !== undefined) {
    clearInterval(refreshTimer)
    refreshTimer = undefined
  }
})
</script>
