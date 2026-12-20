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
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { openAITierTableSchema } from '../openai-tier-api'
import { OpenAITierSection } from '../openai-tier-section'

const table = {
  revision: 'rev-1',
  rows: [
    {
      model: 'gpt-4o',
      tpm: [30000, 450000, 800000, 2000000, 30000000],
    },
  ],
}

async function renderTable() {
  const i18n = createInstance()
  await i18n.init({
    lng: 'en',
    resources: { en: { translation: {} } },
    interpolation: { escapeValue: false },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: table },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <OpenAITierSection />
      </QueryClientProvider>
    </I18nextProvider>
  )
  await screen.findByDisplayValue('gpt-4o')
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('OpenAI Tier editor', () => {
  it('adds a model and saves all rows with the original revision', async () => {
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, data: { ...table, revision: 'rev-2' } },
    })
    await renderTable()
    await userEvent.click(screen.getByRole('button', { name: 'Add model' }))
    await userEvent.type(screen.getByLabelText('Model 1'), 'gpt-5')
    const threshold = screen.getByLabelText('Model 1 Tier 1 TPM')
    await userEvent.clear(threshold)
    await userEvent.type(threshold, '500000')
    await userEvent.click(screen.getByRole('button', { name: 'Save Settings' }))
    await waitFor(() =>
      expect(put).toHaveBeenCalledWith('/api/openai-tiers/', {
        revision: 'rev-1',
        rows: [
          { model: 'gpt-5', tpm: [500000, 0, 0, 0, 0] },
          ...table.rows,
        ],
      })
    )
  })

  it('rejects decreasing thresholds and duplicate model names in schema', () => {
    expect(
      openAITierTableSchema.safeParse({
        revision: '',
        rows: [{ model: 'gpt-4o', tpm: [500000, 100000, 0, 0, 0] }],
      }).success
    ).toBe(false)
    expect(
      openAITierTableSchema.safeParse({
        revision: '',
        rows: [
          { model: 'gpt-4o', tpm: [30000, 0, 0, 0, 0] },
          { model: 'GPT-4O', tpm: [30000, 0, 0, 0, 0] },
        ],
      }).success
    ).toBe(false)
  })
})
