import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { OperationsDay, OperationsPayment } from '../types'
import { OperationsMetricChart } from './operations-metric-chart'

export function PaymentsPanel(props: {
  payments: OperationsPayment[]
  days: OperationsDay[]
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const currencyId = useId()
  const [selectedCurrency, setSelectedCurrency] = useState<string | null>(null)
  const currencies = [
    ...new Set(
      props.payments.flatMap((row) =>
        row.evidence === 'verified_callback' && row.currency
          ? [row.currency]
          : []
      )
    ),
  ].sort()
  const currency =
    selectedCurrency && currencies.includes(selectedCurrency)
      ? selectedCurrency
      : (currencies[0] ?? null)
  const verified = props.payments.filter(
    (row) => row.evidence === 'verified_callback' && row.currency === currency
  )
  const recorded = props.payments.filter((row) => row.evidence === 'unknown')
  const number = (value: number | null) =>
    value === null
      ? t('Unknown')
      : formatNumber(value, locale, { fullPrecision: true })
  const daily = props.days.flatMap((day) =>
    verified.map((payment) => {
      const row = day.payments.find(
        (entry) =>
          entry.evidence === 'verified_callback' &&
          entry.currency === currency &&
          entry.provider === payment.provider &&
          entry.payment_method === payment.payment_method
      )
      return {
        ...(row ?? { ...payment, verified_amount: 0, count: 0 }),
        date: day.date,
      }
    })
  )
  return (
    <section
      className='@container/payments min-w-0 space-y-4'
      aria-label={t('Payment analysis')}
    >
      <div className='flex flex-wrap items-end justify-between gap-3'>
        <div className='min-w-0 flex-1 basis-72 space-y-1 [overflow-wrap:anywhere]'>
          <h3 className='font-semibold'>{t('Verified payment receipts')}</h3>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Receipts are shown in their original currency by provider — Currencies are never combined or converted — Credited quota is shown separately'
            )}
          </p>
        </div>
        {currencies.length > 0 && (
          <div className='w-full min-w-0 space-y-2 @min-[32rem]/payments:w-48'>
            <Label htmlFor={currencyId}>{t('Receipt currency')}</Label>
            <Select
              items={currencies.map((value) => ({ value, label: value }))}
              value={currency}
              onValueChange={setSelectedCurrency}
            >
              <SelectTrigger id={currencyId} className='w-full'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {currencies.map((value) => (
                  <SelectItem key={value} value={value}>
                    {value}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        )}
      </div>
      <Card className='min-w-0'>
        <CardHeader>
          <CardTitle>{t('Verified payment receipts')}</CardTitle>
        </CardHeader>
        <CardContent className='space-y-4'>
          <StaticDataTable
            data={verified}
            getRowKey={(row) =>
              JSON.stringify([row.provider, row.payment_method, row.currency])
            }
            className='max-w-full min-w-0'
            tableClassName='min-w-[40rem] tabular-nums'
            tableProps={{ 'aria-label': t('Verified payment receipts') }}
            columns={[
              {
                id: 'provider',
                header: t('Provider'),
                cell: (row) => row.provider || t('Unknown'),
              },
              {
                id: 'method',
                header: t('Payment method'),
                cell: (row) => row.payment_method || t('Unknown'),
              },
              {
                id: 'currency',
                header: t('Original currency'),
                cell: (row) => row.currency || t('Unknown'),
              },
              {
                id: 'amount',
                header: t('Verified receipt amount'),
                cell: (row) => number(row.verified_amount),
              },
              {
                id: 'count',
                header: t('Payments'),
                cell: (row) => number(row.count),
              },
            ]}
            emptyContent={
              <EmptyState
                className='min-h-32'
                title={t('No verified payment receipts')}
              />
            }
          />
          {currency && (
            <Tabs defaultValue='chart'>
              <TabsList aria-label={t('Receipt trend display')}>
                <TabsTrigger value='chart'>{t('Chart')}</TabsTrigger>
                <TabsTrigger value='table'>{t('Table')}</TabsTrigger>
              </TabsList>
              <TabsContent value='chart'>
                <div className='grid min-w-0 grid-cols-[repeat(auto-fit,minmax(min(100%,24rem),1fr))] gap-4'>
                  {verified.map((payment) => {
                    const label = t(
                      '{{provider}} / {{method}} receipts ({{currency}})',
                      {
                        provider: payment.provider || t('Unknown'),
                        method: payment.payment_method || t('Unknown'),
                        currency,
                      }
                    )
                    return (
                      <div
                        key={JSON.stringify([
                          payment.provider,
                          payment.payment_method,
                        ])}
                        className='min-w-0 space-y-3'
                      >
                        <h4 className='text-sm font-medium [overflow-wrap:anywhere]'>
                          {label}
                        </h4>
                        <OperationsMetricChart
                          label={label}
                          points={daily
                            .filter(
                              (row) =>
                                row.provider === payment.provider &&
                                row.payment_method === payment.payment_method
                            )
                            .map((row) => ({
                              date: row.date,
                              value: row.verified_amount,
                            }))}
                          formatValue={(value) =>
                            `${number(value)} ${currency}`
                          }
                          formatTick={number}
                        />
                      </div>
                    )
                  })}
                </div>
              </TabsContent>
              <TabsContent value='table'>
                <StaticDataTable
                  data={daily}
                  getRowKey={(row) =>
                    JSON.stringify([
                      row.date,
                      row.provider,
                      row.payment_method,
                      row.currency,
                    ])
                  }
                  className='max-w-full min-w-0'
                  tableClassName='min-w-[40rem] tabular-nums'
                  tableProps={{
                    'aria-label': t('Daily verified payment receipts'),
                  }}
                  columns={[
                    { id: 'date', header: t('Date'), cell: (row) => row.date },
                    {
                      id: 'provider',
                      header: t('Provider'),
                      cell: (row) => row.provider || t('Unknown'),
                    },
                    {
                      id: 'method',
                      header: t('Payment method'),
                      cell: (row) => row.payment_method || t('Unknown'),
                    },
                    {
                      id: 'currency',
                      header: t('Original currency'),
                      cell: (row) => row.currency || t('Unknown'),
                    },
                    {
                      id: 'amount',
                      header: t('Verified receipt amount'),
                      cell: (row) => number(row.verified_amount),
                    },
                    {
                      id: 'count',
                      header: t('Payments'),
                      cell: (row) => number(row.count),
                    },
                  ]}
                  emptyContent={
                    <EmptyState className='min-h-32' title={t('No Data')} />
                  }
                />
              </TabsContent>
            </Tabs>
          )}
        </CardContent>
      </Card>
      <Card className='min-w-0'>
        <CardHeader>
          <CardTitle>{t('Recorded payment amounts by provider')}</CardTitle>
        </CardHeader>
        <CardContent className='space-y-3'>
          <p className='text-muted-foreground text-sm'>
            {t(
              'These recorded amounts have unconfirmed currency and are excluded from verified receipts — Amounts cannot be combined across providers'
            )}
          </p>
          <StaticDataTable
            data={recorded}
            getRowKey={(row) =>
              JSON.stringify([row.provider, row.payment_method])
            }
            className='max-w-full min-w-0'
            tableClassName='min-w-[40rem] tabular-nums'
            tableProps={{
              'aria-label': t('Recorded payment amounts by provider'),
            }}
            columns={[
              {
                id: 'provider',
                header: t('Provider'),
                cell: (row) => row.provider || t('Unknown'),
              },
              {
                id: 'method',
                header: t('Payment method'),
                cell: (row) => row.payment_method || t('Unknown'),
              },
              {
                id: 'amount',
                header: t('Recorded amount'),
                cell: (row) => number(row.recorded_amount),
              },
              {
                id: 'currency',
                header: t('Original currency'),
                cell: () => t('Unknown'),
              },
              {
                id: 'count',
                header: t('Payments'),
                cell: (row) => number(row.count),
              },
            ]}
            emptyContent={
              <EmptyState className='min-h-32' title={t('No Data')} />
            }
          />
        </CardContent>
      </Card>
    </section>
  )
}
