import { defineStore } from 'pinia'
import { ref } from 'vue'
import { authApi } from '@/api/auth'
import router from '@/router'
import { useWebSocketStore } from './websocket'
import { connectNotificationStream, disconnectNotificationStream } from '@/composables/useNotificationToast'

export const useAuthStore = defineStore('auth', () => {
  const accessToken = ref(localStorage.getItem('pt-forward-access-token') || '')
  const isLoggedIn = ref(!!accessToken.value)

  async function login(username: string, password: string) {
    const resp = await authApi.login({ username, password })
    const data = resp.data.data
    accessToken.value = data.accessToken
    isLoggedIn.value = true
    localStorage.setItem('pt-forward-access-token', data.accessToken)
    localStorage.setItem('pt-forward-refresh-token', data.refreshToken)
    // 回归审核修①：SPA 登录无页面刷新——显式连接通知流（App.vue mounted
    // 时未登录·token 写入后不重触发 mounted）
    connectNotificationStream()
  }

  function logout() {
    const wsStore = useWebSocketStore()
    wsStore.disconnect()
    // 回归审核修②：登出断通知流（与 websocket 同款——防 SSE 持旧 token 死循环重连）
    disconnectNotificationStream()
    accessToken.value = ''
    isLoggedIn.value = false
    localStorage.removeItem('pt-forward-access-token')
    localStorage.removeItem('pt-forward-refresh-token')
    router.push({ name: 'Login' })
  }

  return { accessToken, isLoggedIn, login, logout }
})
