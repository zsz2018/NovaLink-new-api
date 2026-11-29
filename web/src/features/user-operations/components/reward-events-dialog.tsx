import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { toIntlLocale } from '@/i18n/languages'

import { getRewardEvents } from '../api'
import { useOperationsPagination } from '../hooks/use-operations-pagination'
import type { UserReward } from '../types'
import { OperationsTable } from './operations-table'

export function RewardEventsDialog(props: {
  reward: UserReward
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { page, pageSize, setPage } = useOperationsPagination(20)
  const query = useQuery({
    queryKey: [
      'user-operations',
      'reward-events',
      props.reward.id,
      page,
      pageSize,
    ],
    queryFn: ({ signal }) =>
      getRewardEvents(props.reward.id, page, pageSize, signal),
  })
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  const actions: Record<string, string> = {
    pause: t('Pause reward'),
    resume: t('Resume reward'),
    cancel: t('Cancel reward'),
    retry: t('Retry reward'),
  }
  const statuses: Record<string, string> = {
    pending: t('Pending'),
    paused: t('Paused'),
    paid: t('Paid'),
    cancelled: t('Cancelled'),
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Reward history')}
      description={t('Reward #{{id}} for user #{{user}}', {
        id: props.reward.id,
        user: props.reward.user_id,
      })}
      contentClassName='min-w-0 sm:max-w-[min(90rem,calc(100vw-2rem))]'
      titleClassName='pr-6 leading-snug [overflow-wrap:anywhere]'
      descriptionClassName='pr-6 [overflow-wrap:anywhere]'
      bodyClassName='min-w-0 [overflow-wrap:anywhere]'
    >
      <OperationsTable
        data={query.data}
        pending={query.isPending}
        error={query.error}
        retry={() => void query.refetch()}
        page={page}
        pageSize={pageSize}
        onPageChange={setPage}
        label={t('Reward history')}
        tableClassName='min-w-[56rem]'
        getRowKey={(row) => row.id}
        columns={[
          {
            id: 'time',
            header: t('Time'),
            cell: (row) => date.format(row.created_at * 1000),
          },
          {
            id: 'actor',
            header: t('Operator ID'),
            cell: (row) => row.actor_id,
          },
          {
            id: 'action',
            header: t('Action'),
            cell: (row) => actions[row.action] ?? row.action,
          },
          {
            id: 'before',
            header: t('Previous status'),
            cell: (row) => statuses[row.before_status] ?? row.before_status,
          },
          {
            id: 'after',
            header: t('Resulting status'),
            cell: (row) => statuses[row.after_status] ?? row.after_status,
          },
          {
            id: 'reason',
            header: t('Reason'),
            className: 'w-[35%]',
            cell: (row) => (
              <span className='block min-w-0 [overflow-wrap:anywhere] whitespace-normal'>
                {row.reason}
              </span>
            ),
          },
        ]}
      />
    </Dialog>
  )
}
