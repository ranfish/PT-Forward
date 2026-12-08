import client from './client'
import type { ApiResponse, SeedingClientConfig } from './types'

export type DownloadClientConfig = SeedingClientConfig

export interface DownloadTask {
  id: number
  created_at: string
  updated_at: string
  source: string
  subscription_id?: number
  client_uid: number
  info_hash: string
  torrent_name: string
  save_path: string
  total_size: number
  site_name: string
  status: string
  progress: number
  upload_speed: number
  download_speed: number
  ratio: number
  uploaded: number
  num_seeds: number
  num_peers: number
  error_message: string
  transfer_status: string
  transfer_client_uid: number
  transfer_hash: string
  transferred_at?: string
  deleted_at?: string
  delete_action: string
  category: string
}

export interface DownloadTaskListResponse {
  items: DownloadTask[]
  total: number
  page: number
  size: number
}

// §59.655 刀2：下载规则任务（1:N·「任务绑下载器绑下载规则」）
export interface RuleTask {
  id?: number
  created_at?: string
  updated_at?: string
  client_uid: number
  role: string
  name: string
  rule_ids: string // JSON 数组字符串（如 [3,7,13]）
  enabled: boolean
  eval_cron: string
  scope: string // managed | all
  save_path: string // 可选过滤·空=全下载器
}

export const downloadsApi = {
  list(params?: { page?: number; size?: number; client_id?: number; status?: string }) {
    const query = new URLSearchParams()
    if (params?.page) query.set('page', String(params.page))
    if (params?.size) query.set('size', String(params.size))
    if (params?.client_id) query.set('client_id', String(params.client_id))
    if (params?.status) query.set('status', params.status)
    const qs = query.toString()
    return client.get<ApiResponse<DownloadTaskListResponse>>(`/downloads${qs ? '?' + qs : ''}`)
  },

  get(id: number) {
    return client.get<ApiResponse<DownloadTask>>(`/downloads/${id}`)
  },

  delete(id: number, deleteCompanions: boolean) {
    return client.delete<ApiResponse<unknown>>(`/downloads/${id}`, { data: { deleteCompanions } })
  },

  bulkAction(ids: number[], action: string, deleteCompanions?: boolean) {
    return client.post<ApiResponse<{ succeeded: number; failed: number }>>(`/downloads/bulk-action`, {
      ids,
      action,
      deleteCompanions,
    })
  },

  addByUrl(clientId: number, url: string, category?: string, paused?: boolean) {
    return client.post<ApiResponse<DownloadTask>>('/downloads', {
      clientId,
      url,
      category: category || '',
      paused: paused || false,
    })
  },

  retryTransfer(id: number) {
    return client.post<ApiResponse<unknown>>(`/downloads/${id}/retry-transfer`)
  },

  listConfigs() {
    return client.get<ApiResponse<DownloadClientConfig[]>>('/downloads/configs')
  },

  createConfig(data: Partial<DownloadClientConfig>) {
    return client.post<ApiResponse<DownloadClientConfig>>('/downloads/configs', data)
  },

  updateConfig(id: number, data: Partial<DownloadClientConfig>) {
    return client.put<ApiResponse<DownloadClientConfig>>(`/downloads/configs/${id}`, data)
  },

  deleteConfig(id: number) {
    return client.delete<ApiResponse<unknown>>(`/downloads/configs/${id}`)
  },

  // §59.655 刀2：下载规则任务（1:N 任务级绑定——rule_tasks）
  listRuleTasks(params?: { role?: string; client_uid?: number }) {
    return client.get<ApiResponse<RuleTask[]>>('/rule-tasks', { params })
  },
  createRuleTask(data: Partial<RuleTask>) {
    return client.post<ApiResponse<RuleTask>>('/rule-tasks', data)
  },
  updateRuleTask(id: number, data: Partial<RuleTask>) {
    return client.put<ApiResponse<RuleTask>>(`/rule-tasks/${id}`, data)
  },
  deleteRuleTask(id: number) {
    return client.delete<ApiResponse<unknown>>(`/rule-tasks/${id}`)
  },

  spaceStats() {
    return client.get<ApiResponse<SpaceStat[]>>('/downloads/space-stats')
  },
}

export interface SpaceStat {
  clientId: number
  name: string
  freeSpace: number
  totalSpace: number
  pendingBytes: number
  effectiveFree: number
  torrentCount: number
  downloadingCount: number
}
