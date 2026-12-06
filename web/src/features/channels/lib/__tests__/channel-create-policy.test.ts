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
import { describe, expect, test } from 'vitest'

import {
  DEFAULT_CHANNEL_CREATE_PROVIDERS,
  isValidDomainSuffixRule,
  matchAllowedDomainSuffix,
  normalizeDomainSuffixRule,
  validateNonRootBaseUrl,
} from '../channel-create-policy'

describe('channel-create-policy', () => {
  test('normalizes escaped dots and wildcard prefixes', () => {
    expect(normalizeDomainSuffixRule('  services\\.ai\\.azure\\.com  ')).toBe(
      'services.ai.azure.com'
    )
    expect(normalizeDomainSuffixRule('*.OpenAI.Azure.com.')).toBe(
      'openai.azure.com'
    )
  })

  test('validates domain suffix syntax and rejects IPs and bare TLDs', () => {
    expect(isValidDomainSuffixRule('openai.azure.com')).toBe(true)
    expect(isValidDomainSuffixRule('services\\.ai\\.azure\\.com')).toBe(true)
    expect(isValidDomainSuffixRule('127.0.0.1')).toBe(false)
    expect(isValidDomainSuffixRule('com')).toBe(false)
    expect(isValidDomainSuffixRule('https://openai.azure.com')).toBe(false)
  })

  test('matches exact domain and subdomains without substring bypasses', () => {
    const rules = ['openai.azure.com', 'services\\.ai\\.azure\\.com']
    expect(matchAllowedDomainSuffix('openai.azure.com', rules)).toBe(true)
    expect(matchAllowedDomainSuffix('demo.openai.azure.com', rules)).toBe(true)
    expect(matchAllowedDomainSuffix('demo.services.ai.azure.com', rules)).toBe(
      true
    )
    expect(matchAllowedDomainSuffix('evilopenai.azure.com', rules)).toBe(false)
    expect(matchAllowedDomainSuffix('openai.azure.com.evil.com', rules)).toBe(
      false
    )
  })

  test('validates required, optional, and forbidden Base URL modes', () => {
    const openai = DEFAULT_CHANNEL_CREATE_PROVIDERS.find((p) => p.type === 1)
    const azure = DEFAULT_CHANNEL_CREATE_PROVIDERS.find((p) => p.type === 3)
    const aws = DEFAULT_CHANNEL_CREATE_PROVIDERS.find((p) => p.type === 33)

    expect(validateNonRootBaseUrl('', openai)).toBeNull()
    expect(validateNonRootBaseUrl('https://api.openai.com', openai)).toBeNull()
    expect(validateNonRootBaseUrl('http://api.openai.com', openai)).toBe(
      'Base URL must use HTTPS'
    )
    expect(validateNonRootBaseUrl('https://evil.example.com', openai)).toBe(
      'Base URL domain is not in the allowed list for this channel type'
    )

    expect(validateNonRootBaseUrl('', azure)).toBe(
      'Base URL is required for this channel type'
    )
    expect(
      validateNonRootBaseUrl('https://my.services.ai.azure.com', azure)
    ).toBeNull()

    expect(validateNonRootBaseUrl('', aws)).toBeNull()
    expect(
      validateNonRootBaseUrl('https://bedrock.us-east-1.amazonaws.com', aws)
    ).toBe('Custom Base URL is not allowed for this channel type')
  })
})

