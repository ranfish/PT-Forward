<template>
  <a-modal
    :open="open"
    :title="refetchMode ? '批量重获（强刷）' : '批量获取未配置种子'"
    width="900px"
    :footer="null"
    destroy-on-close
    :mask-closable="!fetching"
    :keyboard="!fetching"
    @cancel="handleClose"
  >
    <!-- 工具栏 -->
    <div style="margin-bottom: 12px; display: flex; gap: 8px; align-items: center; flex-wrap: wrap">
      <a-input-search
        v-if="torrents.length > 0"
        v-model:value="searchText"
        placeholder="搜索种子名"
        style="width: 250px"
        allow-clear
      />
      <a-button size="small" @click="openPriorityDialog">获取优先级</a-button>
      <a-button v-if="torrents.length > 0 && !refetchMode" size="small" @click="loadUnconfigured">刷新</a-button>
      <a-tag v-if="torrents.length > 0" color="blue">{{ refetchMode ? torrents.length + ' 行待重获' : torrents.length + ' 个未配置' }}</a-tag>
    </div>

    <!-- 进度条 -->
    <a-alert
      v-if="fetching"
      :message="progress.stopRequested ? `停止中…当前种子完成后终止 ${progress.done}/${progress.total}` : `正在获取数据... ${progress.done}/${progress.total}`"
      :type="progress.stopRequested ? 'warning' : 'info'"
      show-icon
      style="margin-bottom: 12px"
    >
      <!-- §59.499: antd-vue Alert 不渲染默认插槽（v0.0.1392 停止按钮写在
           默认 slot 从未显示·99 无缓存环境 Playwright DOM dump 实证
           空注释占位）——移入 #description 插槽 -->
      <template #description>
        <a-progress :percent="progress.total > 0 ? Math.round(progress.done / progress.total * 100) : 0" size="small" />
        <a-button v-if="!progress.stopRequested" size="small" danger style="margin-top: 4px" @click="stopBatchFetch">停止</a-button>
      </template>
    </a-alert>

    <!-- 完成汇总 -->
    <a-alert
      v-if="fetchDone"
      :message="`完成: ${progress.done - progress.failed} 成功${progress.failed > 0 ? ', ' + progress.failed + ' 失败' : ''}${deferredCount > 0 ? ', ' + deferredCount + ' 瞬态延后重试中' : ''}`"
      :type="progress.failed > 0 ? 'warning' : 'success'"
      show-icon
      closable
      style="margin-bottom: 12px"
      @close="fetchDone = false"
    >
      <template #description>
        <div v-if="progress.items.length > 0" style="max-height: 200px; overflow-y: auto; margin-top: 8px">
          <div v-for="item in progress.items" :key="item.hash" style="display: flex; align-items: center; gap: 6px; padding: 2px 0; font-size: 12px">
            <span v-if="item.status === 'done'" style="color: #52c41a">✓</span>
            <span v-else-if="item.status === 'deferred'" style="color: #faad14">⏳</span>
            <span v-else-if="item.status === 'failed'" style="color: #ff4d4f">✗</span>
            <span v-else style="color: #999">…</span>
            <span style="flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap">{{ item.name }}</span>
            <span v-if="item.error" style="color: #999; max-width: 200px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap">{{ item.error }}</span>
          </div>
        </div>
      </template>
    </a-alert>

    <!-- 种子列表 -->
    <a-table
      v-if="torrents.length > 0"
      :data-source="filteredTorrents"
      :columns="columns"
      :loading="loading"
      row-key="hash"
      size="small"
      :scroll="{ y: 400 }"
      :row-selection="{ selectedRowKeys: selectedHashes, onChange: onSelectChange }"
      :pagination="{
        pageSize: dialogPageSize,
        showSizeChanger: true,
        pageSizeOptions: ['20', '50', '100', '200'],
        showTotal: (t: number) => `共 ${t} 条`,
        size: 'small',
        onShowSizeChange: (_current: number, size: number) => { dialogPageSize = size },
      }"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'name'">
          <span style="font-size: 12px">{{ record.name }}</span>
        </template>
        <template v-if="column.key === 'size'">
          {{ formatBytes(record.size) }}
        </template>
      </template>
    </a-table>

    <a-empty v-else-if="!loading" :description="refetchMode ? '无待重获行' : '无未配置种子（全部已获取或无快照）'" />

    <!-- 优先级设置弹窗 -->
    <a-modal
      v-model:open="priorityDialogVisible"
      title="获取站点优先级"
      width="520px"
      :confirm-loading="prioritySaving"
      @ok="savePriority"
    >
      <a-alert
        type="info"
        show-icon
        style="margin-bottom: 12px"
        message="设置「获取数据」时的站点优先级（制作组映射命中优先于本列表）"
      />
      <div style="min-height: 40px">
        <div v-for="(site, index) in priorityList" :key="site" style="display: flex; align-items: center; gap: 8px; padding: 4px 0">
          <span style="color: #999; font-size: 12px; min-width: 24px">{{ index + 1 }}.</span>
          <span style="font-size: 13px; flex: 1">{{ site }}</span>
          <a-button size="small" type="text" :disabled="index === 0" @click="movePriority(index, -1)">↑</a-button>
          <a-button size="small" type="text" :disabled="index === priorityList.length - 1" @click="movePriority(index, 1)">↓</a-button>
        </div>
        <a-empty v-if="priorityList.length === 0" description="未配置（使用默认优先级）" :image="null" style="padding: 12px 0" />
      </div>
    </a-modal>

    <!-- Footer -->
    <div style="margin-top: 12px; display: flex; justify-content: flex-end; gap: 8px">
      <a-button @click="handleClose">关闭</a-button>
      <a-button
        type="primary"
        :loading="fetching"
        :disabled="selectedHashes.length === 0"
        @click="startBatchFetch"
      >
        {{ refetchMode ? '开始重获（强刷·' + selectedHashes.length + '）' : '获取数据（' + selectedHashes.length + '）' }}
      </a-button>
    </div>
  </a-modal>
</template>

<script setup lang="ts">
import { ref, computed, watch, onUnmounted } from 'vue'
import { message } from 'ant-design-vue'
import { seedConfigApi } from '@/api/publish'
import { formatBytes } from '@/utils/format'

const props = defineProps<{
  open: boolean
  clientId?: number
  savePath?: string
  // §59.479: 重获模式——带入行集（禁转/无映射筛选视图「批量重获」）；
  // 非空时跳过未配置加载·全选·force 强刷（绕过簇跳过）
  refetchItems?: Array<{ hash: string; name: string; size: number; savePath: string }> | null
}>()
const emit = defineEmits<{
  (e: 'update:open', val: boolean): void
  (e: 'completed'): void
}>()

interface UnconfiguredTorrent {
  hash: string
  name: string
  size: number
  clientId: number
  savePath: string
}

// §59.479: 重获模式判定（带入行集非空即重获）
const refetchMode = computed(() => Array.isArray(props.refetchItems) && props.refetchItems!.length > 0)

const torrents = ref<UnconfiguredTorrent[]>([])
const loading = ref(false)
const searchText = ref('')
// §59.29: 弹窗每页条数（可调 20/50/100/200，localStorage 持久化）
const dialogPageSize = ref<number>(parseInt(localStorage.getItem('batch-fetch-page-size') || '50', 10) || 50)
watch(dialogPageSize, v => {
  try { localStorage.setItem('batch-fetch-page-size', String(v)) } catch { /* silent */ }
})
const selectedHashes = ref<string[]>([])

const fetching = ref(false)
const fetchDone = ref(false)
const progress = ref({
  active: false,
  stopRequested: false,
  total: 0,
  done: 0,
  failed: 0,
  items: [] as Array<{ hash: string; name: string; status: string; error?: string }>,
})

const priorityDialogVisible = ref(false)
const prioritySaving = ref(false)
const priorityList = ref<string[]>([])

const columns = [
  { title: '种子名', key: 'name', ellipsis: true },
  { title: '大小', key: 'size', width: 80 },
]

const deferredCount = computed(() => progress.value.items.filter((it: { status: string }) => it.status === 'deferred').length)

const filteredTorrents = computed(() => {
  if (!searchText.value) return torrents.value
  const q = searchText.value.toLowerCase()
  return torrents.value.filter(t => t.name.toLowerCase().includes(q))
})

watch(() => props.open, async (val) => {
  if (val) {
    // §59.32: 恢复运行中的批量获取任务（后端仍在跑时直接进入进度视图）
    try {
      const resp = await seedConfigApi.batchFetchProgress()
      const p = resp.data?.data
      if (p?.active) {
        progress.value = {
          active: true,
          stopRequested: p.stopRequested || false,
          total: p.total || 0,
          done: p.done || 0,
          failed: p.failed || 0,
          items: (p.items || []).map((it: { hash: string; name: string; status: string; error?: string }) => ({ ...it })),
        }
        fetching.value = true
        fetchDone.value = false
        torrents.value = []
        selectedHashes.value = []
        startPolling()
        return
      }
    } catch { /* 查询失败按全新弹窗处理 */ }
    reset()
    if (refetchMode.value) {
      // §59.479: 重获模式——带入行集全选（跳过未配置加载）
      torrents.value = (props.refetchItems || []).map(it => ({ hash: it.hash, name: it.name, size: it.size, clientId: props.clientId || 0, savePath: it.savePath }))
      selectedHashes.value = torrents.value.map(t => t.hash)
      return
    }
    await loadUnconfigured()
  } else {
    // §59.622（审计 34 刀1）：程序化关闭（props.open→false）——统一走
    // stop（门闩+清句柄·原此分支无清理为 A2 红根因）
    stopPolling()
  }
})

function reset() {
  torrents.value = []
  selectedHashes.value = []
  searchText.value = ''
  fetching.value = false
  fetchDone.value = false
  progress.value = { active: false, stopRequested: false, total: 0, done: 0, failed: 0, items: [] }
}

async function loadUnconfigured() {
  if (!props.clientId || !props.savePath) return
  loading.value = true
  try {
    const resp = await seedConfigApi.snapshotUnconfigured(props.clientId, props.savePath)
    torrents.value = resp.data?.data?.items || []
  } catch {
    message.error('加载未配置种子失败')
    torrents.value = []
  } finally {
    loading.value = false
  }
}

function onSelectChange(keys: string[]) {
  selectedHashes.value = keys
}

async function startBatchFetch() {
  if (selectedHashes.value.length === 0) return
  const items = torrents.value
    .filter(t => selectedHashes.value.includes(t.hash))
    .map(t => ({ hash: t.hash, name: t.name, size: t.size, savePath: t.savePath }))

  try {
    await seedConfigApi.batchFetch(items, props.clientId || 0, refetchMode.value)
    fetching.value = true
    fetchDone.value = false
    progress.value = { active: true, stopRequested: false, total: items.length, done: 0, failed: 0, items: [] }
    pollProgress()
  } catch (e) {
    message.error('启动批量获取失败：' + (e as Error).message)
  }
}

let pollTimer: ReturnType<typeof setTimeout> | null = null
// §59.622（审计 34 刀1·§59.32 v0.0.627/628+§59.495）：停机门闩——关闭/卸载
// 后在途 await 返回不续新句柄（递归轮询续期竞态根修·clearTimeout 只能清
// 已注册句柄·在途回调返回后仍会续期）。start 复位（重开恢复轮询·一次性
// 标志防永久拦截）；stop 全路径统一（watch false/卸载/handleClose 正例）。
let pollStopped = false

function stopPolling() {
  pollStopped = true
  if (pollTimer) clearTimeout(pollTimer)
  pollTimer = null
}

function startPolling() {
  pollStopped = false
  pollProgress()
}

// §59.495: graceful 停止——当前颗完成后终止·剩余保持未获取
async function stopBatchFetch() {
  try {
    await seedConfigApi.batchFetchCancel()
    message.info('停止请求已接受——当前种子完成后终止')
  } catch (e) {
    message.error('停止请求失败：' + (e as Error).message)
  }
}

function pollProgress() {
  pollTimer = setTimeout(async () => {
    if (pollStopped) return // §59.622: 关闭/卸载后不执行新回调
    try {
      const resp = await seedConfigApi.batchFetchProgress()
      const data = resp.data?.data
      if (pollStopped) return // §59.622: await 在途期间关闭——不写状态不续期
      if (data) {
        progress.value = {
          active: data.active,
          stopRequested: data.stopRequested || false,
          total: data.total,
          done: data.done,
          failed: data.failed,
          items: data.items || [],
        }
      }
      if (data?.active) {
        pollProgress()
      } else {
        fetching.value = false
        fetchDone.value = true
        const success = (data?.done || 0) - (data?.failed || 0)
        const stopped = progress.value.stopRequested
        message[stopped ? 'warning' : 'success'](
          stopped
            ? `批量获取已停止: ${success} 成功${(data?.failed || 0) > 0 ? ', ' + data.failed + ' 失败' : ''}·剩余保持未获取`
            : `获取完成: ${success} 成功${(data?.failed || 0) > 0 ? ', ' + data.failed + ' 失败' : ''}`)
        emit('completed')
        if (!refetchMode.value) await loadUnconfigured()
      }
    } catch {
      if (pollStopped) return // §59.622: catch 路径同门闩（不续期）
      if (fetching.value) pollProgress()
    }
  }, 1500)
}

function handleClose() {
  stopPolling() // §59.622: 正例路径并入统一 stop（门闩+清句柄）
  if (fetching.value) {
    message.info('批量获取将在后台继续，重新打开此弹窗可查看进度')
  }
  emit('update:open', false)
}

// §59.622（审计 34 刀1）：卸载清理——父组件 v-if 卸载（程序化关闭）与
// 组件销毁统一走 stop（门闩防在途续期·graceful 语义保持：后端任务继续）。
onUnmounted(stopPolling)

async function openPriorityDialog() {
  try {
    const resp = await seedConfigApi.getFetchPriority()
    priorityList.value = resp.data?.data?.priority || []
  } catch { /* silent */ }
  priorityDialogVisible.value = true
}

async function savePriority() {
  prioritySaving.value = true
  try {
    await seedConfigApi.setFetchPriority([...priorityList.value])
    message.success('优先级已保存')
    priorityDialogVisible.value = false
  } catch (e) {
    message.error((e as Error).message)
  } finally {
    prioritySaving.value = false
  }
}

function movePriority(index: number, direction: number) {
  const target = index + direction
  if (target < 0 || target >= priorityList.value.length) return
  const item = priorityList.value.splice(index, 1)[0]
  priorityList.value.splice(target, 0, item)
}
</script>
