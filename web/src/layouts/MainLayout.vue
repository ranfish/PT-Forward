<template>
  <a-layout style="min-height: 100vh">
    <a-layout-sider
      v-model:collapsed="collapsed"
      collapsible
      :width="220"
      theme="dark"
    >
      <div class="logo">PT-Forward</div>
      <a-menu
        v-model:selected-keys="selectedKeys"
        v-model:open-keys="openKeys"
        theme="dark"
        mode="inline"
      >
        <a-menu-item-group :title="t('nav.resourceManagement')">
          <a-menu-item key="/" @click="$router.push('/')">
            <template #icon><DashboardOutlined /></template>
            <span>{{ t('nav.dashboard') }}</span>
          </a-menu-item>
          <a-menu-item key="/sites" @click="$router.push('/sites')">
            <template #icon><GlobalOutlined /></template>
            <span>{{ t('nav.sites') }}</span>
          </a-menu-item>
          <a-menu-item key="/downloaders" @click="$router.push('/downloaders')">
            <template #icon><CloudDownloadOutlined /></template>
            <span>{{ t('nav.downloaders') }}</span>
          </a-menu-item>
          <a-menu-item key="/subscriptions" @click="$router.push('/subscriptions')">
            <template #icon><NotificationOutlined /></template>
            <span>{{ t('nav.subscriptions') }}</span>
          </a-menu-item>
        </a-menu-item-group>

        <a-menu-item-group :title="t('nav.coreFeatures')">
          <a-sub-menu key="seeding-sub">
            <template #icon><ThunderboltOutlined /></template>
            <template #title>{{ t('nav.seeding') }}</template>
            <a-menu-item key="/seeding" @click="$router.push('/seeding')">{{ t('nav.seedingDashboard') }}</a-menu-item>
            <a-menu-item key="/seeding/scoring" @click="$router.push('/seeding/scoring')">{{ t('nav.seedingScoring') }}</a-menu-item>
            <a-menu-item key="/seeding/torrents" @click="$router.push('/seeding/torrents')">{{ t('nav.seedingTorrents') }}</a-menu-item>
            <a-menu-item key="/seeding/stats" @click="$router.push('/seeding/stats')">{{ t('nav.seedingStats') }}</a-menu-item>
          </a-sub-menu>
          <a-sub-menu key="publish-sub">
            <template #icon><SendOutlined /></template>
            <template #title>{{ t('nav.publish') }}</template>
            <a-menu-item key="/publish" @click="$router.push('/publish')">总览</a-menu-item>
            <a-menu-item key="/publish/seeds" @click="$router.push('/publish/seeds')">种子配置</a-menu-item>
            <a-menu-item key="/publish/torrents" @click="$router.push('/publish/torrents')">一种多站</a-menu-item>
            <a-menu-item key="/publish/data" @click="$router.push('/publish/data')">一站多种</a-menu-item>
            <a-menu-item key="/publish/auto" @click="$router.push('/publish/auto')">自动发布</a-menu-item>
            <a-menu-item key="/publish/logs" @click="$router.push('/publish/logs')">发布日志</a-menu-item>
            <a-menu-item key="/publish/rules" @click="$router.push('/publish/rules')">发布规则</a-menu-item>
          </a-sub-menu>
          <a-menu-item key="/reseed" @click="$router.push('/reseed')">
            <template #icon><CopyOutlined /></template>
            <span>{{ t('nav.reseed') }}</span>
          </a-menu-item>
          <a-menu-item key="/downloads" @click="$router.push('/downloads')">
            <template #icon><DownloadOutlined /></template>
            <span>{{ t('nav.downloads') }}</span>
          </a-menu-item>
          <a-menu-item key="/rules" @click="$router.push('/rules')">
            <template #icon><ProfileOutlined /></template>
            <span>{{ t('nav.deleteRules') }}</span>
          </a-menu-item>
          <a-menu-item key="/iyuu" @click="$router.push('/iyuu')">
            <template #icon><ApiOutlined /></template>
            <span>{{ t('nav.iyuu') }}</span>
          </a-menu-item>
          <a-menu-item key="/cloud-fp" @click="$router.push('/cloud-fp')">
            <template #icon><CloudOutlined /></template>
            <span>{{ t('nav.cloudFp') }}</span>
          </a-menu-item>
          <a-menu-item key="/lifecycle" @click="$router.push('/lifecycle')">
            <template #icon><HeartOutlined /></template>
            <span>{{ t('nav.lifecycle') }}</span>
          </a-menu-item>
          <a-menu-item key="/scheduler" @click="$router.push('/scheduler')">
            <template #icon><FieldTimeOutlined /></template>
            <span>{{ t('nav.scheduler') }}</span>
          </a-menu-item>
        </a-menu-item-group>

        <a-menu-item-group :title="t('nav.system')">
          <a-menu-item key="/system" @click="$router.push('/system')">
            <template #icon><DashboardOutlined /></template>
            <span>{{ t('nav.systemHealth') }}</span>
          </a-menu-item>
          <a-menu-item key="/events" @click="$router.push('/events')">
            <template #icon><UnorderedListOutlined /></template>
            <span>{{ t('nav.torrentEvents') }}</span>
          </a-menu-item>
          <a-menu-item key="/httpclient" @click="$router.push('/httpclient')">
            <template #icon><StopOutlined /></template>
            <span>{{ t('nav.freezeStatus') }}</span>
          </a-menu-item>
          <a-menu-item key="/fingerprints" @click="$router.push('/fingerprints')">
            <template #icon><SafetyOutlined /></template>
            <span>{{ t('nav.fingerprints') }}</span>
          </a-menu-item>
          <a-menu-item key="/logs" @click="$router.push('/logs')">
            <template #icon><FileTextOutlined /></template>
            <span>{{ t('nav.logs') }}</span>
          </a-menu-item>
          <a-menu-item key="/orphans" @click="$router.push('/orphans')">
            <template #icon><FolderOpenOutlined /></template>
            <span>{{ t('orphan.title') }}</span>
          </a-menu-item>
          <a-menu-item key="/audit" @click="$router.push('/audit')">
            <template #icon><AuditOutlined /></template>
            <span>{{ t('nav.audit') }}</span>
          </a-menu-item>
          <a-sub-menu key="settings-sub">
            <template #icon><SettingOutlined /></template>
            <template #title>{{ t('nav.settings') }}</template>
            <a-menu-item key="/settings" @click="$router.push('/settings')">{{ t('nav.settings') }}</a-menu-item>
            <a-menu-item key="/settings/notifications" @click="$router.push('/settings/notifications')">{{ t('nav.notifications') }}</a-menu-item>
            <a-menu-item key="/settings/auth" @click="$router.push('/settings/auth')">{{ t('nav.authSettings') }}</a-menu-item>
            <a-menu-item key="/settings/filter-rules" @click="$router.push('/settings/filter-rules')">{{ t('nav.filterRules') }}</a-menu-item>
          </a-sub-menu>
        </a-menu-item-group>
      </a-menu>
      <div class="sidebar-version">
        <span>{{ backendVersion }}</span>
        <a-button type="link" size="small" style="padding: 0 0 0 4px; font-size: 12px;" :loading="updateChecking" @click="checkUpdate">
          检查更新
        </a-button>
      </div>
    </a-layout-sider>

    <a-modal v-model:open="updateModalVisible" title="系统更新" :footer="null" width="500px" :mask-closable="!updating" :keyboard="!updating">
      <div v-if="updateChecking" style="text-align: center; padding: 20px;">
        <a-spin tip="正在检查更新..." />
      </div>
      <div v-else-if="updateInfo">
        <a-descriptions :column="1" size="small" bordered>
          <a-descriptions-item label="当前版本">{{ updateInfo.current_version }}</a-descriptions-item>
          <a-descriptions-item label="最新版本">
            <span :style="{ color: updateInfo.has_update ? '#fa541c' : '#52c41a' }">
              {{ updateInfo.latest_version || '-' }}
            </span>
          </a-descriptions-item>
        </a-descriptions>
        <div v-if="updateInfo.error" style="color: #ff4d4f; margin-top: 12px;">{{ updateInfo.error }}</div>
        <!-- §59.759 刀F: stale 态警示——本版含工具层升级，仅 OTA 无法完整生效。
             tools_ok 缺省（旧后端/未知）按无障碍处理（fail-open 与后端同哲学） -->
        <a-alert v-if="updateInfo.has_update && updateInfo.tools_ok === false" type="warning" show-icon style="margin-top: 12px;">
          <template #message>本版本包含工具层升级</template>
          <template #description>
            <div>重拉镜像以获取新功能（Docker 部署）：</div>
            <pre style="white-space: pre-wrap; font-size: 12px; margin: 4px 0;">docker compose pull && docker compose up -d</pre>
            <div v-if="updateInfo.image_layer_stale?.length" style="color: #999; font-size: 12px;">
              {{ updateInfo.image_layer_stale.join('；') }}
            </div>
          </template>
        </a-alert>
        <!-- §59.759 刀F: 回滚黑名单警示——该版本曾在本环境启动失败已自动回滚。
             按钮保留（手动重试允许——用户可能已排障）+警示文案 -->
        <a-alert v-if="updateInfo.has_update && updateInfo.rolled_back" type="error" show-icon style="margin-top: 12px;">
          <template #message>该版本曾在本环境启动失败</template>
          <template #description>
            <div>此前更新此版本后连续启动失败，已自动回滚。若问题已修复可重试，否则请等待新版本。</div>
          </template>
        </a-alert>
        <div v-if="updateInfo.has_update" style="margin-top: 16px;">
          <!-- §59.499: antd-vue Alert 默认插槽不渲染（全库同型第三处）——正文移入 #description -->
          <!-- §59.503 附二: v-if 判净化后结果（releaseNotesClean）——判原始值时
               "仅 Full Changelog 一行"的 body 净化后空串 → Alert 标题在内容空
               （存量 release 形态实证）；v-if 与显示同源杜绝 -->
          <a-alert v-if="releaseNotesClean" type="info" show-icon style="margin-bottom: 12px;">
            <template #message>更新内容</template>
            <template #description>
              <pre style="white-space: pre-wrap; font-size: 12px; max-height: 200px; overflow: auto; margin: 0;">{{ releaseNotesClean }}</pre>
            </template>
          </a-alert>
          <!-- §59.759 刀F: stale 时禁用更新按钮（新代码+旧工具=未测试组合——
               §59.756 组合不兼容实证）；黑名单态保留按钮（警示已显） -->
          <a-popconfirm
            v-if="updateInfo.tools_ok !== false"
            :title="updateInfo.rolled_back
              ? '该版本曾在本环境启动失败已自动回滚，确认重试？系统将自动重启。'
              : '确认更新？系统将自动重启。'"
            ok-text="确认"
            cancel-text="取消"
            @confirm="performUpdate"
          >
            <a-button type="primary" :loading="updating" style="width: 100%">
              {{ updating ? '正在下载并更新...' : '立即更新' }}
            </a-button>
          </a-popconfirm>
          <a-button v-else type="primary" disabled style="width: 100%">
            需先重拉镜像（OTA 已暂停）
          </a-button>
          <div style="text-align: center; margin-top: 8px; color: #999; font-size: 12px;">
            更新过程约 1-2 分钟，完成后系统自动重启
          </div>
        </div>
        <div v-else style="text-align: center; padding: 20px; color: #52c41a;">
          <a-check-circle-outlined style="font-size: 24px;" />
          <div style="margin-top: 8px;">已是最新版本</div>
        </div>
      </div>
    </a-modal>

    <a-layout>
      <a-layout-header class="header">
        <div class="header-right">
          <!-- TODO: 全局任务监控面板（暂注释，待功能完善后启用）
          <a-popover trigger="click" placement="bottomRight">
            <a-badge :count="activeTaskCount" :offset="[-2, 4]" size="small">
              <a-button type="text" :loading="taskLoading">
                <template #icon><ThunderboltOutlined /></template>
              </a-button>
            </a-badge>
            <template #content>
              <div style="min-width: 260px">
                <div style="font-weight: 600; margin-bottom: 8px">后台任务</div>
                <div v-if="activeTasks.length === 0" style="color: #999; font-size: 12px">无运行中的任务</div>
                <div v-for="task in activeTasks" :key="task.key" style="display: flex; align-items: center; gap: 8px; padding: 4px 0; font-size: 12px">
                  <a-spin v-if="task.running" size="small" />
                  <CheckCircleFilled v-else style="color: #52c41a" />
                  <span style="flex: 1">{{ task.label }}</span>
                  <span v-if="task.detail" style="color: #999">{{ task.detail }}</span>
                </div>
              </div>
            </template>
          </a-popover>
          -->
          <a-select
            :value="locale"
            size="small"
            style="width: 100px"
            @change="switchLocale"
          >
            <a-select-option value="zh-CN">{{ t('common.chinese') }}</a-select-option>
            <a-select-option value="en">English</a-select-option>
          </a-select>
          <a-button type="text" @click="toggleTheme">
            <template #icon>
              <BulbOutlined />
            </template>
          </a-button>
          <a-button type="text" danger @click="authStore.logout()">
            <template #icon><LogoutOutlined /></template>
            {{ t('auth.logout') }}
          </a-button>
        </div>
      </a-layout-header>
      <a-layout-content class="content">
        <router-view />
      </a-layout-content>
    </a-layout>
  </a-layout>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { message as antMessage } from 'ant-design-vue'
import {
  DashboardOutlined,
  GlobalOutlined,
  CloudDownloadOutlined,
  NotificationOutlined,
  ThunderboltOutlined,
  CheckCircleFilled,
  CopyOutlined,
  SendOutlined,
  DownloadOutlined,
  ProfileOutlined,
  SafetyOutlined,
  FileTextOutlined,
  FolderOpenOutlined,
  AuditOutlined,
  SettingOutlined,
  BulbOutlined,
  LogoutOutlined,
  ApiOutlined,
  CloudOutlined,
  VideoCameraOutlined,
  ClusterOutlined,
  HeartOutlined,
  FieldTimeOutlined,
  UnorderedListOutlined,
  StopOutlined,
} from '@ant-design/icons-vue'
import { useAuthStore } from '@/stores/auth'
import { useTheme } from '@/composables/useTheme'
import { useWebSocketStore } from '@/stores/websocket'
import { systemApi } from '@/api/system'
import type { UpdateInfo } from '@/api/system'

const { t, locale } = useI18n()
const route = useRoute()
const authStore = useAuthStore()
const { toggle: toggleTheme } = useTheme()
const wsStore = useWebSocketStore()

const backendVersion = ref('-')
const updateChecking = ref(false)
const updateModalVisible = ref(false)
const updateInfo = ref<UpdateInfo | null>(null)

// §59.503: 更新信息剥内部章节前缀——GitHub 自动 Release notes 每行=commit
// 标题原文，行首 "§59.XXX[ 附N]：" 是 docs/31 章节锚定（commit 侧必须保留
// ——项目管理需要），对更新弹窗读者是无意义前缀。展示层逐行剥掉：
// ①冒号形态 "§59.502 附：内容" → 剥到冒号（含）
// ②无冒号形态 "§59.500 刀3 MI 素材融合" → 剥编号+附标记+后随空白
// 内容中间的 § 引用（如 "——§59.159 形态①"）非行首不动；无分隔符紧跟
// 内容（§59.500刀3）不剥（保守防误伤）。
const reSectionPrefix = /^(\s*(?:[-*]\s*)?)§\d+(?:\.\d+)?(?:\s*附[一二三四五六七八九十百\d]*)?(?:[：:]\s*|\s+)/
// §59.503 附:只保留更新内容本体——剥 GitHub 自动 notes 的非内容元素：
// ①列表标记 "* " ②行尾 " by @user in https://…" ③结构行（## What's Changed /
// **Full Changelog**·含 ## New Contributors 等 ## 通配）④首尾空行 trim
const reListMark = /^\s*[-*]\s+/
const reTailAuthor = /\s+by\s+@\S+\s+in\s+\S+\s*$/
const reStructLine = /^\s*(?:##\s|\*\*Full Changelog\*\*)/
// §59.522: 内部维护 commit 行过滤——「AGENTS.md: vX 版本行」纯流程行/
// 「docs: §X 追记…落盘」纯补充行（内容与主 commit 重复）对用户是噪声
// （git log 生成形态带「- 」列表前缀——正则需兼容）
const reInternalLine = /^\s*(?:[-*]\s*)?(?:AGENTS\.md:\s*|docs:\s*)/
function stripSectionPrefix(notes: string): string {
  return notes
    .split('\n')
    .filter((line) => !reStructLine.test(line))
    .filter((line) => !reInternalLine.test(line))
    .map((line) =>
      line.replace(reSectionPrefix, '$1').replace(reListMark, '').replace(reTailAuthor, ''),
    )
    .join('\n')
    .trim()
}

// §59.503 附二: 净化结果单点 computed——v-if 与显示同源（空 body/仅
// 结构行的存量 release 净化后空 → Alert 整体隐藏，诚实无内容）
const releaseNotesClean = computed(() =>
  updateInfo.value?.release_notes ? stripSectionPrefix(updateInfo.value.release_notes) : '',
)
const updating = ref(false)

function switchLocale(lang: string) {
  locale.value = lang
  localStorage.setItem('pt-forward-locale', lang)
}

const collapsed = ref(false)
const openKeys = ref<string[]>([])

const selectedKeys = computed(() => [route.path])

watch(
  () => route.path,
  (path) => {
    if (path.startsWith('/seeding')) {
      if (!openKeys.value.includes('seeding-sub')) {
        openKeys.value = [...openKeys.value, 'seeding-sub']
      }
    }
    if (path.startsWith('/publish')) {
      if (!openKeys.value.includes('publish-sub')) {
        openKeys.value = [...openKeys.value, 'publish-sub']
      }
    }
    if (path.startsWith('/settings')) {
      if (!openKeys.value.includes('settings-sub')) {
        openKeys.value = [...openKeys.value, 'settings-sub']
      }
    }
  },
  { immediate: true },
)

// 全局任务监控（暂注释，待功能完善后启用）
// const taskLoading = ref(false)
// const activeTasks = ref<Array<{ key: string; label: string; running: boolean; detail?: string }>>([])
// const activeTaskCount = computed(() => activeTasks.value.filter(t => t.running).length)
// let taskPollTimer: ReturnType<typeof setInterval> | null = null

// async function pollBackgroundTasks() {
//   taskLoading.value = true
//   const tasks: typeof activeTasks.value = []
//   try {
//     const resp = await systemApi.info()
//     const data = resp.data?.data as Record<string, unknown> | undefined
//     const seedingActive = (data?.seedingActive as number) || 0
//     if (seedingActive > 0) {
//       tasks.push({ key: 'seeding', label: '刷流引擎', running: true, detail: `${seedingActive} 种子做种中` })
//     }
//   } catch { /* silent */ }
//   if (tasks.length === 0) {
//     tasks.push({ key: 'idle', label: '所有系统正常', running: false })
//   }
//   activeTasks.value = tasks
//   taskLoading.value = false
// }

onMounted(() => {
  wsStore.connect()
  systemApi.health().then((resp) => {
    backendVersion.value = resp.data?.data?.version || '-'
  }).catch(() => {})
  // pollBackgroundTasks()
  // taskPollTimer = setInterval(pollBackgroundTasks, 15000)
})

onUnmounted(() => {
  // if (taskPollTimer) clearInterval(taskPollTimer)
})

async function checkUpdate() {
  updateChecking.value = true
  updateModalVisible.value = true
  updateInfo.value = null
  try {
    const resp = await systemApi.checkUpdate()
    updateInfo.value = resp.data.data as unknown as UpdateInfo
  } catch {
    updateInfo.value = {
      has_update: false,
      current_version: backendVersion.value,
      latest_version: '',
      release_notes: '',
      download_url: '',
      error: '检查更新失败，请检查网络连接',
    }
  } finally {
    updateChecking.value = false
  }
}

async function performUpdate() {
  updating.value = true
  try {
    // §59.688 审计85 V-03：携带确认的目标版本（后端与 release 比对）
    const targetVersion = updateInfo.value?.latest_version || ''
    await systemApi.performUpdate(targetVersion)
    antMessage.loading('正在下载并更新，系统将在几秒后重启...', 0)
    setTimeout(() => {
      window.location.reload()
    }, 30000)
  } catch {
    antMessage.error('更新失败')
    updating.value = false
  }
}
</script>

<style scoped>
.logo {
  height: 48px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  font-size: 18px;
  font-weight: 700;
  letter-spacing: 1px;
}

.sidebar-version {
  padding: 8px 16px 16px;
  text-align: center;
  color: rgba(255, 255, 255, 0.35);
  font-size: 11px;
  font-family: monospace;
  margin-top: auto;
}

.header {
  background: #fff;
  padding: 0 24px;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.08);
}

.header-right {
  display: flex;
  align-items: center;
  gap: 8px;
}

.content {
  margin: 16px;
  padding: 24px;
  background: #fff;
  border-radius: 8px;
  min-height: 360px;
}

:deep(.dark) .header {
  background: #141414;
}

:deep(.dark) .content {
  background: #1f1f1f;
}
</style>
