import { zodResolver } from '@hookform/resolvers/zod'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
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
import { getServerErrorStatus } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { useReferralChange } from '../hooks/use-referral-change'
import { withdrawalActionSchema, withdrawalActions } from '../lib/withdrawal'
import type { ReferralChange, UserWithdrawal, WithdrawalAction } from '../types'
import { WithdrawalSummary } from './withdrawal-summary'

type ActionValues = z.infer<typeof withdrawalActionSchema>
export function WithdrawalActionDialog(props: {
  withdrawal: UserWithdrawal
  action: WithdrawalAction | 'cancel'
  onClose: () => void
  onSaved?: () => void
}) {
  const { t } = useTranslation()
  const actor = useAuthStore((state) => state.auth.user)
  const allowed =
    props.action === 'cancel'
      ? actor?.id === props.withdrawal.user_id &&
        props.withdrawal.status === 'pending'
      : withdrawalActions(props.withdrawal, actor).includes(props.action)
  const schema = withdrawalActionSchema.superRefine((values, context) => {
    if (props.action === 'pay' && !values.payment_reference) {
      context.addIssue({
        code: 'custom',
        path: ['payment_reference'],
        message: 'Payment reference is required',
      })
    }
    if (props.action === 'reject' && !values.confirmed_unpaid) {
      context.addIssue({
        code: 'custom',
        path: ['confirmed_unpaid'],
        message: 'Confirm that no payment has been made',
      })
    }
  })
  const form = useForm<ActionValues>({
    resolver: zodResolver(schema),
    defaultValues: {
      reason: '',
      payment_reference: '',
      confirmed_unpaid: false,
    },
  })
  const [reviewed, setReviewed] = useState<ReferralChange | null>(null)
  const change = useReferralChange(() => {
    props.onSaved?.()
    props.onClose()
  })
  const stale =
    change.mutation.isError &&
    getServerErrorStatus(change.mutation.error) === 409
  const blocked =
    !allowed || change.mutation.isPending || reviewed !== null || stale
  const titles = {
    claim: t('Claim withdrawal'),
    pay: t('Record manual payment'),
    reject: t('Reject unpaid withdrawal'),
    cancel: t('Cancel withdrawal'),
  }
  return (
    <>
      <Dialog
        open
        title={titles[props.action]}
        description={t('Withdrawal #{{id}} for user #{{user}}', {
          id: props.withdrawal.id,
          user: props.withdrawal.user_id,
        })}
        onOpenChange={(open) => {
          if (!open && !change.mutation.isPending) props.onClose()
        }}
        showCloseButton={!change.mutation.isPending}
        bodyClassName='space-y-4 min-w-0 [overflow-wrap:anywhere]'
        footer={
          <>
            <Button
              variant='outline'
              onClick={props.onClose}
              disabled={change.mutation.isPending}
            >
              {t('Close')}
            </Button>
            <Button form='withdrawal-action' type='submit' disabled={blocked}>
              {t('Review withdrawal action')}
            </Button>
          </>
        }
      >
        <WithdrawalSummary data={props.withdrawal} />
        {props.action === 'claim' && (
          <p className='text-muted-foreground text-sm'>
            {t(
              'Claim this request before making a manual payment — Only the assigned administrator can record payment or reject it as unpaid'
            )}
          </p>
        )}
        {props.action === 'pay' && (
          <p className='text-muted-foreground text-sm'>
            {t(
              'Record a payment only after paying the saved payee and exact CNY amount outside this site'
            )}
          </p>
        )}
        {!allowed && (
          <p role='alert'>
            {t(
              'This withdrawal action is not available for the current user or status'
            )}
          </p>
        )}
        <Form {...form}>
          <form
            id='withdrawal-action'
            className='space-y-4'
            onSubmit={form.handleSubmit((values) => {
              if (blocked) return
              const common = {
                version: props.withdrawal.version,
                reason: values.reason,
              }
              if (props.action === 'cancel') {
                setReviewed({
                  kind: 'cancel',
                  id: props.withdrawal.id,
                  change: {
                    ...common,
                    action: 'cancel',
                    payment_reference: '',
                  },
                })
              } else {
                setReviewed({
                  kind: 'withdrawal',
                  id: props.withdrawal.id,
                  change: {
                    ...common,
                    action: props.action,
                    payment_reference:
                      props.action === 'pay' ? values.payment_reference : '',
                  },
                })
              }
            })}
          >
            <fieldset disabled={blocked} className='space-y-4'>
              {props.action === 'pay' && (
                <FormField
                  control={form.control}
                  name='payment_reference'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Payment reference')}</FormLabel>
                      <FormControl>
                        <Input {...field} maxLength={128} autoComplete='off' />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}
              <FormField
                control={form.control}
                name='reason'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Reason')}</FormLabel>
                    <FormControl>
                      <Textarea
                        {...field}
                        className='min-w-0 [overflow-wrap:anywhere]'
                      />
                    </FormControl>
                    <p className='text-muted-foreground text-xs'>
                      {t('Required, up to 200 UTF-8 bytes')}
                    </p>
                    <FormMessage />
                  </FormItem>
                )}
              />
              {props.action === 'reject' && (
                <FormField
                  control={form.control}
                  name='confirmed_unpaid'
                  render={({ field }) => (
                    <FormItem className='flex flex-wrap items-center gap-2'>
                      <FormControl>
                        <Checkbox
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                      <FormLabel>
                        {t('I confirm no payment has been made')}
                      </FormLabel>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}
            </fieldset>
          </form>
        </Form>
      </Dialog>
      <ConfirmDialog
        open={reviewed !== null}
        onOpenChange={(open) => {
          if (!open && !change.mutation.isPending) setReviewed(null)
        }}
        title={titles[props.action]}
        desc={
          <div className='space-y-3 [overflow-wrap:anywhere]'>
            <WithdrawalSummary data={props.withdrawal} />
            {reviewed && 'change' in reviewed && (
              <>
                <p>{reviewed.change.reason}</p>
                {reviewed.change.payment_reference && (
                  <p>
                    {t('Payment reference')}:{' '}
                    {reviewed.change.payment_reference}
                  </p>
                )}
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
        disabled={!allowed || stale}
        destructive={props.action === 'reject' || props.action === 'cancel'}
        isLoading={change.mutation.isPending}
        confirmText={t('Verify and apply')}
        handleConfirm={() => {
          if (reviewed && allowed && !stale) change.submit(reviewed)
        }}
      />
      <SecureVerificationDialog {...change.verification.dialogProps} />
    </>
  )
}
