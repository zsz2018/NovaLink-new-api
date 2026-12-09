import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { getLevelHistory } from '@/features/user-operations/api'
import { OperationsTable } from '@/features/user-operations/components/operations-table'
import { useOperationsPagination } from '@/features/user-operations/hooks/use-operations-pagination'
import { annualLevelDateFormatter } from '@/features/user-operations/lib/annual-level'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { ReferralLotDialog } from './invitee-top-ups'

export function LevelHistory(props: { historySince: number }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const date = annualLevelDateFormatter(locale)
  const { page, pageSize, setPage } = useOperationsPagination(10)
  const history = useQuery({
    queryKey: ['user-credit', 'level-history', page, pageSize],
    queryFn: ({ signal }) =>
      getLevelHistory({ p: page, page_size: pageSize }, signal),
  })
  const historySince = history.data?.history_since ?? props.historySince
  const percentage = (value: number) =>
    `${formatNumber(value, locale, { fullPrecision: true })}%`
  const reasons = {
    initial: t('Initial assessment'),
    annual_review: t('Annual review'),
    purchase: t('Top-up upgrade'),
    redemption_backfill: t('Historical recharge redemption'),
    redemption_purchase: t('Recharge redemption upgrade'),
    admin_override: t('Administrator override'),
    policy_change: t('Policy change'),
  }

  return (
    <OperationsTable
      data={history.data}
      pending={history.isPending}
      error={history.error}
      retry={() => void history.refetch()}
      page={page}
      pageSize={pageSize}
      onPageChange={setPage}
      label={t('Level change history')}
      getRowKey={(row) => row.id}
      tableClassName='min-w-[52rem] table-auto'
      columns={[
        {
          id: 'effective-at',
          header: t('Effective at'),
          cell: (row) => date.format(row.effective_at * 1000),
        },
        {
          id: 'previous-level',
          header: t('Previous level'),
          cell: (row) => row.previous_level_name || '—',
        },
        {
          id: 'level',
          header: t('User level'),
          cell: (row) => row.level_name || '—',
        },
        {
          id: 'previous-percentage',
          header: t('Previous commission rate'),
          cell: (row) =>
            row.previous_level_name ? percentage(row.previous_percentage) : '—',
        },
        {
          id: 'percentage',
          header: t('Commission rate'),
          cell: (row) => percentage(row.percentage),
        },
        {
          id: 'reason',
          header: t('Reason'),
          cell: (row) => reasons[row.reason] ?? '—',
        },
        {
          id: 'lot',
          header: t('Top-up lot ID'),
          cell: (row) =>
            row.wallet_lot_id ? (
              <ReferralLotDialog lotId={row.wallet_lot_id} />
            ) : (
              '—'
            ),
        },
      ]}
    >
      <p className='text-muted-foreground text-sm'>
        {historySince > 0
          ? t(
              'History is available from {{date}}. Earlier changes are unavailable.',
              {
                date: date.format(historySince * 1000),
              }
            )
          : t('The start of level history is unavailable.')}
      </p>
    </OperationsTable>
  )
}
