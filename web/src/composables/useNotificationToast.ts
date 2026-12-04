import { onBeforeUnmount, onMounted } from 'vue'
import { notification } from 'ant-design-vue'
// 审计 50 刀4（D-4·U-P1-9）：前端 SSE 通知流+右上角 toast。
// 数据源：GET /api/v1/notifications/stream（事件类型 notification.dispatch）。
// 认证：query token（对齐 LogViewer 的 SSE 惯例——EventSource 无法带 header）。

export interface NotificationStreamEvent {
  event: string
  title: string
  message: string
  level: string
  priority: number
  timestamp: string
}

let eventSource: EventSource | null = null
let reconnectTimer: ReturnType<typeof setTimeout> | null = null

const RECONNECT_DELAY_MS = 15_000

function levelToNotificationType(level: string): 'success' | 'info' | 'error' | 'warning' {
  switch (level) {
    case 'Success':
    case 'success':
      return 'success'
    case 'Error':
    case 'error':
      return 'error'
    case 'warn':
    case 'warning':
      return 'warning'
    default:
      return 'info'
  }
}

function showToast(se: NotificationStreamEvent) {
  const type = levelToNotificationType(se.level)
  notification[type]({
    message: se.title,
    description: se.message,
    duration: se.priority <= 1 ? 0 : 4.5, // 高优（1）不自动关闭
    placement: 'topRight',
    // 回归审核修⑤：key 去重（同 event:title 不堆叠——重复事件 toast 风暴防御）
    key: `notify:${se.event}:${se.title}`,
  })
}

function connect() {
  // CI 修复（EventSource 环境防御）：vitest/jsdom 等环境无 EventSource——
  // 安全跳过（v0.0.1779 login 挂钩后 auth.test.ts 走到此处 ReferenceError）。
  if (typeof EventSource === 'undefined') return
  // 回归审核修①：登录后连流（SPA 无页面刷新——mounted 检查一次不够）
  const token = localStorage.getItem('pt-forward-access-token')
  if (!token) return
  if (eventSource) return // 幂等（已连接跳过——refresh token 场景重复触发）
  const proto = window.location.protocol === 'https:' ? 'https:' : 'http:'
  const url = `${proto}//${window.location.host}/api/v1/notifications/stream?token=${token}`
  eventSource = new EventSource(url)

  eventSource.addEventListener('notification.dispatch', (ev) => {
    try {
      const se = JSON.parse((ev as MessageEvent).data) as NotificationStreamEvent
      if (se && se.title) {
        showToast(se)
      }
    } catch {
      // 非 JSON 帧忽略（心跳/注释帧）
    }
  })

  // 断线重连（SSE 原生只自动重连一次——主动轮询式重连）
  eventSource.onerror = () => {
    disconnect()
    // 回归审核修②：401/token 失效死循环防御——重连前 gate
    // （token 已清除〔登出/401 拦截〕则停止——等待下次登录显式连接）
    if (!localStorage.getItem('pt-forward-access-token')) return
    reconnectTimer = setTimeout(connect, RECONNECT_DELAY_MS)
  }
}

function disconnect() {
  if (eventSource) {
    eventSource.close()
    eventSource = null
  }
  if (reconnectTimer) {
    clearTimeout(reconnectTimer)
    reconnectTimer = null
  }
}

// useNotificationToast：App.vue 全局挂载一次（登录后才连——token 存在即连）。
export function useNotificationToast(): void {
  onMounted(connect) // 已登录直连（token gate 在 connect 内）
  onBeforeUnmount(disconnect)
}

// 登录/登出挂点（显式调用——对齐 useWebSocketStore.disconnect 惯例）：
// login 成功 → connectNotificationStream()；logout/401 清除 → disconnectNotificationStream()。
export function connectNotificationStream(): void {
  connect()
}

export function disconnectNotificationStream(): void {
  disconnect()
}

// 测试钩子（单元可注入 mock fetch——SSE 无 DOM 环境跳过）。
export const _internal = { showToast, levelToNotificationType }
