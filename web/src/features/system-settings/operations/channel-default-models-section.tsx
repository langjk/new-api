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
import { useQueryClient } from '@tanstack/react-query'
import { Plus, RotateCcw, Trash2 } from 'lucide-react'
import { type FormEvent, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { EmptyState } from '@/components/empty-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { ChannelTypeLogo } from '@/features/channels/components/channel-type-badge'
import {
  CHANNEL_TYPE_OPTIONS,
  CHANNEL_TYPES,
} from '@/features/channels/constants'
import { channelsQueryKeys } from '@/features/channels/lib/channel-actions'
import {
  ANTHROPIC_DEFAULT_MODELS,
  GPT_DEFAULT_MODELS,
} from '@/features/channels/lib/channel-form'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import {
  SettingsControlGroup,
  SettingsForm,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const MAX_MODELS_PER_TYPE = 500
const MAX_MODEL_NAME_LENGTH = 200

type ProviderModelsDraft = {
  type: number
  modelsText: string
}

type ChannelDefaultModelsSectionProps = {
  defaultValues: {
    'channel_default_models.models': string
  }
}

function getProviderLabel(channelType: number): string {
  return (
    CHANNEL_TYPES[channelType as keyof typeof CHANNEL_TYPES] ??
    `Type #${channelType}`
  )
}

function parseModelsText(raw: string): string[] {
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

function parseRawModelsJson(raw: string): ProviderModelsDraft[] {
  const fallback = (): ProviderModelsDraft[] => [
    { type: 1, modelsText: GPT_DEFAULT_MODELS.split(',').join('\n') },
    { type: 14, modelsText: ANTHROPIC_DEFAULT_MODELS.split(',').join('\n') },
  ]
  const trimmed = (raw ?? '').trim()
  if (!trimmed) return fallback()
  try {
    const parsed = JSON.parse(trimmed) as unknown
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return fallback()
    }
    const drafts: ProviderModelsDraft[] = []
    for (const [key, value] of Object.entries(
      parsed as Record<string, unknown>
    )) {
      const channelType = Number(key)
      if (
        !Number.isInteger(channelType) ||
        channelType <= 0 ||
        String(channelType) !== key ||
        !Array.isArray(value)
      ) {
        continue
      }
      const models = value
        .filter((item): item is string => typeof item === 'string')
        .map((item) => item.trim())
        .filter(Boolean)
      drafts.push({ type: channelType, modelsText: models.join('\n') })
    }
    drafts.sort((a, b) => a.type - b.type)
    return drafts
  } catch {
    return fallback()
  }
}

function buildBuiltinDefaultDrafts(): ProviderModelsDraft[] {
  return [
    { type: 1, modelsText: GPT_DEFAULT_MODELS.split(',').join('\n') },
    { type: 14, modelsText: ANTHROPIC_DEFAULT_MODELS.split(',').join('\n') },
  ]
}

export function ChannelDefaultModelsSection(
  props: ChannelDefaultModelsSectionProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const updateOption = useUpdateOption()

  const initialRaw = props.defaultValues['channel_default_models.models']
  const [drafts, setDrafts] = useState<ProviderModelsDraft[]>(() =>
    parseRawModelsJson(initialRaw)
  )
  const [selectedAddType, setSelectedAddType] = useState<string>('')
  const [validationError, setValidationError] = useState<string | null>(null)

  useEffect(() => {
    setDrafts(parseRawModelsJson(initialRaw))
    setValidationError(null)
  }, [initialRaw])

  const existingTypeSet = useMemo(
    () => new Set(drafts.map((item) => item.type)),
    [drafts]
  )

  const addableProviderOptions = useMemo(
    () =>
      CHANNEL_TYPE_OPTIONS.filter((option) => !existingTypeSet.has(option.value)),
    [existingTypeSet]
  )

  const handleAddProvider = () => {
    const channelType = Number(selectedAddType)
    if (!Number.isInteger(channelType) || channelType <= 0) return
    if (existingTypeSet.has(channelType)) return
    setDrafts((prev) => [...prev, { type: channelType, modelsText: '' }])
    setSelectedAddType('')
    setValidationError(null)
  }

  const handleRemoveProvider = (channelType: number) => {
    setDrafts((prev) => prev.filter((item) => item.type !== channelType))
    setValidationError(null)
  }

  const handleModelsChange = (channelType: number, modelsText: string) => {
    setDrafts((prev) =>
      prev.map((item) =>
        item.type === channelType ? { ...item, modelsText } : item
      )
    )
    setValidationError(null)
  }

  const handleRestoreDefaults = () => {
    setDrafts(buildBuiltinDefaultDrafts())
    setValidationError(null)
  }

  const handleSave = async (event?: FormEvent) => {
    event?.preventDefault()
    const payload: Record<string, string[]> = {}
    for (const draft of drafts) {
      const models = parseModelsText(draft.modelsText)
      for (const modelName of models) {
        if (
          modelName.length > MAX_MODEL_NAME_LENGTH ||
          /[\s,]/.test(modelName)
        ) {
          const msg = t('Invalid model name: {{model}}', { model: modelName })
          setValidationError(msg)
          toast.error(msg)
          return
        }
      }
      if (models.length > MAX_MODELS_PER_TYPE) {
        const msg = t(
          'Channel type {{type}} exceeds the maximum of {{max}} default models',
          { type: draft.type, max: MAX_MODELS_PER_TYPE }
        )
        setValidationError(msg)
        toast.error(msg)
        return
      }
      if (models.length > 0) {
        payload[String(draft.type)] = models
      }
    }

    setValidationError(null)
    await updateOption.mutateAsync({
      key: 'channel_default_models.models',
      value: JSON.stringify(payload),
    })
    await queryClient.invalidateQueries({
      queryKey: channelsQueryKeys.defaultModels(),
    })
  }

  return (
    <SettingsSection title={t('Channel default models')}>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Configure default model lists used when creating or updating a channel with an empty model field. Order is preserved, and the first text model is used for preflight tests.'
        )}
      </p>
      <SettingsForm onSubmit={(event) => void handleSave(event)}>
        <SettingsPageFormActions
          onSave={() => void handleSave()}
          isSaving={updateOption.isPending}
          saveLabel='Save Settings'
        />

        <SettingsControlGroup>
          <div className='flex flex-wrap items-center gap-2'>
            <div className='min-w-56 flex-1 sm:max-w-xs'>
              <Select
                items={addableProviderOptions.map((option) => ({
                  value: String(option.value),
                  label: `${t(option.label)} (#${option.value})`,
                }))}
                value={selectedAddType}
                onValueChange={(value) => setSelectedAddType(String(value))}
                disabled={addableProviderOptions.length === 0}
              >
                <SelectTrigger aria-label={t('Select provider to configure')}>
                  <SelectValue
                    placeholder={t('Select provider to configure')}
                  />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {addableProviderOptions.map((option) => (
                      <SelectItem
                        key={option.value}
                        value={String(option.value)}
                      >
                        {t(option.label)} (#{option.value})
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={handleAddProvider}
              disabled={!selectedAddType}
            >
              <Plus className='mr-1.5 h-4 w-4' aria-hidden='true' />
              {t('Add provider')}
            </Button>
            <Button
              type='button'
              variant='ghost'
              size='sm'
              onClick={handleRestoreDefaults}
            >
              <RotateCcw className='mr-1.5 h-4 w-4' aria-hidden='true' />
              {t('Restore defaults')}
            </Button>
          </div>

          {validationError && (
            <p role='alert' className='text-destructive text-sm font-medium'>
              {validationError}
            </p>
          )}

          {drafts.length === 0 ? (
            <EmptyState
              className='min-h-0 py-6'
              title={t('No default channel models configured')}
              description={t(
                'Add a provider above to define default models, or restore the built-in defaults.'
              )}
            />
          ) : (
            <div className='space-y-3'>
              {drafts.map((draft) => {
                const label = t(getProviderLabel(draft.type))
                const parsedModels = parseModelsText(draft.modelsText)
                const textareaId = `channel-default-models-${draft.type}`
                return (
                  <section
                    key={draft.type}
                    aria-label={label}
                    className='border-border/60 bg-muted/10 space-y-3 rounded-lg border p-4'
                  >
                    <div className='flex flex-wrap items-center justify-between gap-2'>
                      <div className='flex flex-wrap items-center gap-2.5'>
                        <ChannelTypeLogo type={draft.type} size={20} />
                        <span className='text-sm font-semibold'>{label}</span>
                        <Badge
                          variant='secondary'
                          className='font-mono text-xs'
                        >
                          #{draft.type}
                        </Badge>
                        <Badge variant='outline' className='text-xs'>
                          {t('{{count}} models', {
                            count: formatNumber(parsedModels.length, locale),
                          })}
                        </Badge>
                      </div>
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        onClick={() => handleRemoveProvider(draft.type)}
                        aria-label={`${t('Remove')} ${label}`}
                      >
                        <Trash2 className='mr-1.5 h-4 w-4' aria-hidden='true' />
                        {t('Remove')}
                      </Button>
                    </div>
                    <div className='space-y-1.5'>
                      <Label htmlFor={textareaId}>
                        {t('Default models (one per line or comma-separated)')}
                      </Label>
                      <Textarea
                        id={textareaId}
                        rows={6}
                        className='font-mono text-xs'
                        value={draft.modelsText}
                        onChange={(event) =>
                          handleModelsChange(draft.type, event.target.value)
                        }
                        placeholder={t('Enter model names, one per line')}
                      />
                    </div>
                  </section>
                )
              })}
            </div>
          )}
        </SettingsControlGroup>
      </SettingsForm>
    </SettingsSection>
  )
}
