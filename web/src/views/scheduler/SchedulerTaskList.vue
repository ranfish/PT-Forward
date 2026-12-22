<template>
  <div>
    <div style="margin-bottom: 16px; display: flex; justify-content: flex-end">
      <a-button @click="fetchTasks">{{ t('common.refresh') }}</a-button>
    </div>

    <a-table
      :columns="columns"
      :data-source="tasks"
      :loading="loading"
      :pagination="false"
      row-key="name"
      size="small"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'name'">
          <a-button type="link" size="small" @click="viewDetail(record)">{{ taskLabel(record.name) }}</a-button>
        </template>
        <template v-if="column.key === 'status'">
          <a-tag :color="record.paused ? 'orange' : 'green'">{{ record.paused ? t('common.paused') : t('common.running') }}</a-tag>
        </template>
        <template v-if="column.key === 'last_run_at'">
          {{ formatTime(record.last_run_at) }}
        </template>
        <template v-if="column.key === 'stats'">
          <span style="color: #52c41a">{{ record.success_count }}</span> / <span style="color: #ff4d4f">{{ record.error_count }}</span>
        </template>
        <template v-if="column.key === 'schedule'">
          <a-typography-text
            copyable
            :content="record.schedule"
            style="cursor: pointer"
            @click="openReschedule(record)"
          >
            {{ record.schedule }}
          </a-typography-text>
        </template>
        <template v-if="column.key === 'actions'">
          <a-space>
            <a-button size="small" :disabled="record.paused" @click="triggerTask(record)">{{ t('common.trigger') }}</a-button>
            <a-button v-if="record.paused" size="small" type="primary" @click="resumeTask(record)">{{ t('common.resume') }}</a-button>
            <a-button v-else size="small" @click="pauseTask(record)">{{ t('common.pause') }}</a-button>
            <a-button size="small" @click="openReschedule(record)">{{ t('scheduler.reschedule') }}</a-button>
          </a-space>
        </template>
      </template>
    </a-table>

    <a-modal
      v-model:open="rescheduleVisible"
      :title="t('scheduler.editSchedule')"
      :confirm-loading="rescheduleLoading"
      @ok="doReschedule"
    >
      <a-form :label-col="{ span: 6 }">
        <a-form-item :label="t('scheduler.taskName')">
          <a-input :value="rescheduleTarget ? taskLabel(rescheduleTarget.name) : ''" disabled />
        </a-form-item>
        <a-form-item :label="t('scheduler.currentPeriod')">
          <a-input :value="rescheduleTarget?.schedule" disabled />
        </a-form-item>
        <a-form-item :label="t('scheduler.newPeriod')">
          <a-input v-model:value="newSchedule" :placeholder="t('scheduler.cronPlaceholder')" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="detailVisible" :title="t('scheduler.taskDetail')" :footer="null" width="500px">
      <a-spin :spinning="detailLoading">
        <a-descriptions v-if="detailData" bordered :column="1" size="small">
          <a-descriptions-item :label="t('scheduler.taskName')">{{ taskLabel(detailData.name) }}</a-descriptions-item>
          <a-descriptions-item :label="t('common.type')">{{ typeLabel(detailData.type) }}</a-descriptions-item>
          <a-descriptions-item :label="t('scheduler.schedulePeriod')">{{ detailData.schedule }}</a-descriptions-item>
          <a-descriptions-item :label="t('common.status')">
            <a-tag :color="detailData.paused ? 'orange' : 'green'">{{ detailData.paused ? t('common.paused') : t('common.running') }}</a-tag>
          </a-descriptions-item>
          <a-descriptions-item :label="t('scheduler.lastRun')">{{ formatTime(detailData.last_run_at) }}</a-descriptions-item>
          <a-descriptions-item :label="t('scheduler.successFail')">
            <span style="color: #52c41a">{{ detailData.success_count }}</span> / <span style="color: #ff4d4f">{{ detailData.error_count }}</span>
          </a-descriptions-item>
          <a-descriptions-item v-if="detailData.last_error" :label="t('scheduler.lastError')">{{ detailData.last_error }}</a-descriptions-item>
        </a-descriptions>
      </a-spin>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { message } from 'ant-design-vue'
import { useI18n } from 'vue-i18n'
import { schedulerApi } from '@/api/scheduler'
import { formatTime } from '@/utils/format'
import type { SchedulerTask } from '@/api/types'

const taskNameMap: Record<string, string> = {
  client_ping: '客户端心跳检测',
  publish_pending: '待发布处理',
  publish_groups: '发布组处理',
  publish_lifecycle: '发布生命周期管理',
  publish_seeding_confirm: '发布做种确认',
  reseed_tasks: '辅种任务处理',
  seeding_cleanup: '刷流清理',
  seeding_auto_delete: '刷流自动删除',
  seeding_rule_tasks: '刷流规则任务',
  seeding_traffic_stats: '刷流流量统计',
  rss_disk_budget_expire: 'RSS 磁盘预算过期',
  rss_detect_cache_expire: 'RSS 识别缓存过期',
  rss_cleanup_old_seen: 'RSS 清理旧记录',
  notification_cleanup_history: '通知历史清理',
  site_stats_sync: '站点统计同步',
  seeding_free_wait_check: '刷流免费等待检查',
  // §59.759 用户报告补全：12 项任务缺失中文映射（注册于 main.go
  // registerSchedulerTasks 但未同步本 map——接入遗漏批量根治）
  auto_update: '自动更新',
  // §59.761 附三：main.go 动态注册任务（const 形态——源码扫描锚盲区）
  'iyuu-coverage-sync': 'IYUU 覆盖同步',
  'no-transfer-recheck': '禁转标记复检',
  search_cache_cleanup: '搜索缓存清理',
  traffic_data_cleanup: '流量数据清理',
  db_vacuum: '数据库清理优化',
  wal_checkpoint: '数据库 WAL 检查点',
  coverage_cache_cleanup: '覆盖率缓存清理',
  rule_executions_cleanup: '规则执行记录清理',
  ptgen_cache_cleanup: 'PTGen 缓存清理',
  traffic_hourly_aggregate: '流量小时聚合',
}

function taskLabel(name: string): string {
  // §59.761: reseed 动态任务〔reseed_task_%d——辅种任务表驱动注册〕
  // 静态 map 不可枚举——模式匹配显示中文
  const m = /^reseed_task_(\d+)$/.exec(name)
  if (m) return `辅种任务 ${m[1]}`
  return taskNameMap[name] || name
}

const taskTypeMap: Record<string, string> = {
  maintenance: '维护',
  publish: '发布',
  reseed: '辅种',
  seeding: '刷流',
  rss: 'RSS',
  // §59.759 用户报告补全：update/stats 类型缺映射（auto_update/流量聚合
  // 的任务类型列显示裸英文）
  update: '更新',
  stats: '统计',
  coverage: '覆盖同步',
}

function typeLabel(tp: string): string {
  return taskTypeMap[tp] || tp
}

const { t } = useI18n()

const loading = ref(false)
const tasks = ref<SchedulerTask[]>([])

const rescheduleVisible = ref(false)
const rescheduleLoading = ref(false)
const rescheduleTarget = ref<SchedulerTask | null>(null)
const newSchedule = ref('')
const detailVisible = ref(false)
const detailLoading = ref(false)
const detailData = ref<SchedulerTask | null>(null)

const columns = [
  { title: t('scheduler.taskName'), dataIndex: 'name', key: 'name', width: 220 },
  { title: t('common.type'), dataIndex: 'type', key: 'type', width: 100, customRender: ({ text }: { text: string }) => typeLabel(text) },
  { title: t('scheduler.schedulePeriod'), key: 'schedule', width: 160 },
  { title: t('common.status'), key: 'status', width: 90 },
  { title: t('scheduler.lastRun'), key: 'last_run_at', width: 180 },
  { title: t('scheduler.successFail'), key: 'stats', width: 100 },
  { title: t('scheduler.lastError'), dataIndex: 'last_error', key: 'last_error', ellipsis: true },
  { title: t('common.actions'), key: 'actions', width: 240, fixed: 'right' },
]

let requestSeq = 0 // §59.614: 请求序号门闩（审计 42 刀1）

async function fetchTasks() {
  const seq = ++requestSeq // §59.614: 入口自增捕获
  loading.value = true
  try {
    const resp = await schedulerApi.list()
    if (seq !== requestSeq) return // §59.614: 旧请求晚返回——回写丢弃
    tasks.value = resp.data?.data?.items || []
  } catch {
    if (seq === requestSeq) message.error(t('scheduler.fetchTaskListFailed')) // §59.614: 陈旧失败不污染最新请求提示
  } finally {
    if (seq === requestSeq) loading.value = false // §59.614: 仅最新请求 settle 才归位
  }
}

async function triggerTask(task: SchedulerTask) {
  try {
    await schedulerApi.trigger(task.name)
    message.success(t('scheduler.taskTriggered', { name: task.name }))
    await fetchTasks()
  } catch {
    message.error(t('scheduler.triggerFailed'))
  }
}

async function pauseTask(task: SchedulerTask) {
  try {
    await schedulerApi.pause(task.name)
    message.success(t('scheduler.taskPaused', { name: task.name }))
    await fetchTasks()
  } catch {
    message.error(t('scheduler.pauseFailed'))
  }
}

async function resumeTask(task: SchedulerTask) {
  try {
    await schedulerApi.resume(task.name)
    message.success(t('scheduler.taskResumed', { name: task.name }))
    await fetchTasks()
  } catch {
    message.error(t('scheduler.resumeFailed'))
  }
}

function openReschedule(task: SchedulerTask) {
  rescheduleTarget.value = task
  newSchedule.value = task.schedule
  rescheduleVisible.value = true
}

async function viewDetail(task: SchedulerTask) {
  detailVisible.value = true
  detailLoading.value = true
  detailData.value = null
  try {
    const resp = await schedulerApi.get(task.name)
    detailData.value = resp.data?.data || task
  } catch {
    detailData.value = task
  } finally {
    detailLoading.value = false
  }
}

async function doReschedule() {
  if (!rescheduleTarget.value || !newSchedule.value) return
  rescheduleLoading.value = true
  try {
    await schedulerApi.reschedule(rescheduleTarget.value.name, newSchedule.value)
    message.success(t('scheduler.scheduleUpdated'))
    rescheduleVisible.value = false
    await fetchTasks()
  } catch {
    message.error(t('scheduler.rescheduleFailed'))
  } finally {
    rescheduleLoading.value = false
  }
}

onMounted(fetchTasks)
</script>
