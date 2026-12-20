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
import { CalendarRange, Check, PlusCircle, RotateCcw, Search } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DateTimePicker } from '@/components/datetime-picker'
import { Dialog } from '@/components/dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
} from '@/components/ui/command'
import { Label } from '@/components/ui/label'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { Separator } from '@/components/ui/separator'
import { cn } from '@/lib/utils'

export interface ChannelCreatedRangeSelection {
  start?: Date
  end?: Date
}

export function ChannelSourceFilter(props: {
  options: string[]
  selected: string[]
  onChange: (next: string[]) => void
}) {
  const { t } = useTranslation()
  const selectedSet = new Set(props.selected)

  const handleToggle = (value: string) => {
    const next = new Set(selectedSet)
    if (next.has(value)) {
      next.delete(value)
    } else {
      next.add(value)
    }
    props.onChange([...next].sort((a, b) => a.localeCompare(b)))
  }

  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant='outline'
            size='sm'
            className='h-9 border-dashed'
            disabled={props.options.length === 0 && props.selected.length === 0}
          />
        }
      >
        <PlusCircle className='mr-1.5 size-4' aria-hidden='true' />
        {t('Channel source')}
        {selectedSet.size > 0 && (
          <>
            <Separator orientation='vertical' className='mx-2 h-4' />
            <Badge
              variant='secondary'
              className='rounded-sm px-1 font-normal lg:hidden'
            >
              {selectedSet.size}
            </Badge>
            <div className='hidden space-x-1 lg:flex'>
              {selectedSet.size > 2 ? (
                <Badge
                  variant='secondary'
                  className='rounded-sm px-1 font-normal'
                >
                  {selectedSet.size} {t('selected')}
                </Badge>
              ) : (
                props.selected.map((src) => (
                  <Badge
                    variant='secondary'
                    key={src}
                    className='rounded-sm px-1 font-normal'
                  >
                    {src}
                  </Badge>
                ))
              )}
            </div>
          </>
        )}
      </PopoverTrigger>
      <PopoverContent className='max-w-[360px] min-w-[240px] p-0' align='start'>
        <Command>
          <CommandInput placeholder={t('Channel source')} />
          <CommandList>
            <CommandEmpty>{t('No results found.')}</CommandEmpty>
            <CommandGroup>
              {props.options.map((src) => {
                const isSelected = selectedSet.has(src)
                return (
                  <CommandItem key={src} onSelect={() => handleToggle(src)}>
                    <div
                      className={cn(
                        'border-primary flex size-4 items-center justify-center rounded-sm border',
                        isSelected
                          ? 'bg-primary text-primary-foreground'
                          : 'opacity-50 [&_svg]:invisible'
                      )}
                    >
                      <Check
                        className='text-background size-3.5'
                        aria-hidden='true'
                      />
                    </div>
                    <span className='min-w-0 flex-1 truncate' title={src}>
                      {src}
                    </span>
                  </CommandItem>
                )
              })}
            </CommandGroup>
            {selectedSet.size > 0 && (
              <>
                <CommandSeparator />
                <CommandGroup>
                  <CommandItem
                    onSelect={() => props.onChange([])}
                    className='justify-center text-center'
                  >
                    {t('Clear filters')}
                  </CommandItem>
                </CommandGroup>
              </>
            )}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}

export function ChannelCreatedRangeFilter(props: {
  value: ChannelCreatedRangeSelection
  onChange: (next: ChannelCreatedRangeSelection) => void
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [draft, setDraft] = useState<ChannelCreatedRangeSelection>(props.value)

  const active = Boolean(props.value.start || props.value.end)
  const invalidRange = Boolean(
    draft.start && draft.end && draft.end.getTime() < draft.start.getTime()
  )

  const handleOpenChange = (nextOpen: boolean) => {
    if (nextOpen) {
      setDraft(props.value)
    }
    setOpen(nextOpen)
  }

  const handleApply = () => {
    if (invalidRange) return
    props.onChange({ start: draft.start, end: draft.end })
    setOpen(false)
  }

  const handleReset = () => {
    setDraft({})
    props.onChange({})
    setOpen(false)
  }

  return (
    <Dialog
      open={open}
      onOpenChange={handleOpenChange}
      trigger={
        <Button
          variant='outline'
          size='sm'
          className={cn('h-9', active && 'border-primary')}
          aria-pressed={active}
        >
          <CalendarRange className='mr-1.5 size-4' aria-hidden='true' />
          {t('Channel created time')}
          {active && (
            <Badge
              variant='secondary'
              className='ml-1.5 rounded-sm px-1 font-normal'
            >
              {t('Filtered')}
            </Badge>
          )}
        </Button>
      }
      title={t('Channel created time range')}
      description={t(
        'Filter live channels by creation time for bill reconciliation. Original cumulative usage ledger counters are never modified.'
      )}
      contentClassName='sm:max-w-md'
      footerClassName='grid grid-cols-2 gap-2 sm:flex'
      footer={
        <>
          <Button onClick={handleReset} variant='outline' type='button'>
            <RotateCcw className='mr-2 size-4' aria-hidden='true' />
            {t('Reset')}
          </Button>
          <Button
            onClick={handleApply}
            type='button'
            disabled={invalidRange}
          >
            <Search className='mr-2 size-4' aria-hidden='true' />
            {t('Apply Filters')}
          </Button>
        </>
      }
    >
      <div className='grid gap-3 py-1'>
        <div className='grid gap-2'>
          <div className='flex items-center justify-between'>
            <Label>{t('Created from')}</Label>
            {draft.start && (
              <Button
                type='button'
                variant='ghost'
                size='sm'
                className='h-6 px-2 text-xs'
                onClick={() => setDraft((prev) => ({ ...prev, start: undefined }))}
              >
                {t('Clear')}
              </Button>
            )}
          </div>
          <DateTimePicker
            value={draft.start}
            onChange={(date) =>
              setDraft((prev) => ({ ...prev, start: date || undefined }))
            }
            placeholder={t('Select start time')}
          />
        </div>
        <div className='grid gap-2'>
          <div className='flex items-center justify-between'>
            <Label>{t('Created until')}</Label>
            {draft.end && (
              <Button
                type='button'
                variant='ghost'
                size='sm'
                className='h-6 px-2 text-xs'
                onClick={() => setDraft((prev) => ({ ...prev, end: undefined }))}
              >
                {t('Clear')}
              </Button>
            )}
          </div>
          <DateTimePicker
            value={draft.end}
            onChange={(date) =>
              setDraft((prev) => ({ ...prev, end: date || undefined }))
            }
            placeholder={t('Select end time')}
          />
        </div>
        {invalidRange && (
          <p role='alert' className='text-destructive text-sm'>
            {t('Select a valid time range')}
          </p>
        )}
        <p className='text-muted-foreground text-xs'>
          {t(
            'You can set only a start time, only an end time, or both. Deleted channels are not included in creation-time filtering.'
          )}
        </p>
      </div>
    </Dialog>
  )
}
