import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Info, RefreshCw } from 'lucide-react'
import { useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { InfoTooltip } from '@/components/info-tooltip'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { CompactDateTimeRangePicker } from '@/features/usage-logs/components/compact-date-time-range-picker'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import { getOperationsOverview } from '../api'
import { operationsRange, type OperationsPeriod } from '../lib/period'
import { OperationsTrend } from './operations-trend'
import { PaymentsPanel } from './payments-panel'
import { PurchaseSummary } from './purchase-summary'
import { UsageRetention } from './usage-retention'

const periods: { value: Exclude<OperationsPeriod, 'custom'>; label: string }[] =
  [
    { value: 'today', label: 'Today' },
    { value: 'week', label: 'This week' },
    { value: 'month', label: 'Current month' },
    { value: 'quarter', label: 'Last 3 months' },
    { value: 'half', label: 'Last 6 months' },
    { value: 'year', label: 'This year' },
  ]

export function OverviewPanel() {
  const { t, i18n } = useTranslation()
  const metricDetailsId = useId()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [period, setPeriod] = useState<OperationsPeriod>('month')
  const [start, setStart] = useState<Date>()
  const [end, setEnd] = useState<Date>()
  const [now, setNow] = useState(() => new Date())
  const range = useMemo(
    () => operationsRange(period, now, start, end),
    [period, now, start, end]
  )
  const query = useQuery({
    queryKey: ['user-operations', 'overview', range],
    queryFn: ({ signal }) => {
      if (!range) throw new Error('Invalid statistics date range')
      return getOperationsOverview(range, signal)
    },
    enabled: range !== null,
    placeholderData: keepPreviousData,
  })
  const data = query.data
  let selectedStart = start
  let selectedEnd = end
  if (period !== 'custom') {
    selectedStart = range ? new Date(range.start * 1000) : undefined
    selectedEnd = range ? new Date(range.end * 1000) : undefined
  }
  const number = (value: number) => formatNumber(value, locale)
  const quota = (value: number) =>
    formatQuotaWithCurrency(value, { locale, fullPrecision: true })
  return (
    <div className='@container/overview min-w-0 space-y-5'>
      <div
        role='group'
        aria-label={t('Statistics period')}
        className='flex min-w-0 flex-wrap items-center gap-2'
      >
        <CompactDateTimeRangePicker
          start={selectedStart}
          end={selectedEnd}
          presetMode='rolling'
          className='h-auto min-h-8 w-full min-w-0 @min-[32rem]/overview:w-auto'
          onChange={(selection) => {
            setStart(selection.start)
            setEnd(selection.end)
            setPeriod('custom')
            setNow(new Date())
          }}
        />
        {periods.map((item) => (
          <Button
            key={item.value}
            type='button'
            variant={period === item.value ? 'default' : 'outline'}
            aria-pressed={period === item.value}
            onClick={() => {
              setPeriod(item.value)
              setNow(new Date())
            }}
          >
            {t(item.label)}
          </Button>
        ))}
        <Button
          type='button'
          variant='outline'
          disabled={query.isFetching || !range}
          aria-busy={query.isFetching}
          onClick={() => {
            if (period === 'custom') {
              void query.refetch()
              return
            }
            const nextNow = new Date()
            const nextRange = operationsRange(period, nextNow)
            setNow(nextNow)
            if (
              nextRange?.start === range?.start &&
              nextRange?.end === range?.end &&
              nextRange?.timezone_offset === range?.timezone_offset
            ) {
              void query.refetch()
            }
          }}
        >
          <RefreshCw
            aria-hidden='true'
            className={
              query.isFetching ? 'animate-spin motion-reduce:animate-none' : ''
            }
          />
          {t('Refresh')}
        </Button>
      </div>
      {!range && (
        <p role='alert' className='text-destructive'>
          {t('Choose a valid date range of at most two years')}
        </p>
      )}
      {query.isPending && range && <LoadingState />}
      {query.isError && (
        <ErrorState
          description={query.error.message}
          onRetry={() => void query.refetch()}
        />
      )}
      {data && range && !query.isError && (
        <div
          className={query.isFetching ? 'space-y-5 opacity-60' : 'space-y-5'}
          aria-busy={query.isFetching}
        >
          <dl className='grid grid-cols-1 gap-3 @min-[22rem]/overview:grid-cols-2 @min-[48rem]/overview:grid-cols-3 @min-[64rem]/overview:grid-cols-4 @min-[88rem]/overview:grid-cols-6'>
            {[
              [t('Total users'), number(data.total_users)],
              [
                t('Enabled / disabled'),
                `${number(data.enabled_users)} / ${number(data.disabled_users)}`,
              ],
              [t('New registrations'), number(data.new_users)],
              [
                t('Active / inactive users'),
                data.usage_data_available
                  ? `${number(data.active_users)} / ${number(data.inactive_users)}`
                  : t('Unavailable'),
              ],
              [t('Never used users'), number(data.never_used_users)],
              [
                t('Users logged in during period'),
                number(data.recent_login_users),
              ],
              [
                t('Positive wallet balances'),
                quota(data.positive_quota),
                t(
                  'Sum of all positive user wallet balances — Zero and negative balances are excluded'
                ),
              ],
              [
                t('Outstanding debt'),
                quota(data.debt_quota),
                t(
                  'Sum of the absolute values of negative user wallet balances, shown as a positive amount — For example, a wallet balance of -10 counts as 10 of outstanding debt'
                ),
              ],
              [
                t('Net wallet balance'),
                quota(data.net_quota),
                t(
                  'Sum of all user wallet balances, including negative balances — Net wallet balance = positive wallet balances - outstanding debt — The result can be negative'
                ),
              ],
              [t('Affiliate balance'), quota(data.affiliate_quota)],
              [t('Users in debt'), number(data.debt_users)],
              [
                t('Consumed quota'),
                data.usage_data_available
                  ? quota(data.consumed_quota)
                  : t('Unavailable'),
              ],
              [
                t('API Requests'),
                data.usage_data_available
                  ? number(data.requests)
                  : t('Unavailable'),
              ],
              [t('Successful top-ups'), number(data.successful_topups)],
              [
                t('Online top-up credited quota'),
                quota(data.online_topup_quota),
              ],
              [t('Total purchased quota'), quota(data.purchased_quota)],
              [t('Purchasing users'), number(data.purchasing_users)],
              [
                t('Redeemed quota / redemptions'),
                `${quota(data.redeemed_quota)} / ${number(data.redemption_count)}`,
              ],
            ].map(([label, value, description], index) => (
              <div key={label} className='min-w-0 rounded-lg border p-3'>
                <dt className='text-muted-foreground flex min-h-6 items-center gap-1 text-xs [overflow-wrap:anywhere]'>
                  {label}
                  {description && (
                    <Tooltip>
                      <TooltipTrigger
                        aria-describedby={`${metricDetailsId}-${index}`}
                        render={
                          <Button
                            type='button'
                            variant='ghost'
                            size='icon-xs'
                            aria-label={t('Details for {{metric}}', {
                              metric: label,
                            })}
                          />
                        }
                      >
                        <Info className='size-3.5' aria-hidden='true' />
                      </TooltipTrigger>
                      <TooltipContent
                        id={`${metricDetailsId}-${index}`}
                        role='tooltip'
                        className='block space-y-1'
                      >
                        <p>{description}</p>
                        <p>
                          {t(
                            'These are current balances at the latest refresh, regardless of the selected period — Disabled users are included; deleted users are excluded'
                          )}
                        </p>
                      </TooltipContent>
                    </Tooltip>
                  )}
                </dt>
                <dd className='mt-2 text-xl font-semibold [overflow-wrap:anywhere]'>
                  {value}
                </dd>
              </div>
            ))}
          </dl>
          {!data.usage_data_available && (
            <p role='status' className='text-muted-foreground text-sm'>
              {t(
                'Usage totals and activity rankings are unavailable for this period — Missing usage is not treated as zero'
              )}
            </p>
          )}
          <OperationsTrend
            days={data.days ?? []}
            usageAvailable={data.usage_data_available}
          />
          <PaymentsPanel
            payments={data.payments}
            days={data.days}
            redeemedQuota={data.redeemed_quota}
            redemptionCount={data.redemption_count}
            revenueExchangeRate={data.revenue_usd_exchange_rate}
          />
          <p className='text-muted-foreground text-sm'>
            {t(
              'Registration cohorts and invitation outcomes are observed until {{time}}',
              {
                time: new Intl.DateTimeFormat(locale, {
                  dateStyle: 'medium',
                  timeStyle: 'short',
                }).format(Math.min(data.range.end, data.generated_at) * 1000),
              }
            )}
          </p>
          <PurchaseSummary
            summary={data.purchase_summary}
            purchasingUsers={data.purchasing_users}
            cohorts={data.registration_cohorts}
          />
          <UsageRetention rows={data.usage_retention} />
          <div className='grid min-w-0 grid-cols-1 gap-4 @min-[48rem]/overview:grid-cols-2 @min-[88rem]/overview:grid-cols-4'>
            {[
              {
                label: t('Consumption ranking'),
                rows: data.consumption_ranking ?? [],
                quotaLabel: t('Consumed quota'),
                available: data.usage_data_available,
                description: undefined,
              },
              {
                label: t('Purchased quota ranking'),
                rows: data.topup_ranking ?? [],
                quotaLabel: t('Credited purchase quota'),
                available: true,
                description: undefined,
              },
              {
                label: t('Invitation ranking'),
                rows: data.invitation_ranking ?? [],
                quotaLabel: null,
                available: true,
                description: t(
                  'Ranks inviters by users registered during the selected period'
                ),
              },
              {
                label: t('Effective invitation ranking'),
                rows: data.effective_invitation_ranking,
                quotaLabel: null,
                available: true,
                description: t(
                  'Counts invited users registered during the period who made a wallet purchase or settled paid usage before the period ends — Both accounts must be enabled — This activity metric differs from the effective paid purchase contributions used for user levels'
                ),
              },
            ].map((ranking) => (
              <Card key={ranking.label} className='min-w-0'>
                <CardHeader>
                  <CardTitle className='flex items-center gap-1'>
                    {ranking.label}
                    {ranking.description && (
                      <InfoTooltip label={ranking.label}>
                        {ranking.description}
                      </InfoTooltip>
                    )}
                  </CardTitle>
                </CardHeader>
                <CardContent>
                  {ranking.available ? (
                    <StaticDataTable
                      data={ranking.rows}
                      getRowKey={(row) => row.user_id}
                      className='max-w-full min-w-0'
                      tableClassName='min-w-64'
                      tableProps={{ 'aria-label': ranking.label }}
                      columns={[
                        {
                          id: 'user-id',
                          header: t('User ID'),
                          cell: (row) => String(row.user_id),
                        },
                        {
                          id: 'name',
                          header: t('User'),
                          cell: (row) => row.username || `#${row.user_id}`,
                        },
                        ...(ranking.quotaLabel
                          ? [
                              {
                                id: 'quota',
                                header: ranking.quotaLabel,
                                cell: (row: { quota: number }) =>
                                  quota(row.quota),
                              },
                            ]
                          : []),
                        {
                          id: 'count',
                          header: ranking.quotaLabel
                            ? t('Count')
                            : t('Invited users'),
                          cell: (row) => number(row.count),
                        },
                      ]}
                      emptyContent={
                        <EmptyState className='min-h-32' title={t('No Data')} />
                      }
                    />
                  ) : (
                    <EmptyState
                      className='min-h-32'
                      title={t('Unavailable')}
                      description={t('Usage statistics unavailable')}
                    />
                  )}
                </CardContent>
              </Card>
            ))}
          </div>
        </div>
      )}
    </div>
  )
}
