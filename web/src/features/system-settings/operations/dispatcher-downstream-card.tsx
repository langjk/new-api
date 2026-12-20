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
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { PasswordInput } from '@/components/password-input'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import {
  testDispatcherDownstream,
  type DispatcherDownstreamConfig,
} from './dispatcher-api'
import { DownstreamModelWhitelistOverrides } from './dispatcher-model-whitelist-editor'

type DispatcherDownstreamCardProps = {
  downstream: DispatcherDownstreamConfig
  globalModelWhitelists?: Record<string, string[]>
  disabled: boolean
  onChange: (next: DispatcherDownstreamConfig) => void
  onDelete: () => void
}

export function DispatcherDownstreamCard(props: DispatcherDownstreamCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [overridesText, setOverridesText] = useState(() => {
    if (
      !props.downstream.overrides ||
      Object.keys(props.downstream.overrides).length === 0
    ) {
      return ''
    }
    return JSON.stringify(props.downstream.overrides, null, 2)
  })
  const [overridesError, setOverridesError] = useState('')

  const testMutation = useMutation({
    mutationFn: testDispatcherDownstream,
    gcTime: 0,
    retry: false,
  })

  const updateField = <K extends keyof DispatcherDownstreamConfig>(
    key: K,
    value: DispatcherDownstreamConfig[K]
  ) => {
    props.onChange({ ...props.downstream, [key]: value })
  }

  const handleOverridesChange = (raw: string) => {
    setOverridesText(raw)
    const trimmed = raw.trim()
    if (!trimmed) {
      setOverridesError('')
      updateField('overrides', undefined)
      return
    }
    try {
      const parsed = JSON.parse(trimmed) as unknown
      if (
        typeof parsed !== 'object' ||
        parsed === null ||
        Array.isArray(parsed)
      ) {
        setOverridesError(t('Overrides must be a JSON object'))
        return
      }
      setOverridesError('')
      updateField('overrides', parsed as Record<string, unknown>)
    } catch {
      setOverridesError(t('Overrides must be a valid JSON object'))
    }
  }

  const canTest =
    Boolean(props.downstream.base_url.trim()) &&
    Boolean(
      (props.downstream.token && props.downstream.token.trim()) ||
      props.downstream.token_configured
    )

  return (
    <div className='space-y-4 rounded-lg border p-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex items-center gap-2'>
          <span className='font-medium'>
            {props.downstream.name || t('New downstream')}
          </span>
          {props.downstream.token_configured && !props.downstream.token && (
            <Badge variant='secondary'>{t('Token configured')}</Badge>
          )}
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <div className='flex items-center gap-2'>
            <Label htmlFor={`ds-enabled-${props.downstream.name}`}>
              {t('Enabled')}
            </Label>
            <Switch
              id={`ds-enabled-${props.downstream.name}`}
              checked={props.downstream.enabled}
              disabled={props.disabled}
              onCheckedChange={(checked) => updateField('enabled', checked)}
            />
          </div>
          <Button
            type='button'
            variant='outline'
            size='sm'
            disabled={props.disabled || testMutation.isPending || !canTest}
            onClick={() => testMutation.mutate(props.downstream)}
          >
            {testMutation.isPending ? t('Testing...') : t('Test connection')}
          </Button>
          <Button
            type='button'
            variant='outline'
            size='sm'
            disabled={props.disabled}
            onClick={props.onDelete}
          >
            {t('Delete')}
          </Button>
        </div>
      </div>

      {testMutation.data && (
        <p role='status' className='text-muted-foreground text-xs'>
          {testMutation.data.reachable
            ? t('Connection successful ({{latency}} ms, {{groups}} groups)', {
                latency: formatNumber(testMutation.data.latency_ms, locale),
                groups: formatNumber(testMutation.data.group_count, locale),
              })
            : `${testMutation.data.message} · ${formatNumber(testMutation.data.latency_ms, locale)} ms`}
        </p>
      )}
      {testMutation.isError && (
        <p role='status' className='text-destructive text-xs'>
          {t('Downstream connection test failed')}
        </p>
      )}

      <div className='grid gap-4 md:grid-cols-2'>
        <div className='space-y-1.5'>
          <Label>{t('Downstream identifier')}</Label>
          <Input
            value={props.downstream.name}
            disabled={props.disabled}
            maxLength={64}
            placeholder='noahgrape'
            onChange={(e) => updateField('name', e.target.value)}
          />
        </div>
        <div className='space-y-1.5'>
          <Label>{t('Base URL')}</Label>
          <Input
            value={props.downstream.base_url}
            disabled={props.disabled}
            placeholder='https://example.com'
            onChange={(e) => updateField('base_url', e.target.value)}
          />
        </div>
        <div className='space-y-1.5'>
          <Label>{t('Auth mode')}</Label>
          <NativeSelect
            value={props.downstream.auth_mode}
            disabled={props.disabled}
            onChange={(e) =>
              updateField(
                'auth_mode',
                e.target.value as DispatcherDownstreamConfig['auth_mode']
              )
            }
          >
            <NativeSelectOption value='token'>
              {t('System access token')}
            </NativeSelectOption>
            <NativeSelectOption value='bearer'>
              {t('Bearer token')}
            </NativeSelectOption>
            <NativeSelectOption value='cookie'>
              {t('Session cookie')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
        <div className='space-y-1.5'>
          <Label>{t('Access token')}</Label>
          <PasswordInput
            value={props.downstream.token ?? ''}
            disabled={props.disabled}
            autoComplete='off'
            placeholder={
              props.downstream.token_configured
                ? t('Leave blank to keep stored token')
                : t('Enter access token')
            }
            onChange={(e) => updateField('token', e.target.value)}
          />
        </div>
        <div className='space-y-1.5'>
          <Label>{t('User ID (New-API-User)')}</Label>
          <Input
            value={props.downstream.user_id}
            disabled={props.disabled}
            placeholder='1'
            onChange={(e) => updateField('user_id', e.target.value)}
          />
        </div>
        <div className='space-y-1.5'>
          <Label>{t('Statistics mode')}</Label>
          <NativeSelect
            value={props.downstream.statistics_mode}
            disabled={props.disabled}
            onChange={(e) =>
              updateField(
                'statistics_mode',
                e.target.value as DispatcherDownstreamConfig['statistics_mode']
              )
            }
          >
            <NativeSelectOption value='data'>
              {t('Hourly data (/api/data/)')}
            </NativeSelectOption>
            <NativeSelectOption value='log_stat'>
              {t('Log summary (/api/log/stat)')}
            </NativeSelectOption>
            <NativeSelectOption value='none'>
              {t('Disabled (skip dashboard sync)')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
        <div className='space-y-1.5'>
          <Label>{t('Proxy URL')}</Label>
          <PasswordInput
            value={props.downstream.proxy}
            disabled={props.disabled}
            autoComplete='off'
            placeholder='socks5h://user:password@host:1080'
            onChange={(e) => updateField('proxy', e.target.value)}
          />
        </div>
        <div className='flex items-center gap-2 self-end pb-2'>
          <Switch
            checked={props.downstream.send_user_header}
            disabled={props.disabled}
            onCheckedChange={(checked) =>
              updateField('send_user_header', checked)
            }
          />
          <Label>{t('Send New-API-User header')}</Label>
        </div>
      </div>

      <div className='space-y-1.5'>
        <Label>{t('Setting overrides (JSON)')}</Label>
        <Textarea
          value={overridesText}
          disabled={props.disabled}
          rows={3}
          placeholder='{"setting": {"socks5_proxy_level": "medium"}}'
          onChange={(e) => handleOverridesChange(e.target.value)}
        />
        {overridesError && (
          <p className='text-destructive text-xs'>{overridesError}</p>
        )}
      </div>

      <DownstreamModelWhitelistOverrides
        downstreamName={props.downstream.name}
        value={props.downstream.model_whitelists}
        globalWhitelists={props.globalModelWhitelists}
        disabled={props.disabled}
        onChange={(next) => updateField('model_whitelists', next)}
      />
    </div>
  )
}
