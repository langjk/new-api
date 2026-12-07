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
import { RateLimitSection } from '../request-limits/rate-limit-section'
import { SSRFSection } from '../request-limits/ssrf-section'
import { TokenLimitSection } from '../request-limits/token-limit-section'
import type { SecuritySettings } from '../types'
import { createSectionRegistry } from '../utils/section-registry'
import { ChannelCreatePolicySection } from './channel-create-policy-section'
import { SecurityAlertSection } from './security-alert-section'

const SECURITY_SECTIONS = [
  {
    id: 'rate-limit',
    titleKey: 'Rate Limiting',
    build: (settings: SecuritySettings) => (
      <RateLimitSection
        defaultValues={{
          ModelRequestRateLimitEnabled: settings.ModelRequestRateLimitEnabled,
          ModelRequestRateLimitCount: settings.ModelRequestRateLimitCount,
          ModelRequestRateLimitSuccessCount:
            settings.ModelRequestRateLimitSuccessCount,
          ModelRequestRateLimitDurationMinutes:
            settings.ModelRequestRateLimitDurationMinutes,
          ModelRequestRateLimitGroup: settings.ModelRequestRateLimitGroup,
        }}
      />
    ),
  },

  {
    id: 'ssrf',
    titleKey: 'SSRF Protection',
    build: (settings: SecuritySettings) => (
      <SSRFSection
        defaultValues={{
          'fetch_setting.enable_ssrf_protection':
            settings['fetch_setting.enable_ssrf_protection'],
          'fetch_setting.allow_private_ip':
            settings['fetch_setting.allow_private_ip'],
          'fetch_setting.domain_filter_mode':
            settings['fetch_setting.domain_filter_mode'],
          'fetch_setting.ip_filter_mode':
            settings['fetch_setting.ip_filter_mode'],
          'fetch_setting.domain_list': settings['fetch_setting.domain_list'],
          'fetch_setting.ip_list': settings['fetch_setting.ip_list'],
          'fetch_setting.allowed_ports':
            settings['fetch_setting.allowed_ports'],
          'fetch_setting.apply_ip_filter_for_domain':
            settings['fetch_setting.apply_ip_filter_for_domain'],
        }}
      />
    ),
  },
  {
    id: 'token-limits',
    titleKey: 'Token Limits',
    build: (settings: SecuritySettings) => (
      <TokenLimitSection
        defaultValues={{
          'token_setting.max_user_tokens':
            settings['token_setting.max_user_tokens'],
        }}
      />
    ),
  },
  {
    id: 'security-alerts',
    titleKey: 'Security Monitoring',
    build: (settings: SecuritySettings) => (
      <SecurityAlertSection
        defaultValues={{
          'security_alert.enabled': settings['security_alert.enabled'],
          'security_alert.webhook_url': settings['security_alert.webhook_url'],
          'security_alert.webhook_secret':
            settings['security_alert.webhook_secret'],
          'security_alert.webhook_secret_configured':
            settings['security_alert.webhook_secret_configured'],
          'security_alert.env_webhook_configured':
            settings['security_alert.env_webhook_configured'],
          'security_alert.env_json_log_forced':
            settings['security_alert.env_json_log_forced'],
          'security_alert.notify_admins':
            settings['security_alert.notify_admins'],
          'security_alert.structured_log_enabled':
            settings['security_alert.structured_log_enabled'],
          'security_alert.alert_on_admin_login':
            settings['security_alert.alert_on_admin_login'],
          'security_alert.alert_on_new_ip_only':
            settings['security_alert.alert_on_new_ip_only'],
          'security_alert.alert_on_p0_operations':
            settings['security_alert.alert_on_p0_operations'],
          'security_alert.alert_on_auth_failures':
            settings['security_alert.alert_on_auth_failures'],
          'security_alert.auth_failure_threshold':
            settings['security_alert.auth_failure_threshold'],
          'security_alert.auth_failure_window_minutes':
            settings['security_alert.auth_failure_window_minutes'],
          'security_alert.quota_alert_threshold':
            settings['security_alert.quota_alert_threshold'],
        }}
      />
    ),
  },
  {
    id: 'channel-create-policy',
    titleKey: 'Channel Creation Policy',
    build: (settings: SecuritySettings) => (
      <ChannelCreatePolicySection
        defaultValues={{
          'channel_create_policy.providers':
            settings['channel_create_policy.providers'],
          'channel_create_policy.max_batch_size':
            settings['channel_create_policy.max_batch_size'],
          'channel_create_policy.max_sub_accounts':
            settings['channel_create_policy.max_sub_accounts'],
        }}
      />
    ),
  },
] as const

export type SecuritySectionId = (typeof SECURITY_SECTIONS)[number]['id']

const securityRegistry = createSectionRegistry<
  SecuritySectionId,
  SecuritySettings
>({
  sections: SECURITY_SECTIONS,
  defaultSection: 'rate-limit',
  basePath: '/system-settings/security',
  urlStyle: 'path',
})

export const SECURITY_SECTION_IDS = securityRegistry.sectionIds
export const SECURITY_DEFAULT_SECTION = securityRegistry.defaultSection
export const getSecuritySectionNavItems = securityRegistry.getSectionNavItems
export const getSecuritySectionContent = securityRegistry.getSectionContent
export const getSecuritySectionMeta = securityRegistry.getSectionMeta
