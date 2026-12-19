<template>
  <div style="padding: 24px">
    <div>
      <!-- 批量发布（站中心，§59.133 ③ / §59.166 一站多种接线） ═══ -->
      <div class="batch-publish-pane">
        <div class="batch-toolbar">
          <a-select
            v-model:value="selectedClient"
            style="width: 170px"
            :loading="clientsLoading"
            placeholder="下载器（全部）"
            allow-clear
            @change="onClientChange"
          >
            <a-select-option v-for="c in clients" :key="c.client_id" :value="c.client_id">
              {{ c.name || `#${c.client_id}` }}（{{ c.paths.length }} 路径）
            </a-select-option>
          </a-select>
          <a-select
            v-model:value="selectedPath"
            style="width: 230px; margin-left: 10px"
            placeholder="保存路径（全部）"
            allow-clear
            :disabled="!selectedClient"
            @change="onBatchFilterChange"
          >
            <a-select-option v-for="p in pathOptions" :key="p.save_path" :value="p.save_path">
              {{ p.save_path }}（{{ p.count }}）
            </a-select-option>
          </a-select>
          <a-radio-group
            v-model:value="readyFilter"
            button-style="solid"
            size="small"
            style="margin-left: 10px"
            @change="onBatchFilterChange"
          >
            <a-radio-button value="all">全部</a-radio-button>
            <a-radio-button value="publishable" :disabled="!selectedTarget">可发布</a-radio-button>
            <a-radio-button value="published" :disabled="!selectedTarget">已发布</a-radio-button>
          </a-radio-group>
          <!-- §59.547: 手动刷新（重拉列表——用最新覆盖表/发布记录重算三态过滤与四色） -->
          <a-button
            size="small"
            style="margin-left: 10px"
            :loading="injectLoading"
            title="重拉列表（用最新覆盖数据重算）"
            @click="fetchInjectList"
          >
            <template #icon><ReloadOutlined /></template>
          </a-button>
          <a-input-search
            v-model:value="injectSearch"
            placeholder="搜索簇名称..."
            style="width: 230px; margin-left: 10px"
            allow-clear
            @search="onBatchFilterChange"
          />
          <a-tag v-if="injectTotal" color="blue" style="margin-left: 8px">共 {{ injectTotal }} 簇</a-tag>
          <span v-if="selectedInjectHashes.length" :style="{ marginLeft: '8px', color: selectedInjectHashes.length > 100 ? '#cf1322' : '#1677ff' }">
            已选 {{ selectedInjectHashes.length }} 簇<span v-if="selectedInjectHashes.length > 100">（超单批上限 100——请分批）</span>
          </span>
          <a-button style="margin-left: 10px" @click="pickerOpen = true">
            {{ selectedTarget ? `目标站：${selectedTarget} ▾` : '选择发布站' }}
          </a-button>
          <!-- §59.276: 页面级发布按钮——选站后筛可发布选种直接发布（保留站选择，
               省去重开弹窗；弹窗发布按钮保留双入口） -->
          <a-button
            type="primary"
            style="margin-left: 8px"
            :disabled="!selectedTarget || !selectedInjectHashes.length || selectedInjectHashes.length > 100 || pickerSiteBusy"
            :loading="batchSubmitting"
            @click="submitBatch(true)"
          >
            发布{{ selectedTarget ? `到 ${selectedTarget}` : '' }}（{{ selectedInjectHashes.length }} 簇）
          </a-button>
          <!-- §59.728: 推种分类/标签（本页发布携带——页面记忆） -->
          <PushTagConfig ref="pushTagCfg" storage-key="ptf_publish_push_tags_site_centric" :client-id="selectedClient" />
        </div>

        <a-alert
          type="info"
          show-icon
          style="margin-bottom: 12px"
          message="一站多种：勾选多个种子簇 → 选择发布站 → 串行发布（站点配置间隔）。已覆盖目标站的簇不阻塞——发布时自动跳过并记录日志；源站禁转簇已隐藏。"
        />

        <a-table
          :columns="injectColumns"
          :data-source="filteredInjectRows"
          :loading="injectLoading"
          :pagination="{
            current: injectPage,
            pageSize: injectPageSize,
            total: injectTotal,
            showSizeChanger: true,
            pageSizeOptions: ['50', '100'],
            showTotal: (t: number) => `共 ${t} 簇`,
          }"
          row-key="hash"
          size="small"
          :scroll="{ x: 1100 }"
          :row-selection="{
            selectedRowKeys: selectedInjectHashes,
            onChange: onSelectionChange,
            // §59.274: 未审核行禁选（观察期同列）——审核门前置到选种层，
            // 已审核才可进批次（用户定案：选不上优于发布时报错）
            getCheckboxProps: (record: SeedListItem) => ({
              // §59.274: 未审核行禁选（观察期同列）——审核门前置到选种层，
              // 已审核才可进批次（用户定案：选不上优于发布时报错）
              // §59.613: 分集行禁选（入口段硬门 α——系统级禁发分集·选不上
              // 自然发不出·发布链 v2 终审兜底 API 直调）
              disabled: !isValidHash(record.hash) || !record.reviewed || !!record.episode_blocked,
            }),
          }"
          @change="onInjectTableChange"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'name'">
              <div class="cluster-name">
                {{ record.name }}
                <a-tag v-if="!isValidHash(record.hash)" color="default" style="margin-left: 4px">观察期</a-tag>
                <a-tag v-if="!record.reviewed" color="red" style="margin-left: 4px">未审核</a-tag>
                <!-- §59.613: 分集行红标（悬停判定依据·与发布链 v2 同源文案） -->
                <a-tooltip v-if="record.episode_blocked" :title="record.episode_block_reason">
                  <a-tag color="volcano" style="margin-left: 4px">分集</a-tag>
                </a-tooltip>
              </div>
              <div v-if="record.title && record.title !== record.name" class="cluster-title">{{ record.title }}</div>
            </template>
            <template v-if="column.key === 'category'">
              <a-tag v-if="record.category" :color="categoryTagColor(record.category)" style="margin: 0">
                {{ CATEGORY_LABELS[record.category] || record.category }}
              </a-tag>
              <span v-else style="color: #999; font-size: 12px">—</span>
            </template>
            <template v-if="column.key === 'size'">
              {{ formatBytes(record.size) }}
            </template>
            <template v-if="column.key === 'sites'">
              <!-- §59.521: 已有站点=做种面（tracker 归属）——前 7 tag + +N 悬浮卡片（Popover）全量网格 -->
              <!-- §59.547 四色 tag（选站上下文·site_tags 在场时）：
                   选中站（第一位）：绿=我们发的 / 蓝=别人发的
                   非选中站：绿=我们发的 / 黑=有副本 / 黄=站上有+无副本（辅种机会） -->
              <template v-if="record.site_tags?.length">
                <a-tag
                  v-for="st in record.site_tags.slice(0, 7)"
                  :key="st.name"
                  :color="siteTagColor(st, selectedTarget || '')"
                  style="margin: 1px"
                >
                  {{ st.name }}
                </a-tag>
                <a-popover v-if="record.site_tags.length > 7" trigger="click" placement="left">
                  <template #content>
                    <div style="max-width: 360px">
                      <div style="margin-bottom: 6px; color: #999; font-size: 12px">共 {{ record.site_tags.length }} 站（绿=我们发 黑=做种 黄=辅种机会 蓝=选中站别人发）</div>
                      <a-tag
                        v-for="st in record.site_tags"
                        :key="st.name"
                        :color="siteTagColor(st, selectedTarget || '')"
                        style="margin: 2px"
                      >
                        {{ st.name }}
                      </a-tag>
                    </div>
                  </template>
                  <a-tag color="blue" style="margin: 1px; cursor: pointer">+{{ record.site_tags.length - 7 }}</a-tag>
                </a-popover>
              </template>
              <template v-else-if="record.sites?.length">
                <a-tag v-for="st in record.sites.slice(0, 7)" :key="st" style="margin: 1px">{{ st }}</a-tag>
                <a-popover v-if="record.sites.length > 7" trigger="click" placement="left">
                  <template #content>
                    <div style="max-width: 360px">
                      <div style="margin-bottom: 6px; color: #999; font-size: 12px">共 {{ record.sites.length }} 站做种</div>
                      <a-tag v-for="st in record.sites" :key="st" style="margin: 2px">{{ st }}</a-tag>
                    </div>
                  </template>
                  <a-tag color="blue" style="margin: 1px; cursor: pointer">+{{ record.sites.length - 7 }}</a-tag>
                </a-popover>
              </template>
              <span v-else style="color: #999; font-size: 12px">—</span>
            </template>
            <template v-if="column.key === 'status'">
              <a-tag :color="statusColor(record.status)" style="margin: 0">{{ statusLabel(record.status) }}</a-tag>
            </template>
            <template v-if="column.key === 'actions'">
              <a-button size="small" @click="previewSeed(record)">预览种子</a-button>
            </template>
          </template>
        </a-table>

        <!-- §59.166 选站弹窗（平铺单选 + 右下发布——一种多站 Modal 同构）-->
        <a-modal
          v-model:open="pickerOpen"
          :title="batchTask ? (batchTask.finished ? '批量发布完成' : '批量发布中') : '选择发布站'"
          width="620px"
          :footer="null"
          :mask-closable="!batchTask || batchTask.finished"
        >
          <!-- 态 1：选站（batchTask 空）-->
          <template v-if="!batchTask">
            <SiteTiles v-model="pickerValue" :sites="tileSites" />
            <div style="margin-top: 20px; text-align: right">
              <a-button style="margin-right: 10px" @click="pickerOpen = false">关闭</a-button>
              <a-button
                type="primary"
                :disabled="!pickerValue || !selectedInjectHashes.length || selectedInjectHashes.length > 100 || pickerSiteBusy"
                :loading="batchSubmitting"
                @click="submitBatch"
              >
                发布到 {{ pickerValue || '目标站' }}（{{ selectedInjectHashes.length }} 种）
              </a-button>
            </div>
            <p style="margin-top: 8px; color: #999; font-size: 12px">
              点选站点即时生效；已覆盖目标站的簇不阻塞——发布时自动跳过并记录日志。
            </p>
          </template>
          <!-- 态 2：进度（公共组件——与一种多站共用）-->
          <PublishProgressPanel
            v-else-if="!batchTask.finished"
            :progress="{ done: batchTask.done, total: batchTask.total, currentTitle: batchTask.current_title }"
            :results="batchTask.results"
            :stop-requested="batchTask.stop_requested ?? false"
            row-mode="seed"
            @stop="stopBatchPublish"
          />
          <!-- 态 3：完成汇总 -->
          <PublishProgressPanel
            v-else
            :results="batchTask.results"
            row-mode="seed"
            @done="batchTask = null"
          />
        </a-modal>

        <CrossSeedPanel
          v-model:open="previewPanelOpen"
          :preset-torrent="previewPreset"
          :initial-preview="previewDirect"
          @success="fetchInjectList"
        />

        <!-- §59.469 附六: MDP——音乐种详情抽屉（入口 probeMusicSeed 分流） -->
        <MusicDetailPanel v-model:open="mdpOpen" :detail="mdpDetail" :preset="mdpPreset" />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import client from '@/api/client'
import { executeApi, type SiteBatchTask } from '@/api/formConfig'
import type { SiteTagRow } from '@/api/publish'
import { ReloadOutlined } from '@ant-design/icons-vue'
import SiteTiles from './SiteTiles.vue'
import PublishProgressPanel from './PublishProgressPanel.vue'
import PushTagConfig from './PushTagConfig.vue'
import CrossSeedPanel from './CrossSeedPanel.vue'
import MusicDetailPanel from './MusicDetailPanel.vue'
import { message } from 'ant-design-vue'
import { seedConfigApi, type SeedDetail, type SeedListItem } from '@/api/publish'
import { CATEGORY_LABELS } from '@/generated/dict'
import { categoryTagColor } from '@/utils/categoryDisplay'
import { formatBytes } from '@/utils/format'


// ==================== Tab 1: 批量发布（§59.133 ③ 站中心 / §59.166 一站多种） ====================

const targetSites = ref<Array<{ name: string; has_pre_audit: boolean }>>([])
const selectedTarget = ref<string | undefined>(undefined)

// §59.547: sites 列四色 tag 着色（选站上下文）
//   选中站：绿=我们发的（ours·永久） / 蓝=别人发的
//   非选中站：绿=我们发的 / 默认（白底黑字·黑字）=有副本（做种/已辅种） /
//   黄(gold)=站上有+无副本（辅种机会）
// v0.0.1547 用户观感修正：黑=黑字（antd 默认样式白底黑字）非黑底标签
function siteTagColor(st: SiteTagRow, target: string): string {
  if (target && st.name === target) {
    return st.ours ? 'green' : 'blue'
  }
  if (st.ours) return 'green'
  // §59.547 回归审核：看似与默认返回等价实为必要顺序拦截——
  // seeded+covered 组合（已辅种且覆盖表有记录）必须显示黑（已辅种）
  // 而非 fallthrough 到 gold（黄=辅种机会·语义错误）。勿当死代码清理。
  if (st.seeded) return ''
  if (st.covered) return 'gold'
  return ''
}
const clients = ref<Array<{ client_id: number; name: string; paths: Array<{ save_path: string; count: number }> }>>([])
const clientsLoading = ref(false)
const selectedClient = ref<number | undefined>(undefined)
const selectedPath = ref<string | undefined>(undefined)
const readyFilter = ref<'all' | 'publishable' | 'published'>('all') // §59.166 三态（未选站默认全部）
const injectSearch = ref('')
const injectRows = ref<SeedListItem[]>([])
const injectTotal = ref(0)
const injectLoading = ref(false)
const injectPage = ref(1)
const injectPageSize = ref(50)
const selectedInjectHashes = ref<string[]>([])

const pathOptions = computed(() => {
  const c = clients.value.find(x => x.client_id === selectedClient.value)
  return c ? c.paths : []
})

// 簇 hash 有效性（观察期造键 `${client}|${name}` 非真 infohash——不可执行发布）
function isValidHash(h: string | undefined): boolean {
  return !!h && h.length === 40 && !h.includes('|')
}

async function fetchClients() {
  clientsLoading.value = true
  try {
    const resp = await seedConfigApi.uniquePaths()
    clients.value = resp.data?.data?.clients || []
  } catch { /* ignore */ } finally {
    clientsLoading.value = false
  }
}

function onClientChange() {
  selectedPath.value = undefined
  injectPage.value = 1
  fetchInjectList()
}

function onBatchFilterChange() {
  injectPage.value = 1
  fetchInjectList()
}

// §59.166 预览种子（CrossSeedPanel——一种多站同款；pending 簇经此返回编辑）
const previewPanelOpen = ref(false)
const previewPreset = ref<{ info_hash: string; name: string; size: number; save_path: string; client_id: number; source_site?: string } | null>(null)
const previewDirect = ref(false)

// §59.469 附六: MDP 入口分流——音乐种开 MDP·其余走转种抽屉现状链
const mdpOpen = ref(false)
const mdpDetail = ref<SeedDetail | null>(null)
const mdpPreset = ref<{ info_hash: string; name: string; size: number; client_id: number } | null>(null)

async function previewSeed(record: SeedListItem) {
  // 探测先行（方案 a）：getSeed 成功且 music 在场→MDP 纯渲染；
  // 失败/不在场→转种抽屉（零破坏——影视行为不变）
  const d = await seedConfigApi.probeMusicSeed(record.hash, record.client_id)
  if (d) {
    mdpDetail.value = d
    mdpPreset.value = {
      info_hash: record.hash,
      name: record.name,
      size: record.size,
      client_id: record.client_id,
    }
    mdpOpen.value = true
    return
  }
  previewPreset.value = {
    info_hash: record.hash,
    name: record.name,
    size: record.size,
    save_path: record.save_path,
    // §59.170 BUG-1: client_id 原样传字符串（"PT0"）——原 Number() NaN→0→'' 致截图 400
    client_id: record.client_id,
    source_site: record.site_name,
  }
  // §59.170 F2: 直开预览（含自动保存）仅 reviewed 行——非 reviewed 开编辑模式
  // （§59.166 自述"pending 簇经此返回编辑"本意；无门禁时空表单自动 PUT 会
  // 连坐簇 reviewed——46 行实锤）
  previewDirect.value = !!record.reviewed
  previewPanelOpen.value = true
}

// §59.166 选站弹窗状态（pickerValue 即时同步 selectedTarget——工具栏按钮显示）
const pickerOpen = ref(false)
// §59.535 刀5: picker 打开时刷新单选簇已有站判据（选择集可能变化）
watch(pickerOpen, (v) => {
  if (v) fetchPickerCovered()
})
const pickerValue = ref('')
// §59.728: 推种分类/标签配置 ref（页面级）
const pushTagCfg = ref<InstanceType<typeof PushTagConfig> | null>(null)
watch(pickerValue, (v) => { selectedTarget.value = v || undefined })

const pickerSiteBusy = computed(() => {
  const t = batchTask.value
  return t !== null && !t.finished && t.target_site === pickerValue.value
})

// §59.535 刀5: 单选簇时该簇已有站（三面并集）置灰+「已有」标记；多选簇
// 不过滤（用户定案——N 对 N 在 UI 层无解·执行层逐对跳过兜底）。
const pickerCovered = ref<string[]>([])
async function fetchPickerCovered() {
  if (selectedInjectHashes.value.length !== 1) {
    pickerCovered.value = []
    return
  }
  try {
    const res = await client.get('/publish/seeds/covered-sites', { params: { hash: selectedInjectHashes.value[0] } })
    pickerCovered.value = res.data?.data?.sites || []
  } catch {
    pickerCovered.value = []
  }
}
const tileSites = computed(() => {
  const covered = new Set(pickerCovered.value)
  return targetSites.value.map(t => ({ name: t.name, hasPreAudit: t.has_pre_audit, covered: covered.has(t.name) }))
})

function onSelectionChange(keys: (string | number)[]) {
  selectedInjectHashes.value = keys.map(String)
}

// ═══ §59.166 一站多种：批量任务（提交+轮询+断线恢复）═══
const batchTask = ref<SiteBatchTask | null>(null)
// §59.513: 批量发布 graceful 停止——置位后轮询自然带回终态（停止请求
// 已接受→当前颗完成后 finished）；幂等（重复点/loading 态由面板驱动）
async function stopBatchPublish() {
  const t = batchTask.value
  if (!t || t.finished) return
  try {
    await executeApi.siteBatchCancel(t.target_site)
    message.info('停止请求已接受——当前种子完成后终止')
  } catch (e) {
    message.error(String(e))
  }
}
const batchSubmitting = ref(false)
let pollTimer: ReturnType<typeof setTimeout> | undefined

// §59.166 数据状态列（一种多站同款）
const STATUS_META: Record<string, { label: string; color: string }> = {
  forbidden: { label: '禁转', color: 'red' },
  system_forbidden: { label: '系统禁转', color: 'red' },
  unsupported: { label: '不支持', color: 'volcano' }, // §59.578: ①不认识∪②获取终态失败
  reviewed: { label: '已审核', color: 'green' },
  pending: { label: '待审核', color: 'blue' },
  incomplete: { label: '配置不完整', color: 'orange' },
  group_banned: { label: '黑名单组', color: 'volcano' }, // §59.692: 全局劣质黑名单组
  unfetched: { label: '未获取', color: 'default' },
}
function statusLabel(st: string): string {
  return STATUS_META[st]?.label || st
}

function statusColor(st: string): string {
  return STATUS_META[st]?.color || 'default'
}

async function submitBatch(keepTarget = false) {
  if (!selectedTarget.value || !selectedInjectHashes.value.length) return
  const valid = selectedInjectHashes.value.filter(isValidHash)
  if (!valid.length) {
    message.warning('所选簇均无有效 infoHash（观察期簇需先完善数据）')
    return
  }
  if (valid.length < selectedInjectHashes.value.length) {
    message.info(`已剔除 ${selectedInjectHashes.value.length - valid.length} 个无有效 hash 的簇`)
  }
  batchSubmitting.value = true
  try {
    // §59.728: 推种分类/标签（页面级配置携带）
    const pc = pushTagCfg.value?.getPayload()
    const res = await executeApi.executeSiteBatch(valid, selectedTarget.value, pc?.pushCategory || '', pc?.pushTags || [])
    const tid = res.data?.data?.task_id
    if (tid) {
      batchTask.value = { task_id: tid, target_site: selectedTarget.value, total: res.data?.data?.total || selectedInjectHashes.value.length, done: 0, results: [], finished: false, started_at: new Date().toISOString() }
      selectedInjectHashes.value = []
      // §59.166 弹窗进度态：发布后弹窗不关（进度→汇总→[完成]手动关闭）
      // §59.276: keepTarget（页面级发布按钮）保留站选择——连续批次免重选站；
      // 弹窗发布维持原清站行为
      if (!keepTarget) {
        selectedTarget.value = undefined
        pickerValue.value = ''
      } else {
        pickerOpen.value = true // 进度态复用弹窗展示
      }
      schedulePoll(tid)
    }
  } catch (err) {
    // §59.166 回归审核补：40901 人话提示（同站互斥——可能来自其它标签页提交）
    const e2 = err as { response?: { status?: number; data?: { message?: string } }; message?: string }
    const status = e2?.response?.status
    if (status === 409) {
      message.warning('该站已有批量任务运行中，请等待完成')
    } else {
      // §59.166 实战回归：非 409 静默吞错=「点击发布没反应」——必须人话报错
      const detail = e2?.response?.data?.message || e2?.message || '请求失败'
      message.error('发布失败: ' + detail)
    }
  } finally {
    batchSubmitting.value = false
  }
}

function schedulePoll(taskId: string) {
  if (pollTimer) clearTimeout(pollTimer)
  pollTimer = setTimeout(async () => {
    try {
      const res = await executeApi.siteBatchProgress(taskId)
      const t = res.data?.data
      if (t) batchTask.value = t
      if (t && !t.finished) schedulePoll(taskId)
    } catch (err) {
      // 404=任务过期（30 分钟 TTL）→ 终止轮询并标记完成；其他错误（网络抖动）继续
      const status = (err as { response?: { status?: number } })?.response?.status
      if (status === 404) {
        if (batchTask.value) batchTask.value = { ...batchTask.value, finished: true, error: '任务进度已过期（结果见发布日志）' }
      } else {
        schedulePoll(taskId)
      }
    }
  }, 2000)
}

// 挂载恢复：全部活跃任务无锚查询（选站不持久化——刷新后站名已丢，§59.166 回归审核修正）
async function resumeActiveBatch() {
  try {
    const res = await executeApi.siteBatchActiveAll()
    const list = res.data?.data as SiteBatchTask[] | SiteBatchTask | null | undefined
    const t = Array.isArray(list) ? list[0] : list
    if (t && !t.finished) {
      batchTask.value = t
      pickerOpen.value = true // 断线恢复：自动开弹窗（进度态在眼前）
      schedulePoll(t.task_id)
    }
  } catch { /* 无任务 */ }
}

onUnmounted(() => {
  if (pollTimer) clearTimeout(pollTimer)
  // §59.612（审计 28 刀1）: 注入搜索防抖补清（原漏清——审计 28 V-02）
  if (injectSearchTimer) clearTimeout(injectSearchTimer)
})

const injectColumns = [
  { title: '簇名称', dataIndex: 'name', key: 'name', ellipsis: true, sorter: (a: SeedListItem, b: SeedListItem) => a.name.localeCompare(b.name) },
  { title: '类型', key: 'category', width: 80, sorter: (a: SeedListItem, b: SeedListItem) => (a.category || '').localeCompare(b.category || '') },
  { title: '大小', key: 'size', width: 90, sorter: (a: SeedListItem, b: SeedListItem) => a.size - b.size },
  { title: '副本', key: 'copies', width: 90, align: 'center' as const, sorter: (a: SeedListItem, b: SeedListItem) => (a.copy_count ?? 1) - (b.copy_count ?? 1) },
  { title: '已有站点', key: 'sites', width: 300, sorter: (a: SeedListItem, b: SeedListItem) => (a.sites?.length ?? 0) - (b.sites?.length ?? 0) },
  { title: '数据状态', key: 'status', width: 90, align: 'center' as const },
  { title: '操作', key: 'actions', width: 100 },
]


// 行集直通（已存在预判在行级 exist 列与勾选禁用表达——§59.166 重构）
const filteredInjectRows = computed(() => injectRows.value)

async function fetchTargetSites() {
  // §59.166: form-config targets（已启用发布配置——与 execute-site-batch 后端校验同口径）
  try {
    const resp = await executeApi.targets()
    targetSites.value = (resp.data?.data || []) as Array<{ name: string; has_pre_audit: boolean }>
  } catch { /* ignore */ }
}

async function fetchInjectList() {
  injectLoading.value = true
  try {
    const resp = await seedConfigApi.listSeeds({
      client_id: selectedClient.value ?? undefined,
      save_path: selectedPath.value || '',
      // §59.166 三态：publishable/published 走 target_site+publish_state（后端
      // publishable 自含 reviewed）；all 不带
      publish_state: (readyFilter.value === 'publishable' || readyFilter.value === 'published') ? readyFilter.value : '',
      target_site: readyFilter.value === 'all' ? '' : (selectedTarget.value || ''),
      // §59.143: 发布页隐藏源站禁转簇
      exclude_forbidden: 'true',
      search: injectSearch.value,
      page: injectPage.value,
      page_size: injectPageSize.value,
    })
    injectRows.value = ((resp.data?.data?.items || []) as SeedListItem[]).map((it) => ({
      ...it,
      hash: it.hash || `${it.client_id}|${it.name}`,
    }))
    injectTotal.value = resp.data?.data?.total || 0
    // 跨页保留勾选（批量发布跨页累积）；目标站变化时已存在语义变，onInjectFilterChange 显式清
  } catch {
    message.error('加载 ready 簇失败')
    injectRows.value = []
    injectTotal.value = 0
  } finally {
    injectLoading.value = false
    persistFilters()
  }
}

function onInjectFilterChange() {
  injectPage.value = 1
  // 筛选变化清勾选（目标站变化→已存在语义变；搜索变化→行集变）
  selectedInjectHashes.value = []
  fetchInjectList()
}

function onInjectTableChange(pag: { current?: number; pageSize?: number }) {
  if (pag.current) injectPage.value = pag.current
  if (pag.pageSize) injectPageSize.value = pag.pageSize
  fetchInjectList()
}


let injectSearchTimer: ReturnType<typeof setTimeout> | undefined
watch(injectSearch, () => {
  if (injectSearchTimer) clearTimeout(injectSearchTimer)
  injectSearchTimer = setTimeout(() => onInjectFilterChange(), 400)
})

// §59.276: 批量完成自动刷新列表——已发种即时出清"可发布"（此前须手动
// 切"已发布"再切回"可发布"刷新——三步舞根因）
watch(() => batchTask.value?.finished, (fin) => {
  if (fin) fetchInjectList()
})

// 换目标站联动（§59.166 用户定案）：选站→切"可发布"；清站→回"全部"
// （发布消费清站后筛选自动复位——可发布/已发布在未选站时无意义）
watch(selectedTarget, (v) => {
  if (v) readyFilter.value = 'publishable'
  else if (readyFilter.value !== 'all') readyFilter.value = 'all'
  // §59.591: 选站/换站/清站→数据联动——查询参数变（target_site/publish_
  // state 依赖 selectedTarget/readyFilter）·程序化切 tab 不触发 radio
  // @change（Ant Design Vue change=用户交互事件）——须显式重拉。页码归
  // 1+勾选清空（onInjectFilterChange 同款定案：目标站变化→已存在语义变
  // →旧勾选挂错站）。用户实证：选瓷器后列表内容停留旧数据·须手动刷新
  // 或切 tab 二次触发（§59.276 三步舞同族·batchTask 场景修过漏本场景）。
  injectPage.value = 1
  selectedInjectHashes.value = []
  fetchInjectList()
  if (!batchTask.value || batchTask.value.finished) resumeActiveBatch()
})

// §59.166 记忆：下载器/路径/ready/搜索/页大小（一种多站同款机制，独立 key）
const FILTERS_KEY = 'publish_data_filters'
function persistFilters() {
  try {
    localStorage.setItem(FILTERS_KEY, JSON.stringify({
      client: selectedClient.value ?? undefined,
      path: selectedPath.value || undefined,
      // ready 不持久化（§59.166：站视角三态离站无意义——恢复恒 all）
      search: injectSearch.value || undefined,
      page_size: injectPageSize.value,
    }))
  } catch { /* silent */ }
}
function restoreFilters() {
  try {
    const raw = localStorage.getItem(FILTERS_KEY)
    if (!raw) return
    const f = JSON.parse(raw) as { client?: number; path?: string; ready?: 'all' | 'publishable' | 'published'; search?: string; page_size?: number }
    if (f.client) selectedClient.value = Number(f.client) || undefined
    if (f.path) selectedPath.value = f.path
    // §59.166 回归审核：站不持久化——publishable/published 恢复后无站=禁用 radio
    // 矛盾选中态（定案④从恢复路径复现）——非 all 一律回退
    if (f.ready && f.ready === 'all') readyFilter.value = 'all'
    if (f.search) injectSearch.value = f.search
    if (f.page_size) injectPageSize.value = f.page_size
  } catch { /* silent */ }
}

onMounted(() => {
  restoreFilters()
  fetchClients()
  fetchTargetSites()
  fetchInjectList()
  resumeActiveBatch()
})
</script>

<style scoped>
.batch-panel {
  margin-top: 16px;
  padding: 12px;
  border: 1px solid #e8e8e8;
  border-radius: 8px;
  background: #fafafa;
}
.batch-current {
  margin: 8px 0 0;
  color: #555;
}
.inject-toolbar {
  display: flex;
  align-items: center;
  margin-bottom: 12px;
  flex-wrap: wrap;
  gap: 4px;
}
:deep(.row-incomplete) {
  background-color: #fff2f0;
}
:deep(.row-incomplete:hover) {
  background-color: #ffe7e4;
}
.cell-missing {
  color: #cf1322;
  font-weight: 500;
}
.cluster-name {
  font-size: 13px;
  word-break: break-all;
}
.cluster-title {
  font-size: 12px;
  color: #999;
  margin-top: 2px;
}
</style>
