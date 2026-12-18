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
import { Input } from '@/components/ui/input'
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
import { CHANNEL_TYPES } from '@/features/channels/constants'
import { channelsQueryKeys } from '@/features/channels/lib/channel-actions'
import {
  CONFIGURABLE_NON_ROOT_CHANNEL_TYPE_OPTIONS,
  DEFAULT_CHANNEL_CREATE_MAX_BATCH_SIZE,
  DEFAULT_CHANNEL_CREATE_PROVIDERS,
  DEFAULT_MAX_SUB_ACCOUNTS,
  MAX_CHANNEL_CREATE_MAX_BATCH_SIZE,
  MAX_MAX_SUB_ACCOUNTS,
  isValidDomainSuffixRule,
  normalizeDomainSuffixRule,
  type ChannelBaseURLMode,
  type ChannelProviderPolicy,
} from '@/features/channels/lib/channel-create-policy'

import {
  SettingsControlGroup,
  SettingsForm,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

export type ChannelCreatePolicySectionValues = {
  'channel_create_policy.providers': ChannelProviderPolicy[]
  'channel_create_policy.max_batch_size': number
  'channel_create_policy.max_sub_accounts': number
}

type ChannelCreatePolicySectionProps = {
  defaultValues: ChannelCreatePolicySectionValues
}

type ProviderDraft = {
  type: number
  base_url_mode: ChannelBaseURLMode
  domainsText: string
}

function toDrafts(providers: ChannelProviderPolicy[]): ProviderDraft[] {
  return providers.map((provider) => ({
    type: provider.type,
    base_url_mode: provider.base_url_mode,
    domainsText: (provider.allowed_domains ?? []).join('\n'),
  }))
}

// 0 is a valid limit (sub-account creation off), so only a missing value
// falls back to the default.
function subAccountLimitText(value: number | undefined): string {
  return String(value ?? DEFAULT_MAX_SUB_ACCOUNTS)
}

function getProviderLabel(channelType: number): string {
  return (
    CHANNEL_TYPES[channelType as keyof typeof CHANNEL_TYPES] ??
    `Type #${channelType}`
  )
}

function SettingsControlHeading(props: { title: string; description: string }) {
  return (
    <div className='space-y-1'>
      <h4 className='text-sm font-medium'>{props.title}</h4>
      <p className='text-muted-foreground text-xs'>{props.description}</p>
    </div>
  )
}

export function ChannelCreatePolicySection(
  props: ChannelCreatePolicySectionProps
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const updateOption = useUpdateOption()

  const [maxBatchSize, setMaxBatchSize] = useState<string>(() =>
    String(
      props.defaultValues['channel_create_policy.max_batch_size'] ||
        DEFAULT_CHANNEL_CREATE_MAX_BATCH_SIZE
    )
  )
  const [maxSubAccounts, setMaxSubAccounts] = useState<string>(() =>
    subAccountLimitText(
      props.defaultValues['channel_create_policy.max_sub_accounts']
    )
  )
  const [providers, setProviders] = useState<ProviderDraft[]>(() =>
    toDrafts(props.defaultValues['channel_create_policy.providers'])
  )
  const [selectedAddType, setSelectedAddType] = useState<string>('')
  const [validationError, setValidationError] = useState<string | null>(null)

  useEffect(() => {
    setMaxBatchSize(
      String(
        props.defaultValues['channel_create_policy.max_batch_size'] ||
          DEFAULT_CHANNEL_CREATE_MAX_BATCH_SIZE
      )
    )
    setMaxSubAccounts(
      subAccountLimitText(
        props.defaultValues['channel_create_policy.max_sub_accounts']
      )
    )
    setProviders(
      toDrafts(props.defaultValues['channel_create_policy.providers'])
    )
    setValidationError(null)
  }, [props.defaultValues])

  const existingTypeSet = useMemo(
    () => new Set(providers.map((provider) => provider.type)),
    [providers]
  )

  const addableProviderOptions = useMemo(
    () =>
      CONFIGURABLE_NON_ROOT_CHANNEL_TYPE_OPTIONS.filter(
        (option) => !existingTypeSet.has(option.value)
      ),
    [existingTypeSet]
  )

  const baseUrlModeItems = useMemo(
    () => [
      { value: 'optional', label: t('Optional (official default)') },
      { value: 'required', label: t('Required') },
      { value: 'forbidden', label: t('Forbidden (no custom Base URL)') },
    ],
    [t]
  )

  const handleAddProvider = () => {
    const typeNum = Number(selectedAddType)
    if (
      !Number.isInteger(typeNum) ||
      typeNum <= 0 ||
      existingTypeSet.has(typeNum)
    ) {
      return
    }
    setProviders((previous) => [
      ...previous,
      {
        type: typeNum,
        base_url_mode: 'optional',
        domainsText: '',
      },
    ])
    setSelectedAddType('')
    setValidationError(null)
  }

  const handleRemoveProvider = (typeNum: number) => {
    setProviders((previous) =>
      previous.filter((provider) => provider.type !== typeNum)
    )
    setValidationError(null)
  }

  const handleModeChange = (typeNum: number, mode: ChannelBaseURLMode) => {
    setProviders((previous) =>
      previous.map((provider) =>
        provider.type === typeNum
          ? {
              ...provider,
              base_url_mode: mode,
              domainsText: mode === 'forbidden' ? '' : provider.domainsText,
            }
          : provider
      )
    )
    setValidationError(null)
  }

  const handleDomainsChange = (typeNum: number, domainsText: string) => {
    setProviders((previous) =>
      previous.map((provider) =>
        provider.type === typeNum ? { ...provider, domainsText } : provider
      )
    )
    setValidationError(null)
  }

  const handleRestoreDefaults = () => {
    setMaxBatchSize(String(DEFAULT_CHANNEL_CREATE_MAX_BATCH_SIZE))
    setMaxSubAccounts(String(DEFAULT_MAX_SUB_ACCOUNTS))
    setProviders(toDrafts(DEFAULT_CHANNEL_CREATE_PROVIDERS))
    setValidationError(null)
  }

  const handleSave = async (event?: FormEvent) => {
    event?.preventDefault()

    const parsedBatch = Number(maxBatchSize.trim())
    if (
      !Number.isInteger(parsedBatch) ||
      parsedBatch < 1 ||
      parsedBatch > MAX_CHANNEL_CREATE_MAX_BATCH_SIZE
    ) {
      const msg = t('Batch limit must be an integer between 1 and {{max}}', {
        max: MAX_CHANNEL_CREATE_MAX_BATCH_SIZE,
      })
      setValidationError(msg)
      toast.error(msg)
      return
    }

    const parsedSubAccounts = Number(maxSubAccounts.trim())
    if (
      maxSubAccounts.trim() === '' ||
      !Number.isInteger(parsedSubAccounts) ||
      parsedSubAccounts < 0 ||
      parsedSubAccounts > MAX_MAX_SUB_ACCOUNTS
    ) {
      const msg = t(
        'Sub-account limit must be an integer between 0 and {{max}}',
        { max: MAX_MAX_SUB_ACCOUNTS }
      )
      setValidationError(msg)
      toast.error(msg)
      return
    }

    const normalizedProviders: ChannelProviderPolicy[] = []
    for (const draft of providers) {
      if (draft.base_url_mode === 'forbidden') {
        normalizedProviders.push({
          type: draft.type,
          base_url_mode: 'forbidden',
          allowed_domains: [],
        })
        continue
      }

      const rawLines = draft.domainsText
        .split('\n')
        .map((line) => line.trim())
        .filter(Boolean)
      const normalizedDomains: string[] = []
      for (const rawLine of rawLines) {
        if (!isValidDomainSuffixRule(rawLine)) {
          const msg = t('Invalid domain suffix rule: {{domain}}', {
            domain: rawLine,
          })
          setValidationError(msg)
          toast.error(msg)
          return
        }
        const normalized = normalizeDomainSuffixRule(rawLine)
        if (!normalizedDomains.includes(normalized)) {
          normalizedDomains.push(normalized)
        }
      }
      if (normalizedDomains.length === 0) {
        const msg = t(
          'At least one allowed domain suffix is required for {{provider}}',
          { provider: t(getProviderLabel(draft.type)) }
        )
        setValidationError(msg)
        toast.error(msg)
        return
      }
      normalizedProviders.push({
        type: draft.type,
        base_url_mode: draft.base_url_mode,
        allowed_domains: normalizedDomains,
      })
    }

    setValidationError(null)
    const nextProvidersJSON = JSON.stringify(normalizedProviders)
    const prevProvidersJSON = JSON.stringify(
      props.defaultValues['channel_create_policy.providers']
    )

    const updates: Array<{ key: string; value: string | number }> = []
    if (
      parsedBatch !==
      props.defaultValues['channel_create_policy.max_batch_size']
    ) {
      updates.push({
        key: 'channel_create_policy.max_batch_size',
        value: parsedBatch,
      })
    }
    if (
      parsedSubAccounts !==
      props.defaultValues['channel_create_policy.max_sub_accounts']
    ) {
      updates.push({
        key: 'channel_create_policy.max_sub_accounts',
        value: parsedSubAccounts,
      })
    }
    if (nextProvidersJSON !== prevProvidersJSON) {
      updates.push({
        key: 'channel_create_policy.providers',
        value: nextProvidersJSON,
      })
    }

    for (const item of updates) {
      await updateOption.mutateAsync(item)
    }
    await queryClient.invalidateQueries({
      queryKey: channelsQueryKeys.createPolicy(),
    })
  }

  return (
    <SettingsSection title={t('Channel Creation Policy')}>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Restrict which providers, Base URL domain suffixes, and batch sizes non-root administrators may use when creating channels. Root administrators are never restricted.'
        )}
      </p>
      <SettingsForm onSubmit={(event) => void handleSave(event)}>
        <SettingsPageFormActions
          onSave={() => void handleSave()}
          isSaving={updateOption.isPending}
          saveLabel='Save channel creation policy'
        />

        <SettingsControlGroup>
          <SettingsControlHeading
            title={t('Batch Creation Limit')}
            description={t(
              'Maximum number of channels a non-root administrator can create in a single batch submission.'
            )}
          />
          <div className='max-w-xs space-y-2'>
            <Label htmlFor='channel-create-max-batch'>
              {t('Max channels per batch')}
            </Label>
            <Input
              id='channel-create-max-batch'
              type='number'
              min={1}
              max={MAX_CHANNEL_CREATE_MAX_BATCH_SIZE}
              value={maxBatchSize}
              onChange={(event) => {
                setMaxBatchSize(event.target.value)
                setValidationError(null)
              }}
            />
          </div>
        </SettingsControlGroup>

        <SettingsControlGroup>
          <SettingsControlHeading
            title={t('Supplier Sub-accounts')}
            description={t(
              'Maximum number of sub-accounts each top-level supplier administrator can open for its own suppliers. Suppliers also need the Manage sub-accounts permission. Set 0 to stop new sub-accounts.'
            )}
          />
          <div className='max-w-xs space-y-2'>
            <Label htmlFor='channel-create-max-sub-accounts'>
              {t('Max sub-accounts per supplier')}
            </Label>
            <Input
              id='channel-create-max-sub-accounts'
              type='number'
              min={0}
              max={MAX_MAX_SUB_ACCOUNTS}
              value={maxSubAccounts}
              onChange={(event) => {
                setMaxSubAccounts(event.target.value)
                setValidationError(null)
              }}
            />
            <p className='text-muted-foreground text-xs'>
              {t(
                'Individual top-level suppliers can override this default in User Management.'
              )}
            </p>
          </div>
        </SettingsControlGroup>

        <SettingsControlGroup>
          <SettingsControlHeading
            title={t('Allowed Providers & Base URL Rules')}
            description={t(
              'Only whitelisted providers are available to non-root administrators. Non-root custom Base URLs must use HTTPS and match one of the configured domain suffixes.'
            )}
          />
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
                <SelectTrigger aria-label={t('Select provider to allow')}>
                  <SelectValue placeholder={t('Select provider to allow')} />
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

          {providers.length === 0 ? (
            <EmptyState
              className='min-h-0 py-6'
              title={t('No providers allowed for non-root administrators')}
              description={t(
                'Add at least one provider above or restore the built-in defaults.'
              )}
            />
          ) : (
            <div className='space-y-3'>
              {providers.map((provider) => {
                const label = t(getProviderLabel(provider.type))
                return (
                  <div
                    key={provider.type}
                    className='border-border/60 bg-muted/10 space-y-3 rounded-lg border p-4'
                  >
                    <div className='flex flex-wrap items-center justify-between gap-2'>
                      <div className='flex items-center gap-2.5'>
                        <ChannelTypeLogo type={provider.type} size={20} />
                        <span className='text-sm font-semibold'>{label}</span>
                        <Badge
                          variant='secondary'
                          className='font-mono text-xs'
                        >
                          #{provider.type}
                        </Badge>
                      </div>
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        onClick={() => handleRemoveProvider(provider.type)}
                        aria-label={`${t('Remove')} ${label}`}
                      >
                        <Trash2 className='mr-1.5 h-4 w-4' aria-hidden='true' />
                        {t('Remove')}
                      </Button>
                    </div>

                    <div className='grid gap-4 sm:grid-cols-2'>
                      <div className='space-y-2'>
                        <Label htmlFor={`provider-mode-${provider.type}`}>
                          {t('Base URL policy')}
                        </Label>
                        <Select
                          items={baseUrlModeItems}
                          value={provider.base_url_mode}
                          onValueChange={(value) =>
                            handleModeChange(
                              provider.type,
                              value as ChannelBaseURLMode
                            )
                          }
                        >
                          <SelectTrigger
                            id={`provider-mode-${provider.type}`}
                            aria-label={`${label} ${t('Base URL policy')}`}
                          >
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent alignItemWithTrigger={false}>
                            <SelectGroup>
                              {baseUrlModeItems.map((item) => (
                                <SelectItem key={item.value} value={item.value}>
                                  {item.label}
                                </SelectItem>
                              ))}
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                      </div>

                      {provider.base_url_mode !== 'forbidden' && (
                        <div className='space-y-2'>
                          <Label htmlFor={`provider-domains-${provider.type}`}>
                            {t('Allowed domain suffix rules')}
                          </Label>
                          <Textarea
                            id={`provider-domains-${provider.type}`}
                            rows={3}
                            className='font-mono text-xs'
                            placeholder='openai.azure.com'
                            value={provider.domainsText}
                            onChange={(event) =>
                              handleDomainsChange(
                                provider.type,
                                event.target.value
                              )
                            }
                          />
                          <p className='text-muted-foreground text-xs'>
                            {t(
                              'One domain suffix per line (matches exact host and subdomains).'
                            )}
                          </p>
                        </div>
                      )}
                    </div>
                  </div>
                )
              })}
            </div>
          )}
        </SettingsControlGroup>
      </SettingsForm>
    </SettingsSection>
  )
}
