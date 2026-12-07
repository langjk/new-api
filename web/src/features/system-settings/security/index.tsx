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
import {
  DEFAULT_CHANNEL_CREATE_MAX_BATCH_SIZE,
  DEFAULT_CHANNEL_CREATE_PROVIDERS,
  DEFAULT_MAX_SUB_ACCOUNTS,
} from '@/features/channels/lib/channel-create-policy'

import { SettingsPage } from '../components/settings-page'
import type { SecuritySettings } from '../types'
import {
  SECURITY_DEFAULT_SECTION,
  getSecuritySectionContent,
  getSecuritySectionMeta,
} from './section-registry.tsx'

const defaultSecuritySettings: SecuritySettings = {
  ModelRequestRateLimitEnabled: false,
  ModelRequestRateLimitCount: 0,
  ModelRequestRateLimitSuccessCount: 1000,
  ModelRequestRateLimitDurationMinutes: 1,
  ModelRequestRateLimitGroup: '',
  'fetch_setting.enable_ssrf_protection': true,
  'fetch_setting.allow_private_ip': false,
  'fetch_setting.domain_filter_mode': false,
  'fetch_setting.ip_filter_mode': false,
  'fetch_setting.domain_list': [],
  'fetch_setting.ip_list': [],
  'fetch_setting.allowed_ports': [],
  'fetch_setting.apply_ip_filter_for_domain': false,
  'token_setting.max_user_tokens': 1000,
  'security_alert.enabled': false,
  'security_alert.webhook_url': '',
  'security_alert.webhook_secret': '',
  'security_alert.webhook_secret_configured': false,
  'security_alert.env_webhook_configured': false,
  'security_alert.env_json_log_forced': false,
  'security_alert.notify_admins': true,
  'security_alert.structured_log_enabled': true,
  'security_alert.alert_on_admin_login': true,
  'security_alert.alert_on_new_ip_only': false,
  'security_alert.alert_on_p0_operations': true,
  'security_alert.alert_on_auth_failures': true,
  'security_alert.auth_failure_threshold': 5,
  'security_alert.auth_failure_window_minutes': 5,
  'security_alert.quota_alert_threshold': 5000000,
  'channel_create_policy.providers': DEFAULT_CHANNEL_CREATE_PROVIDERS,
  'channel_create_policy.max_batch_size': DEFAULT_CHANNEL_CREATE_MAX_BATCH_SIZE,
  'channel_create_policy.max_sub_accounts': DEFAULT_MAX_SUB_ACCOUNTS,
}

export function SecuritySettings() {
  return (
    <SettingsPage
      routePath='/_authenticated/system-settings/security/$section'
      defaultSettings={defaultSecuritySettings}
      defaultSection={SECURITY_DEFAULT_SECTION}
      getSectionContent={getSecuritySectionContent}
      getSectionMeta={getSecuritySectionMeta}
    />
  )
}
