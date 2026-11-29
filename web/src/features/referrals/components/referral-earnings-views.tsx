import { useQuery } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { OperationsTable } from '@/features/user-operations/components/operations-table'
import { useOperationsPagination } from '@/features/user-operations/hooks/use-operations-pagination'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { getReferralRewards } from '../api'
import { remainingReferralPrincipal } from '../lib/withdrawal'
import type {
  CommissionBasis,
  ReferralMode,
  UserReferralReward,
} from '../types'
import { ReferralLotDialog } from './invitee-top-ups'
import { ReferralReversalDialog } from './reversal-dialog'

export function ReferralEarningsViews(props: {
  mode?: ReferralMode
  loading?: boolean
  error?: Error | null
  onRetry?: () => void
  admin?: boolean
  campaign?: ReactNode
}) {
  const { t } = useTranslation()
  const [selected, setSelected] = useState('current')
  const mode = props.loading || props.error ? undefined : props.mode
  const activeBasis =
    mode === 'purchase' || mode === 'consumption' ? mode : undefined
  const history = [
    { basis: 'purchase', title: t('Top-up commission history') },
    { basis: 'consumption', title: t('Consumption commission history') },
  ] satisfies { basis: CommissionBasis; title: string }[]
  const historyViews = history.filter(({ basis }) => basis !== activeBasis)
  let currentTitle = t('Current referral earnings')
  if (activeBasis === 'purchase') currentTitle = t('Top-up commission')
  if (activeBasis === 'consumption') currentTitle = t('Consumption commission')
  return (
    <Tabs
      value={selected === activeBasis ? 'current' : selected}
      onValueChange={(value) => setSelected(String(value))}
      className='min-w-0'
    >
      <div className='max-w-full overflow-x-auto overflow-y-hidden'>
        <TabsList aria-label={t('Commission records')}>
          <TabsTrigger value='current'>{currentTitle}</TabsTrigger>
          {historyViews.map(({ basis, title }) => (
            <TabsTrigger key={basis} value={basis}>
              {title}
            </TabsTrigger>
          ))}
          {props.campaign && (
            <TabsTrigger value='campaign'>{t('Reward records')}</TabsTrigger>
          )}
        </TabsList>
      </div>
      <TabsContent value='current' className='min-w-0'>
        {props.loading && <LoadingState />}
        {props.error && (
          <ErrorState
            description={props.error.message}
            onRetry={props.onRetry}
          />
        )}
        {!props.loading && !props.error && !activeBasis && mode !== 'off' && (
          <ErrorState
            title={t('Current referral benefits are unavailable')}
            onRetry={props.onRetry}
          />
        )}
        {mode === 'off' && (
          <EmptyState
            title={t('New referral earnings are currently disabled')}
          />
        )}
        {activeBasis && (
          <ReferralRewards
            key={activeBasis}
            basis={activeBasis}
            admin={props.admin}
          />
        )}
      </TabsContent>
      {historyViews.map(({ basis }) => (
        <TabsContent key={basis} value={basis} className='min-w-0'>
          <ReferralRewards basis={basis} admin={props.admin} />
        </TabsContent>
      ))}
      {props.campaign && (
        <TabsContent value='campaign' className='min-w-0'>
          {props.campaign}
        </TabsContent>
      )}
    </Tabs>
  )
}

function ReferralRewards(props: { admin?: boolean; basis: CommissionBasis }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const canWrite = useAuthStore((state) => state.auth.user?.role === 100)
  const browserSession = useAuthStore(
    (state) => state.auth.session?.current === true
  )
  const { page, pageSize, setPage } = useOperationsPagination(
    props.admin ? 20 : 10
  )
  const [reversal, setReversal] = useState<UserReferralReward | null>(null)
  const query = useQuery({
    queryKey: props.admin
      ? ['user-operations', 'referral', 'rewards', props.basis, page, pageSize]
      : ['user', 'referral', 'rewards', props.basis, page, pageSize],
    queryFn: ({ signal }) =>
      getReferralRewards(page, pageSize, props.basis, props.admin, signal),
  })
  const statuses = {
    pending: t('Pending settlement'),
    available: t('Available'),
    reversed: t('Reversed'),
  }
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  const quota = (value?: number) =>
    value == null
      ? '—'
      : formatQuotaWithCurrency(value, { locale, fullPrecision: true })
  const showConsumption = props.basis === 'consumption'
  return (
    <>
      <Button
        className='mb-3'
        variant='outline'
        size='sm'
        disabled={query.isFetching}
        onClick={() => void query.refetch()}
      >
        {t('Refresh')}
      </Button>
      <OperationsTable
        data={query.data}
        pending={query.isPending}
        error={query.error}
        retry={() => void query.refetch()}
        page={page}
        pageSize={pageSize}
        onPageChange={setPage}
        label={
          showConsumption
            ? t('Consumption commission records')
            : t('Top-up commission records')
        }
        getRowKey={(row) => row.id}
        tableClassName={showConsumption ? 'min-w-[82rem]' : 'min-w-[64rem]'}
        columns={[
          {
            id: 'id',
            header: t('ID'),
            cell: (row) => formatNumber(row.id, locale),
          },
          ...(props.admin
            ? [
                {
                  id: 'user',
                  header: t('User ID'),
                  cell: (row: UserReferralReward) =>
                    formatNumber(row.user_id, locale),
                },
              ]
            : []),
          {
            id: 'invitee',
            header: t('Invited user'),
            cell: (row) => formatNumber(row.related_user_id, locale),
          },
          ...(showConsumption
            ? [
                {
                  id: 'source',
                  header: t('Source'),
                  cell: (row: UserReferralReward) =>
                    row.cutover_id
                      ? t('Mode switch settlement')
                      : t('Consumption commission'),
                },
                {
                  id: 'consumption',
                  header: t('Eligible quota'),
                  cell: (row: UserReferralReward) =>
                    quota(row.eligible_consumption_quota),
                },
                {
                  id: 'lot',
                  header: t('Top-up lot ID'),
                  cell: (row: UserReferralReward) => {
                    const lotId = row.wallet_lot_id
                    if (
                      lotId == null ||
                      !Number.isSafeInteger(lotId) ||
                      lotId <= 0
                    ) {
                      return '—'
                    }
                    if (props.admin && (!canWrite || !browserSession)) {
                      return formatNumber(lotId, locale)
                    }
                    return (
                      <ReferralLotDialog lotId={lotId} admin={props.admin} />
                    )
                  },
                },
              ]
            : [
                {
                  id: 'purchase',
                  header: t('Credited purchase quota'),
                  cell: (row: UserReferralReward) => quota(row.purchase_quota),
                },
              ]),
          {
            id: 'reward',
            header: t('Earnings quota'),
            cell: (row) => quota(row.quota),
          },
          {
            id: 'percentage',
            header: t('Commission rate'),
            cell: (row) => `${formatNumber(row.percentage, locale)}%`,
          },
          {
            id: 'level',
            header: t('User level'),
            cell: (row) => row.level_id,
          },
          {
            id: 'policy',
            header: t('Policy version'),
            cell: (row) => formatNumber(row.policy_version, locale),
          },
          {
            id: 'status',
            header: t('Status'),
            cell: (row) => statuses[row.status] ?? row.status,
          },
          {
            id: 'due',
            header: t('Scheduled release'),
            cell: (row) =>
              row.due_at > 0 ? date.format(row.due_at * 1000) : '—',
          },
          {
            id: 'reversed',
            header: t('Reversed earnings'),
            cell: (row) => quota(row.reversed_quota),
          },
          showConsumption
            ? {
                id: 'reversed-consumption',
                header: t('Reversed consumption quota'),
                cell: (row) => quota(row.reversed_consumption_quota),
              }
            : {
                id: 'reversed-purchase',
                header: t('Reversed purchase quota'),
                cell: (row) => quota(row.reversed_purchase_quota),
              },
          ...(props.admin && canWrite
            ? [
                {
                  id: 'actions',
                  header: t('Actions'),
                  cell: (row: UserReferralReward) => (
                    <Button
                      size='sm'
                      variant='outline'
                      className='h-auto whitespace-normal'
                      disabled={remainingReferralPrincipal(row) <= 0}
                      onClick={() => setReversal(row)}
                    >
                      {row.basis === 'consumption'
                        ? t('Reverse consumption commission')
                        : t('Reverse top-up commission')}
                    </Button>
                  ),
                },
              ]
            : []),
        ]}
      />
      {reversal && (
        <ReferralReversalDialog
          key={reversal.id}
          reward={reversal}
          onClose={() => setReversal(null)}
        />
      )}
    </>
  )
}
