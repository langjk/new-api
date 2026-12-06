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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation } from '@tanstack/react-query'
import { BellRing, ShieldAlert } from 'lucide-react'
import { useEffect } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { PasswordInput } from '@/components/password-input'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { testSecurityAlert } from '../api'
import {
  SettingsControlGroup,
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const createSecurityAlertSchema = (t: (key: string) => string) =>
  z.object({
    enabled: z.boolean(),
    webhook_url: z
      .string()
      .trim()
      .refine(
        (value) => {
          if (value === '') return true
          try {
            const parsed = new URL(value)
            return parsed.protocol === 'http:' || parsed.protocol === 'https:'
          } catch {
            return false
          }
        },
        {
          message: t(
            'Security alert webhook URL must be a valid HTTP or HTTPS URL'
          ),
        }
      ),
    webhook_secret: z.string(),
    notify_admins: z.boolean(),
    structured_log_enabled: z.boolean(),
    alert_on_admin_login: z.boolean(),
    alert_on_new_ip_only: z.boolean(),
    alert_on_p0_operations: z.boolean(),
    alert_on_auth_failures: z.boolean(),
    auth_failure_threshold: z.number().int().min(1).max(1000),
    auth_failure_window_minutes: z.number().int().min(1).max(1440),
    quota_alert_threshold: z.number().int().min(0),
  })

type SecurityAlertFormValues = z.infer<
  ReturnType<typeof createSecurityAlertSchema>
>

export type SecurityAlertSectionValues = {
  'security_alert.enabled': boolean
  'security_alert.webhook_url': string
  'security_alert.webhook_secret': string
  'security_alert.webhook_secret_configured': boolean
  'security_alert.env_webhook_configured': boolean
  'security_alert.env_json_log_forced': boolean
  'security_alert.notify_admins': boolean
  'security_alert.structured_log_enabled': boolean
  'security_alert.alert_on_admin_login': boolean
  'security_alert.alert_on_new_ip_only': boolean
  'security_alert.alert_on_p0_operations': boolean
  'security_alert.alert_on_auth_failures': boolean
  'security_alert.auth_failure_threshold': number
  'security_alert.auth_failure_window_minutes': number
  'security_alert.quota_alert_threshold': number
}

type SecurityAlertSectionProps = {
  defaultValues: SecurityAlertSectionValues
}

function buildFormDefaults(
  values: SecurityAlertSectionValues
): SecurityAlertFormValues {
  return {
    enabled: values['security_alert.enabled'],
    webhook_url: values['security_alert.webhook_url'],
    webhook_secret: '',
    notify_admins: values['security_alert.notify_admins'],
    structured_log_enabled:
      values['security_alert.structured_log_enabled'] ||
      values['security_alert.env_json_log_forced'],
    alert_on_admin_login: values['security_alert.alert_on_admin_login'],
    alert_on_new_ip_only: values['security_alert.alert_on_new_ip_only'],
    alert_on_p0_operations: values['security_alert.alert_on_p0_operations'],
    alert_on_auth_failures: values['security_alert.alert_on_auth_failures'],
    auth_failure_threshold: values['security_alert.auth_failure_threshold'],
    auth_failure_window_minutes:
      values['security_alert.auth_failure_window_minutes'],
    quota_alert_threshold: values['security_alert.quota_alert_threshold'],
  }
}

export function SecurityAlertSection(props: SecurityAlertSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const schema = createSecurityAlertSchema(t)

  const form = useForm<SecurityAlertFormValues>({
    resolver: zodResolver(schema),
    mode: 'onChange',
    defaultValues: buildFormDefaults(props.defaultValues),
  })

  useEffect(() => {
    form.reset(buildFormDefaults(props.defaultValues))
  }, [props.defaultValues, form])

  const testAlertMutation = useMutation({
    mutationFn: async () => requireServerSuccess(await testSecurityAlert()),
    onSuccess: (res) => {
      const delivered = res.data?.delivered ?? 0
      toast.success(
        t('Security alert test delivered to {{count}} destination(s)', {
          count: delivered,
        })
      )
    },
    onError: (error: Error) => {
      handleServerError(error, t('Failed to send security alert test'))
    },
  })

  const envWebhookConfigured =
    props.defaultValues['security_alert.env_webhook_configured']
  const envJsonLogForced =
    props.defaultValues['security_alert.env_json_log_forced']
  const webhookSecretConfigured =
    props.defaultValues['security_alert.webhook_secret_configured']

  const onSubmit = async (values: SecurityAlertFormValues) => {
    const updates: Array<{ key: string; value: string | boolean | number }> = []
    const maybePush = <K extends keyof SecurityAlertSectionValues>(
      optionKey: K,
      nextValue: SecurityAlertSectionValues[K]
    ) => {
      if (nextValue !== props.defaultValues[optionKey]) {
        updates.push({ key: optionKey, value: nextValue })
      }
    }

    maybePush('security_alert.enabled', values.enabled)
    maybePush('security_alert.webhook_url', values.webhook_url.trim())
    if (values.webhook_secret.trim() !== '') {
      updates.push({
        key: 'security_alert.webhook_secret',
        value: values.webhook_secret.trim(),
      })
    }
    maybePush('security_alert.notify_admins', values.notify_admins)
    if (!envJsonLogForced) {
      maybePush(
        'security_alert.structured_log_enabled',
        values.structured_log_enabled
      )
    }
    maybePush('security_alert.alert_on_admin_login', values.alert_on_admin_login)
    maybePush('security_alert.alert_on_new_ip_only', values.alert_on_new_ip_only)
    maybePush(
      'security_alert.alert_on_p0_operations',
      values.alert_on_p0_operations
    )
    maybePush(
      'security_alert.alert_on_auth_failures',
      values.alert_on_auth_failures
    )
    maybePush(
      'security_alert.auth_failure_threshold',
      values.auth_failure_threshold
    )
    maybePush(
      'security_alert.auth_failure_window_minutes',
      values.auth_failure_window_minutes
    )
    maybePush(
      'security_alert.quota_alert_threshold',
      values.quota_alert_threshold
    )

    for (const item of updates) {
      await updateOption.mutateAsync(item)
    }
    if (values.webhook_secret.trim() !== '') {
      form.setValue('webhook_secret', '')
    }
  }

  return (
    <SettingsSection title={t('Security Monitoring')}>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Receive real-time alerts and structured JSON audit logs for high-risk administrative actions, credential disclosures, and repeated authentication or authorization failures.'
        )}
      </p>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
            saveLabel='Save security monitoring settings'
          />

          <Alert>
            <ShieldAlert aria-hidden='true' />
            <AlertTitle className='flex flex-wrap items-center gap-2'>
              <span>{t('Tamper-Resistant Out-of-Band Delivery')}</span>
              {envWebhookConfigured ? (
                <StatusBadge variant='success' size='sm' copyable={false}>
                  {t('Environment Webhook Active')}
                </StatusBadge>
              ) : (
                <StatusBadge variant='neutral' size='sm' copyable={false}>
                  {t('Environment Webhook Not Set')}
                </StatusBadge>
              )}
              {envJsonLogForced ? (
                <StatusBadge variant='info' size='sm' copyable={false}>
                  {t('JSON Log Locked On')}
                </StatusBadge>
              ) : null}
            </AlertTitle>
            <AlertDescription>
              {envWebhookConfigured
                ? t(
                    'SECURITY_ALERT_WEBHOOK_URL is set on the server. Security alerts are always delivered to that external webhook and cannot be disabled from the web console.'
                  )
                : t(
                    'For breach resilience, configure SECURITY_ALERT_WEBHOOK_URL (and optionally SECURITY_ALERT_WEBHOOK_SECRET, SECURITY_ALERT_JSON_LOG=true) via server environment variables so alerts cannot be turned off from the admin panel.'
                  )}
            </AlertDescription>
          </Alert>

          <SettingsControlGroup>
            <FormField
              control={form.control}
              name='enabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Enable console-configured alerts')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Send real-time security alerts through the webhook URL and root notification channels configured below.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />

            <FormField
              control={form.control}
              name='notify_admins'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Notify root accounts')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Deliver security alerts via enabled root accounts personal notification settings (Email, Webhook, Bark, or Gotify).'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />

            <FormField
              control={form.control}
              name='structured_log_enabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Structured JSON security log stream')}</FormLabel>
                    <FormDescription>
                      {envJsonLogForced
                        ? t(
                            'Forced on by SECURITY_ALERT_JSON_LOG environment variable. Emits single-line [SECURITY_AUDIT] JSON records for external log collectors.'
                          )
                        : t(
                            'Emit single-line [SECURITY_AUDIT] JSON records to server logs so external collectors (Filebeat, Vector, Loki) can retain tamper-resistant audit trails.'
                          )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={envJsonLogForced ? true : field.value}
                      onCheckedChange={field.onChange}
                      disabled={envJsonLogForced}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
          </SettingsControlGroup>

          <FormField
            control={form.control}
            name='webhook_url'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Security Alert Webhook URL')}</FormLabel>
                <FormControl>
                  <Input
                    type='url'
                    placeholder='https://hooks.example.com/security-alerts'
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Receives JSON POST payloads with structured event metadata and optional HMAC-SHA256 X-Webhook-Signature header.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='webhook_secret'
            render={({ field }) => (
              <FormItem>
                <FormLabel className='flex items-center gap-2'>
                  <span>{t('Security Alert Webhook Secret')}</span>
                  {webhookSecretConfigured ? (
                    <StatusBadge variant='success' size='sm' copyable={false}>
                      {t('Configured')}
                    </StatusBadge>
                  ) : null}
                </FormLabel>
                <FormControl>
                  <PasswordInput
                    autoComplete='new-password'
                    placeholder={
                      webhookSecretConfigured
                        ? t('Leave blank to keep existing secret')
                        : t('Optional HMAC-SHA256 signing secret')
                    }
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Used to sign outgoing security alert payloads in the X-Webhook-Signature header. Stored secrets are never shown again.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <div className='flex flex-wrap items-center justify-between gap-3 rounded-lg border px-4 py-3'>
            <div className='space-y-0.5'>
              <p className='text-sm font-medium'>
                {t('Test security alert delivery')}
              </p>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Send a test alert to verify active webhook and root notification channels. Save pending changes first.'
                )}
              </p>
            </div>
            <Button
              type='button'
              variant='outline'
              disabled={testAlertMutation.isPending}
              onClick={() => testAlertMutation.mutate()}
            >
              <BellRing className='mr-2 size-4' aria-hidden='true' />
              {testAlertMutation.isPending
                ? t('Sending...')
                : t('Send test alert')}
            </Button>
          </div>

          <SettingsControlGroup>
            <FormField
              control={form.control}
              name='alert_on_p0_operations'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Alert on P0 sensitive operations')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Immediately alert on channel key views, privilege changes, user deletion, 2FA/Passkey resets, admin PAT creation, plugin changes, critical setting updates, and system log exports.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />

            <FormField
              control={form.control}
              name='alert_on_admin_login'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Alert on administrator sign-ins')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Send an alert when a Root or Admin account signs in.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />

            <FormField
              control={form.control}
              name='alert_on_new_ip_only'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>
                      {t('Only alert on new IP or device sign-in')}
                    </FormLabel>
                    <FormDescription>
                      {t(
                        'Suppress repeated administrator sign-in alerts from previously seen IP and browser combinations.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />

            <FormField
              control={form.control}
              name='alert_on_auth_failures'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>
                      {t('Alert on repeated authentication or access failures')}
                    </FormLabel>
                    <FormDescription>
                      {t(
                        'Aggregate failed sign-ins, failed security verifications, unauthorized 403 probes, and invalid payment webhook signatures per source IP.'
                      )}
                    </FormDescription>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
          </SettingsControlGroup>

          <FormField
            control={form.control}
            name='auth_failure_threshold'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Failure burst threshold')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    max={1000}
                    step={1}
                    {...field}
                    onChange={(e) =>
                      field.onChange(Number.parseInt(e.target.value, 10) || 1)
                    }
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Trigger a security burst alert after this many failures from the same IP within the detection window (1-1000).'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='auth_failure_window_minutes'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Failure detection window (minutes)')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    max={1440}
                    step={1}
                    {...field}
                    onChange={(e) =>
                      field.onChange(Number.parseInt(e.target.value, 10) || 1)
                    }
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Sliding time window in minutes for counting repeated failures and deduplicating burst alerts (1-1440).'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='quota_alert_threshold'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Quota mutation alert threshold (raw quota)')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={0}
                    step={100000}
                    {...field}
                    onChange={(e) => {
                      const parsed = Number.parseInt(e.target.value, 10)
                      field.onChange(Number.isNaN(parsed) || parsed < 0 ? 0 : parsed)
                    }}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Alert when manual quota adjustments or redemption code batches meet or exceed this raw quota amount. Set to 0 to alert on every quota change.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
