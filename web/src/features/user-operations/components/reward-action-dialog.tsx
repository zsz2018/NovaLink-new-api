import { zodResolver } from '@hookform/resolvers/zod'
import { useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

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
import { Textarea } from '@/components/ui/textarea'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { getServerErrorStatus } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { useVerifiedChange } from '../hooks/use-verified-change'
import { rewardActionSchema, rewardActions } from '../lib/reward'
import type {
  UserReward,
  UserRewardAction,
  UserRewardActionChange,
} from '../types'

export function RewardActionDialog(props: {
  reward: UserReward
  action: UserRewardAction
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const canWrite = useAuthStore((state) => (state.auth.user?.role ?? 0) >= 100)
  const [reviewed, setReviewed] = useState<UserRewardActionChange | null>(null)
  const reviewButton = useRef<HTMLButtonElement>(null)
  const form = useForm<UserRewardActionChange>({
    resolver: zodResolver(rewardActionSchema),
    defaultValues: {
      action: props.action,
      version: props.reward.version,
      reason: '',
    },
  })
  const { mutation, verification } = useVerifiedChange(props.onClose)
  const stale = mutation.isError && getServerErrorStatus(mutation.error) === 409
  const allowed = canWrite && rewardActions(props.reward).includes(props.action)
  const blocked = !allowed || mutation.isPending || reviewed !== null || stale
  const labels: Record<UserRewardAction, string> = {
    pause: t('Pause reward'),
    resume: t('Resume reward'),
    cancel: t('Cancel reward'),
    retry: t('Retry reward'),
  }
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open && !mutation.isPending) props.onClose()
        }}
        showCloseButton={!mutation.isPending}
        title={labels[props.action]}
        contentClassName='min-w-0'
        titleClassName='pr-6 leading-snug [overflow-wrap:anywhere]'
        descriptionClassName='pr-6 [overflow-wrap:anywhere]'
        bodyClassName='min-w-0 [overflow-wrap:anywhere]'
        footerClassName='flex-wrap [&>button]:h-auto [&>button]:min-h-8 [&>button]:max-w-full [&>button]:py-2 [&>button]:[overflow-wrap:anywhere] [&>button]:whitespace-normal'
        description={t('Reward #{{id}} for user #{{user}}', {
          id: props.reward.id,
          user: props.reward.user_id,
        })}
        footer={
          <>
            <Button
              variant='outline'
              disabled={mutation.isPending}
              onClick={props.onClose}
            >
              {t('Close')}
            </Button>
            <Button
              ref={reviewButton}
              type='submit'
              form='reward-action'
              disabled={blocked}
            >
              {mutation.isPending ? t('Saving...') : t('Review reward action')}
            </Button>
          </>
        }
      >
        <div className='mb-4 space-y-2'>
          <p>
            {t('Reward amount')}:{' '}
            {formatQuotaWithCurrency(props.reward.quota, {
              locale,
              fullPrecision: true,
            })}
          </p>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Resuming or retrying does not bypass scheduled release times, account status, earnings holds or wallet limits'
            )}
          </p>
          {props.action === 'cancel' && (
            <p className='text-destructive text-sm'>
              {t('Cancelled rewards cannot be resumed')}
            </p>
          )}
          {!allowed && (
            <p role='alert'>
              {t(
                'Only root administrators can perform available reward actions'
              )}
            </p>
          )}
        </div>
        <Form {...form}>
          <form
            id='reward-action'
            className='space-y-4'
            onSubmit={form.handleSubmit((values) => {
              if (!blocked) setReviewed(values)
            })}
          >
            <FormField
              control={form.control}
              name='reason'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Reason')}</FormLabel>
                  <FormControl>
                    <Textarea
                      {...field}
                      className='max-w-full min-w-0 [overflow-wrap:anywhere]'
                      disabled={blocked}
                    />
                  </FormControl>
                  <p className='text-muted-foreground text-xs'>
                    {t('Required, up to 200 UTF-8 bytes')}
                  </p>
                  <FormMessage />
                </FormItem>
              )}
            />
            {mutation.isError && (
              <p role='alert' className='text-destructive'>
                {t(mutation.error.message)}
              </p>
            )}
            {stale && (
              <p role='status'>
                {t(
                  'This reward has changed — Close this dialog and refresh reward records before reviewing it again — Your reason is preserved until you close this dialog'
                )}
              </p>
            )}
          </form>
        </Form>
      </Dialog>
      <ConfirmDialog
        className='min-w-0 [overflow-wrap:anywhere] [&_[data-slot=alert-dialog-footer]]:flex-wrap [&_[data-slot=alert-dialog-footer]>button]:h-auto [&_[data-slot=alert-dialog-footer]>button]:min-h-8 [&_[data-slot=alert-dialog-footer]>button]:max-w-full [&_[data-slot=alert-dialog-footer]>button]:py-2 [&_[data-slot=alert-dialog-footer]>button]:whitespace-normal'
        open={reviewed !== null}
        onOpenChange={(open) => {
          if (!open) setReviewed(null)
        }}
        title={labels[props.action]}
        desc={
          <div className='space-y-3'>
            <p>
              {t('Reward #{{id}} for user #{{user}}', {
                id: props.reward.id,
                user: props.reward.user_id,
              })}
            </p>
            <p>
              {t(
                'Resuming or retrying does not bypass scheduled release times, account status, earnings holds or wallet limits'
              )}
            </p>
            <p className='[overflow-wrap:anywhere]'>{reviewed?.reason}</p>
          </div>
        }
        confirmText={t('Verify and apply')}
        destructive={props.action === 'cancel'}
        disabled={!allowed}
        finalFocus={reviewButton}
        handleConfirm={() => {
          if (!reviewed || !allowed || mutation.isPending) return
          const change = reviewed
          setReviewed(null)
          mutation.mutate({
            kind: 'reward',
            reward_id: props.reward.id,
            change,
          })
        }}
      />
      <SecureVerificationDialog {...verification.dialogProps} />
    </>
  )
}
