import axios from 'axios'
import router from '@/router'
import { disconnectNotificationStream } from '@/composables/useNotificationToast'
import i18n from '@/composables/useI18n'

const client = axios.create({
  baseURL: '/api/v1',
  timeout: 30000,
  headers: { 'Content-Type': 'application/json' },
})

let isRefreshing = false
// §59.609 刀1（审计 25）：订阅者签名携带可选 err——失败路径经此通道 reject 排队者
let refreshSubscribers: Array<(token: string, err?: unknown) => void> = []

function onTokenRefreshed(token: string) {
  refreshSubscribers.forEach((cb) => cb(token))
  refreshSubscribers = []
}

function addRefreshSubscriber(cb: (token: string, err?: unknown) => void) {
  refreshSubscribers.push(cb)
}

// §59.609 刀1（审计 25）：refresh 失败/无 refreshToken 两路径的队列失败通知单点——
// 逐个通知（err 非空时排队 Promise 走 reject·调用方拿到错误、loading 可结束）后清空。
// 原两路径只 refreshSubscribers=[] 裸清空 → 排队 Promise 永不 settle、await 永久挂起。
function failRefreshQueue(err: unknown) {
  refreshSubscribers.forEach((cb) => cb('', err))
  refreshSubscribers = []
}

client.interceptors.request.use((config) => {
  const token = localStorage.getItem('pt-forward-access-token')
  if (token) {
    config.headers.Authorization = `Bearer ${token}`
  }
  return config
})

client.interceptors.response.use(
  (resp) => {
    const body = resp.data
    if (body && body.code !== undefined && body.code !== 0) {
      return Promise.reject(new Error(body.message || i18n.global.t('common.requestFailed')))
    }
    return resp
  },
  async (error) => {
    const originalRequest = error.config

    if (error.response?.status === 401 && !originalRequest._retry) {
      originalRequest._retry = true

      if (isRefreshing) {
        // §59.609 刀1：排队 Promise 补 reject 通道（原只 resolve——失败时永不 settle）
        return new Promise((resolve, reject) => {
          addRefreshSubscriber((token: string, err?: unknown) => {
            if (err) {
              reject(err)
              return
            }
            originalRequest.headers.Authorization = `Bearer ${token}`
            resolve(client(originalRequest))
          })
        })
      }

      isRefreshing = true
      const refreshToken = localStorage.getItem('pt-forward-refresh-token')

      if (refreshToken) {
        try {
          const resp = await axios.post('/api/v1/auth/refresh', { refreshToken })
          const { accessToken, refreshToken: newRefresh } = resp.data.data
          localStorage.setItem('pt-forward-access-token', accessToken)
          localStorage.setItem('pt-forward-refresh-token', newRefresh)

          onTokenRefreshed(accessToken)
          isRefreshing = false

          originalRequest.headers.Authorization = `Bearer ${accessToken}`
          return client(originalRequest)
        } catch (refreshErr) {
          // §59.609 刀1：失败时逐个通知排队者（reject 携带刷新失败原始 err——保真归因）再清空
          isRefreshing = false
          failRefreshQueue(refreshErr)
          localStorage.removeItem('pt-forward-access-token')
          localStorage.removeItem('pt-forward-refresh-token')
          // 回归审核修②：401 断通知流（防旧 token SSE 死循环重连）
          disconnectNotificationStream()
          router.push({ name: 'Login' })
        }
      } else {
        // §59.609 刀1：无 refreshToken 同型第二处——同样逐个通知（携带原始 401 err）
        isRefreshing = false
        failRefreshQueue(error)
        localStorage.removeItem('pt-forward-access-token')
        localStorage.removeItem('pt-forward-refresh-token')
        // 回归审核修②：401 断通知流（防旧 token SSE 死循环重连）
        disconnectNotificationStream()
        router.push({ name: 'Login' })
      }
    }

    const msg = error.response?.data?.message || error.message || i18n.global.t('common.networkError')
    return Promise.reject(new Error(msg))
  },
)

export default client
