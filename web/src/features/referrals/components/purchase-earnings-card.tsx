import { useQuery } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { getCreditSelf } from '@/features/user-operations/api'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import { referralAccountQuery } from '../api'
import { ReferralTransferDialog } from './transfer-dialog'
import { ReferralWithdrawalDialog } from './withdrawal-dialog'

function usePurchaseEarnings() {
  const query = useQuery(referralAccountQuery)
  const credit = useQuery({
    queryKey: ['user-credit', 'self'],
    queryFn: ({ signal }) => getCreditSelf(signal),
    refetchOnWindowFocus: true,
  })
  return { query, credit }
}

export function PurchaseEarningsSummary(props: { invitedCount?: number }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { query, credit } = usePurchaseEarnings()
  const data = query.data
  return (
    <section aria-label={t('Referral earnings')} className='min-w-0 space-y-2'>
      <dl className='grid min-w-0 grid-cols-2 gap-x-4 gap-y-3 sm:grid-cols-3 xl:grid-cols-5'>
        <div className='min-w-0'>
          <dt className='text-muted-foreground text-xs [overflow-wrap:anywhere]'>
            {t('Invited user count')}
          </dt>
          <dd className='mt-1 text-sm font-semibold [overflow-wrap:anywhere]'>
            {props.invitedCount == null
              ? '—'
              : formatNumber(props.invitedCount, locale)}
          </dd>
        </div>
        {[
          [t('Available earnings'), data?.account.available_quota],
          [t('Pending settlement'), data?.pending_quota],
          [t('Frozen for withdrawal'), data?.account.frozen_quota],
          [t('Lifetime earnings'), data?.account.earned_quota],
        ].map(([label, value]) => {
          let amount = '—'
          if (value != null && !query.isError) {
            amount = formatQuotaWithCurrency(Number(value), {
              locale,
              fullPrecision: true,
            })
          }
          return (
            <div key={label} className='min-w-0'>
              <dt className='text-muted-foreground text-xs [overflow-wrap:anywhere]'>
                {label}
              </dt>
              <dd className='mt-1 text-sm font-semibold [overflow-wrap:anywhere]'>
                {query.isPending ? <Skeleton className='h-5 w-12' /> : amount}
              </dd>
            </div>
          )
        })}
      </dl>
      {credit.isError && (
        <ErrorState
          description={credit.error.message}
          onRetry={() => void credit.refetch()}
        />
      )}
      {query.isError && (
        <ErrorState
          description={query.error.message}
          onRetry={() => void query.refetch()}
        />
      )}
      {data && !query.isError && data.account.recovery_quota > 0 && (
        <p role='status' className='text-sm'>
          {t('Earnings recovery pending')}:{' '}
          {formatQuotaWithCurrency(data.account.recovery_quota, {
            locale,
            fullPrecision: true,
          })}
        </p>
      )}
    </section>
  )
}

export function PurchaseEarningsActions(props: { onTransferred?: () => void }) {
  const { t } = useTranslation()
  const withdrawalHintId = useId()
  const [dialog, setDialog] = useState<'transfer' | 'withdrawal' | null>(null)
  const { query, credit } = usePurchaseEarnings()
  const spendingBlocked =
    credit.data?.snapshot.earnings_paused !== false ||
    credit.isError ||
    credit.isFetching
  const data = query.data
  if (!data || query.isError) return null
  return (
    <>
      <Button
        disabled={
          spendingBlocked ||
          data.account.available_quota <= 0 ||
          query.isFetching
        }
        onClick={() => setDialog('transfer')}
      >
        {t('Transfer to wallet')}
      </Button>
      <Tooltip>
        <TooltipTrigger
          disabled={data.policy.enabled}
          aria-describedby={!data.policy.enabled ? withdrawalHintId : undefined}
          render={
            <span
              role='group'
              aria-label={t('Request withdrawal')}
              tabIndex={!data.policy.enabled ? 0 : undefined}
              className='focus-visible:ring-ring/50 inline-flex max-w-full min-w-0 rounded-lg outline-none focus-visible:ring-3'
            />
          }
        >
          <Button
            variant='outline'
            className='max-w-full'
            disabled={
              spendingBlocked ||
              !data.policy.enabled ||
              data.account.available_quota <= 0 ||
              query.isFetching
            }
            onClick={() => setDialog('withdrawal')}
          >
            {t('Request withdrawal')}
          </Button>
        </TooltipTrigger>
        <TooltipContent id={withdrawalHintId} role='tooltip'>
          {t('Withdrawals are currently disabled')}
        </TooltipContent>
      </Tooltip>
      {dialog === 'transfer' && (
        <ReferralTransferDialog
          available={data.account.available_quota}
          onClose={() => setDialog(null)}
          onTransferred={props.onTransferred}
        />
      )}
      {dialog === 'withdrawal' && (
        <ReferralWithdrawalDialog data={data} onClose={() => setDialog(null)} />
      )}
    </>
  )
}
