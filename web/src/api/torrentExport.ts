import client from './client'
import type { ApiResponse } from './types'

// §59.710 种子导出——三维单线映射「下载器→路径→站点→种子」。
// 响应形态〔raw map 端点 snake_case〕。

export interface ExportSiteCount {
  site: string
  count: number
}

export interface ExportPathSite {
  path: string
  sites: ExportSiteCount[]
  total: number
}

export interface ExportSeedItem {
  hash: string
  name: string
}

export interface ExportReportRow {
  hash: string
  name: string
  save_path: string
  site: string
  source: string
  error?: string
}

export interface TorrentExportTask {
  id: number
  created_at: string
  updated_at: string
  client_uid: number
  save_path: string
  site_name: string
  hashes_json?: string
  status: 'pending' | 'running' | 'completed' | 'failed'
  total: number
  exported: number
  refetched: number
  skipped: number
  report_json?: string
  zip_path?: string
  error_message?: string
}

export const torrentExportApi = {
  // 级联聚合〔一次轻量 RPC——方案 a〕
  options(clientId: number) {
    return client.get<ApiResponse<{ paths: ExportPathSite[]; total: number }>>('/torrents/export/options', {
      params: { client_id: clientId },
    })
  },
  // 种子搜索〔hash/name 二维模糊+三维过滤〕
  seeds(clientId: number, params: { save_path?: string; site?: string; search?: string }) {
    return client.get<ApiResponse<{ items: ExportSeedItem[]; total: number }>>('/torrents/export/seeds', {
      params: { client_id: clientId, ...params },
    })
  },
  // 创建异步任务〔统一 zip——单颗也 zip〕
  createTask(data: { clientId: number; savePath: string; site: string; hashes: string[] }) {
    return client.post<ApiResponse<{ task_id: number }>>('/torrents/export/tasks', data)
  },
  // 任务列表〔按下载器过滤〕
  listTasks(clientId: number) {
    return client.get<ApiResponse<{ tasks: TorrentExportTask[] }>>('/torrents/export/tasks', {
      params: { client_id: clientId },
    })
  },
  // 单任务状态
  getTask(id: number) {
    return client.get<ApiResponse<TorrentExportTask>>(`/torrents/export/tasks/${id}`)
  },
  // 逐颗报告
  report(id: number) {
    return client.get<ApiResponse<{ rows: ExportReportRow[] }>>(`/torrents/export/tasks/${id}/report`)
  },
  // 删除任务+产物
  deleteTask(id: number) {
    return client.delete<ApiResponse<{ deleted: boolean }>>(`/torrents/export/tasks/${id}`)
  },
  // 产物下载〔流式 zip——axios blob 携带 Authorization·大库 GB 级零内存〕
  downloadTask(id: number) {
    return client.get<Blob>(`/torrents/export/tasks/${id}/download`, { responseType: 'blob' })
  },
}
