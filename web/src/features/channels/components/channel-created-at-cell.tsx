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
import { type ReactNode, useEffect, useReducer } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatTimestampToDate } from '@/lib/format'

import { CHANNEL_STATUS } from '../constants'
import {
  formatChannelSurvivalDuration,
  getChannelSurvivalInfo,
} from '../lib/channel-survival'
import type { Channel } from '../types'

const SURVIVAL_TICK_MS = 60_000
const minuteListeners = new Set<() => void>()
let minuteTimerId: number | null = null

function subscribeMinuteTick(listener: () => void): () => void {
  minuteListeners.add(listener)
  if (minuteTimerId === null) {
    minuteTimerId = window.setInterval(() => {
      for (const callback of minuteListeners) {
        callback()
      }
    }, SURVIVAL_TICK_MS)
  }

  return () => {
    minuteListeners.delete(listener)
    if (minuteListeners.size === 0 && minuteTimerId !== null) {
      window.clearInterval(minuteTimerId)
      minuteTimerId = null
    }
  }
}

export function ChannelCreatedAtCell(props: { channel: Channel }) {
  const { t } = useTranslation()
  const [, forceUpdate] = useReducer((count: number) => count + 1, 0)
  const createdTime = props.channel.created_time
  const isLive =
    Number.isFinite(createdTime) &&
    createdTime > 0 &&
    props.channel.status === CHANNEL_STATUS.ENABLED

  useEffect(() => {
    if (!isLive) {
      return
    }
    return subscribeMinuteTick(forceUpdate)
  }, [isLive])

  if (!createdTime || createdTime <= 0) {
    return null
  }

  const survival = getChannelSurvivalInfo(props.channel, Date.now())
  let survivalNode: ReactNode = null
  if (survival) {
    const durationText = formatChannelSurvivalDuration(
      survival.durationSeconds,
      t
    )
    const survivalLabel = survival.isAlive
      ? t('Alive {{duration}}', { duration: durationText })
      : t('Survived {{duration}}', { duration: durationText })

    if (survival.disabledAt) {
      survivalNode = (
        <TooltipProvider delay={100}>
          <Tooltip>
            <TooltipTrigger
              render={
                <span
                  tabIndex={0}
                  className='text-muted-foreground w-fit cursor-help text-xs font-medium whitespace-nowrap tabular-nums'
                />
              }
            >
              {survivalLabel}
            </TooltipTrigger>
            <TooltipContent side='top'>
              <span className='tabular-nums'>
                {t('Disabled at {{time}}', {
                  time: formatTimestampToDate(survival.disabledAt),
                })}
              </span>
            </TooltipContent>
          </Tooltip>
        </TooltipProvider>
      )
    } else {
      survivalNode = (
        <span className='text-foreground text-xs font-medium whitespace-nowrap tabular-nums'>
          {survivalLabel}
        </span>
      )
    }
  }

  return (
    <div className='flex flex-col gap-0.5'>
      {survivalNode}
      <span className='text-muted-foreground text-xs whitespace-nowrap tabular-nums'>
        {formatTimestampToDate(createdTime)}
      </span>
    </div>
  )
}
