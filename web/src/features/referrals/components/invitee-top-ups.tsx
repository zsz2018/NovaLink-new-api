import { useQuery } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { OperationsTable } from '@/features/user-operations/components/operations-table'
import { useOperationsPagination } from '@/features/user-operations/hooks/use-operations-pagination'
import { annualLevelDateFormatter } from '@/features/user-operations/lib/annual-level'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { getReferralPurchases, getVerifiedReferralLot } from '../api'
import type { ReferralPurchase } from '../types'

export function InviteeTopUps(props: {
  renderLayout: (refresh: ReactNode, table: ReactNode) => ReactNode
  lotId?: number
  admin?: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { page, pageSize, setPage } = useOperationsPagination(10)
  const exact = props.lotId !== undefined
  const query = useQuery({
    queryKey: [
      props.admin ? 'user-operations' : 'user',
      'referral',
      'purchases',
      page,
      pageSize,
      props.lotId,
    ],
    queryFn: ({ signal }) =>
      props.admin && props.lotId !== undefined
        ? getVerifiedReferralLot(props.lotId, signal)
        : getReferralPurchases(page, pageSize, signal, props.lotId),
    select: (data) => {
      if (props.lotId === undefined) return data
      const items = data.items.filter((row) => row.id === props.lotId)
      return { ...data, items, total: items.length }
    },
  })
  const hasExpiry = query.data?.items.some(
    (row) => (row.contribution_expires_at ?? 0) > 0
  )
  const cutoverID = exact
    ? query.data?.items[0]?.commission_cutover_id
    : undefined
  const annualDate = annualLevelDateFormatter(locale)
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  const quota = (value: number | null) =>
    value == null ? '—' : formatNumber(value, locale)

  return props.renderLayout(
    <Button
      variant='outline'
      size='sm'
      disabled={query.isFetching}
      onClick={() => void query.refetch()}
    >
      {t('Refresh')}
    </Button>,
    <OperationsTable
      data={query.data}
      pending={query.isPending}
      error={query.error}
      retry={() => void query.refetch()}
      page={page}
      pageSize={pageSize}
      onPageChange={setPage}
      paginate={!exact}
      label={t('Invitee top-ups')}
      getRowKey={(row) => row.id}
      tableClassName='min-w-[68rem] table-auto [&_td]:align-middle'
      bodyClassName='[&>tr]:h-10'
      columns={[
        {
          id: 'id',
          header: t('Top-up lot ID'),
          cell: (row) => formatNumber(row.id, locale),
        },
        {
          id: 'user',
          header: t('User ID'),
          cell: (row) => formatNumber(row.user_id, locale),
        },
        {
          id: 'username',
          header: t('Username'),
          cell: (row) => (
            <span className='block max-w-48'>{row.username || '—'}</span>
          ),
        },
        {
          id: 'credited-at',
          header: t('Credited at'),
          cell: (row) =>
            row.credited_at > 0 ? date.format(row.credited_at * 1000) : '—',
        },
        ...(hasExpiry
          ? [
              {
                id: 'expires-at',
                header: t('Contribution expires at'),
                cell: (row: NonNullable<typeof query.data>['items'][number]) =>
                  row.contribution_expires_at && row.contribution_expires_at > 0
                    ? annualDate.format(row.contribution_expires_at * 1000)
                    : '—',
              },
            ]
          : []),
        {
          id: 'credited',
          header: t('Credited purchase quota'),
          cell: (row) => quota(row.credited_quota),
        },
        {
          id: 'refunded',
          header: t('Refunded quota'),
          cell: (row) => quota(row.refunded_quota),
        },
        {
          id: 'available',
          header: t('Remaining quota'),
          cell: (row) => quota(row.available_quota),
        },
        {
          id: 'percentage',
          header: t('Frozen commission rate'),
          cell: (row) =>
            row.percentage == null
              ? '—'
              : `${formatNumber(row.percentage, locale, { fullPrecision: true })}%`,
        },
        {
          id: 'level',
          header: t('User level'),
          cell: (row) => row.level_id || '—',
        },
        {
          id: 'earned',
          header: t('Net commission'),
          cell: (row) => quota(row.earned_quota),
        },
        ...(!exact
          ? [
              {
                id: 'estimated',
                header: t('Estimated commission'),
                cell: (row: ReferralPurchase) => quota(row.estimated_quota),
              },
            ]
          : []),
      ]}
    >
      {cutoverID != null && cutoverID > 0 && (
        <p className='text-sm'>
          {t('Mode switch settlement #{{id}}', {
            id: formatNumber(cutoverID, locale),
          })}
        </p>
      )}
      {!exact && (
        <div className='text-muted-foreground space-y-1 text-sm'>
          <p>
            {t(
              'Only settled usage funded by verified invitee top-ups earns commission. Each top-up locks in the inviter’s rate before counting toward a level upgrade, so an upgrade-triggering top-up keeps the previous rate. Rate changes apply only to future top-ups.'
            )}
          </p>
          <p>
            {t(
              'Amounts are shown in wallet quota units. Net commission includes pending amounts and accounts for reversals. The estimate is the most you could earn from the remaining quota if it all funds eligible usage.'
            )}
          </p>
        </div>
      )}
    </OperationsTable>
  )
}

export function ReferralLotDialog(props: { lotId: number; admin?: boolean }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [open, setOpen] = useState(false)
  const lot = formatNumber(props.lotId, locale)
  return (
    <Dialog
      title={t('Top-up lot {{id}}', { id: lot })}
      open={open}
      onOpenChange={setOpen}
      contentClassName='max-h-[85dvh] sm:max-w-[min(92vw,78rem)]'
      trigger={
        <Button
          variant='outline'
          size='sm'
          aria-label={t('Open top-up lot {{id}}', { id: lot })}
        >
          {lot}
        </Button>
      }
    >
      {open && (
        <InviteeTopUps
          lotId={props.lotId}
          admin={props.admin}
          renderLayout={(refresh, table) => (
            <div className='min-w-0 space-y-4'>
              {refresh}
              {table}
            </div>
          )}
        />
      )}
    </Dialog>
  )
}
