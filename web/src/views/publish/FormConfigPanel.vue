<template>
  <div class="form-config-panel">
    <h3>发布表单配置</h3>
    <p class="hint">HTML 上传半自动：粘贴发布页源码 → 解析草稿 → diff 确认 → 落库（唯一写入路径）</p>

    <div class="grid">
      <!-- 左：HTML 上传 -->
      <div class="card">
        <h3>① 上传发布页 HTML</h3>
        <p class="hint">浏览器打开目标站 upload.php → 另存/查看源码 → 粘贴。原文即弃不落库。</p>
        <input type="file" accept=".html,.htm" @change="onFile">
        <textarea v-model="html" rows="8" placeholder="或粘贴 HTML 源码…" />
        <button class="btn primary" :disabled="!html || parsing" @click="doParse">
          {{ parsing ? '解析中…' : '② 解析 + Diff' }}
        </button>
      </div>

      <!-- 右：当前配置只读 -->
      <div class="card">
        <h3>当前配置</h3>
        <template v-if="current">
          <div class="kv"><span>enabled</span><b>{{ current.enabled }}</b></div>
          <div class="kv"><span>framework</span><b>{{ current.framework || '—' }}</b></div>
          <div class="kv"><span>pre_audit_url</span><b>{{ current.pre_audit_url || '—' }}</b></div>
          <!-- §59.422 附三：仅 form_fields.uplver 存在显示（对齐 offer 开关 §59.421 模式）——
               无 uplver 站（慕雪阁/星陨阁/冬樱）不显示无效开关 -->
          <div v-if="current.form_fields?.uplver" class="kv">
            <span>匿名发布</span>
            <a-switch
              :checked="current.anonymous || false"
              checked-children="匿名"
              un-checked-children="实名"
              @change="(v: boolean) => setAnonymous(v)"
            />
            <small>站点默认——勾选后该站发布默认匿名（uplver）</small>
          </div>
          <div v-if="current.form_fields?.offer" class="kv">
            <span>候选发布</span>
            <a-switch
              :checked="current.offer || false"
              checked-children="候选"
              un-checked-children="直发"
              @change="(v: boolean) => setOffer(v)"
            />
            <small>站点默认——勾选后该站发布提交候选区（{{ current.form_fields.offer }}）；默认直发</small>
          </div>
          <div class="kv">
            <span>发布间隔</span>
            <a-input-number
              v-model:value="intervalSeconds"
              :min="1"
              :max="60"
              size="small"
              style="width: 76px"
              :disabled="intervalSaving"
              @change="saveInterval"
            />
            <small>秒——一站多种批量发布种间间隔（连续上传节奏拟人）</small>
          </div>
          <div v-for="(field, domain) in current.form_fields" :key="domain" class="kv">
            <span>{{ domain }}</span><b>{{ field }}</b>
            <small v-if="current.value_mappings?.[domain]?.length">{{ current.value_mappings[domain].length }} 项</small>
          </div>
        </template>
        <p v-else class="hint">未配置（新站首次接入——解析后全量为新增项）</p>
      </div>
    </div>

    <!-- diff 三分类 -->
    <div v-if="diffs" class="card diff-card full">
      <h3>③ Diff 确认<span v-if="diffs.length" class="badge">{{ diffs.length }}</span></h3>
      <p class="hint">matched 已自动校准不显示；added=待标注（standard_keys 空）；changed=改版/语义错位信号；keys_drift=键层分歧（§59.690 提示性·不影响落库继承）</p>
      <table v-if="diffs.length" class="diff-table">
        <thead>
          <tr><th>域</th><th>类型</th><th>Label</th><th>现值</th><th>新值</th><th>语义</th></tr>
        </thead>
        <tbody>
          <tr v-for="(d, i) in diffs" :key="i" :class="d.kind">
            <td>{{ d.domain }}</td>
            <td><span class="kind" :class="d.kind">{{ kindLabel(d.kind) }}</span></td>
            <td>{{ d.label }}<small v-if="d.field_rename">{{ d.field_rename }}</small></td>
            <td>{{ d.current_value || '—' }}</td>
            <td>{{ d.draft_value || '—' }}</td>
            <td>
              <span v-if="d.current_keys?.length">{{ d.current_keys.join(', ') }}</span>
              <span v-else-if="d.kind === 'added'" class="warn">待标注</span>
              <span v-else>—</span>
              <!-- §59.690: drift 两文案（cv 空=弱提示「有意留空请确认」/非空=强提示「键错位」） -->
              <span v-if="d.kind === 'keys_drift'" class="drift-advice">
                <template v-if="d.current_keys?.length">→ 词条库建议 {{ d.draft_keys?.join(', ') }}（配置错位）</template>
                <template v-else>→ 词条库建议 {{ d.draft_keys?.join(', ') }}（未配置键——请确认是否有意留空〔站方专属标签〕）</template>
              </span>
              <span v-if="d.auto_false" class="badge auto">auto:false</span>
            </td>
          </tr>
        </tbody>
      </table>
      <!-- §59.690: drift-only 特殊态（label/value 全对齐·仅键层提示） -->
      <p v-else-if="driftOnly" class="ok">✓ 站方表单对齐（label/value 层零差异）——键层 {{ diffs.length }} 条分歧提示（§59.690 提示性·不阻塞归零）</p>
      <p v-else class="ok">✓ 全部匹配（基线校准通过——无变化无新增）</p>
      <button v-if="diffs.length >= 0 && merged" class="btn primary" @click="doApply">
        ④ 确认落库（{{ mergedSummary }}）
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { message } from 'ant-design-vue'
import { sitesApi } from '@/api/sites'
import { formConfigApi, type FormConfigDiffItem, type PublishFormConfig } from '@/api/formConfig'

// §59.157: 站点详情页嵌入面板（仅 is_target 站渲染——发布语义=目标站）
// siteName 可选：site.name 加载期可能 undefined（严格模式 vue-tsc -b）
const props = defineProps<{ siteName?: string }>()

const current = ref<PublishFormConfig | null>(null)
const html = ref('')
const parsing = ref(false)
const diffs = ref<FormConfigDiffItem[] | null>(null)
const merged = ref<PublishFormConfig | null>(null)

onMounted(() => {
  if (props.siteName) {
    loadCurrent()
    loadInterval()
  }
})

async function loadCurrent() {
  diffs.value = null
  merged.value = null
  if (!props.siteName) return
  const res = await formConfigApi.get(props.siteName)
  current.value = res.data?.data?.config ?? null
}

function onFile(e: Event) {
  const f = (e.target as HTMLInputElement).files?.[0]
  if (!f) return
  const reader = new FileReader()
  reader.onload = () => (html.value = String(reader.result ?? ''))
  reader.readAsText(f)
}

// §59.166 一站多种：发布间隔（sites.publish_interval_seconds——滚轮 1-60 默认 1）
const intervalSeconds = ref(1)
const intervalSaving = ref(false)
let siteId: number | null = null

async function loadInterval() {
  try {
    const res = await sitesApi.list(1, 200)
    const s = (res.data?.data?.items || []).find((x: { name?: string }) => x.name === props.siteName)
    if (s) {
      siteId = (s as { id: number }).id
      intervalSeconds.value = (s as { publish_interval_seconds?: number }).publish_interval_seconds || 1
    }
  } catch { /* 站点列表加载失败保持默认 */ }
}

async function saveInterval() {
  if (siteId == null || intervalSaving.value) return
  intervalSaving.value = true
  try {
    await sitesApi.update(siteId, { publishIntervalSeconds: intervalSeconds.value } as never)
  } finally {
    intervalSaving.value = false
  }
}

async function setAnonymous(v: boolean) {
  if (!current.value || !props.siteName) return
  const res = await formConfigApi.setAnonymous(props.siteName, v)
  current.value = { ...current.value, anonymous: v }
  if (res.data?.data?.warning) {
    console.warn('[setAnonymous]', res.data.data.warning)
  }
}

async function setOffer(v: boolean) {
  if (!current.value || !props.siteName) return
  const res = await formConfigApi.setOffer(props.siteName, v)
  current.value = { ...current.value, offer: v }
  if (res.data?.data?.warning) {
    console.warn('[setOffer]', res.data.data.warning)
  }
}

async function doParse() {
  parsing.value = true
  try {
    if (!props.siteName || !html.value) return
    const res = await formConfigApi.parse(props.siteName, html.value)
    diffs.value = res.data?.data?.diffs ?? []
    merged.value = res.data?.data?.merged ?? null
    html.value = '' // 即弃
  } catch (e: any) {
    // §59.270: 解析失败必须可见（此前无 catch——422/5xx/超时全部静默吞掉，
    // "没反应+原文框不清空"形态；常见 422=粘贴的非发布表单页/登录页源码）
    // §59.607 案A: 读序修正——e.message 为主路径（拦截器已把 body.message
    // 提取为 Error.message·旧 error 键第一优先是运行时死分支·保留兜底过渡）
    message.error('解析失败：' + (e?.message || e?.response?.data?.message || e?.response?.data?.error || '未知错误'))
  } finally {
    parsing.value = false
  }
}

async function doApply() {
  if (!merged.value) return
  if (!props.siteName) return
  try {
    await formConfigApi.apply(props.siteName, merged.value, 'HTML 上传 diff 确认')
    await loadCurrent()
    diffs.value = null
    merged.value = null
  } catch (e: any) {
    // §59.607 案A: 读序修正（同上——e.message 主路径）
    message.error('落库失败：' + (e?.message || e?.response?.data?.message || e?.response?.data?.error || '未知错误'))
  }
}

const mergedSummary = computed(() => {
  if (!merged.value?.form_fields) return ''
  const domains = Object.keys(merged.value.form_fields)
  let values = 0
  for (const v of Object.values(merged.value.value_mappings ?? {})) values += v.length
  return `${domains.length} 域 ${values} 值`
})

function kindLabel(k: string) {
  return { changed: '改版/错位', added: '新增', removed: '删除', renamed: '文案微调', keys_drift: '键分歧' }[k] ?? k
}

// §59.690: drift-only 判定（全部 diff 项都是键层提示——label/value 零差异）
const driftOnly = computed(() => (diffs.value?.length ?? 0) > 0 && diffs.value!.every((d) => d.kind === 'keys_drift'))
</script>

<style scoped>
.form-config-panel { margin-top: 24px; }

.hint { color: #888; font-size: 12px; margin: 4px 0 12px; }
.toolbar { display: flex; gap: 8px; margin-bottom: 16px; }
.site-select { min-width: 200px; }
.grid { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; }
.card { border: 1px solid #ddd; border-radius: 8px; padding: 12px; margin-bottom: 16px; }
.card h3 { margin: 0 0 8px; }
.card textarea { width: 100%; margin: 8px 0; font-family: monospace; font-size: 11px; }
.kv { display: flex; gap: 8px; align-items: baseline; padding: 2px 0; font-size: 13px; }
.kv span { color: #888; min-width: 110px; }
.kv small { color: #aaa; }
.diff-card.full { grid-column: 1 / -1; }
.diff-card table { width: 100%; border-collapse: collapse; font-size: 12px; }
.diff-card th, .diff-card td { border: 1px solid #eee; padding: 4px 8px; text-align: left; }
.diff-card td small { color: #888; display: block; }
tr.keys_drift td { background: #fffde7; } /* §59.690: 键层提示黄白底 */
tr.changed td { background: #fff8e1; }
tr.renamed td { background: #f3f9ff; }
tr.added td { background: #e8f5e9; }
tr.removed td { background: #fbe9e7; }
.kind { font-weight: 600; }
.kind.changed { color: #f57f17; }
.kind.keys_drift { color: #b08800; } /* §59.690 */
.drift-advice { display: block; color: #b08800; font-size: 11px; margin-top: 2px; }
.kind.renamed { color: #1565c0; }
.kind.added { color: #2e7d32; }
.kind.removed { color: #c62828; }
.warn { color: #f57f17; }
.badge { background: #eee; border-radius: 8px; padding: 1px 8px; font-size: 11px; margin-left: 8px; }
.badge.auto { background: #ffe0b2; }
.btn { padding: 6px 16px; border-radius: 6px; border: 1px solid #ccc; background: #fff; cursor: pointer; }
.btn.primary { background: #1976d2; color: #fff; border-color: #1976d2; }
.btn:disabled { opacity: 0.5; cursor: not-allowed; }
.ok { color: #2e7d32; }
</style>
