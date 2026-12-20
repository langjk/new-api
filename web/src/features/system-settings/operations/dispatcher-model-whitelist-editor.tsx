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
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { ChannelTypeLogo } from '@/features/channels/components/channel-type-badge'
import {
  CHANNEL_TYPE_OPTIONS,
  CHANNEL_TYPES,
} from '@/features/channels/constants'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

export type ModelWhitelistMap = Record<string, string[]>

const DEFAULT_GLOBAL_CHANNEL_TYPES = [1, 3, 14, 24, 33, 41] as const

function parseModelWhitelistText(raw: string): string[] {
  const seen = new Set<string>()
  const result: string[] = []
  for (const part of raw.split(/[\n,]/)) {
    const trimmed = part.trim()
    if (!trimmed || seen.has(trimmed)) continue
    seen.add(trimmed)
    result.push(trimmed)
  }
  return result
}

function getChannelTypeLabel(channelType: number): string {
  const key = CHANNEL_TYPES[channelType as keyof typeof CHANNEL_TYPES]
  return key ?? `Type #${channelType}`
}

function buildInitialTexts(
  value: ModelWhitelistMap | undefined
): Record<string, string> {
  const out: Record<string, string> = {}
  if (!value) return out
  for (const [key, models] of Object.entries(value)) {
    out[key] = (models ?? []).join('\n')
  }
  return out
}

type GlobalModelWhitelistEditorProps = {
  value: ModelWhitelistMap | undefined
  disabled: boolean
  onChange: (next: ModelWhitelistMap) => void
}

export function GlobalModelWhitelistEditor(
  props: GlobalModelWhitelistEditorProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [extraTypes, setExtraTypes] = useState<number[]>(() => {
    const defaults = new Set<number>(DEFAULT_GLOBAL_CHANNEL_TYPES)
    return Object.keys(props.value ?? {})
      .map((k) => Number(k))
      .filter((id) => Number.isInteger(id) && id > 0 && !defaults.has(id))
      .sort((a, b) => a - b)
  })
  const [texts, setTexts] = useState<Record<string, string>>(() =>
    buildInitialTexts(props.value)
  )
  const [selectedAddType, setSelectedAddType] = useState('')

  const visibleTypes = useMemo(() => {
    const set = new Set<number>(DEFAULT_GLOBAL_CHANNEL_TYPES)
    for (const id of extraTypes) set.add(id)
    for (const key of Object.keys(props.value ?? {})) {
      const id = Number(key)
      if (Number.isInteger(id) && id > 0) set.add(id)
    }
    const ordered: number[] = [...DEFAULT_GLOBAL_CHANNEL_TYPES]
    for (const id of set) {
      if (!DEFAULT_GLOBAL_CHANNEL_TYPES.includes(id as 1)) {
        ordered.push(id)
      }
    }
    return ordered
  }, [extraTypes, props.value])

  const addableOptions = useMemo(() => {
    const shown = new Set(visibleTypes)
    return CHANNEL_TYPE_OPTIONS.filter((opt) => !shown.has(opt.value))
  }, [visibleTypes])

  const emitGlobalMap = (nextTexts: Record<string, string>) => {
    const out: ModelWhitelistMap = {}
    for (const [key, raw] of Object.entries(nextTexts)) {
      const parsed = parseModelWhitelistText(raw)
      if (parsed.length > 0) {
        out[key] = parsed
      }
    }
    props.onChange(out)
  }

  const handleTextChange = (typeId: number, raw: string) => {
    const key = String(typeId)
    const nextTexts = { ...texts, [key]: raw }
    setTexts(nextTexts)
    emitGlobalMap(nextTexts)
  }

  const handleClearType = (typeId: number) => {
    handleTextChange(typeId, '')
  }

  const handleRemoveExtraType = (typeId: number) => {
    const key = String(typeId)
    setExtraTypes((prev) => prev.filter((id) => id !== typeId))
    const nextTexts = { ...texts }
    delete nextTexts[key]
    setTexts(nextTexts)
    emitGlobalMap(nextTexts)
  }

  const handleAddType = () => {
    const parsedId = Number(selectedAddType)
    if (!Number.isInteger(parsedId) || parsedId <= 0) return
    setExtraTypes((prev) =>
      prev.includes(parsedId) ? prev : [...prev, parsedId]
    )
    setSelectedAddType('')
  }

  return (
    <div className='space-y-4 rounded-lg border p-4'>
      <div className='flex flex-wrap items-start justify-between gap-2'>
        <div className='space-y-1'>
          <h3 className='text-sm font-medium'>
            {t('Push model whitelist (global)')}
          </h3>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Filters outbound models by channel type when pushing to downstream sites (exact, case-sensitive). Empty list means no filtering; supplier uploads to this site are never filtered.'
            )}
          </p>
        </div>
        {addableOptions.length > 0 && (
          <div className='flex items-center gap-2'>
            <NativeSelect
              aria-label={t('Add channel type')}
              value={selectedAddType}
              disabled={props.disabled}
              onChange={(e) => setSelectedAddType(e.target.value)}
            >
              <NativeSelectOption value=''>
                {t('Select channel type')}
              </NativeSelectOption>
              {addableOptions.map((opt) => (
                <NativeSelectOption key={opt.value} value={String(opt.value)}>
                  {t(opt.label)} (#{opt.value})
                </NativeSelectOption>
              ))}
            </NativeSelect>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={props.disabled || !selectedAddType}
              onClick={handleAddType}
            >
              {t('Add type')}
            </Button>
          </div>
        )}
      </div>

      <div className='grid gap-3 md:grid-cols-2'>
        {visibleTypes.map((typeId) => {
          const key = String(typeId)
          const rawText = texts[key] ?? (props.value?.[key] ?? []).join('\n')
          const models = parseModelWhitelistText(rawText)
          const label = getChannelTypeLabel(typeId)
          const isDefaultType = DEFAULT_GLOBAL_CHANNEL_TYPES.includes(
            typeId as 1
          )
          const textareaId = `dispatcher-global-whitelist-${typeId}`

          return (
            <div key={typeId} className='space-y-2 rounded-md border p-3'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <Label
                  htmlFor={textareaId}
                  className='flex items-center gap-2 text-sm font-medium'
                >
                  <ChannelTypeLogo type={typeId} size={16} />
                  <span>{t(label)}</span>
                  <span className='text-muted-foreground text-xs font-normal'>
                    #{typeId}
                  </span>
                </Label>
                <div className='flex items-center gap-1.5'>
                  {models.length > 0 ? (
                    <Badge variant='default'>
                      {t('{{count}} models', {
                        count: formatNumber(models.length, locale),
                      })}
                    </Badge>
                  ) : (
                    <Badge variant='secondary'>{t('No filter')}</Badge>
                  )}
                  {models.length > 0 && (
                    <Button
                      type='button'
                      size='sm'
                      variant='ghost'
                      disabled={props.disabled}
                      onClick={() => handleClearType(typeId)}
                    >
                      {t('Clear')}
                    </Button>
                  )}
                  {!isDefaultType && (
                    <Button
                      type='button'
                      size='sm'
                      variant='ghost'
                      disabled={props.disabled}
                      onClick={() => handleRemoveExtraType(typeId)}
                    >
                      {t('Delete')}
                    </Button>
                  )}
                </div>
              </div>
              <Textarea
                id={textareaId}
                rows={3}
                value={rawText}
                disabled={props.disabled}
                placeholder={t(
                  'One model ID per line or comma-separated (leave empty for no filter)'
                )}
                onChange={(e) => handleTextChange(typeId, e.target.value)}
              />
            </div>
          )
        })}
      </div>
    </div>
  )
}

type DownstreamOverrideMode = 'custom' | 'disable'

type DownstreamOverrideRow = {
  typeId: number
  mode: DownstreamOverrideMode
  text: string
}

function toOverrideRows(
  value: ModelWhitelistMap | undefined
): DownstreamOverrideRow[] {
  if (!value) return []
  return Object.entries(value)
    .map(([key, models]): DownstreamOverrideRow | null => {
      const typeId = Number(key)
      if (!Number.isInteger(typeId) || typeId <= 0) return null
      const list = models ?? []
      return {
        typeId,
        mode: list.length === 0 ? 'disable' : 'custom',
        text: list.join('\n'),
      }
    })
    .filter((row): row is DownstreamOverrideRow => row !== null)
    .sort((a, b) => a.typeId - b.typeId)
}

function rowsToDownstreamMap(
  rows: DownstreamOverrideRow[]
): ModelWhitelistMap | undefined {
  if (rows.length === 0) return undefined
  const out: ModelWhitelistMap = {}
  for (const row of rows) {
    out[String(row.typeId)] =
      row.mode === 'disable' ? [] : parseModelWhitelistText(row.text)
  }
  return out
}

type DownstreamModelWhitelistOverridesProps = {
  downstreamName: string
  value: ModelWhitelistMap | undefined
  globalWhitelists: ModelWhitelistMap | undefined
  disabled: boolean
  onChange: (next: ModelWhitelistMap | undefined) => void
}

export function DownstreamModelWhitelistOverrides(
  props: DownstreamModelWhitelistOverridesProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [rows, setRows] = useState<DownstreamOverrideRow[]>(() =>
    toOverrideRows(props.value)
  )
  const [selectedAddType, setSelectedAddType] = useState('')

  const addableOptions = useMemo(() => {
    const used = new Set(rows.map((r) => r.typeId))
    return CHANNEL_TYPE_OPTIONS.filter((opt) => !used.has(opt.value))
  }, [rows])

  const commitRows = (next: DownstreamOverrideRow[]) => {
    setRows(next)
    props.onChange(rowsToDownstreamMap(next))
  }

  const handleAddOverride = () => {
    const typeId = Number(selectedAddType)
    if (!Number.isInteger(typeId) || typeId <= 0) return
    if (rows.some((r) => r.typeId === typeId)) return
    const globalList = props.globalWhitelists?.[String(typeId)] ?? []
    commitRows([
      ...rows,
      {
        typeId,
        mode: 'custom',
        text: globalList.join('\n'),
      },
    ])
    setSelectedAddType('')
  }

  const handleModeChange = (typeId: number, mode: DownstreamOverrideMode) => {
    commitRows(
      rows.map((row) => (row.typeId === typeId ? { ...row, mode } : row))
    )
  }

  const handleTextChange = (typeId: number, text: string) => {
    commitRows(
      rows.map((row) => (row.typeId === typeId ? { ...row, text } : row))
    )
  }

  const handleRemove = (typeId: number) => {
    commitRows(rows.filter((row) => row.typeId !== typeId))
  }

  return (
    <div className='space-y-3 rounded-md border p-3'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='space-y-0.5'>
          <div className='flex items-center gap-2'>
            <Label>{t('Model whitelist overrides')}</Label>
            {rows.length > 0 && (
              <Badge variant='secondary'>
                {t('{{count}} overrides', {
                  count: formatNumber(rows.length, locale),
                })}
              </Badge>
            )}
          </div>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Unlisted channel types inherit the global whitelist. Override a type with a custom list or explicitly disable filtering for this site.'
            )}
          </p>
        </div>
        {addableOptions.length > 0 && (
          <div className='flex items-center gap-2'>
            <NativeSelect
              aria-label={t('Add override channel type')}
              value={selectedAddType}
              disabled={props.disabled}
              onChange={(e) => setSelectedAddType(e.target.value)}
            >
              <NativeSelectOption value=''>
                {t('Select channel type')}
              </NativeSelectOption>
              {addableOptions.map((opt) => (
                <NativeSelectOption key={opt.value} value={String(opt.value)}>
                  {t(opt.label)} (#{opt.value})
                </NativeSelectOption>
              ))}
            </NativeSelect>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={props.disabled || !selectedAddType}
              onClick={handleAddOverride}
            >
              {t('Add override')}
            </Button>
          </div>
        )}
      </div>

      {rows.length > 0 && (
        <div className='space-y-2'>
          {rows.map((row) => {
            const label = getChannelTypeLabel(row.typeId)
            const models =
              row.mode === 'disable' ? [] : parseModelWhitelistText(row.text)
            const globalCount =
              props.globalWhitelists?.[String(row.typeId)]?.length ?? 0
            const textareaId = `ds-whitelist-${props.downstreamName}-${row.typeId}`

            return (
              <div
                key={row.typeId}
                className='space-y-2 rounded-md border p-2.5'
              >
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <div className='flex flex-wrap items-center gap-2'>
                    <ChannelTypeLogo type={row.typeId} size={16} />
                    <span className='text-sm font-medium'>{t(label)}</span>
                    <span className='text-muted-foreground text-xs'>
                      #{row.typeId}
                    </span>
                    {globalCount > 0 && (
                      <Badge variant='outline'>
                        {t('Global: {{count}}', {
                          count: formatNumber(globalCount, locale),
                        })}
                      </Badge>
                    )}
                    {row.mode === 'disable' || models.length === 0 ? (
                      <Badge variant='secondary'>{t('No filter')}</Badge>
                    ) : (
                      <Badge variant='default'>
                        {t('{{count}} models', {
                          count: formatNumber(models.length, locale),
                        })}
                      </Badge>
                    )}
                  </div>
                  <div className='flex items-center gap-2'>
                    <NativeSelect
                      aria-label={t('Override mode for {{type}}', {
                        type: t(label),
                      })}
                      value={row.mode}
                      disabled={props.disabled}
                      onChange={(e) =>
                        handleModeChange(
                          row.typeId,
                          e.target.value as DownstreamOverrideMode
                        )
                      }
                    >
                      <NativeSelectOption value='custom'>
                        {t('Custom whitelist')}
                      </NativeSelectOption>
                      <NativeSelectOption value='disable'>
                        {t('No filter (override global)')}
                      </NativeSelectOption>
                    </NativeSelect>
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      disabled={props.disabled}
                      onClick={() => handleRemove(row.typeId)}
                    >
                      {t('Inherit global')}
                    </Button>
                  </div>
                </div>
                {row.mode === 'custom' && (
                  <Textarea
                    id={textareaId}
                    aria-label={t('Model whitelist for {{type}}', {
                      type: t(label),
                    })}
                    rows={2}
                    value={row.text}
                    disabled={props.disabled}
                    placeholder={t(
                      'One model ID per line or comma-separated (leave empty for no filter)'
                    )}
                    onChange={(e) =>
                      handleTextChange(row.typeId, e.target.value)
                    }
                  />
                )}
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}
