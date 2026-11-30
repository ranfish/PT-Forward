import { defineStore } from 'pinia'
import { ref, computed } from 'vue'

export const useWebSocketStore = defineStore('websocket', () => {
  const connected = ref(false)
  const messages = ref<Record<string, unknown>[]>([])
  const lastMessage = computed(() => messages.value[messages.value.length - 1] || null)
  let ws: WebSocket | null = null
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let reconnectAttempts = 0
  let heartbeatTimer: ReturnType<typeof setInterval> | null = null
  const activeChannels = ref<string[]>([])
  let stopped = false

  function startHeartbeat() {
    stopHeartbeat()
    heartbeatTimer = setInterval(() => {
      if (ws && ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: 'ping' }))
      }
    }, 30000)
  }

  function stopHeartbeat() {
    if (heartbeatTimer) {
      clearInterval(heartbeatTimer)
      heartbeatTimer = null
    }
  }

  function connect() {
    const token = localStorage.getItem('pt-forward-access-token')
    if (!token) return

    // §59.611（审计 27 刀1）: 本标志语义 =「本次断开是否由主动 disconnect 引起」
    // 的一次性状态。connect 入口复位（token 校验通过后、new WebSocket 之前）：
    // disconnect 后再次 connect 可重建连接；无 token 不复位——保留主动断开窗口，
    // 迟到 onclose 不会在未登录期触发重连。主动断开后不自动重连由两条既有机制
    // 保证：disconnect 清 reconnectTimer + onclose 的取反窗口（原 connect 入口
    // 的永久门闩形态已废弃，静态锚禁止回归）。
    stopped = false

    if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
      return
    }

    const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const url = `${protocol}//${location.host}/api/v1/ws`

    // §59.611 迟到关闭守卫：handler 绑定本实例——被新连接取代后的迟到
    // onclose/onerror 不清当前连接、不误关新 socket、不触发重连。
    const sock = new WebSocket(url)
    ws = sock

    sock.onopen = () => {
      sock.send(JSON.stringify({ type: 'auth', token }))
    }

    sock.onmessage = (event) => {
      try {
        const msg = JSON.parse(event.data)
        if (msg.type === 'server.connected') {
          connected.value = true
          reconnectAttempts = 0
          startHeartbeat()
          if (activeChannels.value.length > 0) {
            sock.send(JSON.stringify({ type: 'subscribe', channels: activeChannels.value }))
          }
          return
        }
        if (msg.type === 'error' && !connected.value) {
          sock.close()
          return
        }
        messages.value = [...messages.value, msg]
        if (messages.value.length > 200) {
          messages.value = messages.value.slice(-100)
        }
      } catch {
        console.warn('[ws] failed to parse message')
      }
    }

    sock.onclose = () => {
      if (ws !== sock) return
      connected.value = false
      ws = null
      stopHeartbeat()
      if (!stopped) {
        scheduleReconnect()
      }
    }

    sock.onerror = () => {
      if (ws !== sock) return
      sock.close()
    }
  }

  function scheduleReconnect() {
    if (reconnectTimer) clearTimeout(reconnectTimer)
    const delay = Math.min(1000 * Math.pow(2, reconnectAttempts), 30000)
    reconnectAttempts++
    reconnectTimer = setTimeout(connect, delay)
  }

  function disconnect() {
    stopped = true
    if (reconnectTimer) clearTimeout(reconnectTimer)
    reconnectTimer = null
    reconnectAttempts = 0
    stopHeartbeat()
    ws?.close()
    ws = null
    connected.value = false
    messages.value = []
  }

  function subscribe(channels: string[]) {
    activeChannels.value = [...new Set([...activeChannels.value, ...channels])]
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: 'subscribe', channels }))
    }
  }

  function unsubscribe(channels: string[]) {
    activeChannels.value = activeChannels.value.filter((c) => !channels.includes(c))
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ type: 'unsubscribe', channels }))
    }
  }

  return { connected, messages, lastMessage, connect, disconnect, subscribe, unsubscribe }
})
