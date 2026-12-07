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
import { Link } from '@tanstack/react-router'
import {
  Check,
  Circle,
  ClipboardList,
  Coins,
  RadioTower,
  ShieldCheck,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import type { HubOverviewData } from '@/features/dashboard/api'
import { cn } from '@/lib/utils'

interface SupplierWorkflowCardProps {
  data?: HubOverviewData
}

export function SupplierWorkflowCard(props: SupplierWorkflowCardProps) {
  const { t } = useTranslation()
  const channels = props.data?.channels
  const consumption = props.data?.consumption

  const hasUploaded = (channels?.total ?? 0) > 0
  const hasDispatched =
    (channels?.enabled ?? 0) > (channels?.staging ?? 0) ||
    (channels?.dead ?? 0) > 0
  const hasConsumption = (consumption?.total_quota ?? 0) > 0

  const steps = [
    {
      key: 'upload',
      title: t('Upload channels'),
      description: t('Add upstream accounts to enter preflight and probing'),
      completed: hasUploaded,
    },
    {
      key: 'dispatch',
      title: t('Assign group & dispatch'),
      description: t(
        'Administrator assigns dispatch groups to downstream sites'
      ),
      completed: hasDispatched,
    },
    {
      key: 'sync',
      title: t('Track synced consumption'),
      description: t(
        'Downstream usage syncs back automatically every 5 minutes'
      ),
      completed: hasConsumption,
    },
  ]

  return (
    <section className='bg-card rounded-2xl border p-4 shadow-xs sm:p-5'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <div>
          <h3 className='text-sm font-semibold'>{t('Supply workflow')}</h3>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Upload channels, monitor status, and review synced consumption'
            )}
          </p>
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <Button size='sm' render={<Link to='/channels' />}>
            <RadioTower data-icon='inline-start' />
            {t('Manage Channels')}
          </Button>
          <Button
            variant='outline'
            size='sm'
            render={
              <Link to='/dashboard/$section' params={{ section: 'totals' }} />
            }
          >
            <Coins data-icon='inline-start' />
            {t('Consumption totals')}
          </Button>
          <Button
            variant='outline'
            size='sm'
            render={<Link to='/usage-logs/audit' />}
          >
            <ClipboardList data-icon='inline-start' />
            {t('Audit Logs')}
          </Button>
          <Button variant='outline' size='sm' render={<Link to='/security' />}>
            <ShieldCheck data-icon='inline-start' />
            {t('Security & Access')}
          </Button>
        </div>
      </div>

      <ol className='mt-4 grid gap-2.5 sm:grid-cols-3'>
        {steps.map((step, index) => {
          const Icon = step.completed ? Check : Circle
          return (
            <li
              key={step.key}
              className='bg-muted/35 flex items-start gap-2.5 rounded-xl border px-3 py-2.5'
            >
              <span
                className={cn(
                  'bg-background mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-md border',
                  step.completed &&
                    'border-success/30 bg-success/10 text-success'
                )}
              >
                <Icon className='size-3.5' aria-hidden='true' />
              </span>
              <div className='min-w-0'>
                <div className='flex items-center gap-1.5 text-xs font-semibold'>
                  <span className='text-muted-foreground font-mono tabular-nums'>
                    {index + 1}.
                  </span>
                  <span className='truncate'>{step.title}</span>
                </div>
                <p className='text-muted-foreground mt-0.5 line-clamp-2 text-xs'>
                  {step.description}
                </p>
              </div>
            </li>
          )
        })}
      </ol>
    </section>
  )
}
