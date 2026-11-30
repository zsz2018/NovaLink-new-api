import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { OperationsDailyRevenue, OperationsDay } from '../types'

export function DailyRevenueTable(props: {
  days: OperationsDay[]
  exchangeRate?: number | null
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const amount = (value: number | null) =>
    value === null
      ? t('Unavailable')
      : formatNumber(value, locale, { fullPrecision: true })
  const rows: (OperationsDailyRevenue & { date: string })[] =
    props.days.flatMap((day) =>
      day.revenue ? [{ ...day.revenue, date: day.date }] : []
    )
  const title = t('Daily total revenue')
  return (
    <Card className='min-w-0'>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <CardDescription>
          {props.exchangeRate != null
            ? t('Site exchange rate: 1 USD = {{rate}} CNY', {
                rate: amount(props.exchangeRate),
              })
            : t('Site exchange rate unavailable')}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <StaticDataTable
          data={rows}
          getRowKey={(row) => row.date}
          className='max-w-full min-w-0'
          tableClassName='min-w-[46rem] tabular-nums'
          tableProps={{ 'aria-label': title }}
          columns={[
            { id: 'date', header: t('Date'), cell: (row) => row.date },
            {
              id: 'verified',
              header: t('Verified receipts (CNY)'),
              cell: (row) => amount(row.verified_cny),
            },
            {
              id: 'redemption',
              header: t('Redemption receipts (CNY)'),
              cell: (row) => amount(row.redemption_cny),
            },
            {
              id: 'total',
              header: t('Daily total (CNY)'),
              cell: (row) => (
                <>
                  <strong>{amount(row.total_cny)}</strong>
                  {row.excluded_count > 0 && (
                    <span
                      className='text-muted-foreground block'
                      data-table-text='secondary'
                    >
                      {t('Partial total · {{payments}} excluded', {
                        payments: formatNumber(row.excluded_count, locale),
                      })}
                    </span>
                  )}
                </>
              ),
            },
            {
              id: 'count',
              header: t('Included payments'),
              cell: (row) => formatNumber(row.included_count, locale),
            },
          ]}
          emptyContent={
            <EmptyState className='min-h-32' title={t('No Data')} />
          }
        />
      </CardContent>
    </Card>
  )
}
