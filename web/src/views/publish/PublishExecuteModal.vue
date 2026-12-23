<template>
  <a-modal
    :open="open"
    title="选站发布"
    :footer="null"
    width="760px"
    @update:open="(v: boolean) => emit('update:open', v)"
  >
    <div v-if="!batchResults && !result" class="step-select">
      <a-form layout="vertical">
        <a-form-item label="目标站（点选点亮——多选并行发布）">
          <div style="margin-bottom: 4px">
            <a-button
              size="small"
              @click="toggleSelectAllSites"
            >
              {{ selectedSites.length ? '取消全选' : '全选站点' }}
            </a-button>
          </div>
          <SiteTiles v-model="selectedSites" :sites="tileSites" multiple />
        </a-form-item>
        <a-form-item v-if="selectedSites.length === 1" label="条件标签人工勾选（auto:false——人工确认后进入）">
          <a-select
            v-model:value="tagOverrides"
            mode="multiple"
            style="width: 100%"
            placeholder="留空=纯自动推断"
            :options="conditionalTagOptions"
          />
        </a-form-item>
      </a-form>
      <div class="actions">
        <a-button
          v-if="selectedSites.length === 1"
          :disabled="loading"
          :loading="loading"
          @click="runDryRun"
        >
          预检（不落站·仅组装校验）
        </a-button>
        <a-button :disabled="!selectedSites.length || loading" type="primary" :loading="loading" @click="runBatch">
          {{ loading ? '发布中…' : `发布（${selectedSites.length || 0} 站）` }}
        </a-button>
      </div>
    </div>

    <div v-if="batchRunning" class="step-result">
      <!-- §59.778: 一种多站全量并行=全部在途=等跑完最安全（用户定案——
           无停止需求·停止收益恒 0）。等待中断/超时后端照常完成落库·结果见发布日志。 -->
      <PublishProgressPanel
        :progress="{ done: 0, total: batchTotal, currentTitle: `并行发布 ${batchTotal} 站·等待结果` }"
        :results="[]"
        row-mode="site"
      />
    </div>

    <div v-if="batchResults" class="step-result">
      <PublishProgressPanel :results="batchResults" row-mode="site" @done="emit('update:open', false)" />
    </div>

    <div v-else-if="result" class="step-result">
      <a-alert
        :type="alertType"
        :message="alertTitle"
        :description="result?.message || undefined"
        show-icon
        style="margin-bottom: 12px"
      />
      <template v-if="result?.pre_audit">
        <h4>官方预检明细</h4>
        <div v-for="(d, i) in result.pre_audit.details || []" :key="i" class="pa-detail" :class="d.level?.toLowerCase()">
          <a-tag :color="d.level === 'ERROR' ? 'red' : d.level === 'WARNING' ? 'orange' : 'green'">{{ d.level }}</a-tag>
          <span class="code">{{ d.errorCode }}</span> {{ d.message }}
        </div>
        <p v-if="!((result?.pre_audit?.details ?? []).length)" class="muted">零明细（满分通过）</p>
      </template>
      <h4 style="margin-top: 12px">表单组装（{{ Object.keys(result?.form || {}).length }} 域）</h4>
      <div class="form-grid">
        <div v-for="(v, k) in result?.form" :key="k" class="kv" :title="`${k} = ${String(v).slice(0, 80)}`">
          <span>{{ result?.form_labels?.[k] || k }}</span><b>{{ valueLabel(k, String(v)) }}</b>
        </div>
      </div>
      <p v-if="result?.tags?.length" class="muted">标签投递：{{ result.tags.map((v, i) => result?.tags_labels?.[i] || v).join('、') }}</p>

      <!-- §59.166 LocalAudit 内部规范提示（advisory——与幸运预检并列的信息源） -->
      <template v-if="result?.local_audit?.length">
        <h4>内部规范提示（不阻塞）</h4>
        <div v-for="(la, i) in result.local_audit" :key="i" class="pa-detail warn">
          <a-tag color="orange">WARN</a-tag>
          <span class="code">{{ auditCodeName(la.code) }}</span> {{ la.message }}
        </div>
      </template>
      <div class="actions">
        <a-button @click="reset">返回重选</a-button>
        <a-button
          v-if="result?.status === 'dry_run_ok' && result?.pre_audit?.passed"
          type="primary"
          :loading="loading"
          @click="runSubmit"
        >
          确认提交（上传+加种）
        </a-button>
        <a-button v-else-if="result?.status === 'dry_run_ok'" disabled>预检未通过——修正后重试</a-button>
      </div>
    </div>
  </a-modal>
</template>

<script setup lang="ts">
import SiteTiles from './SiteTiles.vue'
import PublishProgressPanel from './PublishProgressPanel.vue'
import { computed, ref, watch } from 'vue'
import { message } from 'ant-design-vue'
import client from '@/api/client'
import { executeApi, formConfigApi, type ExecuteResult, type PublishTarget } from '@/api/formConfig'

// §59.728: pushConfig 页面级推种分类/标签透传（一种多站页面 toolbar 配置）
const props = defineProps<{ open: boolean; infoHash: string; seedName?: string; isMusic?: boolean; pushConfig?: { pushCategory: string; pushTags: string[] } }>()
const emit = defineEmits<{ (e: 'update:open', v: boolean): void; (e: 'done'): void }>()

const targets = ref<PublishTarget[]>([])
const conditionalTagOptions = ref<{ label: string; value: string }[]>([])
const selectedSites = ref<string[]>([])

// §59.166: SiteTiles 公共组件（has_pre_audit→hasPreAudit 适配）
// §59.485 刀3: 音乐种目标站过滤——乌托邦 only（唯一音乐目标站·后端
// executor 分流双重收口·前端过滤为体验层防选错站）
// §59.535 刀5: 簇已有站（三面并集）——目标站置灰+「已有」标记（无需重复发布）
const coveredSites = ref<string[]>([])
async function fetchCoveredSites() {
  if (!props.infoHash) return
  try {
    const res = await client.get('/publish/seeds/covered-sites', { params: { hash: props.infoHash } })
    coveredSites.value = res.data?.data?.sites || []
  } catch {
    coveredSites.value = [] // 判据失败保守放行（发布链自有 dedup 防线）
  }
}
const tileSites = computed(() => {
  const list = props.isMusic ? targets.value.filter(t => t.name === '乌托邦') : targets.value
  const covered = new Set(coveredSites.value)
  return list.map(t => ({ name: t.name, hasPreAudit: t.has_pre_audit, covered: covered.has(t.name) }))
})
// §59.680 附二：全选/取消全选可发布站点（用户需求：未选=全选·已选=取消）。
function toggleSelectAllSites() {
  if (selectedSites.value.length > 0) {
    selectedSites.value = []
  } else {
    // §59.778: 全选=可发布站点——排除 §59.535 covered 置灰站（不可点选不应被全选带入）
    selectedSites.value = tileSites.value.filter(t => !t.covered).map(t => t.name)
  }
}

const batchResults = ref<Array<{ site: string; status: string; message?: string; url?: string }> | null>(null)
const tagOverrides = ref<string[]>([])
const loading = ref(false)
const result = ref<ExecuteResult | null>(null)

// §59.312: 内部规范 code → 中文短名（人工预检可读；原 code 悬浮 title 保留）
const AUDIT_CODE_NAMES: Record<string, string> = {
  // §59.504: 规则 12→6（删 6 条见 docs/31）——翻译表同步
  LOCAL_MEDIUM_UNMAPPED: '媒介未映射',
  LOCAL_STANDARD_UNMAPPED: '规格未映射',
  LOCAL_AUDIO_UNMAPPED: '音频未映射',
  LOCAL_TAG_OVERRIDE_NO_EVIDENCE: '标签改判无据',
  LOCAL_IMAGES_INSUFFICIENT: '图量不足',
  LOCAL_BANNED_GROUP: '禁发布组',
}
const auditCodeName = (code: string): string => AUDIT_CODE_NAMES[code] || code

// §59.310: 表单值可读化——下拉域显示站方 label（form_labels 尾段），文本域原值
const valueLabel = (field: string, value: string): string => {
  const fl = result.value?.form_labels?.[field]
  if (fl) {
    const idx = fl.indexOf(' · ')
    if (idx >= 0) return fl.slice(idx + 3)
  }
  return value.length > 40 ? value.slice(0, 40) : value
}

watch(
  () => props.open,
  async (v) => {
    if (v) {
      result.value = null
      batchResults.value = null
      selectedSites.value = []
      tagOverrides.value = []
      try {
        const res = await executeApi.targets()
        targets.value = res.data?.data ?? []
      } catch {
        targets.value = []
      }
      fetchCoveredSites() // §59.535 刀5: 簇已有站（置灰判据·并行不阻塞）
      conditionalTagOptions.value = []
    }
  },
)

const targetSite = computed(() => selectedSites.value[0] ?? '')

watch(targetSite, async (site) => {
  tagOverrides.value = []
  if (!site) return
  try {
    const res = await formConfigApi.get(site)
    const cfg = res.data?.data?.config
    const tags = cfg?.value_mappings?.tags ?? []
    conditionalTagOptions.value = tags
      .filter((t) => t.auto === false && t.standard_keys?.length)
      .map((t) => ({ label: `${t.label}（${t.standard_keys![0]}）`, value: t.standard_keys![0] }))
  } catch {
    conditionalTagOptions.value = []
  }
})

async function runDryRun() {
  loading.value = true
  try {
    const res = await executeApi.execute(props.infoHash, targetSite.value, {
      dryRun: true,
      tagOverrides: tagOverrides.value,
    })
    result.value = res.data?.data?.result ?? null
  } catch (e) {
    message.error(String(e))
  } finally {
    loading.value = false
  }
}

// §59.513 附: 一种多站停止等待——abort 只砍前端等待·后端 Background
// ctx 照常跑完全部站并落库（已发出的请求不可撤回·发布日志可查结果）
const batchRunning = ref(false)
// §59.778: total 快照——防发布中重开弹窗 selectedSites 复位竞态（1/0 显示）
const batchTotal = ref(0)
async function runBatch() {
  loading.value = true
  batchRunning.value = true
  batchTotal.value = selectedSites.value.length
  try {
    const res = await client.post('/publish/seeds/execute-batch', {
      info_hash: props.infoHash,
      target_sites: selectedSites.value,
      tag_overrides: tagOverrides.value,
      push_category: props.pushConfig?.pushCategory || '',
      push_tags: props.pushConfig?.pushTags || [],
    }, { timeout: 600000 })
    batchResults.value = res.data?.data?.results ?? []
    emit('done')
  } catch (e) {
    const err = e as { response?: { data?: { message?: string } } }
    if (err?.response) {
      // 服务端拒绝（早期校验/空集 40004 等）——零站启动，如实报错
      message.error(err.response.data?.message || String(e))
    } else {
      // 超时/网络中断——后端 Background 预算照常跑完全部站并落库
      message.warning('等待中断——已发出的发布会继续完成，结果见发布日志')
    }
  } finally {
    loading.value = false
    batchRunning.value = false
  }
}

const okCount = computed(() => (batchResults.value ?? []).filter((r) => r.status === 'pushed' || r.status === 'pushed_existing').length)
const existCount = computed(() => (batchResults.value ?? []).filter((r) => r.status === 'existing' || r.status === 'duplicate').length)
const failCount = computed(() => {
  const rs = batchResults.value ?? []
  return rs.length - okCount.value - existCount.value
})



async function runSubmit() {
  loading.value = true
  try {
    const res = await executeApi.execute(props.infoHash, targetSite.value, {
      dryRun: false,
      tagOverrides: tagOverrides.value,
    })
    result.value = res.data?.data?.result ?? null
    if (result.value && ['uploaded', 'pushed', 'uploaded_existing', 'pushed_existing', 'existing'].includes(result.value.status)) {
      message.success(`发布成功：${result.value.target_torrent_url || result.value.status}`)
      emit('done')
    }
  } catch (e) {
    message.error(String(e))
  } finally {
    loading.value = false
  }
}

function reset() {
  result.value = null
}

const alertType = computed(() => {
  if (!result.value) return 'info'
  const s = result.value.status
  if (s === 'pushed' || s === 'uploaded') return 'success'
  if (s === 'pushed_existing' || s === 'uploaded_existing') return 'info'
  if (s === 'dry_run_ok') return result.value.pre_audit?.passed ? 'success' : 'warning'
  return 'error'
})
const alertTitle = computed(() => {
  if (!result.value) return ''
  const s = result.value.status
  const pa = result.value.pre_audit
  if (s === 'pushed') return '已发布+已加种'
  if (s === 'uploaded') return '已上传（加种未确认）'
  if (s === 'dry_run_ok') {
    if (!pa) return '预检完成（该站无官方预检接口，仅本地组装校验）'
    return `预检${pa.passed ? '通过' : '未通过'}${pa.totalScore > 0 ? `（${pa.totalScore} 分）` : ''}`
  }
  return `失败：${s}`
})
</script>

<style scoped>
.actions { display: flex; gap: 8px; justify-content: flex-end; margin-top: 12px; }
.form-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 4px 16px; font-size: 12px; }
.kv span { color: #888; margin-right: 8px; }
.kv b { font-weight: 500; word-break: break-all; }
.pa-detail { font-size: 12px; margin: 2px 0; }
.pa-detail .code { color: #c62828; font-family: monospace; margin-right: 4px; }
.muted { color: #888; font-size: 12px; }
h4 { margin: 8px 0 4px; }
</style>
