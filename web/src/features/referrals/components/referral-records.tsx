import { useQuery } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { getCreditConfig } from '@/features/user-operations/api'
import { OperationsTable } from '@/features/user-operations/components/operations-table'
import { useOperationsPagination } from '@/features/user-operations/hooks/use-operations-pagination'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { getVerifiedReferralPurchases, getWithdrawals } from '../api'
import type { UserWithdrawal, VerifiedReferralPurchase } from '../types'
import { ReferralEarningsViews } from './referral-earnings-views'
import { ReferralReversalDialog } from './reversal-dialog'
import { WithdrawalActionDialog } from './withdrawal-action-dialog'
import { WithdrawalDetailDialog } from './withdrawal-detail-dialog'

export function ReferralRecords(props: { admin?: boolean }) {
  const { t } = useTranslation()
  const canQueryPurchases = useAuthStore(
    (state) =>
      state.auth.user?.role === 100 && state.auth.session?.current === true
  )
  const config = useQuery({
    queryKey: ['user-operations', 'config'],
    queryFn: ({ signal }) => getCreditConfig(signal),
    enabled: Boolean(props.admin),
  })
  const commissionBasis = props.admin
    ? config.data?.commission_basis
    : undefined
  const showPurchases = props.admin && canQueryPurchases
  return (
    <Tabs defaultValue='rewards' className='min-w-0'>
      <div className='max-w-full overflow-x-auto'>
        <TabsList aria-label={t('Referral earnings and withdrawals')}>
          <TabsTrigger value='rewards'>{t('Referral earnings')}</TabsTrigger>
          {showPurchases && (
            <TabsTrigger value='purchases'>{t('Verified top-ups')}</TabsTrigger>
          )}
          <TabsTrigger value='withdrawals'>
            {t('Withdrawal applications')}
          </TabsTrigger>
        </TabsList>
      </div>
      <TabsContent value='rewards' className='min-w-0'>
        <ReferralEarningsViews
          admin={props.admin}
          mode={commissionBasis}
          loading={config.isPending}
          error={config.error}
          onRetry={() => void config.refetch()}
        />
      </TabsContent>
      {showPurchases && (
        <TabsContent value='purchases' className='min-w-0'>
          <VerifiedPurchases />
        </TabsContent>
      )}
      <TabsContent value='withdrawals' className='min-w-0'>
        <Withdrawals admin={props.admin} />
      </TabsContent>
    </Tabs>
  )
}

function VerifiedPurchases() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { page, pageSize, setPage } = useOperationsPagination(20)
  const [purchase, setPurchase] = useState<VerifiedReferralPurchase | null>(
    null
  )
  const query = useQuery({
    queryKey: ['user-operations', 'referral', 'purchases', page, pageSize],
    queryFn: ({ signal }) =>
      getVerifiedReferralPurchases(page, pageSize, signal),
  })
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  const quota = (value: number) =>
    formatQuotaWithCurrency(value, { locale, fullPrecision: true })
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
        label={t('Verified top-ups')}
        getRowKey={(row) => row.id}
        columns={[
          {
            id: 'id',
            header: t('Top-up ID'),
            cell: (row) => formatNumber(row.id, locale),
          },
          {
            id: 'user',
            header: t('User ID'),
            cell: (row) => formatNumber(row.user_id, locale),
          },
          {
            id: 'credited',
            header: t('Credited purchase quota'),
            cell: (row) => quota(row.credited_quota),
          },
          {
            id: 'remaining',
            header: t('Remaining purchase quota'),
            cell: (row) => quota(row.remaining_quota),
          },
          {
            id: 'verified',
            header: t('Verified at'),
            cell: (row) =>
              row.verified_at > 0 ? date.format(row.verified_at * 1000) : '—',
          },
          {
            id: 'actions',
            header: t('Actions'),
            cell: (row) => (
              <Button
                size='sm'
                variant='outline'
                className='h-auto whitespace-normal'
                disabled={row.remaining_quota <= 0 || query.isFetching}
                onClick={() => setPurchase(row)}
              >
                {t('Record verified top-up refund')}
              </Button>
            ),
          },
        ]}
      />
      {purchase && (
        <ReferralReversalDialog
          key={purchase.id}
          purchase={purchase}
          onClose={() => setPurchase(null)}
        />
      )}
    </>
  )
}

export function Withdrawals(props: {
  admin?: boolean
  renderLayout?: (refresh: ReactNode, table: ReactNode) => ReactNode
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const actor = useAuthStore((state) => state.auth.user)
  const { page, pageSize, setPage } = useOperationsPagination(
    props.admin ? 20 : 10
  )
  const [detail, setDetail] = useState<number | null>(null)
  const [cancel, setCancel] = useState<UserWithdrawal | null>(null)
  const query = useQuery({
    queryKey: props.admin
      ? ['user-operations', 'referral', 'withdrawals', page, pageSize]
      : ['user', 'referral', 'withdrawals', page, pageSize],
    queryFn: ({ signal }) =>
      getWithdrawals(page, pageSize, props.admin, signal),
  })
  const statuses = {
    pending: t('Pending'),
    paying: t('Payment in progress'),
    paid: t('Paid'),
    cancelled: t('Cancelled'),
    rejected: t('Rejected'),
  }
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  const refresh = (
    <Button
      variant='outline'
      size='sm'
      disabled={query.isFetching}
      onClick={() => void query.refetch()}
    >
      {t('Refresh')}
    </Button>
  )
  const table = (
    <OperationsTable
      data={query.data}
      pending={query.isPending}
      error={query.error}
      retry={() => void query.refetch()}
      page={page}
      pageSize={pageSize}
      onPageChange={setPage}
      label={t('Withdrawal applications')}
      getRowKey={(row) => row.id}
      tableClassName={
        props.renderLayout ? 'min-w-[64rem] table-auto' : 'min-w-[64rem]'
      }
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
                cell: (row: UserWithdrawal) =>
                  formatNumber(row.user_id, locale),
              },
            ]
          : []),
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
          id: 'cny',
          header: t('Withdrawal amount'),
          cell: (row) => `${row.amount_cny} CNY`,
        },
        {
          id: 'rate',
          header: props.renderLayout ? (
            <span className='whitespace-nowrap'>
              {t('USD/CNY exchange rate')}
            </span>
          ) : (
            t('USD/CNY exchange rate')
          ),
          cell: (row) => row.exchange_rate,
        },
        {
          id: 'payee',
          header: t('Payee account'),
          cell: (row) => (
            <div className='space-y-1'>
              <p>{row.method === 'alipay' ? t('Alipay') : t('WeChat Pay')}</p>
              <p>{row.payee_name}</p>
              <p>{row.payee_account}</p>
            </div>
          ),
        },
        {
          id: 'status',
          header: t('Status'),
          cell: (row) => statuses[row.status] ?? row.status,
        },
        {
          id: 'actor',
          header: t('Assigned administrator'),
          cell: (row) =>
            row.assigned_to > 0 ? formatNumber(row.assigned_to, locale) : '—',
        },
        {
          id: 'created',
          header: t('Created at'),
          cell: (row) => date.format(row.created_at * 1000),
        },
        {
          id: 'paid',
          header: t('Paid at'),
          cell: (row) =>
            row.paid_at > 0 ? date.format(row.paid_at * 1000) : '—',
        },
        {
          id: 'reference',
          header: t('Payment reference'),
          cell: (row) => row.payment_reference || '—',
        },
        {
          id: 'reason',
          header: t('Reason'),
          cell: (row) => row.reason || '—',
        },
        {
          id: 'actions',
          header: t('Actions'),
          cell: (row) => (
            <>
              {props.admin && (actor?.role ?? 0) >= 100 && (
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => setDetail(row.id)}
                >
                  {t('Details')}
                </Button>
              )}
              {!props.admin &&
                actor?.id === row.user_id &&
                row.status === 'pending' && (
                  <Button
                    variant='outline'
                    size='sm'
                    className='h-auto whitespace-normal'
                    onClick={() => setCancel(row)}
                  >
                    {t('Cancel withdrawal')}
                  </Button>
                )}
            </>
          ),
        },
      ]}
    />
  )
  return (
    <>
      {props.renderLayout ? (
        props.renderLayout(refresh, table)
      ) : (
        <>
          <p className='text-muted-foreground mb-3 text-sm'>
            {props.admin
              ? t(
                  'Lists show masked payee details — Only root administrators can load full details and process manual withdrawals'
                )
              : t(
                  'You can cancel a pending application before an administrator claims it'
                )}
          </p>
          <div className='mb-3'>{refresh}</div>
          {table}
        </>
      )}
      {detail !== null && (
        <WithdrawalDetailDialog
          key={detail}
          id={detail}
          onClose={() => setDetail(null)}
        />
      )}
      {cancel && (
        <WithdrawalActionDialog
          key={cancel.id}
          withdrawal={cancel}
          action='cancel'
          onClose={() => setCancel(null)}
        />
      )}
    </>
  )
}
