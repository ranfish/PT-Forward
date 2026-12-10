<template>
  <div>
    <a-row :gutter="16" style="margin-bottom: 24px">
      <a-col :span="6">
        <a-card>
          <a-statistic :title="t('lifecycle.queueDepth')" :value="backpressure.queueDepth || 0" />
        </a-card>
      </a-col>
      <a-col :span="6">
        <a-card>
          <a-statistic :title="t('lifecycle.activePublishes')" :value="backpressure.activePublishes || 0" />
        </a-card>
      </a-col>
      <a-col :span="6">
        <a-card>
          <a-statistic :title="t('lifecycle.maxConcurrent')">
            <template #formatter>
              <a-input-number
                v-model:value="backpressureMax"
                :min="1"
                size="small"
                style="width: 100%"
                @change="updateBackpressure"
              />
            </template>
          </a-statistic>
        </a-card>
      </a-col>
      <a-col :span="6">
        <a-card>
          <a-statistic :title="t('lifecycle.pauseOnPressure')">
            <template #formatter>
              <a-switch v-model:checked="pauseOnPressure" @change="updateBackpressure" />
            </template>
          </a-statistic>
          <div style="color:#999;font-size:12px;margin-top:4px">{{ t('lifecycle.pauseOnPressureHint') }}</div>
        </a-card>
      </a-col>
      <a-col :span="6">
        <a-card>
          <a-statistic :title="t('lifecycle.throttled')">
            <template #formatter>
              <a-tag :color="backpressure.isThrottled ? 'red' : 'green'">{{ backpressure.isThrottled ? t('common.yes') : t('common.no') }}</a-tag>
            </template>
          </a-statistic>
        </a-card>
      </a-col>
    </a-row>

    <a-card :title="t('lifecycle.title')">
      <a-spin :spinning="loading">
        <a-form :model="config" layout="vertical">
          <!-- §59.666 审计71 V-02: 阈值模型统一（引擎消费 INT 阈值——原 bool
               开关从未生效〔parse「true」=0 恒忽略〕）；checkInterval/
               maxConcurrentChecks 零消费方摘除（死字段） -->
          <a-form-item :label="t('lifecycle.pauseSeeders')">
            <a-input-number v-model:value="config.pauseSeeders" :min="0" :max="100000" style="width: 200px" />
            <span style="margin-left: 8px; color: #999">0 = 不启用</span>
          </a-form-item>
          <a-form-item :label="t('lifecycle.deleteSeeders')">
            <a-input-number v-model:value="config.deleteSeeders" :min="0" :max="100000" style="width: 200px" />
            <span style="margin-left: 8px; color: #999">0 = 不启用</span>
          </a-form-item>
          <a-form-item :label="t('lifecycle.seedRetentionHours')">
            <a-input-number v-model:value="config.deleteSeedHours" :min="0" :max="87600" style="width: 200px" />
          </a-form-item>
          <a-form-item>
            <a-button type="primary" :loading="saving" @click="saveConfig">{{ t('common.saveConfig') }}</a-button>
          </a-form-item>
        </a-form>
      </a-spin>
    </a-card>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { message } from 'ant-design-vue'
import { useI18n } from 'vue-i18n'
import { lifecycleApi } from '@/api/lifecycle'
import type { BackpressureResponse, LifecycleConfig } from '@/api/types'

const { t } = useI18n()

const loading = ref(false)
const saving = ref(false)
const backpressure = ref<BackpressureResponse>({
  queueDepth: 0,
  maxQueueDepth: 256,
  activePublishes: 0,
  maxConcurrentPublishes: 5,
  bandwidthLimitKB: 0,
  isThrottled: false,
  pauseOnPressure: true,
})
const backpressureMax = ref(0)
const pauseOnPressure = ref(false)

const config = reactive<LifecycleConfig>({
  pauseSeeders: 0,
  deleteSeeders: 0,
  deleteSeedHours: 720,
})

async function fetchConfig() {
  loading.value = true
  try {
    const resp = await lifecycleApi.getConfig()
    const data = resp.data.data as LifecycleConfig
    config.pauseSeeders = data.pauseSeeders ?? 0
    config.deleteSeeders = data.deleteSeeders ?? 0
    config.deleteSeedHours = data.deleteSeedHours ?? 720
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    loading.value = false
  }
}

async function fetchBackpressure() {
  try {
    const resp = await lifecycleApi.getBackpressure()
    const data = resp.data.data as BackpressureResponse
    backpressure.value = data
    backpressureMax.value = data.maxConcurrentPublishes || 0
    pauseOnPressure.value = data.pauseOnPressure || false
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function updateBackpressure() {
  try {
    // §59.668 71复审残余②: 开关随保存持久化（原只 PUT max_concurrent——
    // pause_on_pressure 界面改了存不下·「显示恒开实际改不了」）
    await lifecycleApi.updateBackpressure({
      max_concurrent: backpressureMax.value,
      pause_on_pressure: pauseOnPressure.value,
    })
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

async function saveConfig() {
  saving.value = true
  try {
    await lifecycleApi.updateConfig(config)
    message.success(t('common.configSaved'))
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    saving.value = false
  }
}

onMounted(() => {
  fetchConfig()
  fetchBackpressure()
})
</script>
