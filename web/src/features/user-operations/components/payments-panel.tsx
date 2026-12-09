import { useId, useState } from 'react'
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
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import type { OperationsDay, OperationsPayment } from '../types'
import { DailyRevenueTable } from './daily-revenue-table'
import { OperationsMetricChart } from './operations-metric-chart'

export function PaymentsPanel(props: {
  payments: OperationsPayment[]
  days: OperationsDay[]
  redeemedQuota: number
  redemptionCount: number
  revenueExchangeRate?: number | null
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const currencyId = useId()
  const redemptionTitleId = useId()
  const [selectedCurrency, setSelectedCurrency] = useState<string | null>(null)
  const providerLabel = (provider: string) => {
    if (provider === 'alipay_direct') return t('Alipay (Official)')
    return provider || t('Unknown')
  }
  const evidenceLabel = (evidence: OperationsPayment['evidence']) => {
    if (evidence === 'verified_query') return t('Verified provider query')
    if (evidence === 'verified_callback') return t('Verified provider callback')
    return t('Unknown')
  }
  const currencies = [
    ...new Set(
      props.payments.flatMap((row) =>
        row.evidence !== 'unknown' && row.currency ? [row.currency] : []
      )
    ),
  ].sort()
  const currency =
    selectedCurrency && currencies.includes(selectedCurrency)
      ? selectedCurrency
      : (currencies[0] ?? null)
  const verified = props.payments.filter(
    (row) => row.evidence !== 'unknown' && row.currency === currency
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
          entry.evidence === payment.evidence &&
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
  const redemptionTrend = t('Daily redemption code receipts (CNY)')
  return (
    <section
      className='@container/payments min-w-0 space-y-4'
      aria-label={t('Payment analysis')}
    >
      <DailyRevenueTable
        days={props.days}
        exchangeRate={props.revenueExchangeRate}
      />
      <Card
        className='min-w-0'
        role='region'
        aria-labelledby={redemptionTitleId}
      >
        <CardHeader>
          <CardTitle id={redemptionTitleId}>
            {t('Redemption code receipts')}
          </CardTitle>
          <CardDescription>
            {t(
              'Recharge code receipts are counted on the redemption date at the credited amount. Gift codes are excluded.'
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className='space-y-4'>
          <dl className='flex flex-wrap gap-x-8 gap-y-3'>
            <div>
              <dt className='text-muted-foreground'>{t('Redeemed quota')}</dt>
              <dd className='font-semibold tabular-nums'>
                {formatQuotaWithCurrency(props.redeemedQuota, {
                  locale,
                  fullPrecision: true,
                })}
              </dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Payments')}</dt>
              <dd className='font-semibold tabular-nums'>
                {formatNumber(props.redemptionCount, locale)}
              </dd>
            </div>
          </dl>
          <h4 className='text-sm font-medium'>{redemptionTrend}</h4>
          <OperationsMetricChart
            label={redemptionTrend}
            points={props.days.flatMap((day) =>
              day.revenue
                ? [
                    {
                      date: day.date,
                      value: day.revenue.redemption_cny,
                      detail: t('Redemptions: {{count}}', {
                        count: number(day.redemption_count ?? null),
                      }),
                    },
                  ]
                : []
            )}
            formatValue={(value) => `${number(value)} CNY`}
            formatTick={number}
          />
        </CardContent>
      </Card>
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
              JSON.stringify([
                row.provider,
                row.payment_method,
                row.currency,
                row.evidence,
              ])
            }
            className='max-w-full min-w-0'
            tableClassName='min-w-[40rem] tabular-nums'
            tableProps={{ 'aria-label': t('Verified payment receipts') }}
            columns={[
              {
                id: 'provider',
                header: t('Provider'),
                cell: (row) => providerLabel(row.provider),
              },
              {
                id: 'method',
                header: t('Payment method'),
                cell: (row) => row.payment_method || t('Unknown'),
              },
              {
                id: 'evidence',
                header: t('Payment evidence'),
                cell: (row) => evidenceLabel(row.evidence),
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
                        provider: providerLabel(payment.provider),
                        method: payment.payment_method || t('Unknown'),
                        currency,
                      }
                    )
                    return (
                      <div
                        key={JSON.stringify([
                          payment.provider,
                          payment.payment_method,
                          payment.evidence,
                        ])}
                        className='min-w-0 space-y-3'
                      >
                        <h4 className='text-sm font-medium [overflow-wrap:anywhere]'>
                          {label} · {evidenceLabel(payment.evidence)}
                        </h4>
                        <OperationsMetricChart
                          label={label}
                          points={daily
                            .filter(
                              (row) =>
                                row.provider === payment.provider &&
                                row.payment_method === payment.payment_method &&
                                row.evidence === payment.evidence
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
                      row.evidence,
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
                      cell: (row) => providerLabel(row.provider),
                    },
                    {
                      id: 'method',
                      header: t('Payment method'),
                      cell: (row) => row.payment_method || t('Unknown'),
                    },
                    {
                      id: 'evidence',
                      header: t('Payment evidence'),
                      cell: (row) => evidenceLabel(row.evidence),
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
                cell: (row) => providerLabel(row.provider),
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
