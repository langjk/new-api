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
import { ChevronDown, HelpCircle, Info } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

export interface InfoTooltipProps {
  content: string
  label?: string
  className?: string
}

export function InfoTooltip(props: InfoTooltipProps) {
  const { t } = useTranslation()
  const ariaLabel = props.label
    ? t('About {{label}}', { label: props.label })
    : t('Metric explanation')

  return (
    <TooltipProvider delay={150}>
      <Tooltip>
        <TooltipTrigger
          render={
            <button
              type='button'
              aria-label={ariaLabel}
              onClick={(event) => event.stopPropagation()}
              className={cn(
                'text-muted-foreground/70 hover:text-foreground focus-visible:ring-ring inline-flex size-4 shrink-0 items-center justify-center rounded-full transition-colors focus-visible:ring-2 focus-visible:outline-none',
                props.className
              )}
            />
          }
        >
          <HelpCircle className='size-3.5' aria-hidden='true' />
        </TooltipTrigger>
        <TooltipContent className='max-w-xs leading-relaxed font-normal whitespace-normal'>
          {props.content}
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}

export interface DashboardGuideItem {
  title: string
  description: string
}

export interface DashboardGuideProps {
  title?: string
  summary: string
  items: DashboardGuideItem[]
  defaultOpen?: boolean
  className?: string
}

export function DashboardGuide(props: DashboardGuideProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(Boolean(props.defaultOpen))

  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className={cn(
        'bg-muted/35 rounded-xl border px-3.5 py-2.5',
        props.className
      )}
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='flex min-w-0 flex-1 items-start gap-2'>
          <Info
            className='text-primary mt-0.5 size-4 shrink-0'
            aria-hidden='true'
          />
          <div className='min-w-0 flex-1 text-xs leading-relaxed sm:text-sm'>
            <span className='text-foreground font-medium'>
              {props.title ?? t('Data guide')}
            </span>
            <span className='text-muted-foreground mx-1.5'>·</span>
            <span className='text-muted-foreground'>{props.summary}</span>
          </div>
        </div>
        <CollapsibleTrigger
          render={
            <Button
              type='button'
              variant='ghost'
              size='sm'
              className='text-muted-foreground hover:text-foreground h-7 gap-1 px-2 text-xs'
            />
          }
        >
          <span>{open ? t('Hide guide') : t('Show guide')}</span>
          <ChevronDown
            className={cn(
              'size-3.5 transition-transform duration-150',
              open && 'rotate-180'
            )}
            aria-hidden='true'
          />
        </CollapsibleTrigger>
      </div>

      <CollapsibleContent className='mt-3 border-t pt-3'>
        <dl className='grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3'>
          {props.items.map((item) => (
            <div
              key={item.title}
              className='bg-background/80 rounded-lg border px-3 py-2'
            >
              <dt className='text-foreground text-xs font-semibold'>
                {item.title}
              </dt>
              <dd className='text-muted-foreground mt-1 text-xs leading-relaxed'>
                {item.description}
              </dd>
            </div>
          ))}
        </dl>
      </CollapsibleContent>
    </Collapsible>
  )
}
