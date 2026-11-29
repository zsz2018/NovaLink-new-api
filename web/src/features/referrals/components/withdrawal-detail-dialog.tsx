import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { useAuthStore } from '@/stores/auth-store'

import { getWithdrawalDetail } from '../api'
import { withdrawalActions } from '../lib/withdrawal'
import type { WithdrawalAction } from '../types'
import { WithdrawalActionDialog } from './withdrawal-action-dialog'
import { WithdrawalHistory } from './withdrawal-history'
import { WithdrawalSummary } from './withdrawal-summary'

export function WithdrawalDetailDialog(props: {
  id: number
  onClose: () => void
}) {
  const { t } = useTranslation()
  const actor = useAuthStore((state) => state.auth.user)
  const canRead = (actor?.role ?? 0) >= 100
  const [action, setAction] = useState<WithdrawalAction | null>(null)
  const query = useQuery({
    queryKey: ['user-operations', 'referral', 'withdrawal-detail', props.id],
    queryFn: ({ signal }) => getWithdrawalDetail(props.id, signal),
    enabled: canRead,
    staleTime: 0,
    gcTime: 0,
    meta: { errorToast: false },
  })
  const titles = {
    claim: t('Claim withdrawal'),
    pay: t('Record manual payment'),
    reject: t('Reject unpaid withdrawal'),
  }
  return (
    <>
      <Dialog
        open
        title={t('Withdrawal details')}
        onOpenChange={(open) => {
          if (!open && !action) props.onClose()
        }}
        bodyClassName='space-y-4 min-w-0 [overflow-wrap:anywhere]'
        footer={
          <>
            <Button
              variant='outline'
              onClick={props.onClose}
              disabled={action !== null}
            >
              {t('Close')}
            </Button>
            {canRead &&
              query.data &&
              !query.isError &&
              withdrawalActions(query.data, actor).map((kind) => (
                <Button
                  key={kind}
                  disabled={query.isFetching || action !== null}
                  onClick={() => setAction(kind)}
                >
                  {titles[kind]}
                </Button>
              ))}
          </>
        }
      >
        {!canRead && (
          <p role='alert'>
            {t(
              'Only root administrators can view full payee details and process withdrawals'
            )}
          </p>
        )}
        {canRead && query.isPending && <LoadingState />}
        {query.isError && (
          <ErrorState
            description={query.error.message}
            onRetry={() => void query.refetch()}
          />
        )}
        {canRead && query.data && !query.isError && (
          <>
            <WithdrawalSummary data={query.data} />
            <p>
              {t('Assigned administrator')}: {query.data.assigned_to || '—'}
            </p>
            {query.data.payment_reference && (
              <p>
                {t('Payment reference')}: {query.data.payment_reference}
              </p>
            )}
            {query.data.reason && (
              <p>
                {t('Reason')}: {query.data.reason}
              </p>
            )}
            <WithdrawalHistory id={props.id} />
          </>
        )}
      </Dialog>
      {canRead && action && query.data && (
        <WithdrawalActionDialog
          withdrawal={query.data}
          action={action}
          onClose={() => setAction(null)}
          onSaved={props.onClose}
        />
      )}
    </>
  )
}
