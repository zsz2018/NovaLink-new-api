import { zodResolver } from '@hookform/resolvers/zod'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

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
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency, getCurrencyLabel } from '@/lib/currency'
import {
  formatNumber,
  parseQuotaFromDollars,
  quotaUnitsToDollars,
} from '@/lib/format'
import { getServerErrorStatus } from '@/lib/server-error-message'

import { useReferralChange } from '../hooks/use-referral-change'
import { rawQuotaSchema } from '../lib/withdrawal'
import type { ReferralChange } from '../types'

export function ReferralTransferDialog(props: {
  available: number
  onClose: () => void
  onTransferred?: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const schema = z.object({
    amount: z
      .number()
      .positive()
      .refine(
        (value) =>
          rawQuotaSchema
            .max(props.available)
            .safeParse(parseQuotaFromDollars(value)).success,
        'Choose an amount within your available earnings'
      ),
  })
  const form = useForm<{ amount: number }>({
    resolver: zodResolver(schema),
    defaultValues: { amount: quotaUnitsToDollars(props.available) },
  })
  const [requestId] = useState(() => crypto.randomUUID())
  const [reviewed, setReviewed] = useState<Extract<
    ReferralChange,
    { kind: 'transfer' }
  > | null>(null)
  const change = useReferralChange(() => {
    props.onTransferred?.()
    props.onClose()
  })
  const stale =
    change.mutation.isError &&
    getServerErrorStatus(change.mutation.error) === 409
  return (
    <>
      <Dialog
        open
        title={t('Transfer to wallet')}
        description={t(
          'Transferred earnings become wallet balance and can no longer be withdrawn'
        )}
        onOpenChange={(open) => {
          if (!open && !change.mutation.isPending) props.onClose()
        }}
        showCloseButton={!change.mutation.isPending}
        footer={
          <>
            <Button
              variant='outline'
              disabled={change.mutation.isPending}
              onClick={props.onClose}
            >
              {t('Close')}
            </Button>
            <Button
              type='submit'
              form='referral-transfer'
              disabled={
                reviewed !== null ||
                change.mutation.isPending ||
                props.available <= 0
              }
            >
              {t('Review transfer')}
            </Button>
          </>
        }
      >
        <p className='mb-4 text-sm'>
          {t('Available earnings')}:{' '}
          {formatQuotaWithCurrency(props.available, {
            locale,
            fullPrecision: true,
          })}
        </p>
        <Form {...form}>
          <form
            id='referral-transfer'
            onSubmit={form.handleSubmit((values) =>
              setReviewed({
                kind: 'transfer',
                request_id: requestId,
                quota: parseQuotaFromDollars(values.amount),
              })
            )}
          >
            <FormField
              control={form.control}
              name='amount'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>
                    {t('Transfer amount ({{unit}})', {
                      unit: getCurrencyLabel(),
                    })}
                  </FormLabel>
                  <FormControl>
                    <Input
                      {...field}
                      type='number'
                      min={quotaUnitsToDollars(1)}
                      max={quotaUnitsToDollars(props.available)}
                      step='any'
                      value={Number.isNaN(field.value) ? '' : field.value}
                      onChange={(event) =>
                        field.onChange(event.target.valueAsNumber)
                      }
                      disabled={reviewed !== null || change.mutation.isPending}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </form>
        </Form>
      </Dialog>
      <ConfirmDialog
        open={reviewed !== null}
        onOpenChange={(open) => {
          if (!open && !change.mutation.isPending) setReviewed(null)
        }}
        title={t('Confirm earnings transfer')}
        desc={
          <div className='space-y-3'>
            <p>
              {reviewed &&
                `${formatNumber(reviewed.quota, locale)} · ${formatQuotaWithCurrency(reviewed.quota, { locale, fullPrecision: true })}`}
            </p>
            <p>
              {t(
                'Transferred earnings become wallet balance and can no longer be withdrawn'
              )}
            </p>
            {change.mutation.isError && (
              <p role='alert' className='text-destructive'>
                {t(change.mutation.error.message)}
              </p>
            )}
            {stale && (
              <p role='status'>
                {t(
                  'Refresh your earnings before reviewing this operation again'
                )}
              </p>
            )}
          </div>
        }
        confirmText={t('Verify and apply')}
        isLoading={change.mutation.isPending}
        disabled={stale}
        handleConfirm={() => {
          if (reviewed && !stale) change.submit(reviewed)
        }}
      />
      <SecureVerificationDialog {...change.verification.dialogProps} />
    </>
  )
}
