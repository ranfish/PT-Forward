<template>
  <div style="padding: 0 24px">
    <a-page-header
      title="自动发布"
      sub-title="指定下载器×路径扫描新簇 → 自动获取 → 字段完整自动盖章 → 预判置灰 → 自动发布"
      style="padding-left: 0"
    >
      <template #extra>
        <a-space>
          <a-radio-group v-model:value="view" button-style="solid" size="small">
            <a-radio-button value="tasks">任务</a-radio-button>
            <a-radio-button value="records">记录</a-radio-button>
          </a-radio-group>
          <a-button type="primary" @click="openTaskModal()">
            <template #icon><PlusOutlined /></template>
            新建任务
          </a-button>
        </a-space>
      </template>
    </a-page-header>

    <!-- 任务视图 -->
    <div v-if="view === 'tasks'">
      <a-alert
        v-if="tasks.length === 0 && !loading"
        type="info"
        show-icon
        message="暂无任务——新建任务：选下载器 → 选发布路径 → 点选目标站。任务启用后水位线开始（开启前存量簇不触发）。"
        style="margin-bottom: 12px"
      />
      <a-table :columns="taskColumns" :data-source="tasks" :loading="loading" row-key="id" size="small" :pagination="false">
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'name'">
            <a-tooltip :title="record.name"><span>{{ record.name }}</span></a-tooltip>
          </template>
          <template v-else-if="column.key === 'client'">
            <a-tag>{{ clientName(record.client_uid) }}</a-tag>
          </template>
          <template v-else-if="column.key === 'save_path'">
            <a-tooltip :title="record.save_path"><code style="font-size: 11px">{{ record.save_path }}</code></a-tooltip>
          </template>
          <template v-else-if="column.key === 'target_sites'">
            <a-tag v-for="s in parseJSONSites(record.target_sites)" :key="s" size="small" style="margin: 1px">{{ s }}</a-tag>
          </template>
          <template v-else-if="column.key === 'enabled'">
            <a-switch :checked="record.enabled" size="small" @change="(v: boolean) => toggleTask(record, v)" />
          </template>
          <template v-else-if="column.key === 'stats'">
            <a-space :size="4">
              <a-tag color="green" size="small">完成 {{ record.record_done ?? 0 }}</a-tag>
              <a-tag color="blue" size="small">在途 {{ record.record_active ?? 0 }}</a-tag>
              <a-tag color="red" size="small">失败 {{ record.record_failed ?? 0 }}</a-tag>
            </a-space>
          </template>
          <template v-else-if="column.key === 'enabled_at'">
            {{ record.enabled_at ? formatTime(record.enabled_at) : '—' }}
          </template>
          <template v-else-if="column.key === 'actions'">
            <a-space :size="4">
              <a-button type="link" size="small" @click="openTaskModal(record)">编辑</a-button>
              <a-popconfirm title="删除任务？（历史记录保留）" @confirm="deleteTask(record)">
                <a-button type="link" size="small" danger>删除</a-button>
              </a-popconfirm>
            </a-space>
          </template>
        </template>
      </a-table>
    </div>

    <!-- 记录视图 -->
    <div v-else>
      <a-space style="margin-bottom: 12px">
        <a-select v-model:value="recordStatusFilter" style="width: 160px" allow-clear placeholder="状态筛选" size="small" @change="fetchRecords">
          <a-select-option value="done">已完成</a-select-option>
          <a-select-option value="waiting_artifacts">等待产物</a-select-option>
          <a-select-option value="pending_human">待人工</a-select-option>
          <a-select-option value="skipped">跳过</a-select-option>
          <a-select-option value="failed">失败</a-select-option>
          <a-select-option value="publishing">发布中</a-select-option>
        </a-select>
        <a-select v-model:value="recordTaskFilter" style="width: 200px" allow-clear placeholder="任务筛选" size="small" @change="fetchRecords">
          <a-select-option v-for="t in tasks" :key="t.id" :value="t.id">{{ t.name }}</a-select-option>
        </a-select>
      </a-space>
      <a-table
        :columns="recordColumns"
        :data-source="records"
        :loading="recordLoading"
        row-key="id"
        size="small"
        :pagination="{ current: recordPage, pageSize: recordPageSize, total: recordTotal, size: 'small', showTotal: (t: number) => `共 ${t} 条` }"
        @change="(p: any) => { recordPage = p.current; recordPageSize = p.pageSize; fetchRecords() }"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'task'">
            <a-tag size="small">{{ record.task_name || `#${record.task_id}` }}</a-tag>
          </template>
          <template v-else-if="column.key === 'name'">
            <a-tooltip :title="record.name"><span style="font-size: 12px">{{ record.name.slice(0, 40) }}</span></a-tooltip>
          </template>
          <template v-else-if="column.key === 'status'">
            <a-tag :color="statusColor(record.status)" size="small">
              {{ statusLabel(record.status) }}<template v-if="record.retry_count > 0"> · 重试 {{ record.retry_count }}</template>
            </a-tag>
          </template>
          <template v-else-if="column.key === 'detail'">
            <a-space :size="4" v-if="siteDetailSummary(record.detail).total > 0">
              <a-tag color="green" size="small">{{ siteDetailSummary(record.detail).success }} 成功</a-tag>
              <a-tag v-if="siteDetailSummary(record.detail).timeout > 0" color="orange" size="small">
                {{ siteDetailSummary(record.detail).timeout }} 超时
              </a-tag>
              <a-tag v-if="siteDetailSummary(record.detail).failed > 0" color="red" size="small">
                {{ siteDetailSummary(record.detail).failed }} 失败
              </a-tag>
              <a-popover trigger="click" placement="left">
                <template #content>
                  <div style="max-width: 420px; max-height: 400px; overflow-y: auto">
                    <div v-for="(d, i) in latestSiteDetail(record.detail)" :key="i" style="font-size: 12px; line-height: 1.8">
                      <a-tag :color="statusColor(d.status)" size="small">{{ d.site || '（流程）' }} · {{ d.status }}</a-tag>
                      <a-tooltip v-if="classifySiteDetail(d) === 'timeout'" :title="d.reason">
                        <span style="color: #d48806">站点超时</span>
                      </a-tooltip>
                      <span v-else style="color: #999">{{ truncateReason(d.reason) }}</span>
                    </div>
                    <div style="margin-top: 8px; border-top: 1px solid #eee; padding-top: 6px">
                      <a style="font-size: 12px" @click="$router.push('/publish/logs')">查看发布日志 →</a>
                    </div>
                  </div>
                </template>
                <a style="font-size: 11px; color: #1890ff">明细</a>
              </a-popover>
            </a-space>
            <span v-else style="color: #ccc; font-size: 11px">—</span>
          </template>
          <template v-else-if="column.key === 'updated_at'">
            {{ formatTime(record.updated_at) }}
          </template>
          <template v-else-if="column.key === 'actions'">
            <a-popconfirm
              v-if="['failed', 'pending_human', 'done', 'skipped'].includes(record.status)"
              title="重试？（幂等重走链——只补没做完的）"
              @confirm="retryRecord(record)"
            >
              <a-button type="link" size="small">重试</a-button>
            </a-popconfirm>
          </template>
        </template>
      </a-table>
    </div>

    <!-- 任务编辑一屏（⑧ 定案：下载器下拉→路径下拉→SiteTiles 点选） -->
    <a-modal
      v-model:open="taskModalOpen"
      :title="editingTask ? '编辑任务' : '新建任务'"
      width="720px"
      :confirm-loading="saving"
      @ok="saveTask"
    >
      <a-form layout="vertical" style="margin-top: 12px">
        <a-form-item label="任务名" required>
          <a-input v-model:value="form.name" placeholder="如：PT10/SSD 新簇自动发布" :maxlength="200" />
        </a-form-item>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="下载器" required>
              <a-select v-model:value="form.client_uid" placeholder="选择下载器" show-search option-filter-prop="label" @change="onClientChange">
                <a-select-option v-for="c in clientOptions" :key="c.id" :value="c.id" :label="c.name">{{ c.name }}</a-select-option>
              </a-select>
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="发布路径" required>
              <a-select v-model:value="form.save_path" placeholder="选择下载器下做种路径" show-search option-filter-prop="label" :disabled="!form.client_uid">
                <a-select-option v-for="p in pathOptions" :key="p" :value="p" :label="p"><code style="font-size: 11px">{{ p }}</code></a-select-option>
              </a-select>
            </a-form-item>
          </a-col>
        </a-row>
        <a-form-item label="目标站（点选点亮——多选并行发布）" required>
          <div style="margin-bottom: 4px">
            <a-button size="small" @click="toggleSelectAllSites">
              {{ selectedSites.length ? '取消全选' : '全选站点' }}
            </a-button>
          </div>
          <SiteTiles v-model="selectedSites" :sites="tileSites" multiple />
        </a-form-item>
        <!-- §59.728: 任务级推种分类/标签（该任务发布的种子推种时携带） -->
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="推种分类">
              <a-input v-model:value="form.push_category" placeholder="如：发布种（qB 分类/TR 合并标签）" :maxlength="100" allow-clear />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="推种标签（逗号分隔）">
              <a-input v-model:value="pushTagsText" placeholder="如：发布种,官方发布" allow-clear />
            </a-form-item>
          </a-col>
        </a-row>
        <a-form-item label="启用（开启时刻=水位线——开启前存量簇不触发）">
          <a-switch v-model:checked="form.enabled" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import { classifySiteDetail, latestSiteDetail, siteDetailSummary, truncateReason } from './AutoPublish.helpers'
import { autoPublishApi, parseJSONSites, type AutoPublishTask, type AutoPublishRecord } from '@/api/autoPublish'
import { executeApi, type PublishTarget } from '@/api/formConfig'
import { downloadersApi } from '@/api/downloaders'
import { formatTime } from '@/utils/format'
import SiteTiles from '@/views/publish/SiteTiles.vue'

// ---------- 任务视图 ----------
const view = ref<'tasks' | 'records'>('tasks')
const loading = ref(false)
const tasks = ref<AutoPublishTask[]>([])
const clientOptions = ref<Array<{ id: number; name: string }>>([])
const pathOptions = ref<string[]>([])
const targets = ref<PublishTarget[]>([])

async function fetchTasks() {
  loading.value = true
  try {
    const res = await autoPublishApi.listTasks()
    tasks.value = res.data?.data?.items ?? []
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  } finally {
    loading.value = false
  }
}

async function fetchBases() {
  try {
    // 下载器（轻量列表）
    const res = await downloadersApi.listLight(1, 200, undefined)
    clientOptions.value = (res.data?.data?.items ?? []).map((c: any) => ({ id: c.id, name: c.name }))
  } catch {
    clientOptions.value = []
  }
  try {
    // 目标站（已启用发布配置——SiteTiles 同源 §59.312）
    const res = await executeApi.targets()
    targets.value = res.data?.data ?? []
  } catch {
    targets.value = []
  }
}

const tileSites = computed(() =>
  targets.value.map((t) => ({ name: t.name, hasPreAudit: (t as any).has_pre_audit })),
)

function clientName(uid: number): string {
  const c = clientOptions.value.find((x) => x.id === uid)
  return c ? c.name : `#${uid}`
}

// 路径选项：该下载器的 distinct save_path（unique-paths 树——种子配置页先例）。
async function onClientChange(uid: number) {
  form.value.save_path = ''
  pathOptions.value = []
  if (!uid) return
  try {
    const { default: client } = await import('@/api/client')
    const res = await client.get('/publish/seeds/unique-paths')
    const tree = res.data?.data?.clients ?? []
    const entry = (tree as Array<{ client_id: number; paths: Array<{ save_path: string }> }>)
      .find((c) => c.client_id === uid)
    pathOptions.value = entry ? entry.paths.map((p) => p.save_path) : []
  } catch {
    pathOptions.value = []
  }
}

// ---------- 编辑弹窗 ----------
const taskModalOpen = ref(false)
const editingTask = ref<AutoPublishTask | null>(null)
const saving = ref(false)
const selectedSites = ref<string[]>([])
const form = ref({ name: '', client_uid: 0 as number, save_path: '', enabled: false, push_category: '' })
// §59.728: 推种标签（逗号文本——保存时拆数组）
const pushTagsText = ref('')

function openTaskModal(record?: AutoPublishTask) {
  editingTask.value = record || null
  if (record) {
    form.value = {
      name: record.name,
      client_uid: record.client_uid,
      save_path: record.save_path,
      enabled: record.enabled,
      push_category: record.push_category || '',
    }
    // §59.728: 标签回填（数组→逗号文本）
    const rt = record.push_tags
    pushTagsText.value = Array.isArray(rt) ? rt.join(',') : String(rt || '').replace(/^\[|\]$/g, '').replace(/"/g, '')
    selectedSites.value = parseJSONSites(record.target_sites)
    onClientChange(record.client_uid).then(() => { form.value.save_path = record.save_path })
  } else {
    form.value = { name: '', client_uid: 0, save_path: '', enabled: false, push_category: '' }
    pushTagsText.value = ''
    selectedSites.value = []
    pathOptions.value = []
  }
  taskModalOpen.value = true
}

// §59.728: 全选站点 toggle（逻辑同一种多站 PublishExecuteModal :146）
function toggleSelectAllSites() {
  if (selectedSites.value.length > 0) {
    selectedSites.value = []
  } else {
    selectedSites.value = tileSites.value.map(t => t.name)
  }
}

// §59.728: 逗号文本→标签数组（滤空）
function splitPushTags(text: string): string[] {
  return text.split(',').map(s => s.trim()).filter(Boolean)
}

async function saveTask() {
  if (!form.value.name.trim()) { message.warning('任务名必填'); return }
  if (!form.value.client_uid) { message.warning('请选择下载器'); return }
  if (!form.value.save_path) { message.warning('请选择发布路径'); return }
  if (selectedSites.value.length === 0) { message.warning('请点选目标站（至少一个）'); return }
  saving.value = true
  try {
    if (editingTask.value) {
      await autoPublishApi.updateTask(editingTask.value.id, {
        name: form.value.name.trim(),
        client_uid: form.value.client_uid,
        save_path: form.value.save_path,
        target_sites: selectedSites.value,
        enabled: form.value.enabled,
        push_category: form.value.push_category.trim(),
        push_tags: splitPushTags(pushTagsText.value),
      })
      message.success('任务已更新')
    } else {
      await autoPublishApi.createTask({
        name: form.value.name.trim(),
        client_uid: form.value.client_uid,
        save_path: form.value.save_path,
        target_sites: selectedSites.value,
        enabled: form.value.enabled,
        push_category: form.value.push_category.trim(),
        push_tags: splitPushTags(pushTagsText.value),
      })
      message.success('任务已创建')
    }
    taskModalOpen.value = false
    fetchTasks()
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  } finally {
    saving.value = false
  }
}

async function toggleTask(record: AutoPublishTask, enabled: boolean) {
  try {
    await autoPublishApi.updateTask(record.id, { enabled })
    message.success(enabled ? '已启用（水位线已刷新——开启前存量不触发）' : '已停止（在途簇跑完）')
    fetchTasks()
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
    fetchTasks()
  }
}

async function deleteTask(record: AutoPublishTask) {
  try {
    await autoPublishApi.deleteTask(record.id)
    message.success('已删除（历史记录保留）')
    fetchTasks()
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  }
}

// ---------- 记录视图 ----------
const recordLoading = ref(false)
const records = ref<AutoPublishRecord[]>([])
const recordStatusFilter = ref<string | undefined>(undefined)
const recordTaskFilter = ref<number | undefined>(undefined)
const recordPage = ref(1)
const recordPageSize = ref(50)
const recordTotal = ref(0)

async function fetchRecords() {
  recordLoading.value = true
  try {
    const res = await autoPublishApi.listRecords({
      status: recordStatusFilter.value || undefined,
      task_id: recordTaskFilter.value || undefined,
      page: recordPage.value,
      pageSize: recordPageSize.value,
    })
    records.value = res.data?.data?.items ?? []
    recordTotal.value = res.data?.data?.total ?? 0
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  } finally {
    recordLoading.value = false
  }
}

async function retryRecord(record: AutoPublishRecord) {
  try {
    await autoPublishApi.retryRecord(record.id)
    message.success('已重置——worker 复查轮将重新处理')
    fetchRecords()
  } catch (e: unknown) {
    message.error(e instanceof Error ? e.message : String(e))
  }
}

// ---------- 列定义 ----------
const taskColumns = [
  { title: '任务名', key: 'name', width: 150, ellipsis: true },
  { title: '下载器', key: 'client', width: 90 },
  { title: '路径', key: 'save_path', width: 150, ellipsis: { showTitle: true } },
  { title: '目标站', key: 'target_sites', width: 200 },
  { title: '统计', key: 'stats', width: 200 },
  { title: '启用', key: 'enabled', width: 60 },
  { title: '水位线', key: 'enabled_at', width: 150 },
  { title: '操作', key: 'actions', width: 110, fixed: 'right' as const },
]

const recordColumns = [
  { title: '任务', key: 'task', width: 110 },
  { title: '簇', key: 'name', width: 240, ellipsis: { showTitle: true } },
  { title: '状态', key: 'status', width: 110 },
  { title: '站级明细', key: 'detail', width: 100 },
  { title: '更新时间', key: 'updated_at', width: 160 },
  { title: '操作', key: 'actions', width: 70, fixed: 'right' as const },
]

function statusColor(status: string): string {
  const map: Record<string, string> = {
    done: 'green', publishing: 'processing', classified: 'cyan', fetching: 'geekblue',
    discovered: 'default', waiting_artifacts: 'orange', pending_human: 'purple',
    skipped: 'default', failed: 'red',
    pushed: 'green', existing: 'blue', pushed_existing: 'green',
    skipped_covered: 'default', skipped_exclusion: 'orange', skipped_banned_group: 'volcano',
    skipped_disabled: 'default', preflight_blocked: 'orange', banned_group: 'volcano',
    deferred_interval: 'blue', // §59.689 间隔顺延（站点配置·下轮再查）
  }
  return map[status] || 'default'
}

// §59.680 自动发布站级超时 UX 收敛：分类+摘要+截断三 helper。
// classifySiteDetail：reason 分类（timeout/auth/dup/error——超时类
// 关键词匹配 Go HTTP client 错误形态）。
function statusLabel(status: string): string {
  const map: Record<string, string> = {
    done: '已完成', publishing: '发布中', classified: '已分流', fetching: '获取中',
    discovered: '已登记', waiting_artifacts: '等待产物', pending_human: '待人工',
    skipped: '已跳过', failed: '失败',
  }
  return map[status] || status
}

onMounted(() => {
  fetchTasks()
  fetchBases()
  fetchRecords()
})
</script>
