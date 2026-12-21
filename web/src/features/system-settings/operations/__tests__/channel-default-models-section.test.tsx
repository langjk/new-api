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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { useState } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { channelsQueryKeys } from '@/features/channels/lib/channel-actions'
import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { ChannelDefaultModelsSection } from '../channel-default-models-section'

function TestHarness(props: { initialJson: string }) {
  const [actionsContainer, setActionsContainer] =
    useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider
      actionsContainer={actionsContainer}
      titleStatusContainer={null}
    >
      <div ref={setActionsContainer} />
      <ChannelDefaultModelsSection
        defaultValues={{ 'channel_default_models.models': props.initialJson }}
      />
    </SettingsPageProvider>
  )
}

async function renderSection(initialJson: string) {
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
        <TestHarness initialJson={initialJson} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  return { client }
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('ChannelDefaultModelsSection', () => {
  it('saves normalized deduplicated default models and invalidates channel default models query', async () => {
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, message: '' },
    })
    const { client } = await renderSection(
      JSON.stringify({
        '1': ['gpt-5.1', 'gpt-5.2'],
        '14': ['claude-opus-4-8'],
      })
    )
    const invalidateSpy = vi.spyOn(client, 'invalidateQueries')

    const openaiSection = screen.getByRole('region', { name: 'OpenAI' })
    const openaiTextarea = within(openaiSection).getByLabelText(
      'Default models (one per line or comma-separated)'
    ) as HTMLTextAreaElement
    expect(openaiTextarea.value).toBe('gpt-5.1\ngpt-5.2')

    await userEvent.clear(openaiTextarea)
    await userEvent.type(
      openaiTextarea,
      'gpt-5.4, gpt-5.4-mini\ngpt-5.4\n\ngpt-4o'
    )
    await userEvent.click(screen.getByRole('button', { name: 'Save Settings' }))

    await waitFor(() =>
      expect(put).toHaveBeenCalledWith('/api/option/', {
        key: 'channel_default_models.models',
        value: JSON.stringify({
          '1': ['gpt-5.4', 'gpt-5.4-mini', 'gpt-4o'],
          '14': ['claude-opus-4-8'],
        }),
      })
    )
    expect(invalidateSpy).toHaveBeenCalledWith({
      queryKey: channelsQueryKeys.defaultModels(),
    })
  })

  it('rejects model names with internal whitespace before calling API', async () => {
    const put = vi.spyOn(api, 'put')
    await renderSection(JSON.stringify({ '1': ['gpt-5.1'] }))

    const openaiSection = screen.getByRole('region', { name: 'OpenAI' })
    const openaiTextarea = within(openaiSection).getByLabelText(
      'Default models (one per line or comma-separated)'
    ) as HTMLTextAreaElement
    await userEvent.clear(openaiTextarea)
    await userEvent.type(openaiTextarea, 'bad model name')
    await userEvent.click(screen.getByRole('button', { name: 'Save Settings' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Invalid model name: bad model name'
    )
    expect(put).not.toHaveBeenCalled()
  })

  it('removes providers, shows empty state, and restores built-in defaults', async () => {
    await renderSection(JSON.stringify({ '1': ['gpt-5.1'] }))

    await userEvent.click(screen.getByRole('button', { name: 'Remove OpenAI' }))
    expect(
      screen.getByText('No default channel models configured')
    ).toBeInTheDocument()

    await userEvent.click(
      screen.getByRole('button', { name: 'Restore defaults' })
    )
    expect(screen.getByRole('region', { name: 'OpenAI' })).toBeInTheDocument()
    expect(
      screen.getByRole('region', { name: 'Anthropic' })
    ).toBeInTheDocument()
  })
})
