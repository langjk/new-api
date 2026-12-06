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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { useState } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import {
  SecurityAlertSection,
  type SecurityAlertSectionValues,
} from '../security-alert-section'

const baseValues: SecurityAlertSectionValues = {
  'security_alert.enabled': false,
  'security_alert.webhook_url': '',
  'security_alert.webhook_secret': '',
  'security_alert.webhook_secret_configured': false,
  'security_alert.env_webhook_configured': false,
  'security_alert.env_json_log_forced': false,
  'security_alert.notify_admins': true,
  'security_alert.structured_log_enabled': true,
  'security_alert.alert_on_admin_login': true,
  'security_alert.alert_on_new_ip_only': false,
  'security_alert.alert_on_p0_operations': true,
  'security_alert.alert_on_auth_failures': true,
  'security_alert.auth_failure_threshold': 5,
  'security_alert.auth_failure_window_minutes': 5,
  'security_alert.quota_alert_threshold': 5000000,
}

function SectionHarness(props: { values: SecurityAlertSectionValues }) {
  const [actionsEl, setActionsEl] = useState<HTMLDivElement | null>(null)
  return (
    <div>
      <div ref={setActionsEl} />
      <SettingsPageProvider actionsContainer={actionsEl}>
        <SecurityAlertSection defaultValues={props.values} />
      </SettingsPageProvider>
    </div>
  )
}

async function renderSection(
  overrides: Partial<SecurityAlertSectionValues> = {}
) {
  const i18n = createInstance()
  await i18n.init({
    lng: 'en',
    resources: { en: { translation: {} } },
    interpolation: { escapeValue: false },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <SectionHarness values={{ ...baseValues, ...overrides }} />
      </QueryClientProvider>
    </I18nextProvider>
  )
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('SecurityAlertSection', () => {
  it('displays environment-enforced lock status and disables JSON log toggle when forced by env', async () => {
    await renderSection({
      'security_alert.env_webhook_configured': true,
      'security_alert.env_json_log_forced': true,
      'security_alert.structured_log_enabled': false,
      'security_alert.webhook_secret_configured': true,
    })

    expect(screen.getByText('Environment Webhook Active')).toBeVisible()
    expect(screen.getByText('JSON Log Locked On')).toBeVisible()
    expect(screen.getByText('Configured')).toBeVisible()

    const jsonLogSwitch = screen.getByRole('switch', {
      name: /Structured JSON security log stream/i,
    })
    expect(jsonLogSwitch).toBeChecked()
    expect(jsonLogSwitch).toHaveAttribute('aria-disabled', 'true')
  })

  it('saves only modified options and does not overwrite secret when left blank', async () => {
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, message: '' },
    })

    await renderSection({
      'security_alert.webhook_secret_configured': true,
    })

    const urlInput = screen.getByLabelText('Security Alert Webhook URL')
    await userEvent.type(urlInput, 'https://hooks.example.com/sec')

    const saveButton = await screen.findByRole('button', {
      name: 'Save security monitoring settings',
    })
    await userEvent.click(saveButton)

    await waitFor(() => {
      expect(put).toHaveBeenCalledTimes(1)
    })
    expect(put).toHaveBeenCalledWith('/api/option/', {
      key: 'security_alert.webhook_url',
      value: 'https://hooks.example.com/sec',
    })
  })

  it('calls the security alert test endpoint when clicking Send test alert', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, message: '', data: { delivered: 2 } },
    })

    await renderSection({
      'security_alert.env_webhook_configured': true,
    })

    await userEvent.click(
      screen.getByRole('button', { name: 'Send test alert' })
    )

    await waitFor(() => {
      expect(post).toHaveBeenCalledWith('/api/option/security_alert/test')
    })
  })
})
