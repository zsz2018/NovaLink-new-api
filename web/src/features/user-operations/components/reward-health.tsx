import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import { getOperationsHealth } from '../api'

export function RewardHealth() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const query = useQuery({
    queryKey: ['user-operations', 'health'],
    queryFn: ({ signal }) => getOperationsHealth(signal),
    meta: { errorToast: false },
  })
  const data = query.data
  const number = (value: number) => formatNumber(value, locale)
  const cacheSyncPending = t('Balance synchronization pending')
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
    timeZone: 'UTC',
  })
  return (
    <section
      aria-label={t('Reward health')}
      className='flex max-w-full min-w-0 flex-col gap-4 rounded-lg border p-4 [overflow-wrap:anywhere]'
    >
      <div className='flex min-w-0 flex-col gap-3 @sm/operations:flex-row @sm/operations:flex-wrap @sm/operations:items-center @sm/operations:justify-between'>
        <h3 className='font-semibold'>{t('Reward health')}</h3>
        <Button
          className='h-auto min-h-8 w-full max-w-full py-2 [overflow-wrap:anywhere] whitespace-normal @sm/operations:w-auto'
          variant='outline'
          size='sm'
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          {t('Refresh reward health')}
        </Button>
      </div>
      {query.isPending && <LoadingState />}
      {query.isError && (
        <ErrorState
          description={query.error.message}
          onRetry={() => void query.refetch()}
        />
      )}
      {data && !query.isError && (
        <div className='min-w-0 space-y-4' aria-busy={query.isFetching}>
          <p className='text-muted-foreground text-sm'>
            {t('As of {{time}} (UTC)', {
              time: date.format(data.generated_at * 1000),
            })}
          </p>
          <div role='status' className='space-y-2'>
            {data.alerts.length === 0 ? (
              <p>{t('No reward alerts')}</p>
            ) : (
              <ul className='list-inside list-disc space-y-1'>
                {data.alerts.map((alert) => (
                  <li key={alert.code}>
                    {alert.code === 'cache_sync_pending'
                      ? cacheSyncPending
                      : alert.code}
                    : {number(alert.count)}
                  </li>
                ))}
              </ul>
            )}
          </div>
          <StaticDataTable
            className='w-full max-w-full min-w-0'
            tableClassName='table-fixed [&_td]:[overflow-wrap:anywhere] [&_td]:whitespace-normal [&_th]:whitespace-normal [&_.truncate]:overflow-visible [&_.truncate]:whitespace-normal'
            data={[
              {
                label: t('Paused rewards'),
                value: number(data.paused_rewards),
              },
              {
                label: cacheSyncPending,
                value: number(data.cache_sync_pending),
              },
              {
                label: t('Pending reward amount'),
                value: formatQuotaWithCurrency(data.pending_reward_quota, {
                  locale,
                  fullPrecision: true,
                }),
              },
            ]}
            getRowKey={(row) => row.label}
            tableProps={{ 'aria-label': t('Reward processing status') }}
            columns={[
              { id: 'label', header: t('Metric'), cell: (row) => row.label },
              { id: 'value', header: t('Value'), cell: (row) => row.value },
            ]}
          />
        </div>
      )}
    </section>
  )
}
