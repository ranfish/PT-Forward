<template>
  <div>
    <div class="page-toolbar">
      <a-select
        v-model:value="selectedClient"
        style="width: 180px"
        :loading="clientsLoading"
        placeholder="下载器（全部）"
        allow-clear
        @change="onFilterChange"
      >
        <a-select-option v-for="c in clients" :key="c.client_id" :value="c.client_id">
          {{ c.name || `#${c.client_id}` }} ({{ totalPathsOf(c) }})
        </a-select-option>
      </a-select>
      <a-select
        v-model:value="selectedPath"
        style="width: 220px; margin-left: 12px"
        placeholder="保存路径（全部）"
        allow-clear
        :disabled="!selectedClient"
        @change="onFilterChange"
      >
        <a-select-option v-for="p in pathOptions" :key="p.save_path" :value="p.save_path">
          {{ p.save_path }} ({{ p.count }})
        </a-select-option>
      </a-select>
      <a-radio-group
        v-model:value="readyFilter"
        button-style="solid"
        size="small"
        style="margin-left: 12px"
        @change="onFilterChange"
      >
        <a-radio-button value="all">全部</a-radio-button>
        <a-radio-button value="ready">可发布</a-radio-button>
        <a-radio-button value="pending">待完善</a-radio-button>
      </a-radio-group>
      <a-input-search
        v-model:value="searchText"
        placeholder="搜索簇名称..."
        style="width: 260px; margin-left: 12px"
        allow-clear
        @search="onFilterChange"
      />
      <a-tag v-if="tableData.length" color="blue" style="margin-left: 8px">
        共 {{ total }} 簇
      </a-tag>
      <!-- §59.728: 推种分类/标签（本页发布携带——页面记忆） -->
      <PushTagConfig ref="pushTagCfg" storage-key="ptf_publish_push_tags_one_many" :client-id="selectedClient" />
      <a-button size="small" style="margin-left: auto" @click="groupMappingOpen = true">
        制作组映射
      </a-button>
      <a-button size="small" @click="openDeclFilters">
        过滤规则
      </a-button>
    </div>

    <a-alert
      type="info"
      show-icon
      style="margin-bottom: 12px"
      message="一种多站：以簇为中心——选择一个种子簇，向多个目标站发布。数据不完整的簇请先到种子配置页完善（发布页零拉取）；源站禁转簇已隐藏。"
    />

    <a-table
      :columns="columns"
      :data-source="tableData"
      :loading="loading"
      :pagination="{
        current: currentPage,
        pageSize: pageSize,
        total: total,
        showSizeChanger: true,
        pageSizeOptions: ['50', '100', '200'],
        showTotal: (t: number) => `共 ${t} 簇`,
        size: 'small',
      }"
      row-key="hash"
      size="small"
      :scroll="{ x: 1100 }"
      :sticky="{ offsetHeader: 48 }"
      :row-class-name="(record: SeedListItem) => record.reviewed ? 'cluster-row-ready' : 'cluster-row-pending'"
      @change="onTableChange"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'name'">
          <div class="cluster-name">
            {{ record.name }}
            <!-- §59.613: 分集行红标（悬停判定依据·与发布链 v2 同源文案） -->
            <a-tooltip v-if="record.episode_blocked" :title="record.episode_block_reason">
              <a-tag color="volcano" style="margin-left: 4px">分集</a-tag>
            </a-tooltip>
          </div>
          <div v-if="record.title && record.title !== record.name" class="cluster-title">{{ record.title }}</div>
        </template>
        <template v-if="column.key === 'category'">
          <a-tag v-if="record.category" :color="categoryTagColor(record.category)" style="margin: 0">{{ CATEGORY_LABELS[record.category] || record.category }}</a-tag>
          <span v-else style="color: #999; font-size: 12px">—</span>
        </template>
        <template v-if="column.key === 'size'">
          {{ formatBytes(record.size) }}
        </template>
        <template v-if="column.key === 'copies'">
          <a-tag :color="(record.copy_count ?? 1) > 1 ? 'blue' : 'default'">{{ record.copy_count ?? 1 }} 副本</a-tag>
        </template>
        <template v-if="column.key === 'sites'">
          <!-- §59.521: 已有站点=做种面（tracker 归属）——前 7 tag + +N 悬浮卡片（Popover）全量网格 -->
          <template v-if="record.sites?.length">
            <a-tag v-for="s in record.sites.slice(0, 7)" :key="s" style="margin: 1px">{{ s }}</a-tag>
            <a-popover v-if="record.sites.length > 7" trigger="click" placement="left">
              <template #content>
                <div style="max-width: 360px">
                  <div style="margin-bottom: 6px; color: #999; font-size: 12px">共 {{ record.sites.length }} 站做种</div>
                  <a-tag v-for="s in record.sites" :key="s" style="margin: 2px">{{ s }}</a-tag>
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
          <a-space>
            <template v-if="record.reviewed">
              <!-- §59.469 附九→§59.485 刀3: 音乐种放开选站发布（乌托邦已适配——
                   modal 内目标站过滤为乌托邦 only·后端 executor 双重收口） -->
              <!-- §59.613: 分集行行级发布入口禁用（α 硬禁选——本页无勾选·
                   行级「选站发布」是唯一发布入口·禁用=发不出） -->
              <a-tooltip v-if="record.episode_blocked" :title="record.episode_block_reason">
                <a-button type="primary" size="small" disabled>选站发布</a-button>
              </a-tooltip>
              <a-button v-else type="primary" size="small" @click="openExecute(record)">选站发布</a-button>
              <a-button size="small" @click="previewSeed(record)">预览种子</a-button>
            </template>
            <!-- §59.469 附九: 非 reviewed 音乐种显"预览种子"（MDP 只读·与 PublishData 同款） -->
            <a-button v-else-if="record.is_music" size="small" @click="previewSeed(record)">预览种子</a-button>
            <a-button v-else size="small" @click="goRefine(record)">完善数据</a-button>
          </a-space>
        </template>
      </template>
    </a-table>

    <PublishExecuteModal
      v-model:open="executeOpen"
      :info-hash="executeHash"
      :seed-name="executeName"
      :is-music="executeIsMusic"
      :push-config="pushTagCfg?.getPayload() || { pushCategory: '', pushTags: [] }"
      @done="fetchList"
    />

    <CrossSeedPanel
      v-model:open="previewPanelOpen"
      :preset-torrent="previewPreset"
      :initial-preview="previewDirect"
      @success="onPreviewSaved"
    />

    <!-- §59.469 附六: MDP——音乐种详情抽屉（入口 probeMusicSeed 分流） -->
    <MusicDetailPanel v-model:open="mdpOpen" :detail="mdpDetail" :preset="mdpPreset" />

    <a-modal
      v-model:open="declFilterOpen"
      title="声明过滤规则"
      width="600px"
      :footer="null"
      destroy-on-close
    >
      <a-alert
        type="info"
        show-icon
        message="过滤规则用于自动从简介中移除 ARDTU/CSAUTO 等工具声明"
        style="margin-bottom: 16px"
      />
      <div style="margin-bottom: 12px">
        <a-tag color="blue">系统内置 {{ declBuiltinCount }} 条·随版本自动更新·不可删除</a-tag>
      </div>
      <a-list
        :data-source="declFilterPatterns"
        size="small"
        bordered
      >
        <template #renderItem="{ item, index }">
          <a-list-item>
            <div style="display: flex; justify-content: space-between; align-items: center; width: 100%">
              <span style="font-family: monospace; font-size: 13px">{{ item }}</span>
              <a-button type="link" danger size="small" @click="declFilterPatterns.splice(index, 1)">
                删除
              </a-button>
            </div>
          </a-list-item>
        </template>
      </a-list>
      <div style="margin-top: 12px; display: flex; gap: 8px">
        <a-input
          v-model:value="newDeclPattern"
          placeholder="输入过滤关键词（如 ARDTU工具自动发布）"
          @press-enter="addDeclPattern"
        />
        <a-button type="primary" size="small" @click="addDeclPattern">添加</a-button>
      </div>
      <div style="margin-top: 16px; text-align: right">
        <a-button style="margin-right: 8px" @click="declFilterOpen = false">取消</a-button>
        <a-button type="primary" :loading="declFilterSaving" @click="saveDeclFilters">保存</a-button>
      </div>
    </a-modal>

    <a-modal
      v-model:open="groupMappingOpen"
      title="制作组 → 源站映射"
      width="800px"
      :footer="null"
      destroy-on-close
    >
      <div style="margin-bottom: 12px; display: flex; gap: 8px">
        <a-input v-model:value="newMapping.group_name" placeholder="制作组名（如 CMCTV）" style="width: 160px" />
        <a-input v-model:value="newMapping.domain" placeholder="域名（如 springsunday.net）" style="width: 220px" />
        <a-input v-model:value="newMapping.site_name" placeholder="站点名（留空自动匹配）" style="width: 160px" />
        <a-button type="primary" size="small" @click="addMapping">添加</a-button>
      </div>
      <a-table
        :columns="mappingColumns"
        :data-source="mappings"
        :pagination="mappingPagination"
        row-key="id"
        size="small"
        @change="(pag: { current?: number; pageSize?: number }) => { if (pag.current) mappingPagination.current = pag.current; if (pag.pageSize) mappingPagination.pageSize = pag.pageSize }"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'domain'">
            {{ maskDomain(record.domain) }}
          </template>
          <template v-if="column.key === 'matched_site'">
            <a-tag v-if="record.matchedSite" color="green">{{ record.matchedSite }}</a-tag>
            <a-tag v-else color="red">未匹配</a-tag>
          </template>
          <template v-if="column.key === 'actions'">
            <a-button type="link" size="small" @click="editMapping(record)">编辑</a-button>
            <a-popconfirm v-if="!record.is_builtin" title="确定删除？" @confirm="deleteMapping(record.id)">
              <a-button type="link" danger size="small">删除</a-button>
            </a-popconfirm>
            <a-tooltip v-else title="内置官组不可删除">
              <a-button type="link" danger size="small" disabled>删除</a-button>
            </a-tooltip>
          </template>
        </template>
      </a-table>
    </a-modal>

    <a-modal
      v-model:open="editMappingOpen"
      title="编辑映射"
      width="420px"
      @ok="saveMapping"
    >
      <a-form layout="vertical">
        <a-form-item label="制作组名">
          <a-input v-model:value="editingMapping.group_name" />
        </a-form-item>
        <a-form-item label="域名">
          <a-input v-model:value="editingMapping.domain" />
        </a-form-item>
        <a-form-item label="站点名（手动指定，留空用域名自动匹配）">
          <a-input v-model:value="editingMapping.site_name" placeholder="留空自动匹配" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch, reactive } from 'vue'
import { useRouter } from 'vue-router'
import CrossSeedPanel from './CrossSeedPanel.vue'
import MusicDetailPanel from './MusicDetailPanel.vue'
import { message } from 'ant-design-vue'
import { seedConfigApi, publishTorrentsApi, type SeedDetail, type SeedListItem } from '@/api/publish'
import { formatBytes, maskDomain } from '@/utils/format'
import { CATEGORY_LABELS } from '@/generated/dict'
import { categoryTagColor } from '@/utils/categoryDisplay'

// §59.131 ②: 一种多站页——簇口径改造（R3-1 定案）。
// 数据源 = /publish/seeds 簇端点（零拉取）；行 = (client,path,name) 簇。
// 覆盖查询/转种向导/detect-source 现场调用全部移除（发布页纯消费层）。

const router = useRouter()

const clients = ref<Array<{ client_id: number; name: string; paths: Array<{ save_path: string; count: number }> }>>([])
const clientsLoading = ref(false)

const STORAGE_KEY = 'publish_clusters_filters'

interface PersistedFilters {
  client?: number
  path?: string
  ready?: string
  search?: string
  page_size?: number
}

function loadPersistedFilters(): PersistedFilters {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (raw) return JSON.parse(raw) as PersistedFilters
  } catch { /* silent */ }
  return {}
}

function persistFilters() {
  const data: PersistedFilters = {
    client: selectedClient.value ?? undefined,
    path: selectedPath.value || undefined,
    ready: readyFilter.value,
    search: searchText.value || undefined,
    page_size: pageSize.value,
  }
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(data))
  } catch { /* silent */ }
}

const persisted = loadPersistedFilters()

const selectedClient = ref<number | undefined>(persisted.client ? Number(persisted.client) : undefined)
const selectedPath = ref<string | undefined>(persisted.path)
const readyFilter = ref(persisted.ready || 'all')
const searchText = ref(persisted.search || '')

const tableData = ref<SeedListItem[]>([])
const total = ref(0)
const loading = ref(false)
const currentPage = ref(1)
const pageSize = ref(persisted.page_size || 50)

watch([selectedClient, selectedPath, readyFilter, pageSize], persistFilters)

const pathOptions = computed(() => {
  const c = clients.value.find(c => c.client_id === selectedClient.value)
  return c?.paths || []
})

function totalPathsOf(c: { paths: Array<{ count: number }> }): number {
  return c.paths.reduce((sum, p) => sum + p.count, 0)
}

const columns = [
  { title: '簇名称', dataIndex: 'name', key: 'name', ellipsis: true, sorter: (a: SeedListItem, b: SeedListItem) => a.name.localeCompare(b.name) },
  { title: '类型', key: 'category', width: 80, sorter: (a: SeedListItem, b: SeedListItem) => (a.category || '').localeCompare(b.category || '') },
  { title: '大小', key: 'size', width: 90, sorter: (a: SeedListItem, b: SeedListItem) => a.size - b.size },
  { title: '副本', key: 'copies', width: 90, align: 'center' as const, sorter: (a: SeedListItem, b: SeedListItem) => (a.copy_count ?? 1) - (b.copy_count ?? 1) },
  { title: '已有站点', key: 'sites', width: 300, sorter: (a: SeedListItem, b: SeedListItem) => (a.sites?.length ?? 0) - (b.sites?.length ?? 0) },
  { title: '数据状态', key: 'status', width: 110 },
  { title: '操作', key: 'actions', width: 200 },
]

const STATUS_META: Record<string, { label: string; color: string }> = {
  forbidden: { label: '禁转', color: 'red' },
  system_forbidden: { label: '系统禁转', color: 'red' },
  unsupported: { label: '不支持', color: 'volcano' }, // §59.578: ①不认识∪②获取终态失败
  reviewed: { label: '已审核', color: 'green' },
  pending: { label: '待审核', color: 'blue' },
  incomplete: { label: '配置不完整', color: 'orange' },
  unfetched: { label: '未获取', color: 'default' },
}

function statusLabel(s: string): string {
  return STATUS_META[s]?.label || s
}

function statusColor(s: string): string {
  return STATUS_META[s]?.color || 'default'
}

function onTableChange(pag: { current?: number; pageSize?: number }) {
  if (pag.current) currentPage.value = pag.current
  if (pag.pageSize) pageSize.value = pag.pageSize
  fetchList()
}

function onFilterChange() {
  currentPage.value = 1
  if (selectedClient.value === undefined) selectedPath.value = undefined
  persistFilters()
  fetchList()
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

async function fetchList() {
  loading.value = true
  try {
    const resp = await seedConfigApi.listSeeds({
      client_id: selectedClient.value ?? undefined,
      save_path: selectedPath.value || '',
      // §59.142: radio 值域映射——前端 ready/pending → 后端 true/false（原透传致过滤失效三态同数据）
      ready: readyFilter.value === 'all' ? '' : (readyFilter.value === 'ready' ? 'true' : 'false'),
      // §59.143: 发布页隐藏源站禁转簇
      exclude_forbidden: 'true',
      search: searchText.value,
      page: currentPage.value,
      page_size: pageSize.value,
    })
    tableData.value = ((resp.data?.data?.items || []) as SeedListItem[]).map((it) => ({
      ...it,
      hash: it.hash || `${it.client_id}|${it.name}`,
    }))
    total.value = resp.data?.data?.total || 0
  } catch {
    message.error('加载簇列表失败')
    tableData.value = []
    total.value = 0
  } finally {
    loading.value = false
  }
}

import PublishExecuteModal from './PublishExecuteModal.vue'
import PushTagConfig from './PushTagConfig.vue'

// §59.156 切片 3.5: 选站发布最小闭环（DryRun 预检→确认提交）
const executeOpen = ref(false)
const executeHash = ref('')
// §59.728: 推种分类/标签配置 ref（页面级）
const pushTagCfg = ref<InstanceType<typeof PushTagConfig> | null>(null)
const executeName = ref('')
// §59.485 刀3: 音乐种标记透传（modal 目标站过滤=乌托邦 only）
const executeIsMusic = ref(false)
function openExecute(record: { hash?: string; name?: string; is_music?: boolean }) {
  executeHash.value = record.hash || ''
  executeName.value = record.name || ''
  executeIsMusic.value = !!record.is_music
  executeOpen.value = true
}

// §59.141: 预览种子——ready 行直开 CrossSeedPanel 预览（幂等保存+滚动门槛全套）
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
    // §59.170 BUG-1: client_id 原样传字符串（"PT0"）——原 Number() 转换 NaN→0→''
    // 致面板"重新获取截图/MediaInfo" 400 必填（维护链路 String 兜底只救了维护）
    client_id: record.client_id,
    source_site: record.site_name,
  }
  previewDirect.value = true
  previewPanelOpen.value = true
}

function onPreviewSaved() {
  fetchList()
}

// 引导跳回种子配置页（R3-1 deep-link：自动应用筛选+定位+打开编辑）
function goRefine(record: SeedListItem) {
  router.push({
    path: '/publish/seeds',
    query: {
      client_id: record.client_id,
      save_path: record.save_path,
      name: record.name,
      focus: '1',
    },
  })
}

// 搜索防抖（输入停顿后自动查）
let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(searchText, () => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => onFilterChange(), 400)
})

// §59.612（审计 28 刀1）: 搜索防抖卸载清理——防切页后 400ms 窗口内悬挂触发
onUnmounted(() => {
  if (searchTimer) clearTimeout(searchTimer)
})

onMounted(() => {
  fetchClients()
  fetchList()
})

// --- 映射管理 ---
const groupMappingOpen = ref(false)
const mappings = ref<Array<Record<string, unknown> & { id: number }>>([])
const editMappingOpen = ref(false)
const editingMapping = ref({ id: 0, group_name: '', domain: '', site_name: '' })
const newMapping = reactive({ group_name: '', domain: '', site_name: '' })

const mappingColumns = [
  { title: '制作组', dataIndex: 'group_name', key: 'group_name', width: 120 },
  { title: '域名', dataIndex: 'domain', key: 'domain', ellipsis: true },
  { title: '匹配站点', key: 'matched_site', width: 120 },
  { title: '操作', key: 'actions', width: 120 },
]
const mappingPagination = reactive({
  current: 1,
  pageSize: 20,
  showSizeChanger: true,
  pageSizeOptions: ['20', '50', '100'],
  showTotal: (t: number) => `共 ${t} 条`,
  size: 'small' as const,
})

async function fetchMappings() {
  try {
    const resp = await publishTorrentsApi.listGroupMappings()
    mappings.value = (resp.data?.data?.items || []) as Array<Record<string, unknown> & { id: number }>
  } catch { /* ignore */ }
}

watch(groupMappingOpen, (val) => {
  if (val) fetchMappings()
})

async function addMapping() {
  if (!newMapping.group_name) return
  try {
    await publishTorrentsApi.createGroupMapping({
      groupName: newMapping.group_name,
      domain: newMapping.domain,
      siteName: newMapping.site_name,
    })
    newMapping.group_name = ''
    newMapping.domain = ''
    newMapping.site_name = ''
    fetchMappings()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

function editMapping(record: Record<string, unknown> & { id: number }) {
  editingMapping.value = {
    id: record.id,
    group_name: record.group_name as string,
    domain: record.domain as string,
    site_name: record.site_name as string || '',
  }
  editMappingOpen.value = true
}

async function saveMapping() {
  try {
    await publishTorrentsApi.updateGroupMapping(editingMapping.value.id, {
      groupName: editingMapping.value.group_name,
      domain: editingMapping.value.domain,
      siteName: editingMapping.value.site_name,
    })
    editMappingOpen.value = false
    fetchMappings()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function deleteMapping(id: number) {
  try {
    await publishTorrentsApi.deleteGroupMapping(id)
    fetchMappings()
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

// --- 声明过滤规则管理 ---
const declFilterOpen = ref(false)
const declFilterPatterns = ref<string[]>([])
const declBuiltinCount = ref(0)
const declFilterSaving = ref(false)
const newDeclPattern = ref('')

async function openDeclFilters() {
  try {
    const resp = await publishTorrentsApi.getDeclarationFilters()
    const data = resp.data?.data
    declFilterPatterns.value = data?.custom || []
    declBuiltinCount.value = (data?.builtin || []).length
  } catch { /* ignore */ }
  newDeclPattern.value = ''
  declFilterOpen.value = true
}

function addDeclPattern() {
  const pattern = newDeclPattern.value.trim()
  if (pattern && !declFilterPatterns.value.includes(pattern)) {
    declFilterPatterns.value.push(pattern)
    newDeclPattern.value = ''
  }
}

async function saveDeclFilters() {
  declFilterSaving.value = true
  try {
    await publishTorrentsApi.setDeclarationFilters(declFilterPatterns.value)
    message.success('过滤规则已保存')
    declFilterOpen.value = false
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    declFilterSaving.value = false
  }
}
</script>

<style scoped>
.page-toolbar {
  display: flex;
  align-items: center;
  margin-bottom: 16px;
  flex-wrap: wrap;
  gap: 4px;
  position: sticky;
  top: 0;
  z-index: 10;
  background: #fff;
  padding: 8px 0;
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

<style>
.cluster-row-ready {
  background-color: #f6ffed !important;
}
.cluster-row-pending {
  background-color: #fffbe6 !important;
}
</style>
