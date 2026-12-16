<template>
  <div>
    <a-page-header :title="subscription.name || t('subscription.subscriptionDetail')" @back="$router.push('/subscriptions')" />

    <a-spin :spinning="loading">
      <a-descriptions bordered :column="2" style="margin-bottom: 24px">
        <a-descriptions-item :label="t('common.name')">{{ subscription.name }}</a-descriptions-item>
        <a-descriptions-item :label="t('common.site')">{{ subscription.siteName }}</a-descriptions-item>
        <a-descriptions-item :label="t('subscription.rssAddress')" :span="2">{{ ((subscription.urls || []) as string[]).join(', ') }}</a-descriptions-item>
        <a-descriptions-item :label="t('subscription.cronExpression')">{{ subscription.cron }}</a-descriptions-item>
        <a-descriptions-item :label="t('common.status')">
          <a-badge :status="subscription.enabled ? 'success' : 'default'" :text="subscription.enabled ? t('common.enabled') : t('common.disabled')" />
          <a-tag v-if="subscription.paused" color="orange" style="margin-left: 8px">{{ subscription.pauseReason || t('subscription.paused') }}</a-tag>
        </a-descriptions-item>
        <a-descriptions-item :label="t('common.createdAt')">{{ formatTime(subscription.createdAt) }}</a-descriptions-item>
        <a-descriptions-item :label="t('common.updatedAt')">{{ formatTime(subscription.updatedAt) }}</a-descriptions-item>
      </a-descriptions>

      <a-tabs v-model:active-key="activeTab">
        <a-tab-pane key="config" :tab="t('subscription.config')">
          <a-form :model="configForm" layout="vertical" style="max-width: 640px">
            <a-form-item :label="t('common.name')" name="name" :rules="[{ required: true, message: t('common.nameRequired') }]">
              <a-input v-model:value="configForm.name" />
            </a-form-item>
            <a-form-item :label="t('subscription.rssAddress')">
              <a-textarea v-model:value="configForm.urls" :rows="3" :placeholder="t('subscription.rssUrlPerLineShort')" />
            </a-form-item>
            <a-form-item :label="t('subscription.cronExpression')">
              <a-input v-model:value="configForm.cron" :placeholder="t('subscription.cronExample')" />
            </a-form-item>

            <a-divider>{{ t('subscription.downloaderSettings') }}</a-divider>
            <a-form-item :label="t('downloader.title')" name="clientId">
              <a-select v-model:value="configForm.clientId" :placeholder="t('subscription.selectDownloader')" :loading="downloadersLoading" allow-clear>
                <a-select-option v-for="d in downloaders" :key="d.id" :value="d.id">
                  {{ d.name }}（{{ d.type }}）
                </a-select-option>
              </a-select>
            </a-form-item>
            <a-form-item :label="t('subscription.savePathHint')">
              <a-input v-model:value="configForm.savePath" placeholder="/downloads/..." />
            </a-form-item>
            <a-form-item :label="t('subscription.categoryLabel')">
              <a-input v-model:value="configForm.category" :placeholder="t('subscription.categoryPlaceholder')" />
            </a-form-item>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item :label="t('subscription.addPaused')">
                  <a-switch v-model:checked="configForm.addPaused" />
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item :label="t('subscription.autoTmm')">
                  <a-switch v-model:checked="configForm.autoTmm" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-form-item :label="t('subscription.tagsLabel')">
              <a-select v-model:value="configForm.tags" mode="tags" :placeholder="t('subscription.tagsPlaceholder')" style="width: 100%" />
            </a-form-item>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item :label="t('subscription.uploadLimit')">
                  <a-input-number v-model:value="configForm.uploadLimitKb" :min="0" style="width: 100%" :placeholder="t('subscription.noLimit')" />
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item :label="t('subscription.downloadLimit')">
                  <a-input-number v-model:value="configForm.downloadLimitKb" :min="0" style="width: 100%" :placeholder="t('subscription.noLimit')" />
                </a-form-item>
              </a-col>
            </a-row>

            <a-divider>{{ t('subscription.scrapeOptions') }}</a-divider>
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item :label="t('subscription.freeOnly')">
                  <a-switch v-model:checked="configForm.scrapeFree" />
                  <div style="color:#999;font-size:12px;margin-top:4px">{{ t('subscription.freeOnlyHint') }}</div>
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item :label="t('subscription.scrapeHrLabel')">
                  <a-switch v-model:checked="configForm.scrapeHr" />
                  <div style="color:#999;font-size:12px;margin-top:4px">{{ t('subscription.scrapeHrHint') }}</div>
                </a-form-item>
              </a-col>
            </a-row>

            <!-- §59.713: 时效门+官种门 -->
            <a-row :gutter="16">
              <a-col :span="12">
                <a-form-item :label="t('subscription.publishTimeGate')">
                  <a-input-number v-model:value="configForm.publishedWithinDays" :min="0" :max="365" style="width: 100%" />
                  <div style="color:#999;font-size:12px;margin-top:4px">{{ t('subscription.publishTimeGateHint') }}</div>
                </a-form-item>
              </a-col>
              <a-col :span="12">
                <a-form-item :label="t('subscription.officialOnly')">
                  <a-switch v-model:checked="configForm.officialOnly" />
                  <div style="color:#999;font-size:12px;margin-top:4px">{{ t('subscription.officialOnlyHint') }}</div>
                </a-form-item>
              </a-col>
            </a-row>

            <a-divider>{{ t('subscription.automation') }}</a-divider>
            <a-row :gutter="16">
              <a-col :span="8">
                <a-form-item :label="t('subscription.enableAutoPublish')">
                  <a-switch v-model:checked="configForm.publishEnabled" />
                </a-form-item>
              </a-col>
              <a-col :span="8">
                <a-form-item :label="t('subscription.pushNotifyLabel')">
                  <a-switch v-model:checked="configForm.pushNotify" />
                </a-form-item>
              </a-col>
              <a-col :span="8">
                <a-form-item :label="t('subscription.autoReseedLabel')">
                  <a-switch v-model:checked="configForm.autoTransfer" />
                </a-form-item>
              </a-col>
            </a-row>
            <a-row v-if="configForm.pushNotify" :gutter="16">
              <a-col :span="12">
                <a-form-item :label="t('subscription.notifyChannel')">
                  <a-select v-model:value="configForm.notifyId" allow-clear :placeholder="t('subscription.selectNotifyChannel')" :loading="notifyChannelsLoading">
                    <a-select-option v-for="ch in notifyChannels" :key="String(ch.id)" :value="String(ch.id)">{{ ch.name }}（{{ ch.type }}）</a-select-option>
                  </a-select>
                </a-form-item>
              </a-col>
            </a-row>
            <a-row v-if="configForm.publishEnabled" :gutter="16">
              <a-col :span="12">
                <a-form-item :label="t('subscription.publishTargets')">
                  <a-select v-model:value="configForm.publishTargets" mode="multiple" :placeholder="t('subscription.selectPublishTargets')" :loading="sitesLoading" style="width: 100%">
                    <a-select-option v-for="s in targetSites" :key="s.domain" :value="s.domain">{{ s.name }}</a-select-option>
                  </a-select>
                </a-form-item>
              </a-col>
            </a-row>
            <a-row v-if="configForm.autoTransfer" :gutter="16">
              <a-col :span="12">
                <a-form-item :label="t('subscription.reseedClients')">
                  <a-select v-model:value="configForm.transferClientIds" mode="multiple" :placeholder="t('subscription.selectReseedClients')" :loading="downloadersLoading" style="width: 100%">
                    <a-select-option v-for="d in downloaders" :key="d.id" :value="d.id">{{ d.name }}（{{ d.type }}）</a-select-option>
                  </a-select>
                </a-form-item>
              </a-col>
            </a-row>
            <a-divider>{{ t('subscription.lifecycleManagement') }}</a-divider>
            <a-row :gutter="16">
              <a-col :span="8">
                <a-form-item :label="t('subscription.lifecyclePauseSeeders')">
                  <a-input-number v-model:value="configForm.lifecyclePauseSeeders" :min="0" style="width: 100%" />
                  <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('subscription.lifecyclePauseSeedersHint') }}</div>
                </a-form-item>
              </a-col>
              <a-col :span="8">
                <a-form-item :label="t('subscription.lifecycleDeleteSeeders')">
                  <a-input-number v-model:value="configForm.lifecycleDeleteSeeders" :min="0" style="width: 100%" />
                  <div style="font-size: 11px; color: #999; margin-top: 2px">{{ t('subscription.lifecycleDeleteSeedersHint') }}</div>
                </a-form-item>
              </a-col>
              <a-col :span="8">
                <a-form-item :label="t('subscription.lifecycleDeleteSeedHours')">
                  <DurationInput v-model:display="lcdsHoursDisplay" v-model:unit="lcdsHoursUnit" :min="0" />
                </a-form-item>
              </a-col>
            </a-row>

            <a-collapse :bordered="false" style="margin-bottom: 24px">
              <a-collapse-panel key="advanced" :header="t('common.advancedOptions')">
                <a-divider>{{ t('subscription.rateAndFilter') }}</a-divider>
                <a-row :gutter="16">
                  <a-col :span="12">
                    <a-form-item :label="t('subscription.skipSameSize')">
                      <a-switch v-model:checked="configForm.skipSameSize" />
                    </a-form-item>
                  </a-col>
                  <a-col :span="12">
                    <a-form-item :label="t('subscription.skipSameSizeStrict')">
                      <a-switch v-model:checked="configForm.skipSameSizeStrict" />
                    </a-form-item>
                  </a-col>
                </a-row>
                <a-row v-if="configForm.skipSameSize" :gutter="16">
                  <a-col :span="12">
                    <a-form-item :label="t('subscription.sameSizeWindowMin')">
                      <a-input-number v-model:value="configForm.skipSameSizeWindowMin" :min="0" style="width: 100%" />
                    </a-form-item>
                  </a-col>
                  <a-col :span="12">
                    <a-form-item :label="t('subscription.maxAddCountPerHour')">
                      <a-input-number v-model:value="configForm.addCountPerHour" :min="0" style="width: 100%" />
                    </a-form-item>
                  </a-col>
                </a-row>

                <a-divider>{{ t('subscription.customRegex') }}</a-divider>
                <a-form-item :label="t('subscription.useCustomRegex')">
                  <a-switch v-model:checked="configForm.useCustomRegex" />
                </a-form-item>
                <template v-if="configForm.useCustomRegex">
                  <a-form-item :label="t('subscription.regexStr')">
                    <a-input v-model:value="configForm.regexStr" placeholder="(.*)" />
                  </a-form-item>
                  <a-form-item :label="t('subscription.replaceStr')">
                    <a-input v-model:value="configForm.replaceStr" placeholder="$1" />
                  </a-form-item>
                </template>

                <a-divider>{{ t('subscription.freeWaitStrategy') }}</a-divider>
                <a-form-item :label="t('subscription.freeWaitEnabled')">
                  <a-switch v-model:checked="configForm.freeWaitEnabled" />
                </a-form-item>
                <a-row v-if="configForm.freeWaitEnabled" :gutter="16">
                  <a-col :span="8">
                    <a-form-item :label="t('subscription.freeWaitMaxSec')">
                      <DurationInput v-model:display="fwMaxDisplay" v-model:unit="fwMaxUnit" :min="0" />
                    </a-form-item>
                  </a-col>
                  <a-col :span="8">
                    <a-form-item :label="t('subscription.freeWaitRecheckSec')">
                      <DurationInput v-model:display="fwRecheckDisplay" v-model:unit="fwRecheckUnit" :min="0" />
                    </a-form-item>
                  </a-col>
                  <a-col :span="8">
                    <a-form-item :label="t('subscription.freeWaitMinRemain')">
                      <DurationInput v-model:display="fwMinRemainDisplay" v-model:unit="fwMinRemainUnit" :min="0" />
                    </a-form-item>
                  </a-col>
                </a-row>

                <a-divider>{{ t('subscription.feasibility') }}</a-divider>
                <a-form-item :label="t('subscription.feasibilityEnabled')">
                  <a-switch v-model:checked="configForm.feasibilityEnabled" />
                </a-form-item>
                <a-row v-if="configForm.feasibilityEnabled" :gutter="16">
                  <a-col :span="8">
                    <a-form-item :label="t('subscription.feasibilitySpeedLimit')">
                      <a-input-number v-model:value="configForm.feasibilitySpeedLimit" :min="0" style="width: 100%" />
                    </a-form-item>
                  </a-col>
                  <a-col :span="8">
                    <a-form-item :label="t('subscription.feasibilitySizeLimit')">
                      <a-input-number v-model:value="configForm.feasibilitySizeLimit" :min="0" style="width: 100%" />
                    </a-form-item>
                  </a-col>
                  <a-col :span="8">
                    <a-form-item :label="t('subscription.feasibilitySafety')">
                      <a-input-number v-model:value="configForm.feasibilitySafety" :min="0" :max="1" :step="0.1" style="width: 100%" />
                    </a-form-item>
                  </a-col>
                </a-row>

                <a-divider>{{ t('subscription.diskBudget') }}</a-divider>
                <a-form-item :label="t('subscription.diskBudgetEnabled')">
                  <a-switch v-model:checked="configForm.diskBudgetEnabled" />
                </a-form-item>
                <a-row v-if="configForm.diskBudgetEnabled" :gutter="16">
                  <a-col :span="12">
                    <a-form-item :label="t('subscription.diskBudgetMinGB')">
                      <a-input-number v-model:value="configForm.diskBudgetMinGB" :min="0" style="width: 100%" />
                    </a-form-item>
                  </a-col>
                </a-row>

                <a-divider>{{ t('subscription.clientSelection') }}</a-divider>
                <a-row :gutter="16">
                  <a-col :span="12">
                    <a-form-item :label="t('subscription.clientSelectMode')">
                      <a-select v-model:value="configForm.clientSelection">
                        <a-select-option value="fixed">{{ t('subscription.clientSelectModeFixed') }}</a-select-option>
                        <a-select-option value="most_space">{{ t('subscription.clientSelectModeMostSpace') }}</a-select-option>
                        <a-select-option value="least_load">{{ t('subscription.clientSelectModeLeastLoad') }}</a-select-option>
                        <a-select-option value="round_robin">{{ t('subscription.clientSelectModeRoundRobin') }}</a-select-option>
                        <a-select-option value="best_fit">{{ t('subscription.clientSelectModeBestFit') }}</a-select-option>
                      </a-select>
                    </a-form-item>
                  </a-col>
                  <a-col :span="12">
                    <a-form-item :label="t('subscription.candidateClients')">
                      <a-select v-model:value="configForm.candidateClients" mode="multiple" :placeholder="t('subscription.selectCandidateClients')" :loading="downloadersLoading" style="width: 100%">
                        <a-select-option v-for="d in downloaders" :key="d.id" :value="d.id">
                          {{ d.name }}（{{ d.type }}）
                        </a-select-option>
                      </a-select>
                    </a-form-item>
                  </a-col>
                </a-row>

                <a-divider>{{ t('subscription.diskGuard') }}</a-divider>
                <a-row :gutter="16">
                  <a-col :span="12">
                    <a-form-item :label="t('subscription.diskGuardEnabled')">
                      <a-switch v-model:checked="configForm.diskGuardEnabled" />
                    </a-form-item>
                  </a-col>
                  <a-col :span="12">
                    <a-form-item :label="t('subscription.diskGuardThreshold')">
                      <a-input-number v-model:value="configForm.diskGuardThreshold" :min="0" style="width: calc(100% - 40px)" />
                      <span style="margin-left: 8px; color: #999">GB</span>
                    </a-form-item>
                  </a-col>
                </a-row>
              </a-collapse-panel>
            </a-collapse>

            <a-form-item>
              <a-button type="primary" :loading="configSaving" @click="saveConfig">{{ t('common.saveConfig') }}</a-button>
            </a-form-item>
          </a-form>
        </a-tab-pane>
        <a-tab-pane key="dryrun" :tab="t('subscription.dryrun')">
          <a-button type="primary" :loading="dryrunLoading" style="margin-bottom: 16px" @click="runDryrun">
            {{ t('subscription.runDryrun') }}
          </a-button>
          <a-table
            :columns="dryrunColumns"
            :data-source="dryrunResults"
            :pagination="false"
            row-key="title"
            size="small"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'free_state'">
                <a-tooltip v-if="record.freeSource" :title="freeSourceTip(record.freeSource)">
                  <a-tag :color="freeStateColor(record.freeState)">{{ freeStateText(record.freeState) }}</a-tag>
                </a-tooltip>
                <a-tag v-else :color="freeStateColor(record.freeState)">{{ freeStateText(record.freeState) }}</a-tag>
              </template>
            </template>
          </a-table>
        </a-tab-pane>
        <a-tab-pane key="history" :tab="t('subscription.fetchHistory')">
          <a-table
            :columns="historyColumns"
            :data-source="history"
            :loading="historyLoading"
            :pagination="{ pageSize: 20 }"
            row-key="id"
            size="small"
          />
        </a-tab-pane>
        <!-- §59.33: 已见种子（清 seen 重推） -->
        <a-tab-pane key="seen" :tab="t('subscription.seenHistory')">
          <div style="margin-bottom: 12px; display: flex; gap: 8px; align-items: center">
            <a-button :loading="seenLoading" @click="loadSeen">{{ t('common.refresh') }}</a-button>
            <a-button danger :disabled="selectedSeenIds.length === 0" @click="confirmClearSeen">
              {{ t('subscription.clearSeen') }}（{{ selectedSeenIds.length }}）
            </a-button>
            <span style="color: #999; font-size: 12px">{{ t('subscription.clearSeenHint') }}</span>
          </div>
          <a-table
            :columns="seenColumns"
            :data-source="seenList"
            :loading="seenLoading"
            :pagination="{ pageSize: 20 }"
            row-key="torrent_id"
            size="small"
            :row-selection="{ selectedRowKeys: selectedSeenIds, onChange: (keys: string[]) => selectedSeenIds = keys }"
          />
        </a-tab-pane>
        <a-tab-pane key="rules" :tab="t('subscription.rules')">
          <p style="color: #666; margin-bottom: 16px">
            {{ t('subscription.rulesHint') }}
          </p>
          <div v-for="(cond, idx) in ruleConditions" :key="idx" style="margin-bottom: 12px">
            <a-row :gutter="8" align="middle">
              <a-col :span="6">
                <a-select v-model:value="cond.key" :placeholder="t('subscription.selectField')" style="width:100%">
                  <a-select-option value="title">{{ t('subscription.title') }}</a-select-option>
                  <a-select-option value="size">{{ t('subscription.volumeSize') }}</a-select-option>
                  <a-select-option value="uploader">{{ t('subscription.uploader') }}</a-select-option>
                  <a-select-option value="site">{{ t('common.site') }}</a-select-option>
                  <a-select-option value="free">{{ t('subscription.isFree') }}</a-select-option>
                  <a-select-option value="discount_level">{{ t('subscription.discountLevel') }}</a-select-option>
                </a-select>
              </a-col>
              <a-col :span="6">
                <a-select v-model:value="cond.compareType" :placeholder="t('subscription.compareMethod')" style="width:100%">
                  <a-select-option value="equals">{{ t('subscription.equals') }}</a-select-option>
                  <a-select-option value="bigger">{{ t('subscription.greaterThan') }}</a-select-option>
                  <a-select-option value="smaller">{{ t('subscription.lessThan') }}</a-select-option>
                  <a-select-option value="contain">{{ t('subscription.contains') }}</a-select-option>
                  <a-select-option value="not_contain">{{ t('subscription.notContains') }}</a-select-option>
                  <a-select-option value="regexp">{{ t('subscription.regexpMatch') }}</a-select-option>
                </a-select>
              </a-col>
              <a-col :span="10">
                <div v-if="cond.key === 'size'" style="display: flex; gap: 8px">
                  <a-input-number
                    v-model:value="cond.numValue"
                    style="flex: 1"
                    :min="0"
                    :placeholder="t('subscription.volumeSize')"
                  />
                  <a-select v-model:value="cond.sizeUnit" style="width: 80px">
                    <a-select-option value="MB">MB</a-select-option>
                    <a-select-option value="GB">GB</a-select-option>
                  </a-select>
                </div>
                <a-select v-else-if="cond.key === 'free'" v-model:value="cond.value" style="width:100%">
                  <a-select-option value="true">{{ t('subscription.yesFree') }}</a-select-option>
                  <a-select-option value="false">{{ t('subscription.noNotFree') }}</a-select-option>
                </a-select>
                <a-input v-else v-model:value="cond.value" :placeholder="t('subscription.inputValue')" style="width:100%" />
              </a-col>
              <a-col :span="2">
                <a-button type="text" danger :disabled="ruleConditions.length <= 1" @click="ruleConditions.splice(idx, 1)">
                  {{ t('subscription.deleteShort') }}
                </a-button>
              </a-col>
            </a-row>
          </div>
          <a-button type="dashed" block style="margin-bottom:16px" @click="ruleConditions.push({key:'title',compareType:'contain',value:'',numValue:0,sizeUnit:'GB'})">
            {{ t('subscription.addCondition') }}
          </a-button>
          <a-form layout="vertical" style="max-width: 600px">
            <a-form-item>
              <a-button type="primary" :loading="rulesSaving" @click="saveRules">{{ t('subscription.saveRulesBtn') }}</a-button>
            </a-form-item>
          </a-form>
        </a-tab-pane>
      </a-tabs>
    </a-spin>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, onMounted , watch } from 'vue'
import { useRoute } from 'vue-router'
import { message, Modal } from 'ant-design-vue'
import { useI18n } from 'vue-i18n'
import { subscriptionsApi } from '@/api/subscriptions'
import { settingsApi } from '@/api/settings'
import DurationInput from '@/components/DurationInput.vue'
import { durationStoreValue, durationDisplayValue, smartDurationUnit } from '@/utils/duration'
import type { DurationUnit } from '@/utils/duration'
import { formatBytes, formatTime } from '@/utils/format'
import { downloadersApi } from '@/api/downloaders'
import { notificationsApi } from '@/api/notifications'
import { sitesApi } from '@/api/sites'
import { useEnumLabels } from '@/utils/enumLabels'
import type { RSSSubscription, ClientConfig, RuleCondition, NotificationChannel, Site } from '@/api/types'

interface RuleCond {
  key: string
  compareType: string
  value: string
  numValue: number
  sizeUnit: string
}

const { t } = useI18n()
const { translateFetchStatus } = useEnumLabels()

const route = useRoute()
const id = Number(route.params.id)

const loading = ref(false)
const configSaving = ref(false)
const dryrunLoading = ref(false)
const historyLoading = ref(false)
const subscription = ref<Partial<RSSSubscription>>({})
const dryrunResults = ref<Record<string, unknown>[]>([])
const history = ref<Record<string, unknown>[]>([])
const activeTab = ref('config')

// §59.33: 已见种子（清 seen 重推）
const seenLoading = ref(false)
const seenList = ref<Array<Record<string, unknown>>>([])
const selectedSeenIds = ref<string[]>([])
const seenColumns = [
  { title: t('subscription.torrentId'), dataIndex: 'torrent_id', width: 100 },
  { title: t('subscription.title'), dataIndex: 'title', ellipsis: true },
  { title: t('common.status'), dataIndex: 'status', width: 90 },
  { title: t('subscription.freeStatus'), dataIndex: 'is_free', width: 80,
    customRender: ({ text }: { text: boolean }) => (text ? '✓' : '—') },
]

async function loadSeen() {
  seenLoading.value = true
  try {
    const resp = await subscriptionsApi.listSeen(id, 200)
    seenList.value = (resp.data?.data?.items || []) as Array<Record<string, unknown>>
    // §59.33: 默认全选当前页（设计规定；用户可取消勾选）
    selectedSeenIds.value = seenList.value.map(i => String(i['torrent_id'] || ''))
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    seenLoading.value = false
  }
}

async function confirmClearSeen() {
  Modal.confirm({
    title: t('subscription.clearSeenConfirm', { count: selectedSeenIds.value.length }),
    content: t('subscription.clearSeenHint'),
    okText: t('subscription.clearSeen'),
    okType: 'danger',
    cancelText: t('common.cancel'),
    onOk: async () => {
      try {
        const resp = await subscriptionsApi.clearSeen(id, { torrent_ids: selectedSeenIds.value })
        const cleared = resp.data?.data?.cleared ?? 0
        message.success(t('subscription.clearSeenDone', { count: cleared }))
        await loadSeen()
      } catch (e: unknown) {
        message.error((e as Error).message)
      }
    },
  })
}

watch(activeTab, (v) => {
  if (v === 'seen' && seenList.value.length === 0) loadSeen()
})
const downloaders = ref<Partial<ClientConfig>[]>([])
const downloadersLoading = ref(false)
const notifyChannels = ref<NotificationChannel[]>([])
const notifyChannelsLoading = ref(false)
const targetSites = ref<Partial<Site>[]>([])
const sitesLoading = ref(false)

const configForm = reactive({
  name: '',
  urls: '',
  cron: '',
  clientId: undefined as number | undefined,
  savePath: '',
  category: '',
  addPaused: false,
  autoTmm: false,
  tags: [] as string[],
  uploadLimitKb: 0,
  downloadLimitKb: 0,
  scrapeFree: false,
  publishedWithinDays: 3,
  officialOnly: false,
  scrapeHr: false,
  publishEnabled: false,
  pushNotify: false,
  autoTransfer: false,
  notifyId: '',
  publishTargets: [] as string[],
  transferClientIds: [] as number[],
  lifecyclePauseSeeders: 0,
  lifecycleDeleteSeeders: 0,
  lifecycleDeleteSeedHours: 0,
  skipSameSize: false,
  skipSameSizeWindowMin: 30,
  skipSameSizeStrict: false,
  addCountPerHour: 0,
  useCustomRegex: false,
  regexStr: '',
  replaceStr: '',
  freeWaitEnabled: false,
  freeWaitMaxWaitSec: 7200,
  freeWaitRecheckSec: 600,
  freeWaitMinRemain: 30,
  feasibilityEnabled: false,
  feasibilitySpeedLimit: 0,
  feasibilitySizeLimit: 0,
  feasibilitySafety: 0.8,
  diskBudgetEnabled: false,
  diskBudgetMinGB: 10,
  candidateClients: [] as number[],
  clientSelection: 'fixed',
  diskGuardEnabled: true,
  diskGuardThreshold: 1,
})

// §59.596 刀2: 订阅页 4 时长字段智能回显（「数值+单位」UI 原子·底层单位不动·
// 加载 smartDurationField 换算显示·保存 durationStoreValue 换算回写底层）。
// 初始值=configForm 默认值的智能换算（回归审核 P1 修正：防 fetchSubscription
// 失败 catch 时 display 与底层失联→保存把默认 7200/600/30 清零覆盖）。
const lcdsHoursDisplay = ref(0)
const lcdsHoursUnit = ref<DurationUnit>('minutes')
const fwMaxDisplay = ref(2)
const fwMaxUnit = ref<DurationUnit>('hours')
const fwRecheckDisplay = ref(10)
const fwRecheckUnit = ref<DurationUnit>('minutes')
const fwMinRemainDisplay = ref(30)
const fwMinRemainUnit = ref<DurationUnit>('minutes')
const ruleConditions = ref<RuleCond[]>([{ key: 'title', compareType: 'contain', value: '', numValue: 0, sizeUnit: 'GB' }])
const rulesSaving = ref(false)

const dryrunColumns = [
  { title: t('subscription.title'), dataIndex: 'title', key: 'title', ellipsis: true },
  { title: t('common.size'), dataIndex: 'size', key: 'size', width: 100 },
  { title: t('subscription.freeState'), key: 'free_state', width: 100 },
  { title: t('subscription.matched'), dataIndex: 'matched', key: 'matched', width: 80 },
  { title: t('subscription.reason'), dataIndex: 'reason', key: 'reason' },
]

const historyColumns = [
  { title: t('subscription.time'), dataIndex: 'fetchedAt', key: 'fetchedAt', width: 180 },
  { title: t('subscription.newTorrents'), dataIndex: 'newCount', key: 'newCount', width: 100 },
  { title: t('common.status'), dataIndex: 'status', key: 'status', width: 100, customRender: ({ text }: { text: string }) => translateFetchStatus(text) },
]

async function fetchDownloaders() {
  downloadersLoading.value = true
  try {
    const resp = await downloadersApi.listLight(1, 200)
    downloaders.value = resp.data?.data?.items || resp.data?.data || []
  } catch {
    downloaders.value = []
  } finally {
    downloadersLoading.value = false
  }
}

async function fetchNotifyChannels() {
  notifyChannelsLoading.value = true
  try {
    const resp = await notificationsApi.list()
    const data = resp.data.data
    notifyChannels.value = data?.items ?? []
  } catch {
    notifyChannels.value = []
  } finally {
    notifyChannelsLoading.value = false
  }
}

async function fetchTargetSites() {
  sitesLoading.value = true
  try {
    const resp = await sitesApi.list(1, 200)
    targetSites.value = resp.data?.data?.items || []
  } catch {
    targetSites.value = []
  } finally {
    sitesLoading.value = false
  }
}

async function fetchSubscription() {
  loading.value = true
  try {
    const resp = await subscriptionsApi.get(id)
    subscription.value = resp.data.data || {}
    Object.assign(configForm, {
      name: subscription.value.name || '',
      urls: Array.isArray(subscription.value.urls) ? subscription.value.urls.join('\n') : (subscription.value.urls || ''),
      cron: subscription.value.cron || '',
      clientId: subscription.value.clientId || undefined,
      savePath: subscription.value.savePath || '',
      category: subscription.value.category || '',
      addPaused: subscription.value.addPaused || false,
      autoTmm: subscription.value.autoTmm || false,
      tags: Array.isArray(subscription.value.tags) ? subscription.value.tags : [],
      uploadLimitKb: subscription.value.uploadLimitKb || 0,
      downloadLimitKb: subscription.value.downloadLimitKb || 0,
      scrapeFree: subscription.value.scrapeFree || false,
      publishedWithinDays: subscription.value.publishedWithinDays ?? 3,
      officialOnly: subscription.value.officialOnly || false,
      scrapeHr: subscription.value.scrapeHr || false,
      publishEnabled: subscription.value.publishEnabled || false,
      pushNotify: subscription.value.pushNotify || false,
      autoTransfer: subscription.value.autoTransfer || false,
      notifyId: subscription.value.notifyId || '',
      publishTargets: subscription.value.publishTargets || [],
      transferClientIds: subscription.value.transferClientIds || [],
      lifecyclePauseSeeders: subscription.value.lifecyclePauseSeeders || 0,
      lifecycleDeleteSeeders: subscription.value.lifecycleDeleteSeeders || 0,
      lifecycleDeleteSeedHours: subscription.value.lifecycleDeleteSeedHours || 0,
      skipSameSize: subscription.value.skipSameSize || false,
      skipSameSizeWindowMin: subscription.value.skipSameSizeWindowMin || 30,
      skipSameSizeStrict: subscription.value.skipSameSizeStrict || false,
      addCountPerHour: subscription.value.addCountPerHour || 0,
      useCustomRegex: subscription.value.useCustomRegex || false,
      regexStr: subscription.value.regexStr || '',
      replaceStr: subscription.value.replaceStr || '',
      freeWaitEnabled: subscription.value.freeWaitEnabled || false,
      freeWaitMaxWaitSec: subscription.value.freeWaitMaxWaitSec || 7200,
      freeWaitRecheckSec: subscription.value.freeWaitRecheckSec || 600,
      freeWaitMinRemain: subscription.value.freeWaitMinRemain || 30,
      feasibilityEnabled: subscription.value.feasibilityEnabled || false,
      feasibilitySpeedLimit: subscription.value.feasibilitySpeedLimit || 0,
      feasibilitySizeLimit: subscription.value.feasibilitySizeLimit || 0,
      feasibilitySafety: subscription.value.feasibilitySafety ?? 0.8,
      diskBudgetEnabled: subscription.value.diskBudgetEnabled || false,
      diskBudgetMinGB: subscription.value.diskBudgetMinGB || 10,
      candidateClients: subscription.value.candidateClients || [],
      clientSelection: subscription.value.clientSelection || 'fixed',
      diskGuardEnabled: subscription.value.diskGuardEnabled ?? true,
      diskGuardThreshold: subscription.value.diskGuardThreshold != null ? Number(subscription.value.diskGuardThreshold) / 1073741824 : 1,
    })
    // §59.596 刀2: 智能回显同步（底层→显示）
    {
      const h = subscription.value.lifecycleDeleteSeedHours || 0
      lcdsHoursUnit.value = smartDurationUnit(h * 3600)
      lcdsHoursDisplay.value = durationDisplayValue(h, lcdsHoursUnit.value, 3600)
      const mx = subscription.value.freeWaitMaxWaitSec || 7200
      fwMaxUnit.value = smartDurationUnit(mx)
      fwMaxDisplay.value = durationDisplayValue(mx, fwMaxUnit.value, 1)
      const rc = subscription.value.freeWaitRecheckSec || 600
      fwRecheckUnit.value = smartDurationUnit(rc)
      fwRecheckDisplay.value = durationDisplayValue(rc, fwRecheckUnit.value, 1)
      const mr = subscription.value.freeWaitMinRemain || 30
      fwMinRemainUnit.value = smartDurationUnit(mr * 60)
      fwMinRemainDisplay.value = durationDisplayValue(mr, fwMinRemainUnit.value, 60)
    }
    const conds = subscription.value.conditions || []
    if (Array.isArray(conds) && conds.length) {
      ruleConditions.value = conds.map((c: RuleCondition) => ({
        key: String(c.key || 'title'),
        compareType: String(c.compare_type || 'contain'),
        value: String(c.value || ''),
        numValue: c.key === 'size' ? (Number(c.value || 0) >= 1073741824 ? Number(c.value || 0) / 1073741824 : Number(c.value || 0) / 1048576) : 0,
        sizeUnit: c.key === 'size' ? (Number(c.value || 0) >= 1073741824 || Number(c.value || 0) === 0 ? 'GB' : 'MB') : 'GB',
      }))
    }
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    loading.value = false
  }
}

async function saveConfig() {
  // §59.713: G>C 动态提示〔读全局清理键——超配提示实际生效值〕
  if ((configForm.publishedWithinDays ?? 0) > 0) {
    try {
      const resp = await settingsApi.get('rss_cleanup_days')
      const cleanupDays = parseInt(resp.data?.data?.rss_cleanup_days ?? '7')
      if (!Number.isNaN(cleanupDays) && cleanupDays > 0 && (configForm.publishedWithinDays ?? 0) > cleanupDays) {
        message.warning(t('subscription.gateExceedsCleanup', { days: cleanupDays }))
      }
    } catch {
      // 设置读取失败不阻塞保存
    }
  }
  configSaving.value = true
  try {
    const payload: Record<string, unknown> = {
      name: configForm.name,
      urls: typeof configForm.urls === 'string' ? configForm.urls.split('\n').map((u: string) => u.trim()).filter(Boolean) : configForm.urls,
      cron: configForm.cron,
      clientId: configForm.clientId,
      savePath: configForm.savePath,
      category: configForm.category,
      addPaused: configForm.addPaused,
      autoTmm: configForm.autoTmm,
      tags: configForm.tags,
      uploadLimitKb: configForm.uploadLimitKb,
      downloadLimitKb: configForm.downloadLimitKb,
      scrapeFree: configForm.scrapeFree,
      publishedWithinDays: configForm.publishedWithinDays,
      officialOnly: configForm.officialOnly,
      scrapeHr: configForm.scrapeHr,
      publishEnabled: configForm.publishEnabled,
      pushNotify: configForm.pushNotify,
      autoTransfer: configForm.autoTransfer,
      notifyId: configForm.notifyId,
      publishTargets: configForm.publishTargets,
      transferClientIds: configForm.transferClientIds,
      lifecyclePauseSeeders: configForm.lifecyclePauseSeeders,
      lifecycleDeleteSeeders: configForm.lifecycleDeleteSeeders,
      lifecycleDeleteSeedHours: durationStoreValue(lcdsHoursDisplay.value, lcdsHoursUnit.value, 3600), // §59.596 刀2: 显示值换算落底层小时
      skipSameSize: configForm.skipSameSize,
      skipSameSizeWindowMin: configForm.skipSameSizeWindowMin,
      skipSameSizeStrict: configForm.skipSameSizeStrict,
      addCountPerHour: configForm.addCountPerHour,
      useCustomRegex: configForm.useCustomRegex,
      regexStr: configForm.regexStr,
      replaceStr: configForm.replaceStr,
      freeWaitEnabled: configForm.freeWaitEnabled,
      freeWaitMaxWaitSec: durationStoreValue(fwMaxDisplay.value, fwMaxUnit.value, 1), // §59.596 刀2: 显示值换算落底层秒
      freeWaitRecheckSec: durationStoreValue(fwRecheckDisplay.value, fwRecheckUnit.value, 1), // §59.596 刀2: 显示值换算落底层秒
      freeWaitMinRemain: durationStoreValue(fwMinRemainDisplay.value, fwMinRemainUnit.value, 60), // §59.596 刀2: 显示值换算落底层分钟
      feasibilityEnabled: configForm.feasibilityEnabled,
      feasibilitySpeedLimit: configForm.feasibilitySpeedLimit,
      feasibilitySizeLimit: configForm.feasibilitySizeLimit,
      feasibilitySafety: configForm.feasibilitySafety,
      diskBudgetEnabled: configForm.diskBudgetEnabled,
      diskBudgetMinGB: configForm.diskBudgetMinGB,
      candidateClients: configForm.candidateClients,
      clientSelection: configForm.clientSelection,
      diskGuardEnabled: configForm.diskGuardEnabled,
      diskGuardThreshold: Math.round(configForm.diskGuardThreshold * 1073741824),
    }
    await subscriptionsApi.update(id, payload)
    message.success(t('common.configSaved'))
    fetchSubscription()
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    configSaving.value = false
  }
}

const reasonLabels: Record<string, string> = {
  already_seen: '已存在',
  no_rule_matched: '无匹配规则',
  condition_not_matched: '条件不满足',
  rejected_by_rule: '被拒绝规则过滤',
  no_accept_rule_matched: '无匹配接受规则',
  no_filter_rules: '已匹配',
  global_rule_rejected: '被全局规则拒绝',
  reject_rule_error: '拒绝规则匹配异常',
  accept_rule_error: '接受规则匹配异常',
  global_filter_error: '全局过滤异常',
  matched: '已匹配',
  not_free: '非免费（订阅限定免费）',
  hr_skip: 'HR 种（站点策略跳过）',
  published_too_old: '超时效门（站点发布超 N 天）',
  exceeded_cleanup_bound: '超清理时限（时效门被清理时间截断）',
  official_only_mismatch: '非本站官种',
  official_only_no_group: '无组名（官种判定 miss）',
  rejected: '未匹配',
  skipped: '已跳过',
  seen: '已存在',
  pushed: '已入库',
  pending: '待处理',
}

function dryrunReason(torrent: Record<string, unknown>): string {
  const reason = (torrent.reason as string) || ''
  const rule = (torrent.matched_rule as string) || ''
  const status = (torrent.status as string) || ''
  if (reason) {
    if (reason.startsWith('rejected_by_rule:')) return `被拒绝规则过滤: ${reason.slice('rejected_by_rule:'.length)}`
    if (reason.startsWith('global_rule_rejected:')) return `被全局规则拒绝: ${reason.slice('global_rule_rejected:'.length)}`
    return reasonLabels[reason] || reason
  }
  if (rule) return `匹配规则: ${rule}`
  return reasonLabels[status] || status || '-'
}

// §59.712: 试运行免费三态〔free/not_free/unknown〕+来源 tooltip
function freeStateColor(state: string): string {
  const colors: Record<string, string> = { free: 'green', not_free: 'default', unknown: 'orange' }
  return colors[state] || 'default'
}

function freeStateText(state: string): string {
  const texts: Record<string, string> = { free: '免费', not_free: '不免费', unknown: '未知' }
  return texts[state] || state || '未知'
}

function freeSourceTip(source: string): string {
  const tips: Record<string, string> = {
    feed: '来源：RSS feed 自带优惠标记',
    cached: '来源：历史抓取缓存',
    probed: '来源：试运行实时探测（详情页）',
    probe_failed: '来源：探测失败——免费态未确认',
    unprobed: '来源：超出试运行探测上限（前 10 颗）',
  }
  return tips[source] || ''
}

async function runDryrun() {
  dryrunLoading.value = true
  try {
    const resp = await subscriptionsApi.dryrun(id)
    const data = resp.data.data || {}
    const torrents = (data.items || data.recentTorrents || []) as Record<string, unknown>[]
    dryrunResults.value = torrents.map((torrent: Record<string, unknown>) => ({
      title: torrent.title || torrent.name || '-',
      size: torrent.size ? formatBytes(Number(torrent.size)) : '-',
      freeState: (torrent.free_state as string) || 'unknown',
      freeSource: (torrent.free_source as string) || '',
      matched: torrent.status === 'matched' ? t('common.yes') : t('common.no'),
      reason: dryrunReason(torrent),
    }))
    message.success(t('subscription.dryrunComplete', { count: data.total || 0 }))
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    dryrunLoading.value = false
  }
}

async function fetchHistory() {
  historyLoading.value = true
  try {
    const resp = await subscriptionsApi.get(id)
    const sub = resp.data.data || {}
    history.value = ((sub as unknown as Record<string, unknown>).recentFetches || []) as Record<string, unknown>[]
    history.value = (history.value as Record<string, unknown>[]).map((f: Record<string, unknown>, idx: number) => ({
      id: idx + 1,
      fetchedAt: f.fetchedAt || f.createdAt || '-',
      newCount: f.newCount ?? 0,
      status: f.status || 'ok',
    }))
  } catch {
    history.value = []
  } finally {
    historyLoading.value = false
  }
}

async function saveRules() {
  rulesSaving.value = true
  try {
    const conditions = ruleConditions.value.map(c => {
      let sizeVal = c.numValue || 0
      if (c.key === 'size') {
        sizeVal = c.sizeUnit === 'GB' ? sizeVal * 1073741824 : sizeVal * 1048576
      }
      return {
        key: c.key,
        compare_type: c.compareType,
        value: c.key === 'size' ? String(Math.round(sizeVal)) : c.value,
      }
    })
    await subscriptionsApi.updateRules(id, { conditions })
    message.success(t('subscription.rulesSaved'))
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    rulesSaving.value = false
  }
}

onMounted(() => {
  fetchSubscription()
  fetchHistory()
  fetchDownloaders()
  fetchNotifyChannels()
  fetchTargetSites()
})
</script>
