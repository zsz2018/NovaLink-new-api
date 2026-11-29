import { zodResolver } from '@hookform/resolvers/zod'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { getServerErrorStatus } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { useReferralChange } from '../hooks/use-referral-change'
import {
  referralReversalSchema,
  remainingReferralPrincipal,
} from '../lib/withdrawal'
import type {
  ReferralChange,
  UserReferralReward,
  VerifiedReferralPurchase,
} from '../types'

export function ReferralReversalDialog(
  props: (
    | { reward: UserReferralReward; purchase?: never }
    | { purchase: VerifiedReferralPurchase; reward?: never }
  ) & { onClose: () => void }
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const canWrite = useAuthStore((state) => (state.auth.user?.role ?? 0) >= 100)
  const target = props.purchase ?? props.reward
  const usesConsumption = props.reward?.basis === 'consumption'
  let remainingLabel = t('Remaining purchase quota')
  let quotaLabel = t('Reversed purchase quota (raw units)')
  let title = t('Reverse top-up commission')
  let description = t(
    'Enter the refunded top-up principal quota — The server reverses the corresponding top-up commission and updates invitation purchase contributions'
  )
  let limitError = 'Reversal cannot exceed the remaining purchase quota'
  if (usesConsumption) {
    remainingLabel = t('Remaining consumption quota')
    quotaLabel = t('Reversed consumption quota (raw units)')
    title = t('Reverse consumption commission')
    description = t(
      'Enter the refunded eligible consumption quota — This reverses the corresponding commission and leaves invitation purchase contributions unchanged'
    )
    limitError = 'Reversal cannot exceed the remaining consumption quota'
  } else if (props.purchase) {
    quotaLabel = t('Refunded purchase quota (raw units)')
    title = t('Record verified top-up refund')
    description = t(
      'Enter the verified refund quota for this top-up — This corrects eligible purchase contributions and any affected consumption commission'
    )
  }
  const remaining =
    props.purchase?.remaining_quota ??
    (props.reward ? remainingReferralPrincipal(props.reward) : 0)
  const schema = referralReversalSchema.refine(
    (values) => values.quota <= remaining,
    {
      path: ['quota'],
      message: limitError,
    }
  )
  const form = useForm<z.infer<typeof schema>>({
    resolver: zodResolver(schema),
    defaultValues: { quota: remaining, reason: '' },
  })
  const [requestId] = useState(() => crypto.randomUUID())
  const [reviewed, setReviewed] = useState<Extract<
    ReferralChange,
    { kind: 'reversal' | 'purchase_refund' }
  > | null>(null)
  const change = useReferralChange(props.onClose)
  const stale =
    change.mutation.isError &&
    getServerErrorStatus(change.mutation.error) === 409
  const blocked =
    !canWrite ||
    remaining <= 0 ||
    change.mutation.isPending ||
    reviewed !== null ||
    stale
  return (
    <>
      <Dialog
        open
        title={title}
        description={description}
        onOpenChange={(open) => {
          if (!open && !change.mutation.isPending) props.onClose()
        }}
        showCloseButton={!change.mutation.isPending}
        footer={
          <>
            <Button
              variant='outline'
              onClick={props.onClose}
              disabled={change.mutation.isPending}
            >
              {t('Close')}
            </Button>
            <Button type='submit' form='referral-reversal' disabled={blocked}>
              {t('Review reversal')}
            </Button>
          </>
        }
      >
        <p className='mb-4 text-sm'>
          {remainingLabel}:{' '}
          {formatQuotaWithCurrency(remaining, { locale, fullPrecision: true })}
        </p>
        <Form {...form}>
          <form
            id='referral-reversal'
            onSubmit={form.handleSubmit((values) => {
              if (!blocked) {
                const request = {
                  id: target.id,
                  request_id: requestId,
                  ...values,
                }
                setReviewed(
                  props.reward
                    ? {
                        ...request,
                        kind: 'reversal',
                        version: props.reward.version,
                      }
                    : { ...request, kind: 'purchase_refund' }
                )
              }
            })}
          >
            <fieldset disabled={blocked} className='space-y-4'>
              <FormField
                control={form.control}
                name='quota'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{quotaLabel}</FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        type='number'
                        min='1'
                        max={remaining}
                        step='1'
                        value={Number.isNaN(field.value) ? '' : field.value}
                        onChange={(event) =>
                          field.onChange(event.target.valueAsNumber)
                        }
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name='reason'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Reason')}</FormLabel>
                    <FormControl>
                      <Textarea {...field} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </fieldset>
          </form>
        </Form>
      </Dialog>
      <ConfirmDialog
        open={reviewed !== null}
        onOpenChange={(open) => {
          if (!open && !change.mutation.isPending) setReviewed(null)
        }}
        title={title}
        desc={
          <div className='space-y-3 [overflow-wrap:anywhere]'>
            <p>
              {props.purchase
                ? t('Top-up #{{id}} for user #{{user}}', {
                    id: target.id,
                    user: target.user_id,
                  })
                : t('Reward #{{id}} for user #{{user}}', {
                    id: target.id,
                    user: target.user_id,
                  })}
            </p>
            {reviewed && (
              <>
                <p>
                  {quotaLabel}: {formatNumber(reviewed.quota, locale)}
                </p>
                <p>{reviewed.reason}</p>
              </>
            )}
            {change.mutation.isError && (
              <p role='alert' className='text-destructive'>
                {t(change.mutation.error.message)}
              </p>
            )}
            {stale && (
              <p role='status'>
                {t(
                  'The policy or request changed — Refresh the records before reviewing this action again'
                )}
              </p>
            )}
          </div>
        }
        destructive
        disabled={!canWrite || stale}
        isLoading={change.mutation.isPending}
        confirmText={t('Verify and apply')}
        handleConfirm={() => {
          if (reviewed && canWrite && !stale) change.submit(reviewed)
        }}
      />
      <SecureVerificationDialog {...change.verification.dialogProps} />
    </>
  )
}
