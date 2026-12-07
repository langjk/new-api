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
import { VChart } from '@visactor/react-vchart'
import { useEffect, useMemo, useState, type ReactNode } from 'react'

import { useTheme } from '@/context/theme-provider'
import { VCHART_OPTION } from '@/lib/vchart'

import { PanelWrapper } from './panel-wrapper'

let themeManagerPromise: Promise<
  (typeof import('@visactor/vchart'))['ThemeManager']
> | null = null

export interface AnalyticsBarPoint {
  time: string
  series: string
  value: number
}

interface AnalyticsBarChartProps {
  title: ReactNode
  description?: ReactNode
  data: AnalyticsBarPoint[]
  seriesOrder: string[]
  colors: string[]
  stacked?: boolean
  loading?: boolean
  empty?: boolean
  emptyMessage?: string
  heightClassName?: string
  headerActions?: ReactNode
}

export function AnalyticsBarChart(props: AnalyticsBarChartProps) {
  const { resolvedTheme } = useTheme()
  const [themeReady, setThemeReady] = useState(false)

  useEffect(() => {
    let active = true
    const applyTheme = async () => {
      setThemeReady(false)
      if (!themeManagerPromise) {
        themeManagerPromise = import('@visactor/vchart').then(
          (m) => m.ThemeManager
        )
      }
      const ThemeManager = await themeManagerPromise
      if (!active) return
      ThemeManager.setCurrentTheme(resolvedTheme === 'dark' ? 'dark' : 'light')
      setThemeReady(true)
    }
    void applyTheme()
    return () => {
      active = false
    }
  }, [resolvedTheme])

  const spec = useMemo(() => {
    const stacked = props.stacked ?? true
    return {
      type: 'bar',
      data: [{ id: 'barData', values: props.data }],
      xField: stacked ? 'time' : ['time', 'series'],
      yField: 'value',
      seriesField: 'series',
      stack: stacked,
      padding: { top: 12, right: 16, bottom: 28, left: 12 },
      color: {
        type: 'ordinal',
        domain: props.seriesOrder,
        range: props.colors,
      },
      bar: {
        style: {
          cornerRadius: stacked ? [2, 2, 0, 0] : [4, 4, 0, 0],
        },
      },
      axes: [
        {
          orient: 'bottom',
          label: { autoRotate: false, autoHide: true },
        },
        {
          orient: 'left',
          min: 0,
        },
      ],
      legends: {
        visible: true,
        orient: 'bottom',
        position: 'start',
      },
      tooltip: {
        trigger: ['hover'],
      },
    }
  }, [props.colors, props.data, props.seriesOrder, props.stacked])

  const heightClass = props.heightClassName ?? 'h-64'
  const chartKey = `${resolvedTheme}-${props.stacked ?? true}-${props.data.length}-${props.seriesOrder.join('|')}`

  return (
    <PanelWrapper
      title={props.title}
      description={props.description}
      loading={props.loading}
      empty={props.empty}
      emptyMessage={props.emptyMessage}
      height={heightClass}
      headerActions={props.headerActions}
    >
      <div className={heightClass}>
        {themeReady && (
          <VChart
            key={chartKey}
            spec={{
              ...spec,
              theme: resolvedTheme === 'dark' ? 'dark' : 'light',
              background: 'transparent',
            }}
            option={VCHART_OPTION}
          />
        )}
      </div>
    </PanelWrapper>
  )
}
