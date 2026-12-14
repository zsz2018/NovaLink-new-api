import { useMutation, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  getServerErrorMessage,
  getServerErrorSources,
  getServerErrorStatus,
  translateServerText,
} from '@/lib/server-error-message'

import { previewCreditConfig } from '../api'
import { useOperationsPagination } from '../hooks/use-operations-pagination'
import type { OperationsConfigPreview, UserCreditConfig } from '../types'
import { CommissionCutoverDetails } from './commission-cutover'
import { ConfigImpactPreview } from './config-impact-preview'
import { WithdrawalQuotePreview } from './withdrawal-policy-preview'

export function PolicyPreviewDialog(props: {
  reviewed: { config: UserCreditConfig; save: boolean }
  pending: boolean
  error: Error | null
  canWrite: boolean
  weightedContribution: boolean
  publishesWeightedContribution?: boolean
  onClose: () => void
  onSave: (cutoverToken?: string) => void
  onRepreview: () => void
  onRefreshConfig: () => Promise<void>
}) {
  const { t } = useTranslation()
  const mode = props.reviewed.config.referral.mode
  let modeLabel = t('Off')
  if (mode === 'purchase') modeLabel = t('Top-up commission')
  if (mode === 'consumption') modeLabel = t('Consumption commission')
  const { page, pageSize, setPage } = useOperationsPagination(10)
  const [previousPage, setPreviousPage] = useState<OperationsConfigPreview>()
  const preview = useQuery({
    queryKey: [
      'user-operations',
      'config-preview',
      props.reviewed.config,
      page,
      pageSize,
    ],
    queryFn: ({ signal }) =>
      previewCreditConfig(
        props.reviewed.config,
        { p: page, page_size: pageSize },
        signal
      ),
    gcTime: 0,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    meta: { errorToast: false },
  })
  const details = preview.data ?? previousPage
  const cutover = details?.commission_cutover
  const previewError =
    preview.error &&
    new Error(translateServerText(t, getServerErrorMessage(preview.error)), {
      cause: preview.error,
    })
  const conflictCodes = new Set(
    [props.error, preview.error]
      .filter((error) => getServerErrorStatus(error) === 409)
      .flatMap((error) =>
        getServerErrorSources(error).map((source) => source.code)
      )
  )
  const stale = conflictCodes.has('referral_cutover_preview_stale')
  const policyConflict = conflictCodes.has('user_credit_config_conflict')
  const refreshConfig = useMutation({
    mutationFn: props.onRefreshConfig,
    meta: { errorToast: false },
  })
  const busy = props.pending || refreshConfig.isPending
  let confirmLabel = t('Verify and save')
  if (cutover) confirmLabel = t('Confirm settlement and save policy')
  if (props.pending) confirmLabel = t('Saving...')
  const repreview = () => {
    if (policyConflict) {
      refreshConfig.mutate()
      return
    }
    props.onRepreview()
    void preview.refetch()
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) props.onClose()
      }}
      showCloseButton={!busy}
      contentClassName='min-w-0 sm:max-w-[min(72rem,calc(100%-2rem))]'
      titleClassName='min-w-0 pr-6 leading-snug [overflow-wrap:anywhere]'
      descriptionClassName='min-w-0 [overflow-wrap:anywhere]'
      bodyClassName='flex min-w-0 flex-col gap-4 [overflow-wrap:anywhere]'
      footerClassName='grid min-w-0 grid-cols-[repeat(auto-fit,minmax(min(100%,12rem),1fr))]'
      title={
        props.reviewed.save
          ? t('Save level and reward policy')
          : t('Policy impact preview')
      }
      description={t(
        'The complete policy will replace the current version — Existing user facts are preserved and benefits are evaluated against the new policy'
      )}
      footer={
        <>
          <Button
            variant='outline'
            className='h-auto min-h-8 w-full min-w-0 py-2 [overflow-wrap:anywhere] whitespace-normal'
            disabled={busy}
            onClick={props.onClose}
          >
            {t('Cancel')}
          </Button>
          {(policyConflict ||
            stale ||
            (cutover && cutover.blocking_hold_count > 0)) && (
            <Button
              variant='outline'
              className='h-auto min-h-8 w-full min-w-0 py-2 [overflow-wrap:anywhere] whitespace-normal'
              disabled={busy || preview.isFetching}
              onClick={repreview}
            >
              {policyConflict
                ? t('Refresh policy and preview again')
                : t('Preview again')}
            </Button>
          )}
          {props.reviewed.save && (
            <Button
              className='h-auto min-h-8 w-full min-w-0 py-2 [overflow-wrap:anywhere] whitespace-normal'
              disabled={
                !props.canWrite ||
                busy ||
                policyConflict ||
                !preview.data ||
                preview.isFetching ||
                preview.isError ||
                stale ||
                Boolean(
                  cutover && (cutover.blocking_hold_count > 0 || !cutover.token)
                )
              }
              onClick={() => props.onSave(cutover?.token)}
            >
              {confirmLabel}
            </Button>
          )}
        </>
      }
    >
      <p>
        {t('Policy version')}: {props.reviewed.config.version}
      </p>
      <p>
        {t('Referral earnings policy')}: {modeLabel}
      </p>
      {props.publishesWeightedContribution && (
        <p>
          {t(
            'Preview uses the weighted contribution rule. Saving the policy activates it.'
          )}
        </p>
      )}
      {!details && preview.isPending && <LoadingState />}
      {!cutover && previewError && (
        <ErrorState description={previewError.message} onRetry={repreview} />
      )}
      {cutover && (
        <CommissionCutoverDetails
          preview={cutover}
          page={page}
          pageSize={pageSize}
          onPageChange={(nextPage, nextSize) => {
            setPreviousPage(details)
            setPage(nextPage, nextSize)
          }}
          loadingPage={preview.isPending}
          error={previewError}
          retry={repreview}
        />
      )}
      {details && (!preview.isError || cutover) && (
        <ConfigImpactPreview preview={details} />
      )}
      <WithdrawalQuotePreview
        config={props.reviewed.config}
        weightedContribution={props.weightedContribution}
      />
      {props.pending && <p role='status'>{t('Saving...')}</p>}
      {refreshConfig.isPending && <LoadingState />}
      {refreshConfig.error && (
        <p role='alert' className='text-destructive'>
          {translateServerText(t, getServerErrorMessage(refreshConfig.error))}
        </p>
      )}
      {props.error && (
        <p
          role='alert'
          className='text-destructive min-w-0 [overflow-wrap:anywhere]'
        >
          {getServerErrorStatus(props.error) === 403
            ? t('Only root administrators can edit level and reward policies')
            : translateServerText(t, getServerErrorMessage(props.error))}
        </p>
      )}
    </Dialog>
  )
}
