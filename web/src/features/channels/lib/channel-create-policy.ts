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
import { CHANNEL_TYPE_OPTIONS, CHANNEL_TYPE_TASK_PLUGIN } from '../constants'
import { CHANNEL_TYPE_ADVANCED_CUSTOM } from './advanced-custom'

export type ChannelBaseURLMode = 'optional' | 'required' | 'forbidden'

export type ChannelProviderPolicy = {
  type: number
  base_url_mode: ChannelBaseURLMode
  allowed_domains: string[]
}

export type ChannelCreatePolicy = {
  restricted: boolean
  max_batch_size: number
  max_sub_accounts?: number
  providers: ChannelProviderPolicy[]
}

export const DEFAULT_CHANNEL_CREATE_MAX_BATCH_SIZE = 100
export const MAX_CHANNEL_CREATE_MAX_BATCH_SIZE = 1000
// Sub-accounts one supplier may open; 0 turns sub-account creation off.
export const DEFAULT_MAX_SUB_ACCOUNTS = 10
export const MAX_MAX_SUB_ACCOUNTS = 1000

export const DEFAULT_CHANNEL_CREATE_PROVIDERS: ChannelProviderPolicy[] = [
  {
    type: 1,
    base_url_mode: 'optional',
    allowed_domains: ['api.openai.com'],
  },
  {
    type: 3,
    base_url_mode: 'required',
    allowed_domains: [
      'openai.azure.com',
      'services.ai.azure.com',
      'cognitiveservices.azure.com',
      'azure.com',
      'azure.cn',
      'microsoft.com',
    ],
  },
  {
    type: 14,
    base_url_mode: 'optional',
    allowed_domains: [
      'api.anthropic.com',
      'services.ai.azure.com',
      'azure.com',
      'azure.cn',
    ],
  },
  {
    type: 24,
    base_url_mode: 'optional',
    allowed_domains: ['generativelanguage.googleapis.com'],
  },
  {
    type: 33,
    base_url_mode: 'forbidden',
    allowed_domains: [],
  },
  {
    type: 41,
    base_url_mode: 'forbidden',
    allowed_domains: [],
  },
]

export const DEFAULT_CHANNEL_CREATE_POLICY: ChannelCreatePolicy = {
  restricted: true,
  max_batch_size: DEFAULT_CHANNEL_CREATE_MAX_BATCH_SIZE,
  providers: DEFAULT_CHANNEL_CREATE_PROVIDERS,
}

const DISALLOWED_NON_ROOT_TYPES = new Set<number>([
  8,
  CHANNEL_TYPE_ADVANCED_CUSTOM,
  CHANNEL_TYPE_TASK_PLUGIN,
])

export const CONFIGURABLE_NON_ROOT_CHANNEL_TYPE_OPTIONS =
  CHANNEL_TYPE_OPTIONS.filter(
    (option) => !DISALLOWED_NON_ROOT_TYPES.has(option.value)
  )

export function normalizeDomainSuffixRule(raw: string): string {
  return raw
    .trim()
    .replaceAll('\\.', '.')
    .toLowerCase()
    .replace(/^\*\./, '')
    .replace(/^\.+/, '')
    .replace(/\.+$/, '')
}

export function isValidDomainSuffixRule(raw: string): boolean {
  const normalized = normalizeDomainSuffixRule(raw)
  if (!normalized) return false
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(normalized) || normalized.includes(':')) {
    return false
  }
  const labels = normalized.split('.')
  if (labels.length < 2) return false
  return labels.every(
    (label) =>
      label.length > 0 &&
      label.length <= 63 &&
      /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(label)
  )
}

export function matchAllowedDomainSuffix(
  host: string,
  allowedDomains: string[]
): boolean {
  const normalizedHost = host.trim().toLowerCase().replace(/\.+$/, '')
  if (!normalizedHost) return false
  return allowedDomains.some((rawRule) => {
    const suffix = normalizeDomainSuffixRule(rawRule)
    if (!suffix) return false
    return normalizedHost === suffix || normalizedHost.endsWith(`.${suffix}`)
  })
}

export function validateNonRootBaseUrl(
  rawUrl: string | undefined,
  policy: ChannelProviderPolicy | undefined
): string | null {
  if (!policy) {
    return 'Channel type is not allowed for non-root administrators'
  }
  const trimmed = String(rawUrl || '').trim()
  if (policy.base_url_mode === 'forbidden') {
    return trimmed
      ? 'Custom Base URL is not allowed for this channel type'
      : null
  }
  if (!trimmed) {
    return policy.base_url_mode === 'required'
      ? 'Base URL is required for this channel type'
      : null
  }
  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    return 'Invalid Base URL format'
  }
  if (parsed.protocol !== 'https:') {
    return 'Base URL must use HTTPS'
  }
  if (parsed.username || parsed.password) {
    return 'Base URL must not contain credentials'
  }
  if (parsed.search || parsed.hash) {
    return 'Base URL must not contain query parameters or fragments'
  }
  if (parsed.port && parsed.port !== '443') {
    return 'Base URL must use the default HTTPS port'
  }
  if (!matchAllowedDomainSuffix(parsed.hostname, policy.allowed_domains)) {
    return 'Base URL domain is not in the allowed list for this channel type'
  }
  return null
}

export function findChannelProviderPolicy(
  policy: ChannelCreatePolicy | null | undefined,
  channelType: number
): ChannelProviderPolicy | undefined {
  return policy?.providers.find((provider) => provider.type === channelType)
}
