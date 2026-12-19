<template>
  <div>
    <!-- 三级级联〔路径→站点〕+ 搜索收窄——种子默认全选可勾选 -->
    <div style="margin-bottom: 12px; display: flex; gap: 12px; flex-wrap: wrap">
      <a-select
        v-model:value="selectedPath"
        :loading="optionsLoading"
        :placeholder="t('downloader.exportSelectPath')"
        show-search
        :options="pathOptions"
        style="min-width: 320px"
        @change="onPathChange"
      />
      <a-select
        v-model:value="selectedSite"
        :placeholder="t('downloader.exportSelectSite')"
        show-search
        :options="siteOptions"
        style="min-width: 180px"
        @change="fetchSeeds"
      />
      <a-input-search
        v-model:value="searchText"
        :placeholder="t('downloader.exportSearchSeed')"
        style="width: 280px"
        allow-clear
        @search="fetchSeeds"
      />
      <a-button :loading="optionsLoading || seedsLoading" @click="refreshAll">
        <template #icon><ReloadOutlined /></template>
        {{ t('common.refresh') }}
      </a-button>
    </div>

    <!-- 种子勾选表〔默认全选〕 -->
    <a-table
      :columns="seedColumns"
      :data-source="seeds"
      :loading="seedsLoading"
      :row-selection="rowSelection"
      :pagination="{ pageSize: 50, showSizeChanger: true, showTotal: (total: number) => t('common.subtotal', { total }) }"
      row-key="hash"
      size="small"
      :scroll="{ y: 360 }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'hash'">
          <a-typography-text :copyable="{ text: record.hash }" style="font-family: monospace; font-size: 12px">
            {{ record.hash.slice(0, 16) }}
          </a-typography-text>
        </template>
      </template>
    </a-table>

    <div style="margin: 12px 0 24px; display: flex; align-items: center; gap: 12px">
      <!-- §59.752/V-1912-01/02: 导出门禁——需有种子+至少勾选一颗+路径已选
      〔原空勾选=导出该维度全部·路径未选也能导出全库〕。 -->
      <a-button type="primary" :loading="creating" :disabled="seeds.length === 0 || selectedHashes.length === 0 || !selectedPath" @click="startExport">
        {{ t('downloader.exportStart', { count: selectedHashes.length }) }}
      </a-button>
      <a-typography-text type="secondary" style="font-size: 12px">
        {{ t('downloader.exportHint') }}
      </a-typography-text>
    </div>

    <!-- 任务列表〔历史/进度/下载/删除〕 -->
    <a-divider>{{ t('downloader.exportTasks') }}</a-divider>
    <a-table
      :columns="taskColumns"
      :data-source="tasks"
      :loading="tasksLoading"
      :pagination="false"
      row-key="id"
      size="small"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'status'">
          <a-tag :color="statusColor(record.status)">{{ statusText(record.status) }}</a-tag>
        </template>
        <template v-else-if="column.key === 'progress'">
          <a-progress
            v-if="record.total > 0"
            :percent="Math.round(((record.exported + record.refetched + record.skipped) / record.total) * 100)"
            size="small"
            :stroke-width="4"
            style="width: 120px"
          />
          <span v-else>-</span>
        </template>
        <template v-else-if="column.key === 'detail'">
          <span style="font-size: 12px">
            {{ record.exported + record.refetched }}/{{ record.total }}
            <template v-if="record.skipped > 0">
              <a-typography-text type="warning">（{{ t('downloader.exportSkipped', { count: record.skipped }) }}）</a-typography-text>
            </template>
          </span>
        </template>
        <template v-else-if="column.key === 'created_at'">
          {{ formatTime(record.created_at) }}
        </template>
        <template v-else-if="column.key === 'error'">
          <a-typography-text v-if="record.error_message" type="danger" style="font-size: 12px" :ellipsis="{ tooltip: record.error_message }">
            {{ record.error_message }}
          </a-typography-text>
          <span v-else>-</span>
        </template>
        <template v-else-if="column.key === 'actions'">
          <a-space>
            <a-button
              v-if="record.status === 'completed' && record.zip_path"
              size="small"
              :loading="downloadingId === record.id"
              @click="downloadTask(record.id)"
            >
              <template #icon><DownloadOutlined /></template>
              {{ t('common.download') }}
            </a-button>
            <a-popconfirm :title="t('downloader.exportDeleteConfirm')" @confirm="deleteTask(record.id)">
              <a-button size="small" danger>
                <template #icon><DeleteOutlined /></template>
              </a-button>
            </a-popconfirm>
          </a-space>
        </template>
      </template>
    </a-table>
  </div>
</template>

<script setup lang="ts">
// §59.710 刀2: 种子导出面板——三维级联〔路径→站点〕+搜索收窄+默认全选
// 勾选+任务列表〔进度轮询/下载/删除〕。挂 /downloaders 详情页 export tab。
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { message } from 'ant-design-vue'
import { ReloadOutlined, DownloadOutlined, DeleteOutlined } from '@ant-design/icons-vue'
import { torrentExportApi } from '@/api/torrentExport'
import type { ExportPathSite, ExportSeedItem, TorrentExportTask } from '@/api/torrentExport'
import { downloadBlob } from '@/utils/download'
import { formatTime } from '@/utils/format'

const props = defineProps<{ clientId: number }>()

const { t } = useI18n()

// ===== 级联状态 =====
const optionsLoading = ref(false)
const paths = ref<ExportPathSite[]>([])
const selectedPath = ref<string>('')
const selectedSite = ref<string>('')

const pathOptions = computed(() =>
  paths.value.map((p) => ({ value: p.path, label: `${p.path}（${p.total}）` })),
)
// 站点选项=当前路径的站点列表〔含「全部」空值〕
const siteOptions = computed(() => {
  const current = paths.value.find((p) => p.path === selectedPath.value)
  const sites = (current?.sites || []).map((s) => ({ value: s.site, label: `${s.site}（${s.count}）` }))
  return [{ value: '', label: t('downloader.exportAllSites') }, ...sites]
})

// ===== 种子搜索与勾选 =====
const seedsLoading = ref(false)
const searchText = ref('')
const seeds = ref<ExportSeedItem[]>([])
const selectedRowKeys = ref<string[]>([])

const selectedHashes = computed(() => selectedRowKeys.value)

const rowSelection = computed(() => ({
  selectedRowKeys: selectedRowKeys.value,
  onChange: (keys: (string | number)[]) => {
    selectedRowKeys.value = keys.map(String)
  },
}))

const seedColumns = computed(() => [
  { title: t('common.name'), dataIndex: 'name', key: 'name', ellipsis: true },
  { title: 'Hash', key: 'hash', width: 160 },
])

// ===== 任务列表 =====
const tasksLoading = ref(false)
const tasks = ref<TorrentExportTask[]>([])
const creating = ref(false)
const downloadingId = ref<number | null>(null)
let pollTimer: ReturnType<typeof setInterval> | null = null

const taskColumns = computed(() => [
  { title: t('common.status'), key: 'status', width: 90 },
  { title: t('downloader.exportProgress'), key: 'progress', width: 150 },
  { title: t('downloader.exportDetail'), key: 'detail', width: 130 },
  { title: t('common.createdAt'), key: 'created_at', width: 160 },
  { title: t('downloader.exportError'), key: 'error', ellipsis: true },
  { title: t('common.actions'), key: 'actions', width: 140 },
])

function statusColor(status: string) {
  const colors: Record<string, string> = {
    pending: 'default',
    running: 'processing',
    completed: 'success',
    failed: 'error',
  }
  return colors[status] || 'default'
}

function statusText(status: string) {
  return t(`downloader.exportStatus.${status}`)
}

// ===== 数据加载 =====
async function fetchOptions() {
  optionsLoading.value = true
  try {
    const resp = await torrentExportApi.options(props.clientId)
    paths.value = resp.data.data?.paths || []
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    optionsLoading.value = false
  }
}

async function fetchSeeds() {
  seedsLoading.value = true
  try {
    const resp = await torrentExportApi.seeds(props.clientId, {
      save_path: selectedPath.value,
      site: selectedSite.value,
      search: searchText.value,
    })
    seeds.value = resp.data.data?.items || []
    // 用户裁定：种子默认全选
    selectedRowKeys.value = seeds.value.map((s) => s.hash)
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    seedsLoading.value = false
  }
}

async function fetchTasks() {
  tasksLoading.value = true
  try {
    const resp = await torrentExportApi.listTasks(props.clientId)
    tasks.value = resp.data.data?.tasks || []
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    tasksLoading.value = false
  }
  schedulePoll()
}

// 运行中任务存在时 5s 轮询〔切走 tab 即卸载停止〕
function schedulePoll() {
  const hasActive = tasks.value.some((tk) => tk.status === 'pending' || tk.status === 'running')
  if (hasActive && pollTimer === null) {
    pollTimer = setInterval(async () => {
      try {
        const resp = await torrentExportApi.listTasks(props.clientId)
        tasks.value = resp.data.data?.tasks || []
      } catch {
        // 轮询失败静默——下轮重试
      }
      if (!tasks.value.some((tk) => tk.status === 'pending' || tk.status === 'running')) {
        stopPoll()
      }
    }, 5000)
  } else if (!hasActive) {
    stopPoll()
  }
}

function stopPoll() {
  if (pollTimer !== null) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

function onPathChange() {
  selectedSite.value = ''
  fetchSeeds()
}

function refreshAll() {
  fetchOptions()
  fetchSeeds()
  fetchTasks()
}

// ===== 任务创建 =====
async function startExport() {
  // 勾选=全部 → hashes 传空〔服务端维度全选重查——防 UI 数据过期〕；子集 → 传子集
  const allSelected = selectedHashes.value.length === seeds.value.length
  const hashes = allSelected ? [] : selectedHashes.value
  creating.value = true
  try {
    const resp = await torrentExportApi.createTask({
      clientId: props.clientId,
      savePath: selectedPath.value,
      site: selectedSite.value,
      hashes,
    })
    const taskId = resp.data.data?.task_id
    message.success(t('downloader.exportTaskCreated', { id: taskId }))
    await fetchTasks()
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    creating.value = false
  }
}

// ===== 产物下载/删除 =====
async function downloadTask(id: number) {
  downloadingId.value = id
  try {
    const resp = await torrentExportApi.downloadTask(id)
    downloadBlob(resp.data, `torrents-export-${id}.zip`)
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    downloadingId.value = null
  }
}

async function deleteTask(id: number) {
  try {
    await torrentExportApi.deleteTask(id)
    message.success(t('common.success'))
    await fetchTasks()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

onMounted(() => {
  fetchOptions()
  fetchTasks()
})

onUnmounted(stopPoll)
</script>
