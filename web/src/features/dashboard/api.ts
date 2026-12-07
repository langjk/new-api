/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { api } from '@/lib/api'

import type {
  FlowQuotaDataItem,
  QuotaDataItem,
  UptimeGroupResult,
} from './types'

// ============================================================================
// Dashboard APIs
// ============================================================================

// ----------------------------------------------------------------------------
// Quota & Usage Data
// ----------------------------------------------------------------------------

// Get user quota data within a time range
// Admin users get all users' data by default.
export async function getUserQuotaDates(
  params: {
    start_timestamp: number
    end_timestamp: number
    default_time?: string
    username?: string
  },
  isAdmin = false
) {
  const endpoint = isAdmin ? '/api/data' : '/api/data/self'
  const res = await api.get<{ success: boolean; data: QuotaDataItem[] }>(
    endpoint,
    { params }
  )
  return res.data
}

// ----------------------------------------------------------------------------
// System Monitoring
// ----------------------------------------------------------------------------

export async function getUserQuotaDataByUsers(params: {
  start_timestamp: number
  end_timestamp: number
}) {
  const res = await api.get<{ success: boolean; data: QuotaDataItem[] }>(
    '/api/data/users',
    { params }
  )
  return res.data
}

export async function getFlowQuotaDates(
  params: {
    start_timestamp: number
    end_timestamp: number
    default_time?: string
    username?: string
  },
  isAdmin = false
) {
  const endpoint = isAdmin ? '/api/data/flow' : '/api/data/flow/self'
  const res = await api.get<{
    success: boolean
    data?: FlowQuotaDataItem[]
    message?: string
  }>(endpoint, { params })
  return res.data
}

// Get uptime monitoring status for all services
export async function getUptimeStatus() {
  const res = await api.get<{ success: boolean; data: UptimeGroupResult[] }>(
    '/api/uptime/status'
  )
  return res.data
}

export interface DownstreamUsageSite {
  name: string
  updated_at: number
  available_from: number
  error: string
  data: QuotaDataItem[]
}
export async function getDownstreamUsage(
  params: { start_timestamp: number; end_timestamp: number },
  signal?: AbortSignal
) {
  const response = await api.get<{
    success: boolean
    message?: string
    data?: DownstreamUsageSite[]
  }>('/api/data/downstreams', { params, signal })
  return response.data
}

export interface ChannelUsageGroup {
  user_id: number
  username: string
  display_name: string
  /** On owner rows, the supplier that opened this sub-account. */
  parent_id?: number
  source: string
  quota: number
  recent_quota: number
  channel_count: number
  retained_count: number
  period_quota?: number
  downstreams?: ChannelUsageDownstream[]
}
export interface ChannelUsageDownstream {
  downstream: string
  quota: number
  recent_quota: number
  period_quota: number
}
export interface ChannelUsageTimelinePoint {
  created_at: number
  source: string
  quota: number
}
export interface ChannelUsageTotals {
  sources: ChannelUsageGroup[]
  users: ChannelUsageGroup[]
  timeline?: ChannelUsageTimelinePoint[]
  all_users: boolean
  metric: string
  updated_at: number
  window_start: number
  window_end: number
  error: string
  recent_error: string
  range?: {
    active: boolean
    requested_start: number
    requested_end: number
    actual_start: number
    actual_end: number
    available_from: number
    available_until: number
    samples: number
    status: 'all_time' | 'complete' | 'partial' | 'unavailable'
  }
}
export async function getChannelUsageTotals(
  signal?: AbortSignal,
  params?: { start_timestamp: number; end_timestamp: number }
) {
  const response = await api.get<{
    success: boolean
    message?: string
    data?: ChannelUsageTotals
    quota_per_unit: number
  }>('/api/data/channel-totals', { signal, params })
  return response.data
}

export interface HubOverviewChannels {
  total: number
  enabled: number
  auto_disabled: number
  manually_disabled: number
  staging: number
  dead: number
  azure_total: number
  azure_probed: number
}

export interface HubOverviewChannelAlert {
  id: number
  name: string
  type: number
  status: number
  group: string
  test_time: number
  created_time: number
  creator_username?: string
}

export interface HubOverviewConsumption {
  available: boolean
  total_quota: number
  recent_quota: number
  recent_available: boolean
  recent_status: string
  updated_at: number
  window_start: number
  window_end: number
  source_count: number
  supplier_count?: number
  error: string
}

export interface HubOverviewDispatcher {
  enabled: boolean
  running: boolean
  counts: Record<string, number>
  last_tick_at: number
  last_usage_sync_at: number
  last_man_usage_sync_at: number
  last_dashboard_sync_at: number
  last_group_sync_at: number
  last_azure_probe_at: number
  last_error: string
  downstream_total: number
  downstream_enabled: number
}

export interface HubOverviewDownstream {
  name: string
  enabled: boolean
  statistics_mode: string
  updated_at: number
  error: string
  quota_24h: number
  requests_24h: number
}

export interface HubOverviewAuditItem {
  event_id: string
  created_at: number
  severity: string
  category: string
  action: string
  username: string
  route: string
  status: number
  success: boolean
}

export interface HubOverviewPushItem {
  id: number
  pushed_at: number
  channel_id: number
  channel_name: string
  downstream: string
  downstream_group: string
  action: string
  status: string
  event: string
  error_message: string
}

export interface HubOverviewSyncItem {
  id: number
  started_at: number
  sync_type: string
  status: string
  target_count: number
  failed_count: number
  summary: string
  error_message: string
}

export interface HubOverviewIncidents {
  audit_critical_24h: number
  audit_high_24h: number
  push_failed_24h: number
  push_retry_24h: number
  push_success_24h: number
  sync_failed_24h: number
  sync_partial_24h: number
  recent_audit_alerts: HubOverviewAuditItem[]
  recent_push_failures: HubOverviewPushItem[]
  recent_sync_issues: HubOverviewSyncItem[]
}

export interface HubOverviewData {
  scope: 'all' | 'own'
  quota_per_unit: number
  channels: HubOverviewChannels
  consumption: HubOverviewConsumption
  channel_alerts: HubOverviewChannelAlert[]
  dispatcher?: HubOverviewDispatcher
  downstreams?: HubOverviewDownstream[]
  incidents?: HubOverviewIncidents
}

export async function getHubOverview(signal?: AbortSignal) {
  const response = await api.get<{
    success: boolean
    message?: string
    data?: HubOverviewData
  }>('/api/data/overview', { signal })
  return response.data
}
