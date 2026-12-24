<template>
  <div>
    <a-card :title="t('settings.title')" style="margin-bottom: 24px">
      <a-form :model="form" layout="vertical" style="max-width: 600px">
        <a-form-item :label="t('settings.httpProxy')">
          <a-input v-model:value="form.httpProxy" :placeholder="t('settings.httpProxyPlaceholder')" />
        </a-form-item>
        <a-form-item :label="t('settings.otaUseProxy')">
          <a-switch v-model:checked="form.otaUseProxy" />
          <span style="margin-left: 8px; color: #999; font-size: 12px">{{ t('settings.otaUseProxyHint') }}</span>
        </a-form-item>
        <!-- §59.792: TR 黑名单代理+定时周期+立即更新 -->
        <a-form-item :label="t('settings.blocklistUseProxy')">
          <a-switch v-model:checked="form.blocklistUseProxy" />
          <span style="margin-left: 8px; color: #999; font-size: 12px">{{ t('settings.blocklistUseProxyHint') }}</span>
        </a-form-item>
        <a-form-item :label="t('settings.blocklistSyncCron')">
          <a-input v-model:value="form.blocklistSyncCron" placeholder="0 */6 * * *" style="width: 200px" />
          <a-button size="small" style="margin-left: 8px" :loading="blocklistUpdating" @click="triggerBlocklistNow">{{ t('settings.blocklistUpdateNow') }}</a-button>
        </a-form-item>
        <!-- §59.793: 黑名单下载地址〔TR 视角——bridge 网络形态需显式〕
             §59.795: placeholder 动态显示自动推导值〔用户一眼看到默认〕 -->
        <a-form-item :label="t('settings.blocklistDownloadUrl')">
          <a-input v-model:value="form.blocklistDownloadUrl" :placeholder="blocklistAutoUrl || t('settings.blocklistDownloadUrlPlaceholder')" style="width: 400px" />
          <div style="color: #999; font-size: 12px">{{ t('settings.blocklistDownloadUrlHint') }}</div>
        </a-form-item>
        <!-- §59.759 刀F: 自动更新总开关——开启后 auto_update 定时任务生效
             （默认每 6h 检查；执行中任务自动等待；工具层升级版本自动暂缓
             并提示重拉镜像；更新后启动失败自动回滚） -->
        <a-form-item :label="t('settings.autoUpdateEnabled')">
          <!-- §59.759 用户报告修复：:checked 单向受控 → 点击后 prop 未更新
               → antd 受控组件视觉回弹（「保存成功但按钮不变」根因——后端
               实际已写入，纯前端显示问题）。v-model 双向绑定与
               websocketEnabled 等三先例同模式 -->
          <a-switch
            v-model:checked="form.autoUpdateEnabled"
            @change="(v: boolean) => saveBoolSetting('auto_update_enabled', v)"
          />
          <span style="margin-left: 8px; color: #999; font-size: 12px">{{ t('settings.autoUpdateEnabledHint') }}</span>
        </a-form-item>
        <a-form-item :label="t('settings.githubToken')">
          <a-input-password
            v-model:value="form.githubToken"
            :placeholder="t('settings.githubTokenPlaceholder')"
          />
          <span v-if="githubTokenMasked" style="margin-left: 0; color: #999; font-size: 12px; display: block; margin-top: 4px">
            {{ t('settings.githubTokenConfigured', { masked: githubTokenMasked }) }}
            <a style="margin-left: 6px" @click="clearGithubToken">{{ t('settings.githubTokenClear') }}</a>
          </span>
          <span style="margin-left: 0; color: #999; font-size: 12px; display: block; margin-top: 4px">{{ t('settings.githubTokenHint') }}</span>
        </a-form-item>
        <a-form-item :label="t('settings.socksProxy')">
          <a-input v-model:value="form.socksProxy" :placeholder="t('settings.socksProxyPlaceholder')" />
        </a-form-item>

        <!-- §59.497: CookieCloud 完整模块（自 /cookiecloud 独立页迁入——
             独立表 cookie_cloud_configs 真实接线；旧 system_settings 三键
             cookieCloudUrl/Uuid/Password 为死键零消费·UI 移除） -->
        <a-divider>{{ t('settings.cookiecloudConfig') }}</a-divider>
        <CookieCloudModule ref="cookieCloudRef" />

        <a-divider>{{ t('settings.otherSettings') }}</a-divider>
        <a-form-item :label="t('settings.websocketEnabled')">
          <a-switch v-model:checked="form.websocketEnabled" @change="(v: boolean) => saveBoolSetting('websocketEnabled', v)" />
        </a-form-item>

        <a-divider>{{ t('settings.loginSecurity') }}</a-divider>
        <a-form-item :label="t('settings.loginLockoutEnabled')">
          <a-switch v-model:checked="form.loginLockoutEnabled" @change="(v: boolean) => saveBoolSetting('login_lockout_enabled', v)" />
        </a-form-item>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item :label="t('settings.loginMaxRetries')">
              <a-input-number v-model:value="form.loginMaxRetries" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item :label="t('settings.loginLockoutMin')">
              <a-input-number v-model:value="form.loginLockoutMin" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>

        <a-divider>{{ t('settings.rateLimit') }}</a-divider>
        <a-form-item :label="t('settings.rateLimitEnabled')">
          <a-switch v-model:checked="form.rateLimitEnabled" @change="(v: boolean) => saveBoolSetting('rate_limit_enabled', v)" />
        </a-form-item>
        <a-row :gutter="16">
          <a-col :span="8">
            <a-form-item :label="t('settings.rateLimitGlobal')">
              <a-input-number v-model:value="form.rateLimitGlobal" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item :label="t('settings.rateLimitWrite')">
              <a-input-number v-model:value="form.rateLimitWrite" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item :label="t('settings.rateLimitDownload')">
              <a-input-number v-model:value="form.rateLimitDownload" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>

        <a-divider>{{ t('settings.screenshotConfig') }}</a-divider>
        <a-form-item :label="t('settings.screenshotEnabled')">
          <a-switch v-model:checked="form.screenshotEnabled" @change="(v: boolean) => saveBoolSetting('screenshot_enabled', v)" />
        </a-form-item>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item :label="t('settings.screenshotMpvPath')">
              <a-input v-model:value="form.screenshotMpvPath" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item :label="t('settings.screenshotCount')">
              <a-input-number v-model:value="form.screenshotCount" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item :label="t('settings.screenshotMinInterval')">
              <a-input-number v-model:value="form.screenshotMinInterval" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item :label="t('settings.screenshotJpegQuality')">
              <a-input-number v-model:value="form.screenshotJpegQuality" :min="1" :max="100" style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item :label="t('settings.screenshotFormat')">
              <a-select v-model:value="form.screenshotFormat" style="width: 100%">
                <a-select-option value="jpeg">JPEG（默认）</a-select-option>
                <a-select-option value="png">PNG（无损——部分站点要求）</a-select-option>
              </a-select>
            </a-form-item>
          </a-col>
        </a-row>

        <a-divider>{{ t('settings.dataCleanup') }}</a-divider>
        <a-row :gutter="16">
          <a-col :span="8">
            <a-form-item :label="t('settings.cleanupPublishResultDays')">
              <a-input-number v-model:value="form.cleanupPublishResultDays" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item :label="t('settings.cleanupSeenRecordDays')">
              <a-input-number v-model:value="form.cleanupSeenRecordDays" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-row :gutter="16">
          <a-col :span="8">
            <a-form-item :label="t('settings.cleanupNotificationDays')">
              <a-input-number v-model:value="form.cleanupNotificationDays" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item :label="t('settings.cleanupPublishTaskDays')">
              <a-input-number v-model:value="form.cleanupPublishTaskDays" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item :label="t('settings.cleanupReseedMatchDays')">
              <a-input-number v-model:value="form.cleanupReseedMatchDays" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item :label="t('settings.rssCleanupDays')">
              <a-input-number v-model:value="form.rssCleanupDays" :min="0" style="width: 100%" />
              <div style="color:#999;font-size:12px;margin-top:4px">{{ t('settings.rssCleanupDaysHint') }}</div>
            </a-form-item>
          </a-col>
        </a-row>
        <a-row :gutter="16">
          <a-col :span="8">
            <a-form-item :label="t('settings.cleanupPtgenCacheDays')">
              <a-input-number v-model:value="form.cleanupPtgenCacheDays" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item :label="t('settings.cleanupSeedingArchiveDays')">
              <a-input-number v-model:value="form.cleanupSeedingArchiveDays" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item :label="t('settings.cleanupAuditLogDays')">
              <a-input-number v-model:value="form.cleanupAuditLogDays" :min="1" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="8">
            <a-form-item :label="t('settings.cleanupTorrentTrafficDays')">
              <a-input-number v-model:value="form.cleanupTorrentTrafficDays" :min="7" style="width: 100%" />
            </a-form-item>
            <!-- §59.368: 订阅停摆告警阈值——连续失败 N 轮状态列变红 -->
            <a-form-item :label="t('settings.rssFailAlertThreshold')">
              <a-input-number v-model:value="form.rssFailAlertThreshold" :min="1" :max="50" style="width: 120px" />
              <span style="margin-left: 8px; color: #999; font-size: 12px">{{ t('settings.rssFailAlertThresholdHint') }}</span>
            </a-form-item>
          </a-col>
        </a-row>

        <!-- §59.656 刀2：新增 4 框（rule_executions/query_state/coverage/screenshot） -->
        <a-row :gutter="16">
          <a-col :span="6">
            <a-form-item label="规则执行轨迹(天)">
              <a-input-number v-model:value="form.cleanupRuleExecutionsDays" :min="0" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="6">
            <a-form-item label="覆盖查询轨迹(天)">
              <a-input-number v-model:value="form.cleanupQueryStateDays" :min="0" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="6">
            <a-form-item label="辅种覆盖缓存(天)">
              <a-input-number v-model:value="form.cleanupCoverageCacheDays" :min="0" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="6">
            <a-form-item label="截图缓存(天)">
              <a-input-number v-model:value="form.screenshotCacheDays" :min="0" style="width: 100%" />
            </a-form-item>
          </a-col>
        </a-row>

        <a-form-item>
          <a-space>
            <a-button type="primary" :loading="saving" @click="saveSettings">{{ t('common.saveConfig') }}</a-button>
            <a-button @click="fetchSettings">{{ t('common.reset') }}</a-button>
          </a-space>
        </a-form-item>
      </a-form>
    </a-card>

    <a-card :title="t('settings.dataManagement')">
      <a-space>
        <a-button :loading="backingUp" @click="backupSettings">{{ t('settings.exportBackup') }}</a-button>
        <a-upload :before-upload="restoreSettings" :show-upload-list="false" accept=".json">
          <a-button :loading="restoring">{{ t('settings.importBackup') }}</a-button>
        </a-upload>
      </a-space>
    </a-card>

    <ImageHostSettings />
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { message, Modal } from 'ant-design-vue'
import client from '@/api/client'
import { useI18n } from 'vue-i18n'
import { settingsApi } from '@/api/settings'
import CookieCloudModule from './CookieCloudModule.vue'
import { switchAutoSave } from '@/utils/switch-auto-save'
import { formatDateForFilename } from '@/utils/format'
import { downloadBlob } from '@/utils/download'
import ImageHostSettings from './ImageHostSettings.vue'

const { t } = useI18n()

function saveBoolSetting(key: string, value: boolean) {
  return switchAutoSave(() => settingsApi.update(key, { value: String(value) }), t('common.configSaved'))
}

const saving = ref(false)
const blocklistUpdating = ref(false)
const blocklistAutoUrl = ref('')

// §59.792: 立即更新黑名单。§59.797 V-2035-01: 改调专用手动端点——
// Fetch+强制推送一条龙、失败 502 诚实回传（原 scheduler Trigger 通道
// hash 未变不补推）。
async function triggerBlocklistNow() {
  blocklistUpdating.value = true
  try {
    await client.post('/blocklist/update')
    message.success(t('settings.blocklistUpdateTriggered'))
  } catch (e: unknown) {
    message.error(String(e))
  } finally {
    blocklistUpdating.value = false
  }
}
// §59.367 附六: GitHub Token 已配置态脱敏回显（后端 github_token_masked）
const githubTokenMasked = ref('')
const backingUp = ref(false)
const restoring = ref(false)

// §59.497: CookieCloud 模块引用（load 自管·save 并入整页）
const cookieCloudRef = ref<InstanceType<typeof CookieCloudModule> | null>(null)

const form = reactive({
  httpProxy: '',
  otaUseProxy: false,
  blocklistUseProxy: false,
  blocklistSyncCron: '0 */6 * * *',
  blocklistDownloadUrl: '',
  // §59.759 刀F: 自动更新开关（读取回显在 load；保存走 saveBoolSetting）
  autoUpdateEnabled: false,
  githubToken: '',
  socksProxy: '',
  websocketEnabled: true,
  loginLockoutEnabled: false,
  loginMaxRetries: 5,
  loginLockoutMin: 5,
  rateLimitEnabled: false,
  rateLimitGlobal: 600,
  rateLimitWrite: 200,
  rateLimitDownload: 50,
  screenshotEnabled: false,
  screenshotMpvPath: 'mpv',
  screenshotCount: 6,
  screenshotMinInterval: 60,
  screenshotJpegQuality: 85,
  screenshotFormat: 'jpeg',
  cleanupPublishResultDays: 30,
  cleanupSeenRecordDays: 30,
  cleanupNotificationDays: 30,
  cleanupPublishTaskDays: 30,
  cleanupReseedMatchDays: 30,
  rssCleanupDays: 7,
  cleanupPtgenCacheDays: 90,
  cleanupSeedingArchiveDays: 90,
  cleanupAuditLogDays: 90,
  cleanupTorrentTrafficDays: 30,
  // §59.656 刀2：新增 4 框
  cleanupRuleExecutionsDays: 30,
  cleanupQueryStateDays: 30,
  cleanupCoverageCacheDays: 7,
  screenshotCacheDays: 30,
  rssFailAlertThreshold: 5,
})

async function fetchSettings() {
  try {
    const resp = await settingsApi.get()
    const raw = resp.data.data
    const data: Record<string, string> = {}
    if (raw && typeof raw === 'object' && raw.items && typeof raw.items === 'object') {
      Object.assign(data, raw.items)
    } else if (Array.isArray(raw)) {
      for (const item of raw) {
        data[item.key] = item.value
      }
    } else if (raw && typeof raw === 'object') {
      Object.assign(data, raw)
    }
    githubTokenMasked.value = data.github_token_masked || ''
    blocklistAutoUrl.value = data.blocklist_download_url_auto || ''
    // §59.367 附六: 脱敏值作为表单初始值（哨兵）——不动+保存=保持（提交值
    // ==哨兵跳过）；选中删除+保存=清除（空→DELETE）；输入新值+保存=覆盖。
    // 哨兵安全：脱敏串含 ****，真 token（ghp_[A-Za-z0-9]{36}）不含 *。
    form.githubToken = githubTokenMasked.value
    Object.assign(form, {
      httpProxy: data.httpProxy || '',
      otaUseProxy: data.otaUseProxy === 'true',
      blocklistUseProxy: data.tr_blocklist_use_proxy === 'true',
      blocklistSyncCron: data.blocklist_sync_cron || '0 */6 * * *',
      blocklistDownloadUrl: data.blocklist_download_url || '',
      autoUpdateEnabled: data.auto_update_enabled === 'true',
      socksProxy: data.socksProxy || '',
      websocketEnabled: data.websocketEnabled !== 'false',
      loginLockoutEnabled: data.login_lockout_enabled === 'true',
      loginMaxRetries: parseInt(data.login_max_retries) || 5,
      rssFailAlertThreshold: parseInt(data.rss_fail_alert_threshold) || 5,
      loginLockoutMin: parseInt(data.login_lockout_min) || 5,
      rateLimitEnabled: data.rate_limit_enabled === 'true',
      rateLimitGlobal: parseInt(data.rate_limit_global) || 600,
      rateLimitWrite: parseInt(data.rate_limit_write) || 200,
      rateLimitDownload: parseInt(data.rate_limit_download) || 50,
      screenshotEnabled: data.screenshot_enabled === 'true',
      screenshotMpvPath: data.screenshot_mpv_path || 'mpv',
      screenshotCount: parseInt(data.screenshot_count) || 6,
      screenshotMinInterval: parseInt(data.screenshot_min_interval) || 60,
      screenshotJpegQuality: parseInt(data.screenshot_jpeg_quality) || 85,
      screenshotFormat: data.screenshot_format === 'png' ? 'png' : 'jpeg',
      cleanupPublishResultDays: parseInt(data.data_cleanup_publish_result_days) || 30,
      cleanupSeenRecordDays: parseInt(data.data_cleanup_seen_record_days) || 30,
      cleanupNotificationDays: parseInt(data.data_cleanup_notification_days) || 30,
      cleanupPublishTaskDays: parseInt(data.data_cleanup_publish_task_days) || 30,
      cleanupReseedMatchDays: parseInt(data.data_cleanup_reseed_match_days) || 30,
      // §59.752/V-1916-02: 非法值回落 7（原 ||0——NaN 显示 0 与后端
      // readCleanupDays 回落 7 不一致，用户一保存把 0 写回真变不清理）。
      rssCleanupDays: Number.isNaN(parseInt(data.rss_cleanup_days ?? '7')) ? 7 : (parseInt(data.rss_cleanup_days ?? '7') || 0),
      cleanupPtgenCacheDays: parseInt(data.data_cleanup_ptgen_cache_days) || 90,
      cleanupSeedingArchiveDays: parseInt(data.data_cleanup_seeding_archive_days) || 90,
      cleanupAuditLogDays: parseInt(data.data_cleanup_audit_log_days) || 90,
      cleanupTorrentTrafficDays: parseInt(data.torrent_traffic_retention_days) || 30,
  cleanupRuleExecutionsDays: parseInt(data.data_cleanup_rule_executions_days) || 30,
  cleanupQueryStateDays: parseInt(data.data_cleanup_query_state_days) || 30,
  cleanupCoverageCacheDays: parseInt(data.data_cleanup_coverage_cache_days) || 7,
  screenshotCacheDays: parseInt(data.screenshot_cache_days) || 30,
    })
  } catch (e: unknown) {
    message.error((e as Error).message)
  }
}

// §59.367 附六: 清除 GitHub Token——显式 DELETE（与"留空提交=不修改"分离，防误清）
async function clearGithubToken() {
  try {
    await Modal.confirm({
      title: t('settings.githubTokenClearConfirmTitle'),
      content: t('settings.githubTokenClearConfirmBody'),
      okText: t('common.confirm'),
      cancelText: t('common.cancel'),
      okType: 'danger',
    })
  } catch {
    return
  }
  try {
    await settingsApi.remove('github_token')
    message.success(t('settings.githubTokenCleared'))
    form.githubToken = ''
    await fetchSettings()
  } catch {
    message.error(t('settings.githubTokenClearFailed'))
  }
}

async function saveSettings() {
  saving.value = true
  try {
    const entries: [string, string][] = [
      ['httpProxy', form.httpProxy],
      ['otaUseProxy', String(form.otaUseProxy)],
      ['tr_blocklist_use_proxy', String(form.blocklistUseProxy)],
      ['blocklist_sync_cron', form.blocklistSyncCron],
      ['blocklist_download_url', form.blocklistDownloadUrl.trim()],
      // §59.367 附六: github_token 三态语义单独处理（见 saveSettings 内
      // githubToken 分支——哨兵保持/空清除/新值覆盖），不进批量 entries。
      ['socksProxy', form.socksProxy],
      ['websocketEnabled', String(form.websocketEnabled)],
      ['login_lockout_enabled', String(form.loginLockoutEnabled)],
      ['login_max_retries', String(form.loginMaxRetries)],
      ['login_lockout_min', String(form.loginLockoutMin)],
      ['rate_limit_enabled', String(form.rateLimitEnabled)],
      ['rate_limit_global', String(form.rateLimitGlobal)],
      ['rate_limit_write', String(form.rateLimitWrite)],
      ['rate_limit_download', String(form.rateLimitDownload)],
      ['screenshot_enabled', String(form.screenshotEnabled)],
      ['screenshot_mpv_path', form.screenshotMpvPath],
      ['screenshot_count', String(form.screenshotCount)],
      ['screenshot_min_interval', String(form.screenshotMinInterval)],
      ['screenshot_jpeg_quality', String(form.screenshotJpegQuality)],
      ['screenshot_format', form.screenshotFormat],
      ['data_cleanup_publish_result_days', String(form.cleanupPublishResultDays)],
      ['data_cleanup_seen_record_days', String(form.cleanupSeenRecordDays)],
      ['data_cleanup_notification_days', String(form.cleanupNotificationDays)],
      ['data_cleanup_publish_task_days', String(form.cleanupPublishTaskDays)],
      ['data_cleanup_reseed_match_days', String(form.cleanupReseedMatchDays)],
      ['rss_cleanup_days', String(form.rssCleanupDays)],
      ['data_cleanup_ptgen_cache_days', String(form.cleanupPtgenCacheDays)],
      ['data_cleanup_seeding_archive_days', String(form.cleanupSeedingArchiveDays)],
      ['data_cleanup_audit_log_days', String(form.cleanupAuditLogDays)],
      // §59.656 刀2：新增 4 键
      ['data_cleanup_rule_executions_days', String(form.cleanupRuleExecutionsDays)],
      ['data_cleanup_query_state_days', String(form.cleanupQueryStateDays)],
      ['data_cleanup_coverage_cache_days', String(form.cleanupCoverageCacheDays)],
      ['screenshot_cache_days', String(form.screenshotCacheDays)],
      ['torrent_traffic_retention_days', String(form.cleanupTorrentTrafficDays)],
      // §59.368: 订阅停摆告警阈值（默认 5——后端读取时同默认）
      ['rss_fail_alert_threshold', String(form.rssFailAlertThreshold)],
    ]
    for (const [key, value] of entries) {
      await settingsApi.update(key, { value })
    }
    // §59.367 附六: github_token 四态——已配置态三态（脱敏哨兵=保持不动
    // （跳过）｜空=清除（DELETE——"选中删除+保存"路径）｜其它=新值覆盖）
    // + **未配置态写入**（§59.403：28 环境案——首配时 masked 为空，旧条件
    // `masked && ...` 恒 false 整个分支被短路，用户输入的真 token 静默
    // 丢弃不落库；其它环境均 1211 前配好（masked 恒非空）无感——三态
    // 重构漏了第四态"未配置→新值写入"）。哨兵含 **** 与真 token（字母
    // 数字）字符集不相交，输入值不可能撞哨兵。
    const tok = form.githubToken.trim()
    if (githubTokenMasked.value) {
      if (tok !== githubTokenMasked.value) {
        if (tok) {
          await settingsApi.update('github_token', { value: tok })
        } else {
          await settingsApi.remove('github_token')
        }
      }
    } else if (tok) {
      // 未配置态：输入新值直接写入（首配路径——28 环境案修复）
      await settingsApi.update('github_token', { value: tok })
    }
    // §59.497: CookieCloud 独立表保存（模块内 save——失败不阻断整页
    // 其它设置已存成功·提示区分）
    try {
      await cookieCloudRef.value?.save()
    } catch {
      message.warning(t('settings.cookiecloudSaveFailed'))
    }
    message.success(t('settings.settingsSaved'))
    // §59.403: 三态变化（覆盖/清除/首配）统一刷新——哨兵保持（tok==masked）不刷
    if (tok !== githubTokenMasked.value) {
      await fetchSettings()
    }
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    saving.value = false
  }
}

async function backupSettings() {
  backingUp.value = true
  try {
    const resp = await settingsApi.backup()
    const blob = new Blob([JSON.stringify(resp.data, null, 2)], { type: 'application/json' })
    downloadBlob(blob, `pt-forward-backup-${formatDateForFilename()}.json`)
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    backingUp.value = false
  }
}

async function restoreSettings(file: File) {
  restoring.value = true
  try {
    const text = await file.text()
    const data = JSON.parse(text)
    await settingsApi.restore(data)
    message.success(t('settings.backupRestored'))
    fetchSettings()
  } catch (e: unknown) {
    message.error((e as Error).message)
  } finally {
    restoring.value = false
  }
  return false
}

onMounted(fetchSettings)
</script>
