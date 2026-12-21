import client from './client'
import type { ApiResponse, PaginatedData } from './types'

export interface AuditLog {
  id: number
  created_at: string
  actor: string
  module: string
  action: string
  target_type: string
  target_id: string
  detail: string
  result: string
}

export interface UpdateInfo {
  has_update: boolean
  current_version: string
  latest_version: string
  release_notes: string
  download_url: string
  error?: string
  // §59.759 刀F: 工具层判定——false=镜像依赖落后（stale：仅 OTA 会致功能
  // 异常，按钮禁用+重拉镜像指引）
  tools_ok?: boolean
  tools_known?: boolean
  // §59.759 刀F: stale 明细〔tool: 需 X 实际 Y〕
  image_layer_stale?: string[]
  // §59.759 刀F: latest ∈ 本地回滚黑名单（曾在本环境启动失败已自动回滚
  // ——按钮保留+警示确认）
  rolled_back?: boolean
}

export const systemApi = {
  health() {
    return client.get<ApiResponse<{ status: string; version: string; uptime: string }>>('/system/health')
  },
  info() {
    return client.get<ApiResponse<{ version: string; buildTime: string; goVersion: string }>>('/system/info')
  },
  listLogs(params?: { level?: string; limit?: number }) {
    return client.get<ApiResponse<{ items: string[]; total: number }>>('/system/logs', { params })
  },
  clearLogs() {
    return client.delete<ApiResponse<void>>('/system/logs')
  },
  listAuditLogs(params?: Record<string, unknown>) {
    return client.get<ApiResponse<PaginatedData<AuditLog>>>('/system/audit-logs', { params })
  },
  checkUpdate() {
    return client.get<ApiResponse<UpdateInfo>>('/system/check-update')
  },
  // §59.688 审计85 V-03：版本显式确认（后端比对 release——不匹配即拒）
  performUpdate(version: string) {
    return client.post<ApiResponse<{ status: string; latest_version: string; current_version: string }>>('/system/update', { version })
  },
}
