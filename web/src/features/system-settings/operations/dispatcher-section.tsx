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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { SettingsSection } from '../components/settings-section'
import {
  DISPATCHER_SYNC_LOGS_QUERY_KEY,
  getDispatcherConfig,
  importDispatcherConfigYAML,
  saveDispatcherConfig,
  triggerDispatcherAction,
  type DispatcherAction,
  type DispatcherConfig,
  type DispatcherConfigPayload,
  type DispatcherDownstreamConfig,
} from './dispatcher-api'
import { DispatcherDownstreamCard } from './dispatcher-downstream-card'
import { GlobalModelWhitelistEditor } from './dispatcher-model-whitelist-editor'
import { DispatcherSyncLogsCard } from './dispatcher-sync-logs-card'

const queryKey = ['system-settings', 'dispatcher-config']

type PrefixRow = {
  keyId: string
  prefix: string
  downstream: string
}

type DownstreamRow = {
  keyId: string
  config: DispatcherDownstreamConfig
}

let nextLocalKeyId = 1
function createLocalKeyId(prefix: string): string {
  const id = nextLocalKeyId
  nextLocalKeyId += 1
  return `${prefix}-${id}`
}

function prefixMapToRows(prefixes: Record<string, string>): PrefixRow[] {
  return Object.entries(prefixes).map(([prefix, downstream]) => ({
    keyId: createLocalKeyId('prefix'),
    prefix,
    downstream,
  }))
}

function downstreamsToRows(
  downstreams: DispatcherDownstreamConfig[]
): DownstreamRow[] {
  return downstreams.map((config) => ({
    keyId: createLocalKeyId('ds'),
    config,
  }))
}

function rowsToPrefixMap(rows: PrefixRow[]): Record<string, string> {
  const result: Record<string, string> = {}
  for (const row of rows) {
    const prefix = row.prefix.trim()
    const downstream = row.downstream.trim()
    if (prefix && downstream) {
      result[prefix] = downstream
    }
  }
  return result
}

function formatUnixTime(
  ts: number,
  locale: string | undefined,
  neverText: string
): string {
  if (!ts || ts <= 0) return neverText
  return new Date(ts * 1000).toLocaleString(locale)
}

export function DispatcherSection() {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey,
    queryFn: getDispatcherConfig,
    gcTime: 0,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    retry: false,
  })
  if (query.isPending) return <LoadingState />
  if (query.isError) {
    return (
      <ErrorState
        title={t('Failed to load dispatcher configuration')}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return (
    <DispatcherEditor key={query.data.config.revision} initial={query.data} />
  )
}

function DispatcherEditor(props: { initial: DispatcherConfigPayload }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const [draft, setDraft] = useState<DispatcherConfig>(props.initial.config)
  const [prefixRows, setPrefixRows] = useState<PrefixRow[]>(() =>
    prefixMapToRows(props.initial.config.route_prefixes)
  )
  const [downstreamRows, setDownstreamRows] = useState<DownstreamRow[]>(() =>
    downstreamsToRows(props.initial.config.downstreams)
  )
  const [dirty, setDirty] = useState(false)
  const [deleteKeyId, setDeleteKeyId] = useState<string | null>(null)
  const [reloadOpen, setReloadOpen] = useState(false)
  const [importOpen, setImportOpen] = useState(false)
  const [importYAML, setImportYAML] = useState('')
  const [importEnable, setImportEnable] = useState(false)

  const status = props.initial.status

  const updateDraft = (
    updater: (prev: DispatcherConfig) => DispatcherConfig
  ) => {
    setDraft(updater)
    setDirty(true)
  }

  const saveMutation = useMutation({
    mutationFn: () =>
      saveDispatcherConfig({
        ...draft,
        downstreams: downstreamRows.map((row) => row.config),
        route_prefixes: rowsToPrefixMap(prefixRows),
      }),
    onSuccess: (saved) => {
      setDraft(saved)
      setDownstreamRows(downstreamsToRows(saved.downstreams))
      setPrefixRows(prefixMapToRows(saved.route_prefixes))
      setDirty(false)
      queryClient.setQueryData<DispatcherConfigPayload>(queryKey, (prev) => ({
        config: saved,
        status: prev ? { ...prev.status, enabled: saved.enabled } : status,
      }))
      toast.success(t('Setting saved'))
    },
  })

  const triggerMutation = useMutation({
    mutationFn: (action: DispatcherAction) => triggerDispatcherAction(action),
    onSuccess: (nextStatus) => {
      queryClient.setQueryData<DispatcherConfigPayload>(queryKey, (prev) =>
        prev ? { ...prev, status: nextStatus } : prev
      )
      toast.success(t('Dispatcher task completed'))
    },
    onSettled: () => {
      void queryClient.invalidateQueries({
        queryKey: DISPATCHER_SYNC_LOGS_QUERY_KEY,
      })
    },
  })

  const importMutation = useMutation({
    mutationFn: () =>
      importDispatcherConfigYAML({
        yaml: importYAML,
        revision: draft.revision,
        enable: importEnable,
      }),
    onSuccess: (saved) => {
      setImportOpen(false)
      setImportYAML('')
      setDraft(saved)
      setDownstreamRows(downstreamsToRows(saved.downstreams))
      setPrefixRows(prefixMapToRows(saved.route_prefixes))
      setDirty(false)
      void queryClient.invalidateQueries({ queryKey })
      toast.success(t('Dispatcher configuration imported'))
    },
  })

  const reload = () => {
    setReloadOpen(false)
    setDirty(false)
    void queryClient.invalidateQueries({ queryKey })
  }

  const addDownstream = () => {
    const empty: DispatcherDownstreamConfig = {
      name: '',
      base_url: '',
      auth_mode: 'token',
      token: '',
      token_configured: false,
      user_id: '',
      send_user_header: true,
      enabled: true,
      proxy: '',
      statistics_mode: 'data',
    }
    setDownstreamRows((prev) => [
      ...prev,
      { keyId: createLocalKeyId('ds'), config: empty },
    ])
    setDirty(true)
  }

  const updateDownstream = (
    keyId: string,
    next: DispatcherDownstreamConfig
  ) => {
    setDownstreamRows((prev) =>
      prev.map((item) =>
        item.keyId === keyId ? { ...item, config: next } : item
      )
    )
    setDirty(true)
  }

  const removeDownstream = (keyId: string) => {
    setDownstreamRows((prev) => prev.filter((item) => item.keyId !== keyId))
    setDirty(true)
  }

  const statusEntries = Object.entries(status.counts || {}).sort(([a], [b]) =>
    a.localeCompare(b)
  )

  return (
    <SettingsSection title={t('Channel dispatcher')}>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Built-in Go dispatcher that routes master channels to downstream New API sites by group prefix, reconciles usage and disabled status, and updates dashboard snapshots.'
        )}
      </p>

      <div className='space-y-3 rounded-lg border p-4'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <div className='flex flex-wrap items-center gap-2'>
            <Badge variant={status.enabled ? 'default' : 'secondary'}>
              {status.enabled ? t('Enabled') : t('Disabled')}
            </Badge>
            <Badge variant='outline'>
              {status.running ? t('Worker running') : t('Worker idle')}
            </Badge>
            {statusEntries.map(([key, count]) => (
              <Badge key={key} variant='secondary'>
                {key}: {formatNumber(count, locale)}
              </Badge>
            ))}
          </div>
          <div className='flex flex-wrap gap-2'>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={triggerMutation.isPending}
              onClick={() => triggerMutation.mutate('tick')}
            >
              {t('Run dispatch tick')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={triggerMutation.isPending}
              onClick={() => triggerMutation.mutate('usage_sync')}
            >
              {t('Sync usage now')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={triggerMutation.isPending}
              onClick={() => triggerMutation.mutate('dashboard_sync')}
            >
              {t('Sync dashboard now')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={triggerMutation.isPending}
              onClick={() => triggerMutation.mutate('group_sync')}
            >
              {t('Sync groups now')}
            </Button>
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={triggerMutation.isPending}
              onClick={() => triggerMutation.mutate('openai_probe')}
            >
              {t('Probe OpenAI now')}
            </Button>
          </div>
        </div>
        <div className='text-muted-foreground grid gap-2 text-xs md:grid-cols-4'>
          <div>
            {t('Last tick')}:{' '}
            {formatUnixTime(status.last_tick_at, locale, t('Never'))}
          </div>
          <div>
            {t('Last usage sync')}:{' '}
            {formatUnixTime(status.last_usage_sync_at, locale, t('Never'))}
          </div>
          <div>
            {t('Last dashboard sync')}:{' '}
            {formatUnixTime(status.last_dashboard_sync_at, locale, t('Never'))}
          </div>
          <div>
            {t('Last OpenAI probe')}:{' '}
            {formatUnixTime(
              status.last_openai_probe_at ?? 0,
              locale,
              t('Never')
            )}
          </div>
        </div>
        {status.last_error && (
          <p className='text-destructive text-xs'>{status.last_error}</p>
        )}
      </div>

      <DispatcherSyncLogsCard />

      <div className='flex flex-wrap gap-2'>
        <Button
          type='button'
          disabled={saveMutation.isPending || !dirty}
          onClick={() => saveMutation.mutate()}
        >
          {saveMutation.isPending ? t('Saving...') : t('Save Settings')}
        </Button>
        <Button
          type='button'
          variant='outline'
          disabled={saveMutation.isPending}
          onClick={() => (dirty ? setReloadOpen(true) : reload())}
        >
          {t('Reload')}
        </Button>
        <Button
          type='button'
          variant='outline'
          disabled={saveMutation.isPending}
          onClick={() => setImportOpen(true)}
        >
          {t('Import YAML')}
        </Button>
      </div>

      <div className='space-y-4 rounded-lg border p-4'>
        <h3 className='text-sm font-medium'>{t('General & sync switches')}</h3>
        <div className='grid gap-4 md:grid-cols-3'>
          <div className='flex items-center justify-between gap-2 rounded-md border p-3'>
            <Label htmlFor='dispatcher-enabled'>
              {t('Enable built-in dispatcher')}
            </Label>
            <Switch
              id='dispatcher-enabled'
              checked={draft.enabled}
              disabled={saveMutation.isPending}
              onCheckedChange={(checked) =>
                updateDraft((prev) => ({ ...prev, enabled: checked }))
              }
            />
          </div>
          <div className='flex items-center justify-between gap-2 rounded-md border p-3'>
            <Label htmlFor='dispatcher-usage-sync'>
              {t('Enable usage sync')}
            </Label>
            <Switch
              id='dispatcher-usage-sync'
              checked={draft.usage_sync_enabled}
              disabled={saveMutation.isPending}
              onCheckedChange={(checked) =>
                updateDraft((prev) => ({
                  ...prev,
                  usage_sync_enabled: checked,
                }))
              }
            />
          </div>
          <div className='flex items-center justify-between gap-2 rounded-md border p-3'>
            <Label htmlFor='dispatcher-dead-handling'>
              {t('Auto-disable dead master channels')}
            </Label>
            <Switch
              id='dispatcher-dead-handling'
              checked={draft.usage_dead_handling}
              disabled={saveMutation.isPending}
              onCheckedChange={(checked) =>
                updateDraft((prev) => ({
                  ...prev,
                  usage_dead_handling: checked,
                }))
              }
            />
          </div>
          <div className='flex items-center justify-between gap-2 rounded-md border p-3'>
            <Label htmlFor='dispatcher-dashboard-sync'>
              {t('Enable dashboard snapshot sync')}
            </Label>
            <Switch
              id='dispatcher-dashboard-sync'
              checked={draft.dashboard_sync_enabled}
              disabled={saveMutation.isPending}
              onCheckedChange={(checked) =>
                updateDraft((prev) => ({
                  ...prev,
                  dashboard_sync_enabled: checked,
                }))
              }
            />
          </div>
          <div className='flex items-center justify-between gap-2 rounded-md border p-3'>
            <Label htmlFor='dispatcher-azure-sync'>
              {t('Probe new Azure channels')}
            </Label>
            <Switch
              id='dispatcher-azure-sync'
              checked={draft.azure_sync_enabled}
              disabled={saveMutation.isPending}
              onCheckedChange={(checked) =>
                updateDraft((prev) => ({
                  ...prev,
                  azure_sync_enabled: checked,
                }))
              }
            />
          </div>
          <div className='flex items-center justify-between gap-2 rounded-md border p-3'>
            <Label htmlFor='dispatcher-openai-sync'>
              {t('Probe new OpenAI channels')}
            </Label>
            <Switch
              id='dispatcher-openai-sync'
              checked={draft.openai_sync_enabled}
              disabled={saveMutation.isPending}
              onCheckedChange={(checked) =>
                updateDraft((prev) => ({
                  ...prev,
                  openai_sync_enabled: checked,
                }))
              }
            />
          </div>
          <div className='flex items-center justify-between gap-2 rounded-md border p-3'>
            <Label htmlFor='dispatcher-group-sync'>
              {t('Auto-sync downstream groups')}
            </Label>
            <Switch
              id='dispatcher-group-sync'
              checked={draft.group_sync_enabled}
              disabled={saveMutation.isPending}
              onCheckedChange={(checked) =>
                updateDraft((prev) => ({
                  ...prev,
                  group_sync_enabled: checked,
                }))
              }
            />
          </div>
        </div>

        <div className='grid gap-4 md:grid-cols-3'>
          <div className='space-y-1.5'>
            <Label>{t('Poll interval (seconds)')}</Label>
            <Input
              type='number'
              min={1}
              max={3600}
              value={draft.poll_interval_seconds}
              disabled={saveMutation.isPending}
              onChange={(e) =>
                updateDraft((prev) => ({
                  ...prev,
                  poll_interval_seconds: Number(e.target.value) || 5,
                }))
              }
            />
          </div>
          <div className='space-y-1.5'>
            <Label>{t('Delivery batch size')}</Label>
            <Input
              type='number'
              min={1}
              max={1000}
              value={draft.delivery_batch}
              disabled={saveMutation.isPending}
              onChange={(e) =>
                updateDraft((prev) => ({
                  ...prev,
                  delivery_batch: Number(e.target.value) || 200,
                }))
              }
            />
          </div>
          <div className='space-y-1.5'>
            <Label>{t('Usage sync interval (seconds)')}</Label>
            <Input
              type='number'
              min={10}
              max={86400}
              value={draft.usage_sync_interval_seconds}
              disabled={saveMutation.isPending}
              onChange={(e) =>
                updateDraft((prev) => ({
                  ...prev,
                  usage_sync_interval_seconds: Number(e.target.value) || 300,
                }))
              }
            />
          </div>
          <div className='space-y-1.5'>
            <Label>{t('Default channel name prefix')}</Label>
            <Input
              value={draft.transform_name_prefix}
              disabled={saveMutation.isPending}
              placeholder='mang-'
              onChange={(e) =>
                updateDraft((prev) => ({
                  ...prev,
                  transform_name_prefix: e.target.value,
                }))
              }
            />
          </div>
          <div className='space-y-1.5'>
            <Label>{t('Dead channel group')}</Label>
            <Input
              value={draft.usage_dead_group}
              disabled={saveMutation.isPending}
              placeholder='已死'
              onChange={(e) =>
                updateDraft((prev) => ({
                  ...prev,
                  usage_dead_group: e.target.value,
                }))
              }
            />
          </div>
          <div className='space-y-1.5'>
            <Label>{t('Default Azure API version')}</Label>
            <Input
              value={draft.azure_default_api_version}
              disabled={saveMutation.isPending}
              placeholder='2025-04-01-preview'
              onChange={(e) =>
                updateDraft((prev) => ({
                  ...prev,
                  azure_default_api_version: e.target.value,
                }))
              }
            />
          </div>
        </div>
      </div>

      <div className='space-y-4 rounded-lg border p-4'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <h3 className='text-sm font-medium'>{t('Routing & prefixes')}</h3>
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={saveMutation.isPending}
            onClick={() => {
              setPrefixRows((prev) => [
                ...prev,
                {
                  keyId: createLocalKeyId('prefix'),
                  prefix: '',
                  downstream: '',
                },
              ])
              setDirty(true)
            }}
          >
            {t('Add prefix route')}
          </Button>
        </div>

        <div className='grid gap-4 md:grid-cols-2'>
          <div className='space-y-1.5'>
            <Label>{t('Routing mode')}</Label>
            <NativeSelect
              value={draft.routing_mode}
              disabled={saveMutation.isPending}
              onChange={(e) =>
                updateDraft((prev) => ({
                  ...prev,
                  routing_mode: e.target.value as 'prefix' | 'exact',
                }))
              }
            >
              <NativeSelectOption value='prefix'>
                {t('Prefix routing')}
              </NativeSelectOption>
              <NativeSelectOption value='exact'>
                {t('Exact routing')}
              </NativeSelectOption>
            </NativeSelect>
          </div>
          <div className='space-y-1.5'>
            <Label>{t('Route separator')}</Label>
            <Input
              value={draft.route_separator}
              disabled={saveMutation.isPending}
              placeholder='-'
              onChange={(e) =>
                updateDraft((prev) => ({
                  ...prev,
                  route_separator: e.target.value,
                }))
              }
            />
          </div>
        </div>

        {prefixRows.length === 0 ? (
          <p className='text-muted-foreground text-sm'>
            {t('No prefix routes configured.')}
          </p>
        ) : (
          <div className='space-y-2'>
            {prefixRows.map((row) => (
              <div
                key={row.keyId}
                className='grid gap-2 md:grid-cols-[1fr_1fr_auto]'
              >
                <Input
                  value={row.prefix}
                  disabled={saveMutation.isPending}
                  placeholder={t('Group prefix (e.g. brivio)')}
                  onChange={(e) => {
                    const value = e.target.value
                    setPrefixRows((prev) =>
                      prev.map((item) =>
                        item.keyId === row.keyId
                          ? { ...item, prefix: value }
                          : item
                      )
                    )
                    setDirty(true)
                  }}
                />
                <Input
                  value={row.downstream}
                  disabled={saveMutation.isPending}
                  placeholder={t('Downstream identifier (e.g. shangliu)')}
                  onChange={(e) => {
                    const value = e.target.value
                    setPrefixRows((prev) =>
                      prev.map((item) =>
                        item.keyId === row.keyId
                          ? { ...item, downstream: value }
                          : item
                      )
                    )
                    setDirty(true)
                  }}
                />
                <Button
                  type='button'
                  variant='outline'
                  disabled={saveMutation.isPending}
                  onClick={() => {
                    setPrefixRows((prev) =>
                      prev.filter((item) => item.keyId !== row.keyId)
                    )
                    setDirty(true)
                  }}
                >
                  {t('Delete')}
                </Button>
              </div>
            ))}
          </div>
        )}
      </div>

      <GlobalModelWhitelistEditor
        value={draft.model_whitelists}
        disabled={saveMutation.isPending}
        onChange={(next) =>
          updateDraft((prev) => ({ ...prev, model_whitelists: next }))
        }
      />

      <div className='space-y-4'>
        <div className='flex items-center justify-between'>
          <h3 className='text-sm font-medium'>{t('Downstream sites')}</h3>
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={saveMutation.isPending}
            onClick={addDownstream}
          >
            {t('Add downstream')}
          </Button>
        </div>

        {downstreamRows.length === 0 ? (
          <p className='text-muted-foreground py-4 text-sm'>
            {t('No downstream sites configured yet.')}
          </p>
        ) : (
          downstreamRows.map((row) => (
            <DispatcherDownstreamCard
              key={row.keyId}
              downstream={row.config}
              globalModelWhitelists={draft.model_whitelists}
              disabled={saveMutation.isPending}
              onChange={(next) => updateDownstream(row.keyId, next)}
              onDelete={() => setDeleteKeyId(row.keyId)}
            />
          ))
        )}
      </div>

      <ConfirmDialog
        open={deleteKeyId !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteKeyId(null)
        }}
        title={t('Delete downstream')}
        desc={t(
          'Remove this downstream from the dispatcher configuration? Existing downstream channels will not be deleted.'
        )}
        destructive
        confirmText={t('Delete')}
        handleConfirm={() => {
          if (deleteKeyId !== null) removeDownstream(deleteKeyId)
          setDeleteKeyId(null)
        }}
      />

      <ConfirmDialog
        open={reloadOpen}
        onOpenChange={setReloadOpen}
        title={t('Reload')}
        desc={t('Discard unsaved changes and reload dispatcher configuration?')}
        handleConfirm={reload}
      />

      <Dialog
        open={importOpen}
        onOpenChange={setImportOpen}
        title={t('Import legacy config.yaml')}
        description={t(
          'Paste a legacy Shang-key config.yaml with literal tokens (without environment variable placeholders). For environment variables or dispatch-state.sqlite3 migration, run the CLI command: new-api dispatcher import.'
        )}
        footer={
          <div className='flex justify-end gap-2'>
            <Button
              type='button'
              variant='outline'
              onClick={() => setImportOpen(false)}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='button'
              disabled={importMutation.isPending || !importYAML.trim()}
              onClick={() => importMutation.mutate()}
            >
              {importMutation.isPending ? t('Importing...') : t('Import')}
            </Button>
          </div>
        }
      >
        <div className='space-y-3'>
          <Textarea
            value={importYAML}
            rows={10}
            placeholder='downstreams: ...'
            onChange={(e) => setImportYAML(e.target.value)}
          />
          <div className='flex items-center gap-2'>
            <Switch
              id='dispatcher-import-enable'
              checked={importEnable}
              onCheckedChange={setImportEnable}
            />
            <Label htmlFor='dispatcher-import-enable'>
              {t('Enable dispatcher immediately after import')}
            </Label>
          </div>
        </div>
      </Dialog>
    </SettingsSection>
  )
}
