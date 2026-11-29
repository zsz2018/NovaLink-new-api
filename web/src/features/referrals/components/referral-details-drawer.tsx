import { useQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  sideDrawerContentClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { getCreditSelf } from '@/features/user-operations/api'
import { OperationsTable } from '@/features/user-operations/components/operations-table'
import {
  WalletCreditDetails,
  WalletCreditRecords,
} from '@/features/user-operations/components/wallet-credit-details'
import { useOperationsPagination } from '@/features/user-operations/hooks/use-operations-pagination'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatQuotaWithCurrency,
  isCurrencyDisplayEnabled,
} from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import { getReferralInvitees } from '../api'
import type {
  ReferralMode,
  ReferralDetailsSection,
  ReferralInvitee,
} from '../types'
import { InviteeTopUps } from './invitee-top-ups'
import { LevelHistory } from './level-history'
import { ReferralEarningsViews } from './referral-earnings-views'
import { Withdrawals } from './referral-records'

export function ReferralDetailsDrawer(props: {
  section: ReferralDetailsSection
  commissionBasis?: ReferralMode
  referralLoading?: boolean
  referralError?: Error | null
  onRetryReferral?: () => void
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const titles = {
    commissions: t('Commission records'),
    invitees: t('Invited user list'),
    purchases: t('Invitee top-ups'),
    withdrawals: t('Withdrawal records'),
    benefits: t('Level details'),
  }
  const title = titles[props.section]
  const isWithdrawals = props.section === 'withdrawals'
  const usesConsumption = props.commissionBasis === 'consumption'
  const lists = {
    commissions: null,
    invitees: InvitedUsers,
    purchases: usesConsumption ? InviteeTopUps : null,
    withdrawals: Withdrawals,
    benefits: null,
  }
  const RefreshableList = lists[props.section]
  return (
    <Sheet open={props.open} onOpenChange={props.onOpenChange}>
      <SheetContent
        side='right'
        aria-describedby={undefined}
        className={sideDrawerContentClassName(
          isWithdrawals
            ? 'min-w-0 sm:max-w-[min(96vw,110rem)]'
            : 'min-w-0 sm:max-w-[min(92vw,90rem)]'
        )}
      >
        {props.open && RefreshableList ? (
          <RefreshableList
            commissionBasis={props.commissionBasis}
            renderLayout={(refresh, table) => (
              <>
                <SheetHeader
                  className={sideDrawerHeaderClassName(
                    'shrink-0 flex-row items-center gap-3 pr-14 sm:pr-14'
                  )}
                >
                  <SheetTitle>{title}</SheetTitle>
                  {refresh}
                </SheetHeader>
                <div className={sideDrawerFormClassName('min-w-0')}>
                  {table}
                </div>
              </>
            )}
          />
        ) : (
          <>
            <SheetHeader
              className={sideDrawerHeaderClassName('shrink-0 pr-12')}
            >
              <SheetTitle>{title}</SheetTitle>
            </SheetHeader>
            <div className={sideDrawerFormClassName('min-w-0')}>
              {props.open && (
                <>
                  {props.section === 'commissions' && (
                    <ReferralEarningsViews
                      mode={props.commissionBasis}
                      loading={props.referralLoading}
                      error={props.referralError}
                      onRetry={props.onRetryReferral}
                      campaign={<WalletCreditRecords />}
                    />
                  )}
                  {props.section === 'purchases' && (
                    <EmptyState
                      title={t(
                        'Invitee top-up records are currently unavailable'
                      )}
                    />
                  )}
                  {props.section === 'benefits' && (
                    <LevelDetails commissionBasis={props.commissionBasis} />
                  )}
                </>
              )}
            </div>
          </>
        )}
      </SheetContent>
    </Sheet>
  )
}

function LevelDetails(props: { commissionBasis?: ReferralMode }) {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: ['user-credit', 'self'],
    queryFn: ({ signal }) => getCreditSelf(signal),
    refetchOnWindowFocus: true,
  })
  if (query.isPending) return <LoadingState />
  if (query.isError) {
    return (
      <ErrorState
        description={query.error.message}
        onRetry={() => void query.refetch()}
      />
    )
  }
  const annual = query.data.snapshot.annual_level
  const referralActive =
    props.commissionBasis === 'purchase' ||
    props.commissionBasis === 'consumption'
  const requirements = (
    <WalletCreditDetails data={query.data} referralActive={referralActive} />
  )
  if (!annual) return requirements
  return (
    <Tabs defaultValue='requirements' className='min-w-0'>
      <div className='max-w-full overflow-x-auto overflow-y-hidden'>
        <TabsList aria-label={t('Level details')}>
          <TabsTrigger value='requirements'>
            {t('Upgrade requirements')}
          </TabsTrigger>
          <TabsTrigger value='history'>{t('Level change history')}</TabsTrigger>
        </TabsList>
      </div>
      <TabsContent value='requirements' className='min-w-0'>
        {requirements}
      </TabsContent>
      <TabsContent value='history' className='min-w-0'>
        <LevelHistory historySince={annual.history_since} />
      </TabsContent>
    </Tabs>
  )
}

function InvitedUsers(props: {
  commissionBasis?: ReferralMode
  renderLayout: (refresh: ReactNode, table: ReactNode) => ReactNode
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { page, pageSize, setPage } = useOperationsPagination(10)
  const query = useQuery({
    queryKey: ['user', 'referral', 'invitees', page, pageSize],
    queryFn: ({ signal }) => getReferralInvitees(page, pageSize, signal),
  })
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  const usesConsumption = props.commissionBasis === 'consumption'
  const showCurrency = isCurrencyDisplayEnabled()
  const quota = (value: number) =>
    showCurrency
      ? formatQuotaWithCurrency(value, { locale, fullPrecision: true })
      : formatNumber(value, locale)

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
      label={t('Invited user list')}
      getRowKey={(row) => row.user_id}
      tableClassName='min-w-[48rem] table-auto [&_td]:align-middle'
      bodyClassName='[&>tr]:h-10'
      columns={[
        {
          id: 'user',
          header: t('User ID'),
          cell: (row) => formatNumber(row.user_id, locale),
        },
        {
          id: 'username',
          header: t('Username'),
          cell: (row) => row.username || '—',
        },
        {
          id: 'invited',
          header: t('Invited at'),
          cell: (row) =>
            row.invited_at > 0 ? date.format(row.invited_at * 1000) : '—',
        },
        {
          id: 'purchase',
          header: t('Eligible purchase quota'),
          className: 'text-right',
          cellClassName: 'text-right tabular-nums',
          cell: (row) => quota(row.eligible_purchase_quota),
        },
        ...(usesConsumption
          ? [
              {
                id: 'consumption',
                header: t('Eligible consumption quota'),
                className: 'text-right',
                cellClassName: 'text-right tabular-nums',
                cell: (row: ReferralInvitee) =>
                  row.eligible_consumption_quota == null
                    ? '—'
                    : quota(row.eligible_consumption_quota),
              },
            ]
          : []),
        {
          id: 'pending',
          header: t('Pending settlement'),
          className: 'text-right',
          cellClassName: 'text-right tabular-nums',
          cell: (row) => quota(row.pending_cashback_quota),
        },
        {
          id: 'settled',
          header: t('Settled earnings'),
          className: 'text-right',
          cellClassName: 'text-right tabular-nums',
          cell: (row) => quota(row.settled_cashback_quota),
        },
      ]}
    />
  )
}
