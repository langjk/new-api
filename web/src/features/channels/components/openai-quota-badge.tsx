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
import { ChevronUp } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatCompactNumber,
  formatNumber,
  formatTimestampToDate,
} from '@/lib/format'

const probeSchema = z.object({
  model: z.string().optional(),
  version: z.string().optional(),
  tier: z.number().int().min(1).max(5).optional(),
  tpm: z.number().optional(),
  rpm: z.number().optional(),
  err: z.string().optional(),
  status: z.number().int().optional(),
  probed_at: z.number().optional(),
})
type OpenAIProbeEntry = z.infer<typeof probeSchema>

function parseOpenAIMeta(meta: string | null | undefined): OpenAIProbeEntry[] {
  if (!meta) return []
  try {
    const parsed: unknown = JSON.parse(meta)
    const entries: unknown[] = Array.isArray(parsed) ? parsed : [parsed]
    return entries.flatMap((entry) => {
      const result = probeSchema.safeParse(entry)
      return result.success ? [result.data] : []
    })
  } catch {
    return []
  }
}

export function OpenAIQuotaBadge(props: { meta: string | null | undefined }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const entries = parseOpenAIMeta(props.meta)
  const tiers = entries.flatMap((entry) =>
    entry.tier == null ? [] : [entry.tier]
  )
  const minTier = tiers.length ? Math.min(...tiers) : undefined
  const maxTier = tiers.length ? Math.max(...tiers) : undefined
  const hasHigherTier = minTier != null && maxTier != null && maxTier > minTier
  const tpms = entries.flatMap((entry) =>
    entry.tpm != null && entry.tpm > 0 ? [entry.tpm] : []
  )
  const maxTPM = tpms.length ? Math.max(...tpms) : undefined

  return (
    <TooltipProvider delay={100}>
      <Tooltip>
        <TooltipTrigger
          render={
            <span
              tabIndex={0}
              className='flex shrink-0 items-center gap-1.5 text-xs font-medium whitespace-nowrap'
            />
          }
        >
          {minTier != null && (
            <span className='inline-flex items-center text-emerald-600 dark:text-emerald-400'>
              <span>Tier {minTier}</span>
              {hasHigherTier && (
                <ChevronUp
                  aria-label={t('Contains higher OpenAI tiers')}
                  className='ml-0.5 h-3.5 w-3.5'
                />
              )}
            </span>
          )}
          {minTier == null && maxTPM != null && (
            <span className='text-emerald-600 dark:text-emerald-400'>
              TPM {formatCompactNumber(maxTPM, locale)}
            </span>
          )}
          {minTier == null && maxTPM == null && (
            <span className='text-muted-foreground'>
              {entries.length ? t('Tier unknown') : t('Tier pending')}
            </span>
          )}
        </TooltipTrigger>
        <TooltipContent side='top'>
          <div className='space-y-1.5 text-xs'>
            <div className='font-medium'>{t('OpenAI quota details')}</div>
            {minTier != null && (
              <div>
                {t('OpenAI quota tier: lowest across tested models')}
              </div>
            )}
            {entries.length === 0 && (
              <div>{t('Waiting for OpenAI quota probe.')}</div>
            )}
            {entries.map((entry) => {
              let label = t('Tier unknown')
              let reason = ''
              if (entry.tier != null) {
                label = `Tier ${entry.tier}`
              } else if (entry.tpm != null && entry.tpm > 0) {
                reason = t(
                  'No OpenAI Tier mapping is available for this model.'
                )
              } else if (
                entry.err ||
                (entry.status != null && entry.status >= 400)
              ) {
                reason = t('OpenAI quota probe failed; Tier is unavailable.')
              } else {
                reason = t('The upstream did not return a usable TPM quota.')
              }
              let error = entry.err
              if (error && /^[A-Za-z]+(?:Error|Timeout):/.test(error)) {
                error = t('OpenAI quota probe failed; Tier is unavailable.')
              }
              return (
                <div key={JSON.stringify(entry)}>
                  <div className='font-medium'>
                    {[entry.model, label].filter(Boolean).join(' · ')}
                  </div>
                  <div>
                    {[
                      entry.version,
                      entry.tpm != null
                        ? `TPM ${formatNumber(entry.tpm, locale)}`
                        : undefined,
                      entry.rpm != null
                        ? `RPM ${formatNumber(entry.rpm, locale)}`
                        : undefined,
                      entry.status != null ? `HTTP ${entry.status}` : undefined,
                      entry.probed_at
                        ? formatTimestampToDate(entry.probed_at)
                        : undefined,
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                  </div>
                  {reason && <div>{reason}</div>}
                  {error && <div>{error}</div>}
                </div>
              )
            })}
          </div>
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}
