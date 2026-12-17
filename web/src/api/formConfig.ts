import client from './client'
import type { ApiResponse } from './types'

// §59.156 切片 3: 站点发布配置中心（HTML 上传半自动）
export interface FormValueMapping {
  label: string
  value: string
  standard_keys?: string[]
  auto?: boolean | null
}

export interface PublishFormConfig {
  enabled: boolean
  framework?: string
  pre_audit_url?: string
  anonymous?: boolean
  offer?: boolean
  form_fields?: Record<string, string>
  value_mappings?: Record<string, FormValueMapping[]>
  tag_config_legacy?: { mode?: string } | null
}

export interface FormConfigDiffItem {
  domain: string
  kind: 'matched' | 'changed' | 'added' | 'removed' | 'renamed' | 'keys_drift' // §59.690: keys_drift 键层提示（renamed 系 §59.378 后端既有·类型补全）
  label: string
  current_value?: string
  draft_value?: string
  current_keys?: string[]
  draft_keys?: string[] // §59.690: drift/changed/renamed 项的词条库侧键
  auto_false?: boolean
  field_rename?: string
}

export const formConfigApi = {
  get(siteName: string) {
    return client.get<ApiResponse<{ site_name: string; config: PublishFormConfig | null }>>(
      '/publish/form-config/get',
      { params: { site_name: siteName } },
    )
  },
  parse(siteName: string, html: string) {
    return client.post<
      ApiResponse<{ site_name: string; draft: PublishFormConfig; merged: PublishFormConfig; diffs: FormConfigDiffItem[] }>
    >('/publish/form-config/parse', { site_name: siteName, html })
  },
  setAnonymous(siteName: string, anonymous: boolean) {
    return client.post<ApiResponse<{ ok: boolean; warning?: string }>>('/publish/form-config/set-anonymous', {
      site_name: siteName,
      anonymous,
    })
  },
  setOffer(siteName: string, offer: boolean) {
    return client.post<ApiResponse<{ ok: boolean; warning?: string }>>('/publish/form-config/set-offer', {
      site_name: siteName,
      offer,
    })
  },
  apply(siteName: string, config: PublishFormConfig, note?: string) {
    return client.post<ApiResponse<{ ok: boolean }>>('/publish/form-config/apply', {
      site_name: siteName,
      config,
      note,
    })
  },
}

export interface LocalAuditFinding {
  code: string
  message: string
  source: string
}

export interface ExecuteResult {
  status: string
  message: string
  local_audit?: LocalAuditFinding[]
  pre_audit?: { passed: boolean; totalScore: number; details?: Array<{ ruleType: string; errorCode: string; message: string; level: string }> } | null
  form?: Record<string, string>
  form_labels?: Record<string, string> // §59.310: 字段名→"域名 · 值label" 可读化
  tag_assets?: string[] // §59.311: 标签资产（canonical 键——Tab1 ③ 同源）
  tags_labels?: string[] // §59.312: 标签投递 label（与 tags 索引对齐）
  tags?: string[]
  upload?: { torrent_id?: string; detail_url?: string } | null
  target_torrent_url?: string
}

export interface PublishTarget {
  name: string
  has_pre_audit: boolean
}

export interface SiteBatchTask {
  task_id: string
  target_site: string
  total: number
  done: number
  current_title?: string
  results: Array<{ info_hash: string; title: string; status: string; message?: string; torrent_id?: string; url?: string }>
  stop_requested?: boolean
  finished: boolean
  error?: string
  started_at: string
  finished_at?: string
}

export const executeApi = {
  targets() {
    return client.get<ApiResponse<PublishTarget[]>>('/publish/form-config/targets')
  },
  // §59.166 一站多种：N 种×1 站批量（任务化+轮询）
  // §59.728: pushCategory/pushTags 推种分类/标签透传（页面级配置）
  executeSiteBatch(infoHashes: string[], targetSite: string, pushCategory?: string, pushTags?: string[]) {
    return client.post<ApiResponse<{ task_id: string; total: number; interval_seconds: number }>>('/publish/seeds/execute-site-batch', {
      infoHashes,
      targetSite,
      pushCategory: pushCategory || '',
      pushTags: pushTags || [],
    })
  },
  siteBatchProgress(taskId: string) {
    return client.get<ApiResponse<SiteBatchTask | null>>(`/publish/seeds/site-batch-progress?task_id=${encodeURIComponent(taskId)}`)
  },
  siteBatchActive(site: string) {
    return client.get<ApiResponse<SiteBatchTask | null>>(`/publish/seeds/site-batch-progress?site=${encodeURIComponent(site)}&active=1`)
  },
  // §59.166: 不带 site → 全部活跃任务（选站不持久化下刷新恢复的无锚查询）
  siteBatchActiveAll() {
    return client.get<ApiResponse<SiteBatchTask[] | null>>('/publish/seeds/site-batch-progress?active=1')
  },
  // §59.513: 批量发布 graceful 停止（幂等三态——当前颗完整执行完后终止）
  siteBatchCancel(site: string) {
    return client.post<ApiResponse<{ message: string; task_id?: string }>>(`/publish/seeds/site-batch-cancel?site=${encodeURIComponent(site)}`)
  },
  execute(infoHash: string, targetSite: string, opts?: { dryRun?: boolean; tagOverrides?: string[]; anonymous?: boolean; pushOnly?: boolean; torrentId?: string; pushClientId?: string | number; pushSavePath?: string }) {
    // 空可选字段不发送：push_client_id 后端为 uint，空串会致 JSON 解码失败
    // （曾被"必填"文案掩盖——DryRun 400 案）
    const body: Record<string, unknown> = {
      info_hash: infoHash,
      target_site: targetSite,
      dry_run: opts?.dryRun ?? true,
      tag_overrides: opts?.tagOverrides ?? [],
      anonymous: opts?.anonymous ?? false,
      push_only: opts?.pushOnly ?? false,
    }
    if (opts?.torrentId) body.torrent_id = opts.torrentId
    if (opts?.pushClientId !== undefined && opts.pushClientId !== '') body.push_client_id = opts.pushClientId
    if (opts?.pushSavePath) body.push_save_path = opts.pushSavePath
    return client.post<ApiResponse<{ result: ExecuteResult }>>('/publish/seeds/execute', body)
  },
}
