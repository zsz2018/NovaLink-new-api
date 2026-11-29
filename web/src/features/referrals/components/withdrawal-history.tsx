import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { OperationsTable } from '@/features/user-operations/components/operations-table'
import { useOperationsPagination } from '@/features/user-operations/hooks/use-operations-pagination'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import { getWithdrawalEvents } from '../api'

export function WithdrawalHistory(props: { id: number }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { page, pageSize, setPage } = useOperationsPagination(20)
  const query = useQuery({
    queryKey: [
      'user-operations',
      'referral',
      'withdrawal-events',
      props.id,
      page,
      pageSize,
    ],
    queryFn: ({ signal }) =>
      getWithdrawalEvents(props.id, page, pageSize, signal),
  })
  const kinds = {
    freeze: t('Earnings frozen'),
    claim: t('Withdrawal claimed'),
    pay: t('Manual payment recorded'),
    reject: t('Withdrawal rejected'),
    cancel: t('Withdrawal cancelled'),
  }
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  return (
    <div className='min-w-0 space-y-3 border-t pt-4'>
      <p className='font-medium'>{t('Withdrawal history')}</p>
      <OperationsTable
        label={t('Withdrawal history')}
        data={query.data}
        pending={query.isPending}
        error={query.error}
        retry={() => void query.refetch()}
        page={page}
        pageSize={pageSize}
        onPageChange={setPage}
        getRowKey={(row) => row.id}
        columns={[
          {
            id: 'kind',
            header: t('Action'),
            cell: (row) => kinds[row.kind] ?? row.kind,
          },
          {
            id: 'actor',
            header: t('Operator'),
            cell: (row) => formatNumber(row.actor_id, locale),
          },
          {
            id: 'quota',
            header: t('Earnings quota'),
            cell: (row) =>
              formatQuotaWithCurrency(row.quota, {
                locale,
                fullPrecision: true,
              }),
          },
          {
            id: 'reason',
            header: t('Reason'),
            cell: (row) => row.reason || '—',
          },
          {
            id: 'time',
            header: t('Created at'),
            cell: (row) => date.format(row.created_at * 1000),
          },
        ]}
      />
    </div>
  )
}
