<template>
  <div style="padding: 24px">
    <!-- Toolbar -->
    <div class="toolbar">
      <div class="toolbar-left">
        <!-- §59.240: 下载器/路径下拉直选（PublishData 同款——弹窗筛选交互升级） -->
        <a-select
          v-model:value="filterClient"
          style="width: 150px"
          placeholder="下载器（全部）"
          allow-clear
          @change="onClientPicked"
        >
          <a-select-option v-for="c in clientSelectOptions" :key="c.value" :value="c.value">
            {{ c.label }}
          </a-select-option>
        </a-select>
        <a-select
          v-model:value="filterPath"
          style="width: 240px; margin-left: 10px"
          placeholder="保存路径（全部）"
          allow-clear
          :disabled="!filterClient"
          @change="onFilterChange"
        >
          <a-select-option v-for="p in pathSelectOptions" :key="p.value" :value="p.value">
            {{ p.label }}
          </a-select-option>
        </a-select>
        <a-input-search
          v-model:value="searchText"
          placeholder="搜索标题/种子名..."
          style="width: 260px"
          allow-clear
          @search="onFilterChange"
        />
        <a-radio-group v-model:value="statusFilter" button-style="solid" size="small" @change="onFilterChange">
          <a-radio-button value="all">全部</a-radio-button>
          <a-radio-button value="reviewed">已审核</a-radio-button>
          <a-radio-button value="pending">待审核</a-radio-button>
          <a-radio-button value="incomplete">不完整</a-radio-button>
          <a-radio-button value="group_banned">黑名单组</a-radio-button>
          <a-radio-button value="forbidden">禁转</a-radio-button>
          <a-radio-button value="unfetched">未获取</a-radio-button>
          <a-radio-button value="unsupported">不支持</a-radio-button>
          <a-radio-button value="observing">观察期</a-radio-button>
        </a-radio-group>

        <!-- 已激活的筛选 tag -->
        <a-tag v-if="hasActiveFilters" closable color="blue" @close.prevent="clearFilters">
          {{ activeFilterText }}
        </a-tag>

        <a-tag v-if="total > 0">{{ total }} 条</a-tag>
      </div>
      <div class="toolbar-right">
        <a-button :loading="loading" @click="fetchList">
          <ReloadOutlined /> 刷新
        </a-button>
        <a-button
          v-if="statusFilter === 'pending'"
          type="primary"
          :loading="batchReviewing"
          :disabled="selectedHashes.length === 0"
          style="margin-right: 8px"
          @click="batchReviewSelected"
        >
          <CheckOutlined /> 批量审核{{ selectedHashes.length > 0 ? `（${selectedHashes.length}）` : '' }}
        </a-button>
        <a-popconfirm
          :title="statusFilter === 'observing' ? `确定清理 ${selectedHashes.length} 个观察期资源？（快照+元数据，发布记录保留）` : statusFilter === 'unsupported' ? `确定重置当前视图 ${tableData.length} 个不支持种子？（清除获取失败烙印——弹窗重现可重取）` : `确定清除 ${selectedHashes.length} 个种子的已获取数据？`"
          :ok-text="statusFilter === 'observing' ? '清理' : statusFilter === 'unsupported' ? '重置' : '清除'"
          cancel-text="取消"
          @confirm="(statusFilter === 'observing' ? batchPurgeObserving : statusFilter === 'unsupported' ? batchClearUnsupported : batchClear)()"
        >
          <a-button danger :loading="batchClearing" :disabled="statusFilter === 'unsupported' ? tableData.length === 0 : selectedHashes.length === 0">
            <ClearOutlined /> {{ statusFilter === 'observing' ? '批量清理' : statusFilter === 'unsupported' ? '批量重置不支持' : '批量清除' }}{{ statusFilter === 'unsupported' ? `（${tableData.length}）` : selectedHashes.length > 0 ? `（${selectedHashes.length}）` : '' }}
          </a-button>
        </a-popconfirm>
        <a-button
          v-if="filterClient && filterPath"
          type="primary"
          :loading="batchFetchActive"
          @click="showBatchFetch = true"
        >
          <PlusOutlined /> 获取未配置
        </a-button>
        <!-- §59.479 C: 问题视图批量重获——当前筛选行集带入弹窗强刷重取
             （常规批量获取会被簇跳过 no-op；单行重获的批量形态）
             §59.578: value 迁移 issues→unsupported（问题视图=不支持视图——
             force 重取烙印颗·与行内 force 通道一致） -->
        <a-button
          v-if="filterClient && filterPath && statusFilter === 'unsupported' && tableData.length > 0"
          :loading="batchFetchActive"
          @click="openBatchRefetch"
        >
          <ReloadOutlined /> 批量重获（{{ tableData.length }}）
        </a-button>
        <!-- §59.514 附八 P2: 主标题重建（原「全库重建重组标题」——任务化+进度+graceful 停止——
             逻辑升级后存量刷列的标准运维通道·全库语义=宁可多花时间修正
             错误标题也不能让错误发布到站点·用户定案文案明示范围） -->
        <a-tooltip title="对全库（所有下载器/路径）已获取种子按当前版本规则重建重组标题——涉及重组逻辑的版本升级后建议点一次">
          <a-button :loading="recomputeActive" @click="startRecompute">
            <SyncOutlined /> 主标题重建{{ recomputeProgressText }}
          </a-button>
        </a-tooltip>
        <!-- §59.746: 副标题清洗——清理形态/词扩充后原地清洗存量获取数据（新数据落库前已自动清洗） -->
        <a-tooltip title="按当前生效的副标题过滤规则原地清洗已获取的副标题（组名水印/自定义词）——过滤词新版本扩充或自行添加后点一次即可清洗存量">
          <a-button style="margin-left: 8px" :loading="subtitleBackfillActive" @click="startSubtitleBackfill">
            <ClearOutlined /> 副标题清洗{{ subtitleBackfillProgressText }}
          </a-button>
        </a-tooltip>
        <!-- §59.516 v0.0.1461: 简介引用清洗——版本过滤词扩充后原地清洗存量获取数据 -->
        <a-tooltip title="按当前生效的声明过滤规则原地清洗已获取的简介与声明引用块——过滤词新版本扩充后点一次即可清洗存量">
          <a-button style="margin-left: 8px" :loading="declBackfillActive" @click="startDeclBackfill">
            <ClearOutlined /> 简介引用清洗{{ declBackfillProgressText }}
          </a-button>
        </a-tooltip>
        <!-- §59.539: 禁转标记复检——标记跟随（消失→放行/还在→滚动续期） -->
        <a-button style="margin-left: 8px" :loading="ntrRunning" @click="runNoTransferRecheck">
          <SafetyCertificateOutlined /> 禁转复检
        </a-button>
        <a-popover v-model:open="ntrCfgOpen" trigger="click" title="禁转复检定时配置">
          <template #content>
            <a-space direction="vertical" style="width: 260px">
              <a-space>
                <a-switch v-model:checked="ntrCfg.enabled" checked-children="开" un-checked-children="关" />
                <span>定时复检</span>
              </a-space>
              <a-input v-model:value="ntrCfg.schedule" placeholder="0 5 * * *（每天 05:00）" :disabled="!ntrCfg.enabled" />
              <a-button type="primary" size="small" :loading="ntrSaving" @click="saveNtrConfig">保存</a-button>
            </a-space>
          </template>
          <a-button style="margin-left: 4px">
            <template #icon><SettingOutlined /></template>
          </a-button>
        </a-popover>
        <!-- §59.542 追记十四：颗数≠行数时「行 N」红色粗体（字号不变）——
             簇内多副本=该资源跨站存在的视觉信号（禁转发报警线索）。 -->
        <a-tag v-if="ntrStatus.last_run" style="margin-left: 4px">
          <template v-for="(p, i) in ntrStatsParts" :key="i">
            <span v-if="p.hot" style="color: #e02020; font-weight: 700">{{ p.text }}</span>
            <span v-else>{{ p.text }}</span>
          </template>
        </a-tag>
      </div>
    </div>

    <!-- Table -->
    <a-table
      :columns="columns"
      :data-source="tableData"
      :loading="loading"
      :pagination="{
        current: currentPage,
        pageSize: pageSize,
        total: total,
        showSizeChanger: true,
        pageSizeOptions: ['20', '50', '100'],
        showTotal: (total: number) => `共 ${total} 条`,
        size: 'small',
      }"
      row-key="hash"
      size="small"
      :scroll="{ x: 1400 }"
      :sticky="{ offsetHeader: 48 }"
      :row-class-name="(record: SeedListItem) => statusRowClass(record.status)"
      :row-selection="{
        selectedRowKeys: selectedHashes,
        onChange: onSelectChange,
        getCheckboxProps: (record: SeedListItem) => ({ disabled: record.status === 'unfetched' || record.status === 'unsupported' }), // §59.578: 未获取族无数据行不可选（发布选择器意图——unsupported 的「清除烙印」通道走刀2 的 unsupported 视图批量清除按钮·不经 checkbox）
      }"
      @change="onTableChange"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'title'">
          <div class="title-cell">
            <div class="title-main" :class="{ 'text-missing': !record.title }">
              {{ record.title || record.name || '(未获取)' }}
            </div>
            <div v-if="record.subtitle" class="title-sub">{{ record.subtitle }}</div>
          </div>
        </template>

        <template v-else-if="column.key === 'client'">
          <div class="client-cell">
            <div>{{ uidName(record.client_id) }}</div>
            <div class="client-path" :title="record.save_path">{{ shortPath(record.save_path) }}</div>
          </div>
        </template>

        <template v-else-if="column.key === 'status'">
          <a-tooltip v-if="record.status === 'observing'" :title="`消失于 ${formatTime(record.last_seen || '')}（${record.variants || 0} 个变体）`">
            <a-tag :color="statusColor(record.status)" size="small">
              观察期 {{ record.cleanup_in_days }}天
            </a-tag>
          </a-tooltip>
          <!-- §59.361 A: 扫描失败态——红 tag 带原因时间（非"扫描中"永转蓝圈） -->
          <a-tooltip v-else-if="record.disc_scan_failed" :title="`扫描失败：${record.disc_scan_error || '未知原因'}（${record.disc_scan_failed_at ? formatTime(record.disc_scan_failed_at) : ''}）——可重扫`">
            <a-tag color="error" size="small">扫描失败</a-tag>
          </a-tooltip>
          <!-- §59.578 刀3: 不支持② 烙印原因 tooltip（可解释性——「为什么不支持」） -->
          <a-tooltip v-else-if="record.status === 'unsupported' && record.fetch_error" :title="`获取失败：${record.fetch_error}（${record.fetch_failed_at ? formatTime(record.fetch_failed_at) : ''}）——不支持视图可批量重置后重试`">
            <a-tag :color="statusColor(record.status)" size="small">{{ statusLabel(record.status) }}</a-tag>
          </a-tooltip>
          <!-- §59.319 附十八: 原盘扫描中提示——bd_info 落库前 5-11 分钟窗口 -->
          <a-tooltip v-else-if="record.disc_scan_pending" title="正在扫描蓝光原盘（BDInfo 分析中，约 5-11 分钟）">
            <a-tag color="processing" size="small">
              {{ statusLabel(record.status) }}
              <LoadingOutlined spin style="margin-left: 4px" />
            </a-tag>
          </a-tooltip>
          <a-tag v-else :color="statusColor(record.status)" size="small">
            {{ statusLabel(record.status) }}
          </a-tag>
          <!-- §59.577 刀2: 外站组身份 tag（状态流后身份剥离——并行字段展示） -->
          <a-tag v-if="record.external_group && record.status !== 'unsupported'" color="geekblue" size="small" style="margin-left: 4px">外站组</a-tag>
        </template>

        <!-- §59.817: 类型列（彩色 tag——与 PublishTorrents/PublishData 同源） -->
        <template v-else-if="column.key === 'category'">
          <a-tag v-if="record.category" :color="categoryTagColor(record.category)" style="margin: 0">{{ CATEGORY_LABELS[record.category] || record.category }}</a-tag>
          <span v-else class="text-missing">—</span>
        </template>

        <template v-else-if="column.key === 'size'">
          {{ formatBytes(record.size) }}
        </template>

        <template v-else-if="column.key === 'tech'">
          <div class="tech-cell">
            <span v-if="record.resolution" class="tech-badge tech-res">{{ record.resolution }}</span>
            <span v-if="record.video_codec" class="tech-badge tech-codec">{{ record.video_codec }}</span>
            <span v-if="record.audio_codec" class="tech-badge tech-audio">{{ record.audio_codec }}</span>
            <span v-if="record.hdr" class="tech-badge tech-hdr">{{ record.hdr }}</span>
            <span v-if="!record.resolution && !record.video_codec && !record.audio_codec" class="text-missing">—</span>
          </div>
        </template>

        <template v-else-if="column.key === 'fields'">
          <!-- §59.469 附九: 音乐行三项红绿标（与审核门方案 B 同构·title/artist/album） -->
          <div v-if="record.is_music" class="fields-cell">
            <span :class="record.title ? 'ck' : 'ck-miss'">标题</span>
            <span :class="record.music_artist ? 'ck' : 'ck-miss'">艺术家</span>
            <span :class="record.music_album ? 'ck' : 'ck-miss'">专辑</span>
          </div>
          <div v-else class="fields-cell">
            <span :class="record.title ? 'ck' : 'ck-miss'">标题</span>
            <span :class="record.poster ? 'ck' : 'ck-miss'">海报</span>
            <span :class="record.has_screenshots ? 'ck' : 'ck-miss'">截图</span>
            <span :class="record.has_description ? 'ck' : 'ck-miss'">简介</span>
            <span :class="record.has_mediainfo ? 'ck' : 'ck-miss'">{{ record.is_disc ? 'BD' : 'MI' }}</span>
          </div>
        </template>

        <template v-else-if="column.key === 'action'">
          <a-space v-if="record.status === 'observing'" :size="0">
            <a-button
              size="small"
              type="link"
              danger
              :loading="purgingSet.has(`${record.client_id}|${record.name}`)"
              @click="purgeObserving(record)"
            >
              立即清理
            </a-button>
          </a-space>
          <a-space v-else :size="0">
            <a-button
              size="small"
              type="link"
              :loading="fetchingSet.has(record.hash)"
              @click="fetchSingle(record)"
            >
              {{ record.status === 'unfetched' || record.status === 'unsupported' ? '获取' : '重获' }}
            </a-button>
            <a-button
              v-if="record.status !== 'unfetched'"
              size="small"
              type="link"
              danger
              :loading="clearingSet.has(record.hash)"
              @click="clearSingle(record)"
            >
              清除
            </a-button>
            <a-button
              v-if="record.disc_scan_failed"
              size="small"
              type="link"
              :loading="rescanSet.has(record.hash)"
              @click="rescanBDInfo(record)"
            >
              重扫
            </a-button>
            <a-button
              v-if="canEdit(record.status)"
              size="small"
              type="link"
              @click="record.is_music ? openMusicDetail(record) : openEdit(record)"
            >
              {{ record.is_music ? '详情' : '编辑' }}
            </a-button>
          </a-space>
        </template>
      </template>
    </a-table>

    <!-- Edit Panel -->
    <CrossSeedPanel
      v-model:open="editOpen"
      :preset-torrent="editPreset"
      @success="onEditSuccess"
    />

    <!-- §59.469 附八: MDP——音乐种详情抽屉（主入口"详情"按钮） -->
    <MusicDetailPanel v-model:open="mdpOpen" :detail="mdpDetail" :preset="mdpPreset" />

    <!-- Batch Fetch Panel -->
    <BatchFetchPanel
      v-if="filterClient && filterPath"
      v-model:open="showBatchFetch"
      :client-id="filterClient"
      :save-path="filterPath"
      :refetch-items="batchRefetchItems"
      @completed="onBatchFetchCompleted"
    />
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted, onBeforeUnmount, watch, h } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { SyncOutlined, PlusOutlined, ReloadOutlined, ClearOutlined, CheckOutlined, LoadingOutlined, SafetyCertificateOutlined, SettingOutlined } from '@ant-design/icons-vue'
import { message, Modal } from 'ant-design-vue'
import CrossSeedPanel from './CrossSeedPanel.vue'
import MusicDetailPanel from './MusicDetailPanel.vue'
import BatchFetchPanel from './BatchFetchPanel.vue'
import { formatBytes, formatTime } from '@/utils/format'
import { seedConfigApi, type SeedDetail, type SeedListItem } from '@/api/publish'
import { categoryTagColor } from '@/utils/categoryDisplay'
import { CATEGORY_LABELS } from '@/generated/dict'

const route = useRoute()
const router = useRouter()

// ==================== 筛选状态（§59.29：挂载即查，筛选弹层选路径） ====================

interface ClientPathEntry {
  client_id: number
  name: string
  paths: Array<{ save_path: string; count: number }>
}

const clientPathTree = ref<ClientPathEntry[]>([])

// 生效的筛选（传给 API）
const filterClient = ref<number | undefined>(undefined)
const filterPath = ref<string | undefined>(undefined)
const statusFilter = ref('all')
const searchText = ref('')

// 弹层临时状态

// 持久化 key
const LS_KEY = 'seed-config-filters'

function loadPersistedFilters() {
  try {
    const raw = localStorage.getItem(LS_KEY)
    if (!raw) return
    const saved = JSON.parse(raw)
    filterClient.value = saved.client ? Number(saved.client) || undefined : undefined
    filterPath.value = saved.path || undefined
    // §59.578: 筛选 value 迁移容错——旧值（issues/external_group/no_mapping）
    // 回流 'all'（value 变更后 localStorage 残留不白屏）
    const s = saved.status || 'all'
    statusFilter.value = ['all', 'reviewed', 'pending', 'incomplete', 'unfetched', 'forbidden', 'unsupported', 'observing', 'system_forbidden'].includes(s) ? s : 'all'
  } catch { /* silent */ }
}

function persistFilters() {
  try {
    localStorage.setItem(LS_KEY, JSON.stringify({
      client: filterClient.value || '',
      path: filterPath.value || '',
      status: statusFilter.value,
    }))
  } catch { /* silent */ }
}

const uidNameMap = computed(() => {
  const m = new Map<number, string>()
  for (const c of clientPathTree.value) m.set(c.client_id, c.name || `#${c.client_id}`)
  return m
})
function uidName(uid: number): string {
  return uidNameMap.value.get(uid) || `#${uid}`
}

const clientSelectOptions = computed(() =>
  clientPathTree.value.map(c => ({ value: c.client_id, label: c.name || `#${c.client_id}` }))
)

const pathSelectOptions = computed(() => {
  // §59.240: 绑 filterClient（下拉直选——tempClient 随弹窗废弃）
  const entry = clientPathTree.value.find(c => c.client_id === filterClient.value)
  return (entry?.paths || []).map(p => ({ value: p.save_path, label: `${p.save_path} (${p.count})` }))
})

// §59.240: 下载器切换——路径联动清空+筛选
function onClientPicked() {
  filterPath.value = undefined
  onFilterChange()
}

const hasActiveFilters = computed(() => !!filterClient.value || !!filterPath.value)

const activeFilterText = computed(() => {
  if (!filterClient.value) return ''
  if (!filterPath.value) return filterClient.value
  return `${filterClient.value}:${shortPath(filterPath.value)}`
})

function shortPath(p: string): string {
  const parts = p.split('/').filter(Boolean)
  return parts.length > 2 ? '.../' + parts.slice(-2).join('/') : p
}

async function fetchClientPaths() {
  try {
    const resp = await seedConfigApi.uniquePaths()
    clientPathTree.value = resp.data?.data?.clients || []
  } catch {
    clientPathTree.value = []
  }
}


function clearFilters() {
  filterClient.value = undefined
  filterPath.value = undefined
  currentPage.value = 1
  persistFilters()
  fetchList()
}

function onFilterChange() {
  currentPage.value = 1
  persistFilters()
  fetchList()
}

// ==================== 列表数据（§59.29：状态/搜索后端过滤） ====================

const loading = ref(false)
const tableData = ref<SeedListItem[]>([])
const total = ref(0)
const currentPage = ref(1)
const pageSize = ref(50)
const batchFetchActive = ref(false)

// §59.479 C: 打开批量重获——当前筛选页行集带入（确认动作在弹窗内点「开始重获」）
function openBatchRefetch() {
  batchRefetchItems.value = tableData.value
    .filter(it => it.hash && !it.hash.includes('|'))
    .map(it => ({ hash: it.hash, name: it.name, size: it.size, savePath: it.save_path }))
  if (!batchRefetchItems.value.length) {
    message.warning('当前视图无可重获行')
    return
  }
  showBatchFetch.value = true
}

async function fetchList() {
  loading.value = true
  try {
    const params = {
      client_id: filterClient.value,
      save_path: filterPath.value || '',
      status: statusFilter.value === 'all' ? '' : statusFilter.value,
      search: searchText.value,
      page: currentPage.value,
      page_size: pageSize.value,
    }
    // §59.38: 观察期独立 API（返回结构同 listSeeds，字段 observing 专属）
    const resp = statusFilter.value === 'observing'
      ? await seedConfigApi.listObserving(params)
      : await seedConfigApi.listSeeds(params)
    tableData.value = ((resp.data?.data?.items || []) as SeedListItem[]).map((it) => ({
      ...it,
      // 观察期行无 hash 语义（组聚合），造 key 供 rowKey
      hash: it.hash || `${it.client_id}|${it.name}`,
    }))
    total.value = resp.data?.data?.total || 0
  } catch {
    message.error('加载列表失败')
    tableData.value = []
    total.value = 0
  } finally {
    loading.value = false
  }
}

function onTableChange(pag: { current?: number; pageSize?: number }) {
  if (pag.current) currentPage.value = pag.current
  if (pag.pageSize) pageSize.value = pag.pageSize
  fetchList()
}

// ==================== 5 态标签 ====================

function statusLabel(status: string): string {
  const map: Record<string, string> = {
    forbidden: '禁转',
    system_forbidden: '系统禁转',
    unsupported: '不支持', // §59.578: ①不认识∪②获取终态失败（刀2 烙印）
    reviewed: '已审核',
    pending: '待审核',
    incomplete: '不完整',
    unfetched: '未获取',
  observing: '观察期',
  }
  return map[status] || status
}

function statusColor(status: string): string {
  const map: Record<string, string> = {
    forbidden: 'red',
    system_forbidden: 'orange',
    unsupported: 'volcano', // §59.578: 终态警示（不支持转载发布）
    reviewed: 'success',
    pending: 'warning',
    incomplete: 'default',
    unfetched: 'default',
  observing: 'orange',
  }
  return map[status] || 'default'
}

function statusRowClass(status: string): string {
  if (status === 'forbidden' || status === 'system_forbidden') return 'row-forbidden'
  if (status === 'unsupported') return 'row-disabled'
  return ''
}

const purgingSet = ref(new Set<string>())

async function purgeObserving(item: SeedListItem) {
  const key = `${item.client_id}|${item.name}`
  Modal.confirm({
    title: '立即清理确认',
    content: `将删除「${(item.name || '').slice(0, 50)}」的快照与元数据（发布记录保留），该操作不可撤销。`,
    okText: '清理',
    okType: 'danger',
    onOk: async () => {
      purgingSet.value.add(key)
      try {
        await seedConfigApi.purgeObserving(item.client_id, item.name || '')
        message.success('已清理')
        await fetchList()
      } catch (e: unknown) {
        message.error(`清理失败: ${(e as Error).message}`)
      } finally {
        purgingSet.value.delete(key)
      }
    },
  })
}

function canEdit(status: string): boolean {
  // §59.28: unfetched 无 metadata，编辑必 404，不提供编辑入口
  return status === 'reviewed' || status === 'pending' || status === 'incomplete'
}

// ==================== 工具函数 ====================

// §59.43: 全局 formatBytes（二进制后缀+两位小数），私有副本删除

const columns = [
  { title: '标题', key: 'title', ellipsis: true, width: 280 },
  { title: '下载器/路径', key: 'client', width: 130 },
  { title: '状态', key: 'status', width: 80 },
  // §59.817: 类型列（彩色 tag + 可排序——与 PublishTorrents/PublishData 同源复用）
  { title: '类型', key: 'category', width: 80, sorter: (a: SeedListItem, b: SeedListItem) => (a.category || '').localeCompare(b.category || '') },
  { title: '大小', key: 'size', width: 80, sorter: (a: SeedListItem, b: SeedListItem) => a.size - b.size },
  { title: '技术参数', key: 'tech', width: 200 },
  { title: '字段', key: 'fields', width: 150 },
  { title: '操作', key: 'action', width: 200, fixed: 'right' as const },
]

// ==================== 编辑 ====================

const editOpen = ref(false)
const editPreset = ref<any>(null)

function openEdit(item: SeedListItem) {
  if (!canEdit(item.status)) {
    message.warning('该种子不可编辑：' + statusLabel(item.status))
    return
  }
  editPreset.value = {
    info_hash: item.hash,
    hash: item.hash,
    name: item.name,
    size: item.size,
    save_path: item.save_path,
    client_id: item.client_id,
    source_site: item.site_name,
  }
  editOpen.value = true
}

// ==================== 音乐种详情（§59.469 附八·方案 A） ====================
// 列表 is_music 行"详情"按钮→probe 拿完整 detail→MDP（只读）。
// probe 异常态（标记在但 detail 拿不到）=warning 不开——音乐种开影视
// 转种抽屉是错·诚实降级。
const mdpOpen = ref(false)
const mdpDetail = ref<SeedDetail | null>(null)
const mdpPreset = ref<{ info_hash: string; name: string; size: number; client_id: number } | null>(null)

async function openMusicDetail(item: SeedListItem) {
  const d = await seedConfigApi.probeMusicSeed(item.hash, item.client_id)
  if (!d) {
    message.warning('获取音乐详情失败：该种子音乐元数据不可用')
    return
  }
  mdpDetail.value = d
  mdpPreset.value = {
    info_hash: item.hash,
    name: item.name,
    size: item.size,
    client_id: item.client_id,
  }
  mdpOpen.value = true
}

function onEditSuccess() {
  fetchList()
}

// ==================== 单种子获取/清除 ====================

const fetchingSet = ref<Set<string>>(new Set())
const clearingSet = ref<Set<string>>(new Set())
// §59.361 A: 单颗重扫（失败态行入口）
const rescanSet = ref<Set<string>>(new Set())

async function rescanBDInfo(item: SeedListItem) {
  rescanSet.value.add(item.hash)
  try {
    const r = await seedConfigApi.rescanBDInfo(item.client_id, item.save_path, item.name)
    const d = r.data?.data
    if (d?.enqueued) {
      message.success('已重新入队扫描（NAS 慢盘大容量原盘可能需 1-3 小时）')
    } else {
      message.info(d?.reason || '无需重扫')
    }
    await fetchList()
  } catch (e: any) {
    message.error('重扫失败：' + (e?.response?.data?.message || e?.message || '未知错误'))
  } finally {
    rescanSet.value.delete(item.hash)
  }
}

// §59.577 刀1: 外站组收录（no_mapping 行——策展通道）
async function fetchSingle(item: SeedListItem) {
  fetchingSet.value.add(item.hash)
  try {
    await seedConfigApi.fetchSingleSeed(item.hash, item.client_id)
    message.success(item.status === 'unfetched' ? '获取成功' : '已重新获取，请重新审核')
    await fetchList()
  } catch (e: any) {
    message.error('获取失败：' + (e?.response?.data?.message || e?.message || '未知错误'))
    // §59.578 刀3: 失败后刷新——终态失败已烙印·列表显示 unsupported②
    // （tag tooltip 含失败原因——可解释性）·瞬态失败保持原状态
    await fetchList()
  } finally {
    fetchingSet.value.delete(item.hash)
  }
}

const selectedHashes = ref<string[]>([])
const batchClearing = ref(false)
const batchReviewing = ref(false) // §59.288: 待审核批量审核

function onSelectChange(keys: string[]) {
  selectedHashes.value = keys
}

// §59.38 审计四: 观察期批量清理——行 key 为造键 client|name（组聚合无 hash 语义），
// 不能走 deleteSeed（活跃视图按 info_hash 清 metadata）
async function batchPurgeObserving() {
  if (selectedHashes.value.length === 0) return
  batchClearing.value = true
  let ok = 0
  let fail = 0
  try {
    for (const key of selectedHashes.value) {
      const sep = key.indexOf('|')
      if (sep <= 0) { fail++; continue }
      const clientId = Number(key.slice(0, sep))
      const name = key.slice(sep + 1)
      try {
        await seedConfigApi.purgeObserving(clientId, name)
        ok++
      } catch {
        fail++
      }
    }
    if (fail === 0) message.success(`已清理 ${ok} 个资源`)
    else message.warning(`清理完成：成功 ${ok}，失败 ${fail}`)
    selectedHashes.value = []
    await fetchList()
  } finally {
    batchClearing.value = false
  }
}

// §59.288: 待审核列表批量审核——hash 形态一次请求（簇同步后端扩散）
async function batchReviewSelected() {
  if (selectedHashes.value.length === 0) return
  Modal.confirm({
    title: `确定审核通过 ${selectedHashes.value.length} 个种子？`,
    okText: '审核通过',
    cancelText: '取消',
    onOk: async () => {
      batchReviewing.value = true
      try {
        const res = await seedConfigApi.batchReviewByHashes(selectedHashes.value, true)
        message.success(`已审核 ${res.data?.data?.updated ?? selectedHashes.value.length} 行`)
        selectedHashes.value = []
        await fetchList()
      } catch (e: any) {
        message.error('批量审核失败：' + (e?.response?.data?.message || e?.message || '未知错误'))
      } finally {
        batchReviewing.value = false
      }
    },
  })
}

async function batchClear() {
  if (selectedHashes.value.length === 0) return
  batchClearing.value = true
  let ok = 0
  let fail = 0
  try {
    for (const h of selectedHashes.value) {
      try {
        await seedConfigApi.deleteSeed(h)
        ok++
      } catch {
        fail++
      }
    }
    if (fail === 0) message.success(`已清除 ${ok} 个种子`)
    else message.warning(`清除完成：成功 ${ok}，失败 ${fail}`)
    selectedHashes.value = []
    await fetchList()
  } finally {
    batchClearing.value = false
  }
}

// §59.578 刀2（补丁1）: unsupported 视图批量清除烙印——不依赖 checkbox
// （未获取族禁选·发布选择器意图不掺和·§59.479 C 问题视图先例模式）：
// 作用于当前视图全部行。deleteSeed 对无 metadata 行=清烙印（弹窗重现
// 通道——误烙恢复·分钟级闭环）。
async function batchClearUnsupported() {
  if (tableData.value.length === 0) return
  batchClearing.value = true
  let ok = 0
  let fail = 0
  try {
    for (const row of tableData.value) {
      try {
        await seedConfigApi.deleteSeed(row.hash)
        ok++
      } catch {
        fail++
      }
    }
    if (fail === 0) message.success(`已重置 ${ok} 个不支持种子（弹窗重现可重取）`)
    else message.warning(`重置完成：成功 ${ok}，失败 ${fail}`)
    await fetchList()
  } finally {
    batchClearing.value = false
  }
}

async function clearSingle(item: SeedListItem) {
  clearingSet.value.add(item.hash)
  try {
    await seedConfigApi.deleteSeed(item.hash)
    message.success('已清除')
    await fetchList()
  } catch (e: any) {
    message.error('清除失败：' + (e?.response?.data?.message || e?.message || '未知错误'))
  } finally {
    clearingSet.value.delete(item.hash)
  }
}

// ==================== §59.514 附八 P2: 重建重组标题 ====================
const recomputeActive = ref(false)
const recomputeProgressText = ref('')
let recomputeTimer: ReturnType<typeof setTimeout> | undefined
// §59.612（审计 28 刀1）: 轮询停机门闩——卸载钩子置位后，在途 async 回调
// 丢弃结果不续期（防「钩子清了旧句柄、await 返回后又续上新句柄」的续期竞态）
let recomputeStopped = false

async function startRecompute() {
  try {
    const resp = await seedConfigApi.recomputeStart()
    if (recomputeStopped) return
    const total = resp.data?.data?.total ?? 0
    message.success(`重建任务已开始（${total} 行）`)
    recomputeActive.value = true
    pollRecompute()
  } catch (e) {
    message.error(String(e))
  }
}

// §59.612（审计 28 刀1）: 停轮询 helper（照 PublishList startCandidatePoll/
// stopCandidatePoll 正例形态）——置停机门闩 + 清当前句柄并置空
function stopRecomputePoll() {
  recomputeStopped = true
  if (recomputeTimer) {
    clearTimeout(recomputeTimer)
    recomputeTimer = undefined
  }
}

function pollRecompute() {
  if (recomputeStopped) return
  if (recomputeTimer) clearTimeout(recomputeTimer)
  recomputeTimer = setTimeout(async () => {
    try {
      const resp = await seedConfigApi.recomputeProgress()
      if (recomputeStopped) return
      const d = resp.data?.data
      if (!d || !d.active) {
        recomputeActive.value = false
        recomputeProgressText.value = ''
        message.success(`重建完成（${d?.done ?? 0}/${d?.total ?? 0}${d?.failed ? ` 失败 ${d.failed}` : ''}）`)
        await fetchList()
        return
      }
      recomputeProgressText.value = `（${d.done}/${d.total}）`
      pollRecompute()
    } catch {
      recomputeActive.value = false
      recomputeProgressText.value = ''
    }
  }, 3000)
}

// ==================== §59.539: 禁转标记复检 ====================
const ntrRunning = ref(false)
const ntrCfgOpen = ref(false)
const ntrSaving = ref(false)
const ntrCfg = reactive({ enabled: false, schedule: '0 5 * * *' })
const ntrStatus = ref<{ running: boolean; last_run: string; last_stats: string }>({ running: false, last_run: '', last_stats: '' })
let ntrTimer: ReturnType<typeof setInterval> | null = null

// §59.542 追记十四：stats 拆段渲染——「检测 X 颗（行 Y）」X≠Y 时
// 「行 Y」段标 hot（红色粗体·字号不变）。行>颗=簇内副本存在=资源
// 跨站存在信号（不同站 .torrent 因 source 字段 hash 不同）。
// §59.548: 文案结构适配——括号闭合挪到结尾（「（行 N：放行...失败 E）」），
// 正则不再要求「行 N」后紧跟「）」。
const ntrStatsParts = computed<{ text: string; hot: boolean }[]>(() => {
  const s = ntrStatus.value.last_stats || ntrStatus.value.last_run || ''
  const m = s.match(/检测 (\d+) 颗（行 (\d+)/)
  if (!m || m[1] === m[2]) return [{ text: s, hot: false }]
  const seg = `行 ${m[2]}`
  const i = s.indexOf(seg)
  if (i < 0) return [{ text: s, hot: false }]
  return [
    { text: s.slice(0, i), hot: false },
    { text: `行 ${m[2]}`, hot: true },
    { text: s.slice(i + seg.length), hot: false },
  ]
})

async function loadNtrStatus() {
  try {
    const resp = await seedConfigApi.noTransferRecheckStatus()
    const d = resp.data.data
    ntrStatus.value = { running: d.running, last_run: d.last_run, last_stats: d.last_stats }
    ntrCfg.enabled = d.enabled
    if (d.schedule) ntrCfg.schedule = d.schedule
    ntrRunning.value = d.running
    if (d.running) startNtrPolling()
  } catch { /* 静默——列表页加载失败不阻塞 */ }
}

async function runNoTransferRecheck() {
  try {
    await seedConfigApi.noTransferRecheckRun()
    message.success('禁转复检已启动')
    startNtrPolling()
  } catch {
    message.warning('复检启动失败')
  }
}

function startNtrPolling() {
  if (ntrTimer) return
  ntrTimer = setInterval(async () => {
    try {
      const resp = await seedConfigApi.noTransferRecheckStatus()
      const d = resp.data.data
      ntrStatus.value = { running: d.running, last_run: d.last_run, last_stats: d.last_stats }
      ntrRunning.value = d.running
      if (!d.running && ntrTimer) {
        clearInterval(ntrTimer)
        ntrTimer = null
        if (d.last_stats) message.info(d.last_stats)
        fetchList()
      }
    } catch { /* 轮询失败静默重试 */ }
  }, 3000)
}

async function saveNtrConfig() {
  ntrSaving.value = true
  try {
    await seedConfigApi.noTransferRecheckConfigSave(ntrCfg.enabled, ntrCfg.schedule)
    message.success('禁转复检配置已保存')
    ntrCfgOpen.value = false
  } catch {
    message.warning('保存失败（检查 cron 表达式格式）')
  } finally {
    ntrSaving.value = false
  }
}

// ==================== §59.516 v0.0.1461: 简介引用清洗 ====================
const declBackfillActive = ref(false)
const declBackfillProgressText = ref('')
let declBackfillTimer: ReturnType<typeof setTimeout> | undefined
// §59.612（审计 28 刀1）: 轮询停机门闩——同 recomputeStopped 语义
let declBackfillStopped = false

async function startDeclBackfill() {
  try {
    const resp = await seedConfigApi.declBackfillStart()
    if (declBackfillStopped) return
    const total = resp.data?.data?.total ?? 0
    message.success(`清洗任务已开始（预筛 ${total} 行）`)
    declBackfillActive.value = true
    pollDeclBackfill()
  } catch (e) {
    message.error(String(e))
  }
}

// §59.612（审计 28 刀1）: 停轮询 helper——置停机门闩 + 清当前句柄并置空
function stopDeclBackfillPoll() {
  declBackfillStopped = true
  if (declBackfillTimer) {
    clearTimeout(declBackfillTimer)
    declBackfillTimer = undefined
  }
}

function pollDeclBackfill() {
  if (declBackfillStopped) return
  if (declBackfillTimer) clearTimeout(declBackfillTimer)
  declBackfillTimer = setTimeout(async () => {
    try {
      const resp = await seedConfigApi.declBackfillProgress()
      if (declBackfillStopped) return
      const d = resp.data?.data
      if (!d || !d.active) {
        declBackfillActive.value = false
        declBackfillProgressText.value = ''
        message.success(`清洗完成（处理 ${d?.done ?? 0} 行·更新 ${d?.changed ?? 0} 行${d?.failed ? ` 失败 ${d.failed}` : ''}）`)
        await fetchList()
        return
      }
      declBackfillProgressText.value = `（${d.done}/${d.total}）`
      pollDeclBackfill()
    } catch {
      declBackfillActive.value = false
      declBackfillProgressText.value = ''
    }
  }, 3000)
}

// ==================== §59.746: 副标题清洗（镜像简介引用清洗） ====================
const subtitleBackfillActive = ref(false)
const subtitleBackfillProgressText = ref('')
let subtitleBackfillTimer: ReturnType<typeof setTimeout> | undefined
// §59.612（审计 28 刀1）: 轮询停机门闩——同 declBackfillStopped 语义
let subtitleBackfillStopped = false

async function startSubtitleBackfill() {
  try {
    const resp = await seedConfigApi.subtitleBackfillStart()
    if (subtitleBackfillStopped) return
    const total = resp.data?.data?.total ?? 0
    message.success(`副标题清洗任务已开始（预筛 ${total} 行）`)
    subtitleBackfillActive.value = true
    pollSubtitleBackfill()
  } catch (e) {
    message.error(String(e))
  }
}

// §59.612（审计 28 刀1）: 停轮询 helper——置停机门闩 + 清当前句柄并置空
function stopSubtitleBackfillPoll() {
  subtitleBackfillStopped = true
  if (subtitleBackfillTimer) {
    clearTimeout(subtitleBackfillTimer)
    subtitleBackfillTimer = undefined
  }
}

function pollSubtitleBackfill() {
  if (subtitleBackfillStopped) return
  if (subtitleBackfillTimer) clearTimeout(subtitleBackfillTimer)
  subtitleBackfillTimer = setTimeout(async () => {
    try {
      const resp = await seedConfigApi.subtitleBackfillProgress()
      if (subtitleBackfillStopped) return
      const d = resp.data?.data
      if (!d || !d.active) {
        subtitleBackfillActive.value = false
        subtitleBackfillProgressText.value = ''
        message.success(`副标题清洗完成（处理 ${d?.done ?? 0} 行·更新 ${d?.changed ?? 0} 行${d?.failed ? ` 失败 ${d.failed}` : ''}）`)
        await fetchList()
        return
      }
      subtitleBackfillProgressText.value = `（${d.done}/${d.total}）`
      pollSubtitleBackfill()
    } catch {
      subtitleBackfillActive.value = false
      subtitleBackfillProgressText.value = ''
    }
  }, 3000)
}

// ==================== 批量获取 ====================

const showBatchFetch = ref(false)
// §59.479: 批量重获行集（null=常规未配置模式；关闭弹窗即清空回落）
const batchRefetchItems = ref<Array<{ hash: string; name: string; size: number; savePath: string }> | null>(null)
watch(showBatchFetch, v => { if (!v) batchRefetchItems.value = null })

function onBatchFetchCompleted() {
  showBatchFetch.value = false
  fetchList()
}

// ==================== 初始化 ====================

// §59.131 ②: deep-link（发布页引导跳回）——/publish/seeds?client_id&save_path&name&focus=1
// 自动应用筛选+定位+打开编辑（R3-1 定案）。处理后清 query 防刷新重复触发。
let deeplinkSkipSearch = false

onMounted(async () => {
  loadNtrStatus()
  loadPersistedFilters()
  fetchClientPaths()
  const q = route.query
  if (q.client_id || q.save_path || q.name) {
    if (q.client_id) {
      filterClient.value = Number(q.client_id)
    }
    if (q.save_path) {
      filterPath.value = String(q.save_path)
    }
    if (q.name) {
      deeplinkSkipSearch = true
      searchText.value = String(q.name)
    }
    currentPage.value = 1
    persistFilters()
    await fetchList()
    if (q.focus === '1') {
      const row = tableData.value.find(it => it.name === String(q.name))
      if (row) {
        // §59.469 附八: 音乐种深链同分流（详情→MDP）
        if (row.is_music) {
          openMusicDetail(row)
        } else {
          openEdit(row)
        }
      } else {
        message.info('未定位到对应种子行，请手动查找')
      }
    }
    router.replace({ query: {} })
    return
  }
  fetchList()
})

// 搜索防抖（输入停顿后自动查）
let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(searchText, () => {
  // deep-link 挂载期赋值不触发防抖查询（onMounted 已显式 fetchList）
  if (deeplinkSkipSearch) {
    deeplinkSkipSearch = false
    return
  }
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => onFilterChange(), 400)
})

onBeforeUnmount(() => {
  if (ntrTimer) clearInterval(ntrTimer)
  // §59.612（审计 28 刀1）: 四 timer 全集清理——两个递归轮询经 stop helper
  // 切断续期链（停机门闩+清句柄置空），searchTimer 防抖直接清
  stopRecomputePoll()
  stopDeclBackfillPoll()
  stopSubtitleBackfillPoll()
  if (searchTimer) clearTimeout(searchTimer)
})
</script>

<style scoped>
.toolbar {
  margin-bottom: 16px;
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.toolbar-left {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.toolbar-right {
  display: flex;
  align-items: center;
  gap: 8px;
}
.title-cell .title-main {
  font-weight: 500;
}
.title-cell .title-sub {
  font-size: 12px;
  color: #999;
}
.client-cell .client-path {
  font-size: 11px;
  color: #999;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 130px;
}
.tech-cell {
  display: flex;
  gap: 4px;
  flex-wrap: wrap;
}
.tech-badge {
  font-size: 10px;
  padding: 1px 5px;
  border-radius: 3px;
  white-space: nowrap;
}
.tech-res { background: #e6f7ff; color: #1890ff; }
.tech-codec { background: #f6ffed; color: #52c41a; }
.tech-audio { background: #fff7e6; color: #faad14; }
.tech-hdr { background: #fff0f6; color: #eb2f96; }
.text-missing { color: #ccc; font-style: italic; }
.fields-cell {
  display: flex;
  gap: 3px;
  font-size: 10px;
}
.fields-cell .ck { color: #52c41a; }
.fields-cell .ck::before { content: '✓ '; }
.fields-cell .ck-miss { color: #ff4d4f; }
.fields-cell .ck-miss::before { content: '✗ '; }
:deep(.row-forbidden) {
  background: #fff2f0;
}
:deep(.row-disabled) {
  opacity: 0.5;
}
</style>
