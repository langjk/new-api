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

import type { QuotaDataItem } from './types'

// ============================================================================
// Hub Dashboard APIs
// ============================================================================

export interface DownstreamUsageSite {
  name: string
  enabled?: boolean
  statistics_mode?: string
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
    quota_per_unit?: number
  }>('/api/data/downstreams', { params, signal })
  return response.data
}

export interface ChannelUsageGroup {
  user_id: number
  username: string
  display_name: string
  /** On owner rows, the supplier that opened this sub-account. */
  parent_id?: number
  parent_username?: string
  source: string
  quota: number
  recent_quota: number
  channel_count: number
  retained_count: number
  period_quota?: number
  settled_quota?: number
  unsettled_quota?: number
  settlement_count?: number
  last_settled_at?: number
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

export interface ChannelAccountSourceMember {
  user_id: number
  username: string
  display_name: string
  is_sub_account: boolean
  channel_count: number
  quota: number
  recent_quota: number
  period_quota: number
}

export interface ChannelAccountSourceGroup {
  user_id: number
  username: string
  display_name: string
  source: string
  quota: number
  recent_quota: number
  period_quota: number
  channel_count: number
  sub_account_count: number
  members?: ChannelAccountSourceMember[]
}

export interface ChannelCreatedRange {
  active: boolean
  start: number
  end: number
}

export interface ChannelUsageTotals {
  sources: ChannelUsageGroup[]
  users: ChannelUsageGroup[]
  account_sources?: ChannelAccountSourceGroup[]
  available_sources?: string[]
  active_sources?: string[]
  channel_created_range?: ChannelCreatedRange
  timeline?: ChannelUsageTimelinePoint[]
  daily_timeline?: ChannelUsageTimelinePoint[]
  account_start_at?: number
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

export interface ChannelUsageTotalsQueryParams {
  start_timestamp?: number
  end_timestamp?: number
  sources?: string
  channel_created_start?: number
  channel_created_end?: number
}

export async function getChannelUsageTotals(
  signal?: AbortSignal,
  params?: ChannelUsageTotalsQueryParams
) {
  const response = await api.get<{
    success: boolean
    message?: string
    data?: ChannelUsageTotals
    quota_per_unit: number
  }>('/api/data/channel-totals', { signal, params })
  return response.data
}

export type AccountSettlementStatus = 'active' | 'voided'

export interface AccountSettlementRecord {
  id: number
  user_id: number
  username: string
  display_name: string
  parent_id?: number
  parent_username?: string
  quota: number
  settled_at: number
  remark: string
  status: AccountSettlementStatus
  operator_id: number
  operator_username: string
  voided_at: number
  voided_by: number
  voided_by_username: string
  void_reason: string
  created_at: number
  updated_at: number
}

export interface AccountSettlementAccountOption {
  user_id: number
  username: string
  display_name: string
  parent_id?: number
  parent_username?: string
  consumed_quota: number
  settled_quota: number
  unsettled_quota: number
  settlement_count: number
  last_settled_at?: number
}

export interface AccountSettlementSummary {
  total_consumed_quota: number
  total_settled_quota: number
  total_unsettled_quota: number
  filtered_active_quota: number
  filtered_active_count: number
  filtered_voided_count: number
}

export interface AccountSettlementListData {
  items: AccountSettlementRecord[]
  total: number
  page: number
  page_size: number
  can_manage: boolean
  summary: AccountSettlementSummary
  accounts: AccountSettlementAccountOption[]
}

export interface AccountSettlementQueryParams {
  user_id?: number
  status?: 'all' | AccountSettlementStatus
  start_timestamp?: number
  end_timestamp?: number
  keyword?: string
  page?: number
  page_size?: number
}

export async function getAccountSettlements(
  params?: AccountSettlementQueryParams,
  signal?: AbortSignal
) {
  const response = await api.get<{
    success: boolean
    message?: string
    data?: AccountSettlementListData
    quota_per_unit: number
  }>('/api/data/settlements', { params, signal })
  return response.data
}

export async function createAccountSettlement(payload: {
  user_id: number
  quota?: number
  amount_usd?: number
  settled_at: number
  remark: string
}) {
  const response = await api.post<{
    success: boolean
    message?: string
    data?: AccountSettlementRecord
    quota_per_unit?: number
  }>('/api/data/settlements', payload)
  return response.data
}

export async function updateAccountSettlement(
  id: number,
  payload: {
    quota?: number
    amount_usd?: number
    settled_at: number
    remark: string
  }
) {
  const response = await api.put<{
    success: boolean
    message?: string
    data?: AccountSettlementRecord
    quota_per_unit?: number
  }>(`/api/data/settlements/${id}`, payload)
  return response.data
}

export async function voidAccountSettlement(
  id: number,
  payload: { reason: string }
) {
  const response = await api.post<{
    success: boolean
    message?: string
    data?: AccountSettlementRecord
    quota_per_unit?: number
  }>(`/api/data/settlements/${id}/void`, payload)
  return response.data
}

export interface DailyStatementSourceAmount {
  source: string
  quota: number
}

export interface DailyStatementDownstreamAmount {
  downstream: string
  quota: number
}

export interface DailyStatementUserRow {
  user_id: number
  parent_id?: number
  parent_username?: string
  username: string
  display_name: string
  quota: number
  sources: DailyStatementSourceAmount[]
  downstreams: DailyStatementDownstreamAmount[]
}

export interface DailyStatementUserOption {
  user_id: number
  parent_id?: number
  parent_username?: string
  username: string
  display_name: string
  month_quota: number
  total_quota?: number
}

export type DailyStatementDayStatus =
  | 'settled'
  | 'live'
  | 'pending'
  | 'future'
  | 'unrecorded'

export interface DailyStatementDay {
  date: string
  day_start: number
  day_end: number
  status: DailyStatementDayStatus
  settled_at: number
  quota: number
  users: DailyStatementUserRow[]
  sources: DailyStatementSourceAmount[]
  downstreams: DailyStatementDownstreamAmount[]
}

export interface DailyStatementSummary {
  month_quota: number
  total_quota?: number
  settled_quota: number
  live_quota: number
  settled_days: number
  active_days: number
  average_daily_quota: number
  peak_date: string
  peak_quota: number
}

export interface DailyStatementsData {
  scope?: 'all' | 'month'
  month: string
  account_start_date?: string
  period_start?: string
  period_end?: string
  timezone: string
  settlement_time: string
  today: string
  all_users: boolean
  selected_user_id: number
  available_from: string
  users: DailyStatementUserOption[]
  summary: DailyStatementSummary
  days: DailyStatementDay[]
}

export async function getDailyStatements(
  params?: { scope?: 'all' | 'month'; month?: string; user_id?: number },
  signal?: AbortSignal
) {
  const response = await api.get<{
    success: boolean
    message?: string
    data?: DailyStatementsData
    quota_per_unit: number
  }>('/api/data/daily-statements', { params, signal })
  return response.data
}

function getLocalTimezoneOffsetSeconds(): number {
  return -new Date().getTimezoneOffset() * 60
}

export interface SupplyAnalyticsSummary {
  total: number
  enabled: number
  auto_disabled: number
  manually_disabled: number
  staging: number
  dead: number
  azure_total: number
  azure_probed: number
  azure_ptu: number
  openai_total?: number
  openai_probed?: number
  added_in_window: number
  died_in_window: number
  added_today: number
  added_yesterday: number
  azure_added_today: number
  azure_added_yesterday: number
  azure_added_in_window: number
  openai_added_today?: number
  openai_added_yesterday?: number
  openai_added_in_window?: number
}

export interface SupplySourceStat {
  source: string
  total: number
  enabled: number
  auto_disabled: number
  manually_disabled: number
  staging: number
  dead: number
  added_today: number
  added_in_window: number
  used_quota: number
}

export interface SupplyChannelTypeStat {
  type: number
  total: number
  enabled: number
  auto_disabled: number
  manually_disabled: number
  staging: number
  dead: number
  added_today: number
  added_in_window: number
  used_quota: number
}

export interface SupplyAzureTierStat {
  tier: string
  total: number
  enabled: number
  auto_disabled: number
  manually_disabled: number
  staging: number
  dead: number
  added_today: number
  added_in_window: number
}

export interface SupplyAzureRegionStat {
  region: string
  total: number
  enabled: number
  dead: number
  added_today: number
  added_in_window: number
}

export interface SupplyAzureTierCount {
  tier: string
  count: number
}

export interface SupplyTodayHourlyPoint {
  hour_start: number
  added: number
  azure_added: number
}

export interface SupplyTodaySummary {
  day_start: number
  total: number
  enabled: number
  auto_disabled: number
  manually_disabled: number
  staging: number
  dead: number
  yesterday_total: number
  azure_total: number
  azure_enabled: number
  azure_auto_disabled: number
  azure_manually_disabled: number
  azure_staging: number
  azure_dead: number
  azure_probed: number
  azure_ptu: number
  azure_unprobed: number
  azure_yesterday_total: number
  openai_total?: number
  openai_enabled?: number
  openai_auto_disabled?: number
  openai_manually_disabled?: number
  openai_staging?: number
  openai_dead?: number
  openai_probed?: number
  openai_unprobed?: number
  openai_yesterday_total?: number
  by_type: SupplyChannelTypeStat[]
  azure_tiers: SupplyAzureTierStat[]
  azure_regions: SupplyAzureRegionStat[]
  openai_tiers?: SupplyAzureTierStat[]
  hourly: SupplyTodayHourlyPoint[]
}

export interface SupplyCreatorStat {
  owner_id: number
  username: string
  parent_username?: string
  total: number
  enabled: number
  auto_disabled: number
  manually_disabled: number
  staging: number
  dead: number
  added_today: number
  added_in_window: number
  azure_total: number
  azure_added_today: number
  azure_tiers_today: SupplyAzureTierCount[]
}

export interface SupplyBanReasonStat {
  reason: string
  event_count: number
  channel_count: number
}

export interface SupplyLifecyclePoint {
  day_start: number
  added: number
  azure_added: number
  dead: number
}

export interface HubSupplyAnalyticsData {
  scope: 'all' | 'own'
  days: number
  generated_at: number
  today_start: number
  summary: SupplyAnalyticsSummary
  today: SupplyTodaySummary
  by_type: SupplyChannelTypeStat[]
  by_source: SupplySourceStat[]
  azure_tiers: SupplyAzureTierStat[]
  azure_regions: SupplyAzureRegionStat[]
  openai_tiers?: SupplyAzureTierStat[]
  by_creator: SupplyCreatorStat[]
  ban_reasons: SupplyBanReasonStat[]
  lifecycle_trend: SupplyLifecyclePoint[]
}

export async function getHubSupplyAnalytics(days: number, signal?: AbortSignal) {
  const response = await api.get<{
    success: boolean
    message?: string
    quota_per_unit?: number
    data?: HubSupplyAnalyticsData
  }>('/api/data/supply-analytics', {
    params: { days, tz_offset: getLocalTimezoneOffsetSeconds() },
    signal,
  })
  return response.data
}

export interface DispatchAnalyticsSummary {
  mapping_total: number
  mapping_ok: number
  mapping_pending: number
  mapping_waiting: number
  mapping_failed: number
  mapping_archived: number
  push_total: number
  push_success: number
  push_retry: number
  push_failed: number
  push_skipped: number
  push_success_rate: number
  has_push_rate: boolean
  sync_total: number
  sync_success: number
  sync_partial: number
  sync_failed: number
  sync_success_rate: number
  has_sync_rate: boolean
  sync_avg_duration_ms: number
  push_avg_duration_ms: number
}

export interface DispatchMappingDownstreamStat {
  downstream: string
  total: number
  ok: number
  pending: number
  waiting: number
  failed: number
  archived: number
}

export interface DispatchPushDownstreamStat {
  downstream: string
  total: number
  success: number
  retry: number
  failed: number
  skipped: number
  avg_duration_ms: number
}

export interface DispatchPushActionStat {
  action: string
  total: number
  success: number
  retry: number
  failed: number
  skipped: number
}

export interface DispatchPushTrendPoint {
  bucket: number
  success: number
  retry: number
  failed: number
}

export interface DispatchSyncTypeStat {
  sync_type: string
  total: number
  success: number
  partial: number
  failed: number
  avg_duration_ms: number
}

export interface DispatchSyncTrendPoint {
  bucket: number
  success: number
  partial: number
  failed: number
}

export interface HubDispatchAnalyticsData {
  days: number
  granularity: 'hour' | 'day'
  generated_at: number
  summary: DispatchAnalyticsSummary
  mappings_by_downstream: DispatchMappingDownstreamStat[]
  push_by_downstream: DispatchPushDownstreamStat[]
  push_by_action: DispatchPushActionStat[]
  push_trend: DispatchPushTrendPoint[]
  sync_by_type: DispatchSyncTypeStat[]
  sync_trend: DispatchSyncTrendPoint[]
}

export async function getHubDispatchAnalytics(
  days: number,
  signal?: AbortSignal
) {
  const response = await api.get<{
    success: boolean
    message?: string
    data?: HubDispatchAnalyticsData
  }>('/api/data/dispatch-analytics', { params: { days }, signal })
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
  openai_total?: number
  openai_probed?: number
  added_today?: number
  azure_added_today?: number
  openai_added_today?: number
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
  creator_parent_username?: string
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
  last_openai_probe_at?: number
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
  parent_username?: string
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
  }>('/api/data/overview', {
    params: { tz_offset: getLocalTimezoneOffsetSeconds() },
    signal,
  })
  return response.data
}
