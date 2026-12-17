import client from './client'
import type { ApiResponse } from './types'

// §59.630 刀4：自动发布 API（任务 CRUD+记录+重试——刀3 后端的消费面）。

export interface AutoPublishTask {
  id: number
  created_at: string
  updated_at: string
  name: string
  enabled: boolean
  enabled_at: string | null
  client_uid: number
  save_path: string
  target_sites: string // JSON 数组
  rule_ids: string // JSON 数组
  record_total?: number
  record_done?: number
  record_failed?: number
  record_active?: number
  /** §59.728: 推种分类/标签（任务级） */
  push_category?: string
  push_tags?: string | string[]
}

export interface AutoPublishRecord {
  id: number
  created_at: string
  updated_at: string
  task_id: number
  task_name?: string
  client_uid: number
  save_path: string
  name: string
  info_hash: string
  status: string
  detail: string // JSON [{site,status,reason}]
  retry_count?: number // §59.689 自动重试计数（0=未重试）
}

export const autoPublishApi = {
  listTasks() {
    return client.get<ApiResponse<{ items: AutoPublishTask[]; total: number }>>('/publish/auto-publish/tasks')
  },
  createTask(data: { name?: string; enabled?: boolean; client_uid?: number; save_path?: string; target_sites?: string[]; rule_ids?: number[]; push_category?: string; push_tags?: string[] }) {
    return client.post<ApiResponse<AutoPublishTask>>('/publish/auto-publish/tasks', data)
  },
  updateTask(id: number, updates: Record<string, unknown>) {
    return client.put<ApiResponse<AutoPublishTask>>(`/publish/auto-publish/tasks/${id}`, updates)
  },
  deleteTask(id: number) {
    return client.delete<ApiResponse<{ message: string }>>(`/publish/auto-publish/tasks/${id}`)
  },
  listRecords(params?: { status?: string; task_id?: number; page?: number; pageSize?: number }) {
    return client.get<ApiResponse<{ items: AutoPublishRecord[]; total: number }>>('/publish/auto-publish/records', { params })
  },
  retryRecord(id: number) {
    return client.post<ApiResponse<{ message: string }>>(`/publish/auto-publish/records/${id}/retry`)
  },
}

// parseSiteDetail 记录 detail 解析（站级明细 [{site,status,reason}]）。
export function parseSiteDetail(detail: string): Array<{ site: string; status: string; reason?: string }> {
  if (!detail) return []
  try {
    return JSON.parse(detail)
  } catch {
    return []
  }
}

// parseJSONSites 任务 target_sites/rule_ids 解析。
export function parseJSONSites(raw: string): string[] {
  if (!raw) return []
  try {
    return JSON.parse(raw)
  } catch {
    return []
  }
}

export function parseJSONRuleIDs(raw: string): number[] {
  if (!raw) return []
  try {
    return JSON.parse(raw)
  } catch {
    return []
  }
}
