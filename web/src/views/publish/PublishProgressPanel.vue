<template>
  <div class="pp-panel">
    <!-- 进度态（一站多种轮询任务） -->
    <template v-if="progress">
      <a-progress :percent="percent" :format="() => `${progress?.done ?? 0}/${progress?.total ?? 0}`" status="active" />
      <p class="pp-current">
        <!-- §59.778: site 行模式（一种多站并行）直显 currentTitle——
             「正在发布 N+1/M」是串行颗语境，并行态渲染为视觉矛盾 -->
        <template v-if="rowMode === 'site'">
          {{ progress.currentTitle || `并行发布 ${progress.total} 站·等待结果` }}
        </template>
        <template v-else>
          正在发布 {{ progress.done + 1 }}/{{ progress.total }}
          <span v-if="progress.currentTitle">：{{ progress.currentTitle }}</span>
        </template>
        <a-spin size="small" style="margin-left: 8px" />
      </p>
      <!-- §59.513: graceful 停止（§59.495 批量获取同款——站点故障/网络
           问题时干等全部失败的逃生口；当前颗完整执行完后终止） -->
      <div v-if="stopRequested !== undefined" style="margin-top: 12px">
        <a-popconfirm title="停止后不再开始下一颗，当前种子将完整执行完。确定停止？" @confirm="emit('stop')">
          <a-button danger :loading="stopRequested">停止批量发布</a-button>
        </a-popconfirm>
      </div>
    </template>

    <!-- 完成态（一种多站/一站多种共用） -->
    <template v-else>
      <a-alert :type="alertType" show-icon style="margin-bottom: 12px">
        <template #message>
          <span style="font-size: 15px; font-weight: 600">
            发布成功 {{ okCount }}<span v-if="rowMode === 'site'"> 站</span><span v-else> 种</span><span v-if="existCount"> · 已存在 {{ existCount }}</span><span v-if="skipCount"> · 跳过 {{ skipCount }}<span v-if="rowMode === 'site'"> 站</span><span v-else> 种</span></span><span v-if="failCount"> · 失败 {{ failCount }}</span>
          </span>
        </template>
        <template #description>
          <!-- §59.505: 弹窗只列失败行（成功项汇总计数+发布日志页查看——
               全列成功行是噪声·用户定案）；全成功时零明细最干净 -->
          <!-- §59.546: skipped 可见性修复——Hatfields 案：skipped 曾是幽灵终态
               （三个汇总数字+明细+日志全不可见）→ 弹窗误显「全部成功」 -->
          <template v-if="attentionRows.length">失败明细（{{ attentionRows.length }}）——成功项详情见发布日志</template>
          <!-- §59.769〔V-2002-04〕: 跳过二分——站上已有（覆盖判据）vs 站点
               熔断冷却（需提示恢复时间/重置——非「无需重发」） -->
          <template v-else-if="circuitSkipCount && !otherSkipCount">发布完成 · {{ circuitSkipCount }}<span v-if="rowMode === 'site'"> 站</span><span v-else> 种</span>=站点熔断冷却中（到期自动恢复或手动重置——非站上已有）</template>
          <!-- §59.770〔V-2004-01②〕: 计数显式拆分——原「跳过 N + 熔断 M」
               的 N 含 M 被读成 N+M（审计实证 1+1 显示「跳过 2 + 熔断 1」） -->
          <template v-else-if="skipCount">全部成功 · 站上已有跳过 {{ otherSkipCount }}<span v-if="rowMode === 'site'"> 站</span><span v-else> 种</span><span v-if="circuitSkipCount"> + 熔断 {{ circuitSkipCount }}</span>——站上已有部分无需重发<span v-if="circuitSkipCount">、熔断部分到期自动恢复</span></template>
          <template v-else>全部成功——详情见发布日志</template>
        </template>
      </a-alert>
      <div v-for="(r, i) in attentionRows" :key="i" class="pp-row">
        <template v-if="rowMode === 'site'">
          <a-tag :color="rowColor(r.status)">{{ r.site || r.title }}</a-tag>
          <span>{{ rowLabel(r.status) }}</span>
        </template>
        <template v-else>
          <span class="pp-title">{{ r.title || r.info_hash }}</span>
          <a-tag :color="rowColor(r.status)" style="margin: 0 8px">{{ rowLabel(r.status) }}</a-tag>
        </template>
        <span v-if="r.message" class="pp-muted">{{ r.message.slice(0, 80) }}</span>
        <a v-if="r.url" :href="r.url" target="_blank" style="font-size: 12px">详情</a>
      </div>
      <div class="pp-actions">
        <a-button @click="$router.push('/publish/logs')">查看发布日志</a-button>
        <a-button type="primary" @click="emit('done')">完成</a-button>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
// §59.166 PublishProgressPanel 发布进度/汇总公共组件（一种多站 Modal 完成态 +
// 一站多种弹窗进度态/完成态——§59.163 三分类交互统一）。
export interface PPResultRow {
  info_hash?: string
  title?: string
  site?: string
  status: string
  message?: string
  url?: string
}

const props = withDefaults(defineProps<{
  progress?: { done: number; total: number; currentTitle?: string } | null
  results: PPResultRow[]
  rowMode: 'site' | 'seed'
  /** §59.513: 传入即启用停止按钮（undefined 不显示——一种多站并行态
   * 不适用 graceful 单串行语义）；loading 态由父层轮询 stop_requested 驱动。
   * §59.778 修复：Vue Boolean prop 缺席默认 false 而非 undefined——
   * 「不传=不显示」设计从未生效（两弹窗按钮恒显的运行时根因）；
   * withDefaults 显式 default: undefined 才能缺席为 undefined。 */
  stopRequested?: boolean
}>(), { stopRequested: undefined })

const emit = defineEmits<{ (e: 'done'): void; (e: 'stop'): void }>()

const percent = computed(() => {
  if (!props.progress) return 0
  return Math.round((props.progress.done / Math.max(props.progress.total, 1)) * 100)
})

const okStatuses = ['pushed', 'pushed_existing']
const existStatuses = ['duplicate', 'existing']
// §59.535 刀6 联合回归 P1: skipped=站上已有·主动跳过（覆盖判据）——正常终态
// 非失败（首版误入 attentionRows 失败明细区+alertType 警告色双错）。
const skipStatuses = ['skipped', 'site_paused'] // §59.768: 熔断拦截=跳过语义（灰显非红显）
const okCount = computed(() => props.results.filter(r => okStatuses.includes(r.status)).length)
// §59.546: skipped 计数可见性（Hatfields 案——幽灵终态修复）
const skipCount = computed(() => props.results.filter(r => skipStatuses.includes(r.status)).length)
// §59.769〔V-2002-04〕: 熔断跳过独立计数〔汇总区分两种跳过语义〕
const circuitSkipCount = computed(() => props.results.filter(r => r.status === 'site_paused').length)
const otherSkipCount = computed(() => skipCount.value - circuitSkipCount.value)
const existCount = computed(() => props.results.filter(r => existStatuses.includes(r.status)).length)
const failCount = computed(() => props.results.filter(r => r.status === 'failed').length)
// §59.505: 明细只列需关注行=failed+未知状态（ok/exist 之外的防御集合）——
// 成功/已存在是正常终态（§59.502 定案），汇总计数已表达，详情走发布日志页
const attentionRows = computed(() =>
  props.results.filter(r => !okStatuses.includes(r.status) && !existStatuses.includes(r.status) && !skipStatuses.includes(r.status)),
)
// §59.770〔V-2004-01①〕: 纯熔断批次〔零成功零失败仅拦截〕用 warning——
// 原恒 success 致「发布成功 0 站+全部成功」绿色误导（审计实证）
const alertType = computed(() => {
  if (attentionRows.value.length > 0) return 'warning'
  if (circuitSkipCount.value > 0 && okCount.value === 0) return 'warning'
  return 'success'
})

const STATUS_LABEL: Record<string, string> = {
  pushed: '发布成功', pushed_existing: '已推种', duplicate: '站上已有', existing: '站上已有', failed: '失败',
  skipped: '站上已有·跳过', // §59.535 刀6: 覆盖判据跳过终态
  site_paused: '站点熔断·跳过', // §59.769〔V-2002-04〕: 熔断冷却拦截（灰显）
}
function rowLabel(st: string): string {
  return STATUS_LABEL[st] || st
}
function rowColor(st: string): string {
  if (okStatuses.includes(st)) return 'success'
  if (existStatuses.includes(st)) return 'warning'
  // §59.769〔V-2002-04〕: 熔断拦截=灰显跳过语义（原兜底 error 红显误导
  // ——审计 V-2002-04「绿色成功+站上已有文案」双重误导的一半）
  if (skipStatuses.includes(st)) return 'default'
  return 'error'
}
</script>

<style scoped>
.pp-current {
  margin: 8px 0 0;
  color: #555;
}
.pp-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 0;
  border-bottom: 1px dashed #f0f0f0;
}
.pp-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.pp-muted {
  color: #999;
  font-size: 12px;
}
.pp-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 16px;
}
</style>
