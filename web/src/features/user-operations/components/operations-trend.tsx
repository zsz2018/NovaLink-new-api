import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatCompactNumber, formatNumber } from '@/lib/format'

import type { OperationsDay } from '../types'
import { OperationsMetricChart } from './operations-metric-chart'

export function OperationsTrend(props: {
  days: OperationsDay[]
  usageAvailable: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const quota = (value: number) =>
    formatQuotaWithCurrency(value, { locale, fullPrecision: true })
  const metrics = [
    {
      key: 'registrations',
      label: t('New registrations'),
      quota: false,
      available: true,
    },
    {
      key: 'requests',
      label: t('API Requests'),
      quota: false,
      available: props.usageAvailable,
    },
    {
      key: 'consumed_quota',
      label: t('Consumed quota'),
      quota: true,
      available: props.usageAvailable,
    },
    {
      key: 'online_topup_quota',
      label: t('Online top-up credited quota'),
      quota: true,
      available: true,
    },
    {
      key: 'purchased_quota',
      label: t('Total purchased quota'),
      quota: true,
      available: true,
    },
  ] as const
  return (
    <section
      aria-label={t('Daily operations trends')}
      className='@container/trends min-w-0'
    >
      <Tabs defaultValue='chart'>
        <TabsList aria-label={t('Trend display')}>
          <TabsTrigger value='chart'>{t('Chart')}</TabsTrigger>
          <TabsTrigger value='table'>{t('Table')}</TabsTrigger>
        </TabsList>
        <TabsContent value='chart'>
          <div className='grid min-w-0 grid-cols-1 gap-4 @min-[48rem]/trends:grid-cols-2 @min-[80rem]/trends:grid-cols-6'>
            {metrics.map((metric, index) => (
              <Card
                key={metric.key}
                className={
                  index >= 3
                    ? 'min-w-0 @min-[80rem]/trends:col-span-3'
                    : 'min-w-0 @min-[80rem]/trends:col-span-2'
                }
              >
                <CardHeader>
                  <CardTitle>{metric.label}</CardTitle>
                </CardHeader>
                <CardContent>
                  <OperationsMetricChart
                    label={metric.label}
                    points={props.days.map((day) => ({
                      date: day.date,
                      value: day[metric.key],
                    }))}
                    available={metric.available}
                    integer={!metric.quota}
                    formatValue={(value) =>
                      metric.quota ? quota(value) : formatNumber(value, locale)
                    }
                    formatTick={(value) =>
                      metric.quota
                        ? formatQuotaWithCurrency(value, {
                            locale,
                            abbreviate: false,
                          })
                        : formatCompactNumber(value, locale)
                    }
                  />
                </CardContent>
              </Card>
            ))}
          </div>
        </TabsContent>
        <TabsContent value='table'>
          <StaticDataTable
            data={props.days}
            getRowKey={(row) => row.date}
            className='max-w-full min-w-0'
            tableClassName='min-w-[56rem] tabular-nums'
            tableProps={{ 'aria-label': t('Daily operations trends') }}
            columns={[
              { id: 'date', header: t('Date'), cell: (row) => row.date },
              ...metrics.map((metric) => ({
                id: metric.key,
                header: metric.label,
                cell: (row: OperationsDay) => {
                  if (!metric.available) return t('Unavailable')
                  return metric.quota
                    ? quota(row[metric.key])
                    : formatNumber(row[metric.key], locale)
                },
              })),
              {
                id: 'redemptions',
                header: t('Redeemed quota'),
                cell: (row) => quota(row.redeemed_quota),
              },
            ]}
            emptyContent={
              <EmptyState className='min-h-32' title={t('No Data')} />
            }
          />
        </TabsContent>
      </Tabs>
    </section>
  )
}
