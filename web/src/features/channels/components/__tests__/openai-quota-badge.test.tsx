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
import { render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, it } from 'vitest'

import { OpenAIQuotaBadge } from '../openai-quota-badge'

async function renderBadge(meta: string | null | undefined) {
  const i18n = createInstance()
  await i18n.init({
    lng: 'en',
    resources: { en: { translation: {} } },
    interpolation: { escapeValue: false },
  })
  return render(
    <I18nextProvider i18n={i18n}>
      <OpenAIQuotaBadge meta={meta} />
    </I18nextProvider>
  )
}

describe('OpenAIQuotaBadge', () => {
  it('shows Tier pending when meta is empty', async () => {
    await renderBadge(null)
    expect(screen.getByText('Tier pending')).toBeInTheDocument()
  })

  it('shows lowest Tier and higher-tier indicator across multiple probed models', async () => {
    await renderBadge(
      JSON.stringify([
        { model: 'gpt-4o', tier: 2, tpm: 450000, rpm: 5000, probed_at: 100 },
        { model: 'gpt-4o-mini', tier: 4, tpm: 10000000, probed_at: 100 },
      ])
    )
    expect(screen.getByText('Tier 2')).toBeInTheDocument()
    expect(
      screen.getByLabelText('Contains higher OpenAI tiers')
    ).toBeInTheDocument()
  })

  it('shows compact TPM when upstream returns TPM for an unmapped model', async () => {
    await renderBadge(
      JSON.stringify([{ model: 'custom-model', tpm: 500000, probed_at: 100 }])
    )
    expect(screen.getByText(/TPM 500K/i)).toBeInTheDocument()
  })

  it('shows Tier unknown when probed without usable TPM', async () => {
    await renderBadge(
      JSON.stringify([{ model: 'gpt-4o', status: 500, err: 'upstream error' }])
    )
    expect(screen.getByText('Tier unknown')).toBeInTheDocument()
  })
})
