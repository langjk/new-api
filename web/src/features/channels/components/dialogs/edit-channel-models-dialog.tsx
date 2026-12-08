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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, Loader2, Settings } from 'lucide-react'
import { useCallback, useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { MultiSelect, type Option } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { fetchUpstreamModels, getAllModels, updateChannel } from '../../api'
import { useChannelModelFetchable } from '../../hooks/use-task-plugin-option'
import { channelsQueryKeys, parseModelsString } from '../../lib'
import type { Channel } from '../../types'
import { useChannels } from '../channels-provider'
import { ConfigureModelsDialog } from './configure-models-dialog'
import { FetchModelsDialog } from './fetch-models-dialog'

type EditChannelModelsDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

type EditChannelModelsDialogContentProps = EditChannelModelsDialogProps & {
  channel: Channel
}

function normalizeSelectedModels(models: readonly string[]): string[] {
  return [...new Set(models.map((item) => item.trim()).filter(Boolean))]
}

export function EditChannelModelsDialog(props: EditChannelModelsDialogProps) {
  const { currentRow } = useChannels()

  if (!props.open || !currentRow) {
    return null
  }

  return (
    <EditChannelModelsDialogContent
      key={`${currentRow.id}:${currentRow.models ?? ''}`}
      open={props.open}
      onOpenChange={props.onOpenChange}
      channel={currentRow}
    />
  )
}

function EditChannelModelsDialogContent(
  props: EditChannelModelsDialogContentProps
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const modelsInputId = useId()
  const modelFetchable = useChannelModelFetchable(props.channel)
  const initialModels = useMemo(
    () => normalizeSelectedModels(parseModelsString(props.channel.models || '')),
    [props.channel.models]
  )
  const [selectedModels, setSelectedModels] = useState<string[]>(initialModels)
  const [validationError, setValidationError] = useState<string | null>(null)
  const [isSaving, setIsSaving] = useState(false)
  const [configureOpen, setConfigureOpen] = useState(false)
  const [fetchModelsOpen, setFetchModelsOpen] = useState(false)

  const { data: allModelsData } = useQuery({
    queryKey: ['channel_models'],
    queryFn: async () => requireServerSuccess(await getAllModels()),
    enabled: props.open,
  })

  const modelOptions = useMemo<Option[]>(() => {
    const allModels = new Set([
      ...(allModelsData?.data?.map((model) => model.id).filter(Boolean) ?? []),
      ...initialModels,
      ...selectedModels,
    ])
    return [...allModels].map((model) => ({
      value: model,
      label: model,
    }))
  }, [allModelsData, initialModels, selectedModels])

  const fetchModelsForChannel = useCallback(async () => {
    const response = requireServerSuccess(
      await fetchUpstreamModels(props.channel.id)
    )
    return Array.isArray(response.data) ? response.data : []
  }, [props.channel.id])

  const handleModelsChange = (nextModels: string[]) => {
    setSelectedModels(normalizeSelectedModels(nextModels))
    setValidationError(null)
  }

  const handleSave = async () => {
    const normalized = normalizeSelectedModels(selectedModels)
    if (normalized.length === 0) {
      setValidationError(t('At least one model is required'))
      return
    }

    setIsSaving(true)
    try {
      const response = await updateChannel(props.channel.id, {
        models: normalized.join(','),
      })
      if (response.success) {
        toast.success(t('Models updated successfully'))
        void queryClient.invalidateQueries({
          queryKey: channelsQueryKeys.lists(),
        })
        void queryClient.invalidateQueries({
          queryKey: channelsQueryKeys.detail(props.channel.id),
        })
        props.onOpenChange(false)
      } else {
        handleServerError(response, t('Failed to update models'))
      }
    } catch (error: unknown) {
      handleServerError(error, t('Failed to update models'))
    } finally {
      setIsSaving(false)
    }
  }

  return (
    <>
      <Dialog
        open={props.open}
        onOpenChange={(nextOpen) => {
          if (!isSaving) {
            props.onOpenChange(nextOpen)
          }
        }}
        title={t('Edit Models')}
        description={
          <>
            {t('Channel:')} <strong>{props.channel.name}</strong>
          </>
        }
        contentClassName='sm:max-w-2xl'
        contentHeight='auto'
        bodyClassName='space-y-4'
        footer={
          <>
            <Button
              type='button'
              variant='outline'
              onClick={() => props.onOpenChange(false)}
              disabled={isSaving}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='button'
              onClick={handleSave}
              disabled={isSaving || selectedModels.length === 0}
            >
              {isSaving && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
              {isSaving ? t('Saving...') : t('Save Models')}
            </Button>
          </>
        }
      >
        <div className='space-y-3'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='min-w-0 space-y-0.5'>
              <Label htmlFor={modelsInputId}>{t('Models')}</Label>
              <p className='text-muted-foreground text-xs'>
                {t('Current models: {{count}}', {
                  count: selectedModels.length,
                })}
              </p>
            </div>
            <div className='flex flex-wrap items-center gap-2'>
              {modelFetchable && (
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  onClick={() => setFetchModelsOpen(true)}
                  disabled={isSaving}
                >
                  <Download className='mr-2 h-4 w-4' aria-hidden='true' />
                  {t('Fetch Models')}
                </Button>
              )}
              <Button
                type='button'
                variant='outline'
                size='sm'
                onClick={() => setConfigureOpen(true)}
                disabled={isSaving || selectedModels.length === 0}
              >
                <Settings className='mr-2 h-4 w-4' aria-hidden='true' />
                {t('Configure Models')}
              </Button>
            </div>
          </div>

          <MultiSelect
            id={modelsInputId}
            options={modelOptions}
            selected={selectedModels}
            onChange={handleModelsChange}
            placeholder={t('Select models or add custom ones')}
            allowCreate
            createLabel='Add custom model "{{value}}"'
            maxVisibleChips={12}
            copyChipOnClick
            disabled={isSaving}
          />

          {validationError && (
            <p role='alert' className='text-destructive text-sm'>
              {validationError}
            </p>
          )}
        </div>
      </Dialog>

      {configureOpen && (
        <ConfigureModelsDialog
          open={configureOpen}
          models={selectedModels}
          onOpenChange={setConfigureOpen}
          onApply={handleModelsChange}
        />
      )}

      {fetchModelsOpen && (
        <FetchModelsDialog
          open={fetchModelsOpen}
          onOpenChange={setFetchModelsOpen}
          channelName={props.channel.name}
          existingModelsOverride={selectedModels}
          customFetcher={fetchModelsForChannel}
          onModelsSelected={handleModelsChange}
        />
      )}
    </>
  )
}
