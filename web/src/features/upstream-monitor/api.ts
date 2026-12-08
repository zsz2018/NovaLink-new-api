import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  MonitorBrowserSetup,
  MonitorConfig,
  MonitorHistoryPage,
  MonitorJob,
  MonitorJobDetail,
  MonitorModelSyncEvent,
  MonitorModelSyncPreview,
  MonitorModelSyncPreviewRequest,
  MonitorProfitDetail,
  MonitorProfitDetailRequest,
  MonitorSnapshot,
  MonitorState,
  MonitorSyncRetention,
  MonitorSyncRetentionRule,
} from './types'

export const monitorQueryKey = ['upstream-monitor'] as const
const base = '/api/upstream_monitor'

export const monitorHistoryQueryKey = [...monitorQueryKey, 'history'] as const

export type MonitorHistoryRows = {
  jobs: MonitorJob
  snapshots: MonitorSnapshot
  'model_sync/history': MonitorModelSyncEvent
}

export async function getMonitorHistory<K extends keyof MonitorHistoryRows>(
  history: K,
  page: number,
  pageSize: number,
  signal?: AbortSignal
): Promise<MonitorHistoryPage<MonitorHistoryRows[K]>> {
  const response = await api.get<{
    success: boolean
    data: MonitorHistoryPage<MonitorHistoryRows[K]>
  }>(`${base}/${history}`, { params: { p: page, page_size: pageSize }, signal })
  return requireServerSuccess(response.data).data
}

const modelSyncRetentionPath = `${base}/model_sync/retention`
export const monitorSyncRetentionQueryKey = [
  ...monitorQueryKey,
  'sync-retention',
] as const

export async function getMonitorSyncRetention(
  signal?: AbortSignal
): Promise<MonitorSyncRetention> {
  const response = await api.get<{
    success: boolean
    data: MonitorSyncRetention
  }>(modelSyncRetentionPath, { signal })
  return requireServerSuccess(response.data).data
}

export async function saveMonitorSyncRetention(
  settings: MonitorSyncRetention
): Promise<MonitorSyncRetention> {
  const response = await api.put<{
    success: boolean
    data: MonitorSyncRetention
  }>(modelSyncRetentionPath, settings)
  return requireServerSuccess(response.data).data
}

export async function cleanMonitorSyncHistory(
  rule: MonitorSyncRetentionRule
): Promise<{ deleted: number }> {
  const response = await api.post<{
    success: boolean
    data: { deleted: number }
  }>(`${base}/model_sync/history/cleanup`, rule)
  return requireServerSuccess(response.data).data
}

export async function getMonitorSnapshot(
  id: string,
  signal?: AbortSignal
): Promise<MonitorSnapshot> {
  const response = await api.get<{ success: boolean; data: MonitorSnapshot }>(
    `${base}/snapshots/${encodeURIComponent(id)}`,
    { signal }
  )
  return requireServerSuccess(response.data).data
}

export async function getMonitorState(): Promise<MonitorState> {
  const response = await api.get<{ success: boolean; data: MonitorState }>(
    `${base}/state`
  )
  return requireServerSuccess(response.data).data
}

export async function getMonitorBrowserSetup(): Promise<
  Record<string, MonitorBrowserSetup>
> {
  const response = await api.get<{
    success: boolean
    data: { browser_setup: Record<string, MonitorBrowserSetup> }
  }>(`${base}/browser_setup`)
  return requireServerSuccess(response.data).data.browser_setup
}

export async function getMonitorProfitDetail(
  request: MonitorProfitDetailRequest
): Promise<MonitorProfitDetail> {
  const response = await api.get<{
    success: boolean
    data: MonitorProfitDetail
  }>(`${base}/profit/detail`, { params: request })
  return requireServerSuccess(response.data).data
}

export async function previewMonitorModelSync(
  request: MonitorModelSyncPreviewRequest,
  signal?: AbortSignal
): Promise<MonitorModelSyncPreview> {
  const response = await api.post<{
    success: boolean
    data: MonitorModelSyncPreview
  }>(`${base}/model_sync/preview`, request, { signal })
  return requireServerSuccess(response.data).data
}

export async function saveMonitorConfig(config: MonitorConfig): Promise<void> {
  const response = await api.put(`${base}/config`, config)
  requireServerSuccess(response.data)
}

export async function pairMonitorDevice(
  name: string,
  proofToken: string
): Promise<{ device_id: string; code: string; expires_at: number }> {
  const response = await api.post(
    `${base}/devices/pair`,
    { name },
    {
      headers: { 'X-Security-Proof': proofToken },
    }
  )
  return requireServerSuccess(response.data).data
}

export async function revokeMonitorDevice(id: string): Promise<void> {
  const response = await api.delete(`${base}/devices/${encodeURIComponent(id)}`)
  requireServerSuccess(response.data)
}

export async function deleteMonitorDeviceRecord(id: string): Promise<void> {
  const response = await api.delete(
    `${base}/devices/${encodeURIComponent(id)}/record`
  )
  requireServerSuccess(response.data)
}

export async function createMonitorJob(input: {
  account_id: string
  device_id: string
  flow_id: string
  mode: 'record' | 'collect'
  record_target?: 'backup'
}): Promise<MonitorJob> {
  const response = await api.post(`${base}/jobs`, input)
  return requireServerSuccess(response.data).data
}

export async function getMonitorJob(id: string): Promise<MonitorJobDetail> {
  const response = await api.get(`${base}/jobs/${encodeURIComponent(id)}`)
  return requireServerSuccess(response.data).data
}

export async function controlMonitorJob(
  id: string,
  action: 'cancel' | 'resume' | 'retry'
): Promise<MonitorJob> {
  const response = await api.post(
    `${base}/jobs/${encodeURIComponent(id)}/control`,
    { action }
  )
  return requireServerSuccess(response.data).data
}
