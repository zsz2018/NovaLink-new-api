import { useTranslation } from 'react-i18next'
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from 'recharts'

import { EmptyState } from '@/components/empty-state'
import {
  ChartContainer,
  ChartTooltip,
  ChartTooltipContent,
} from '@/components/ui/chart'

export function OperationsMetricChart(props: {
  label: string
  points: { date: string; value: number | null; detail?: string }[]
  formatValue: (value: number) => string
  formatTick: (value: number) => string
  available?: boolean
  integer?: boolean
}) {
  const { t } = useTranslation()
  if (props.available === false) {
    return (
      <EmptyState
        className='min-h-56'
        title={t('Unavailable')}
        description={t('Usage statistics unavailable')}
      />
    )
  }
  if (!props.points.some((point) => point.value !== null)) {
    return <EmptyState className='min-h-56' title={t('No Data')} />
  }
  const allZero = props.points.every(
    (point) => point.value === null || point.value === 0
  )
  return (
    <ChartContainer
      className='h-56 w-full max-w-full min-w-0 [&_.recharts-line-curve]:forced-colors:stroke-[CanvasText]'
      config={{
        value: {
          label: props.label,
          theme: { light: '#2a78d6', dark: '#3987e5' },
        },
      }}
      aria-label={props.label}
    >
      <LineChart
        data={props.points}
        accessibilityLayer
        margin={{ left: 8, right: 12, top: 12, bottom: 4 }}
      >
        <CartesianGrid vertical={false} />
        <XAxis
          dataKey='date'
          tickLine={false}
          axisLine={false}
          minTickGap={36}
          tickFormatter={(value) => String(value).slice(5)}
        />
        <YAxis
          tickLine={false}
          axisLine={false}
          width={76}
          domain={allZero ? [0, 1] : [0, 'auto']}
          ticks={allZero ? [0] : undefined}
          allowDecimals={!props.integer}
          tickFormatter={(value) => props.formatTick(Number(value))}
        />
        <ChartTooltip
          cursor={{ stroke: 'var(--border)', strokeWidth: 1 }}
          content={
            <ChartTooltipContent
              className='max-w-[min(20rem,80vw)] [overflow-wrap:anywhere]'
              indicator='line'
              formatter={(value, _name, _item, _index, point) => (
                <div className='flex flex-wrap items-center gap-2'>
                  <span
                    aria-hidden='true'
                    className='h-0.5 w-3 bg-(--color-value)'
                  />
                  <strong className='text-foreground tabular-nums'>
                    {props.formatValue(Number(value))}
                  </strong>
                  <span className='text-muted-foreground'>{props.label}</span>
                  {point &&
                    'detail' in point &&
                    typeof point.detail === 'string' && (
                      <span className='text-muted-foreground basis-full'>
                        {point.detail}
                      </span>
                    )}
                </div>
              )}
            />
          }
        />
        <Line
          dataKey='value'
          name={props.label}
          type='linear'
          stroke='var(--color-value)'
          strokeWidth={2}
          strokeLinecap='round'
          strokeLinejoin='round'
          connectNulls={false}
          dot={
            props.points.filter((point) => point.value !== null).length === 1
              ? { r: 4, stroke: 'var(--card)', strokeWidth: 2 }
              : false
          }
          activeDot={{ r: 4, stroke: 'var(--card)', strokeWidth: 2 }}
          isAnimationActive={false}
        />
      </LineChart>
    </ChartContainer>
  )
}
