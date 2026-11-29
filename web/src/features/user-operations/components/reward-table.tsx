import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { Badge } from '@/components/ui/badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { cn } from '@/lib/utils'

import type { UserReward } from '../types'

export function RewardTable(props: {
  rewards: UserReward[]
  showUser?: boolean
  renderActions?: (reward: UserReward) => ReactNode
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  const kinds: Record<string, string> = {
    inviter: t('Inviter reward'),
    invitee: t('Invitee reward'),
    first_purchase: t('First purchase reward'),
    first_subscription: t('Subscription reward'),
  }
  const statuses: Record<string, string> = {
    pending: t('Pending'),
    paused: t('Paused'),
    paid: t('Paid'),
    cancelled: t('Cancelled'),
    blocked: t('Blocked'),
    failed: t('Failed'),
  }
  const waitReasons: Record<string, string> = {
    waiting_due: t('Waiting for scheduled release'),
    manual_review: t('Awaiting manual review'),
    account_disabled: t('Account disabled'),
    earnings_paused: t('Earnings paused'),
    wallet_limit: t('Wallet limit reached'),
    processing_error: t('Reward processing failed'),
    cache_sync_pending: t('Balance synchronization pending'),
  }
  return (
    <StaticDataTable
      className='w-full max-w-full min-w-0'
      tableClassName={cn(
        'table-fixed [&_td]:align-top [&_td]:[overflow-wrap:anywhere] [&_td]:whitespace-normal [&_th]:[overflow-wrap:anywhere] [&_th]:whitespace-normal [&_.truncate]:overflow-visible [&_.truncate]:whitespace-normal',
        props.showUser ? 'min-w-[80rem]' : 'min-w-[64rem]'
      )}
      data={props.rewards}
      getRowKey={(row) => row.id}
      tableProps={{ 'aria-label': t('Reward records') }}
      columns={[
        ...(props.showUser
          ? [
              {
                id: 'user',
                header: t('User ID'),
                className: 'w-20',
                cell: (row: UserReward) => row.user_id,
              },
            ]
          : []),
        {
          id: 'kind',
          header: t('Reward type'),
          cell: (row) => kinds[row.kind] ?? row.kind,
        },
        {
          id: 'quota',
          header: t('Reward amount'),
          cell: (row) =>
            formatQuotaWithCurrency(row.quota, { locale, fullPrecision: true }),
        },
        {
          id: 'status',
          header: t('Status'),
          cell: (row) => (
            <Badge
              variant='outline'
              className='max-w-full [overflow-wrap:anywhere] whitespace-normal'
            >
              {statuses[row.status] ?? row.status}
            </Badge>
          ),
        },
        {
          id: 'destination',
          header: t('Destination'),
          cell: (row) =>
            row.destination === 'affiliate'
              ? t('Affiliate balance')
              : t('Wallet balance'),
        },
        {
          id: 'due',
          header: t('Scheduled release'),
          cell: (row) =>
            row.due_at > 0 ? date.format(row.due_at * 1000) : '—',
        },
        {
          id: 'paid',
          header: t('Paid at'),
          cell: (row) =>
            row.paid_at > 0 ? date.format(row.paid_at * 1000) : '—',
        },
        {
          id: 'wait',
          header: t('Waiting reason'),
          cell: (row) =>
            waitReasons[row.wait_reason] ?? (row.wait_reason || '—'),
        },
        {
          id: 'error',
          header: t('Details'),
          className: 'w-56',
          cell: (row) => (
            <div className='flex min-w-0 flex-col gap-1 [overflow-wrap:anywhere] whitespace-normal'>
              {row.pause_reason && <p>{row.pause_reason}</p>}
              {row.last_error && <p>{row.last_error}</p>}
              {!row.pause_reason && !row.last_error && '—'}
            </div>
          ),
        },
        ...(props.showUser && props.renderActions
          ? [
              {
                id: 'actions',
                header: t('Actions'),
                className: 'w-56',
                cell: (row: UserReward) => props.renderActions?.(row),
              },
            ]
          : []),
      ]}
      emptyContent={
        <EmptyState className='min-h-32' title={t('No rewards yet')} />
      }
    />
  )
}
