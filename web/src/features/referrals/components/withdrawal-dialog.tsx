import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery } from '@tanstack/react-query'
import { useRef, useState } from 'react'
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
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { useQuotaCurrency } from '@/hooks/use-quota-currency'
import { toIntlLocale } from '@/i18n/languages'
import { getServerErrorStatus } from '@/lib/server-error-message'

import { getWithdrawalQuote } from '../api'
import { useReferralChange } from '../hooks/use-referral-change'
import {
  isWithdrawalQuotaAllowed,
  withdrawalPayeeSchema,
} from '../lib/withdrawal'
import type { ReferralSelf, WithdrawalRequest } from '../types'
import { WithdrawalSummary } from './withdrawal-summary'

type Payee = z.infer<typeof withdrawalPayeeSchema>
export function ReferralWithdrawalDialog(props: {
  data: ReferralSelf
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const policy = props.data.policy
  const quotaPerUnit = props.data.quota_per_unit
  const currency = useQuotaCurrency(quotaPerUnit)
  const [amount, setAmount] = useState<{
    quota: number
    draft?: { key: string; text: string }
  }>(() => ({
    quota: policy.amount_options[0] ?? Math.max(1, policy.min_quota),
  }))
  const { quota, draft } = amount
  if (draft && draft.key !== currency.key) setAmount({ quota })
  const sequence = useRef(0)
  const [request, setRequest] = useState<{
    quota: number
    sequence: number
  } | null>(null)
  const [reviewed, setReviewed] = useState<WithdrawalRequest | null>(null)
  const [requestId] = useState(() => crypto.randomUUID())
  const form = useForm<Payee>({
    resolver: zodResolver(withdrawalPayeeSchema),
    defaultValues: { method: 'alipay', payee_name: '', payee_account: '' },
  })
  const change = useReferralChange(props.onClose)
  const validQuota = isWithdrawalQuotaAllowed(
    quota,
    policy,
    props.data.account.available_quota
  )
  const stale =
    change.mutation.isError &&
    getServerErrorStatus(change.mutation.error) === 409
  const current = request?.quota === quota && validQuota && policy.enabled
  const query = useQuery({
    queryKey: ['user', 'referral', 'quote', requestId, request],
    queryFn: ({ signal }) => {
      if (!request) throw new Error('No quote requested')
      return getWithdrawalQuote(request.quota, signal)
    },
    enabled: current,
    retry: false,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    meta: { errorToast: false },
  })
  const quote =
    current &&
    query.data?.quota === quota &&
    !query.isFetching &&
    !query.isError
      ? query.data
      : null
  const blocked = change.mutation.isPending || reviewed !== null
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open && !change.mutation.isPending) props.onClose()
        }}
        showCloseButton={!change.mutation.isPending}
        title={t('Request withdrawal')}
        description={t(
          'Confirm the quoted CNY amount and payee details — An administrator will process the payment manually'
        )}
        bodyClassName='space-y-4 min-w-0 [overflow-wrap:anywhere]'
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
              form='referral-withdrawal'
              disabled={!policy.enabled || !quote || blocked || stale}
            >
              {t('Review withdrawal')}
            </Button>
          </>
        }
      >
        {!policy.enabled && (
          <p role='status'>{t('Withdrawals are currently disabled')}</p>
        )}
        <p className='text-sm'>
          {t('USD/CNY exchange rate')}: {props.data.exchange_rate}
        </p>
        <p className='text-sm'>
          {t('Minimum withdrawal amount ({{unit}})', { unit: currency.unit })}:{' '}
          {currency.format(policy.min_quota, locale)}
          {' · '}
          {t('Maximum withdrawal amount ({{unit}})', {
            unit: currency.unit,
          })}
          :{' '}
          {policy.max_quota === 0
            ? t('Unlimited')
            : currency.format(policy.max_quota, locale)}
        </p>
        <fieldset
          disabled={blocked || !policy.enabled}
          className='min-w-0 space-y-3'
        >
          <legend className='mb-2 text-sm font-medium'>
            {t('Withdrawal presets')}
          </legend>
          <div className='flex flex-wrap gap-2'>
            {policy.amount_options.map((value) => (
              <Button
                key={value}
                type='button'
                variant={quota === value ? 'default' : 'outline'}
                aria-pressed={quota === value}
                disabled={
                  !isWithdrawalQuotaAllowed(
                    value,
                    policy,
                    props.data.account.available_quota
                  )
                }
                onClick={() => {
                  setAmount({ quota: value })
                  if (quota !== value) setRequest(null)
                }}
                className='h-auto min-h-8 max-w-full [overflow-wrap:anywhere] whitespace-normal'
              >
                {currency.format(value, locale)}
              </Button>
            ))}
          </div>
          {policy.allow_custom_amount && (
            <div className='space-y-2'>
              <Label htmlFor='withdrawal-quota'>
                {t('Withdrawal amount ({{unit}})', { unit: currency.unit })}
              </Label>
              <Input
                id='withdrawal-quota'
                type='number'
                min='0'
                step='any'
                value={
                  draft?.key === currency.key
                    ? draft.text
                    : currency.toInput(quota)
                }
                aria-invalid={!validQuota}
                aria-describedby={
                  !validQuota ? 'withdrawal-quota-error' : undefined
                }
                onChange={(event) => {
                  const text = event.target.value
                  setAmount({
                    quota: currency.parse(text),
                    draft: { key: currency.key, text },
                  })
                  setRequest(null)
                }}
              />
              {!validQuota && (
                <p
                  id='withdrawal-quota-error'
                  role='alert'
                  className='text-destructive text-sm'
                >
                  {Number.isNaN(quota)
                    ? t('Enter a valid amount within the supported range')
                    : t(
                        'Choose a whole quota amount within the policy limits and your available earnings'
                      )}
                </p>
              )}
            </div>
          )}
        </fieldset>
        <Button
          type='button'
          variant='outline'
          disabled={
            !policy.enabled || !validQuota || query.isFetching || blocked
          }
          onClick={() => {
            change.mutation.reset()
            setRequest({ quota, sequence: ++sequence.current })
          }}
        >
          {query.isFetching ? t('Loading...') : t('Get withdrawal quote')}
        </Button>
        {query.isError && current && (
          <p role='alert' className='text-destructive'>
            {t(query.error.message)}
          </p>
        )}
        {quote && (
          <WithdrawalSummary
            data={quote}
            showSiteCurrency
            quotaPerUnit={quotaPerUnit}
          />
        )}
        <Form {...form}>
          <form
            id='referral-withdrawal'
            onSubmit={form.handleSubmit((values) => {
              if (quote && validQuota && policy.enabled && !blocked) {
                setReviewed({ ...quote, ...values, request_id: requestId })
              }
            })}
            className='space-y-4'
          >
            <fieldset
              disabled={blocked || !policy.enabled}
              className='space-y-4'
            >
              <FormField
                control={form.control}
                name='method'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Payment method')}</FormLabel>
                    <FormControl>
                      <NativeSelect {...field}>
                        <NativeSelectOption value='alipay'>
                          {t('Alipay')}
                        </NativeSelectOption>
                        <NativeSelectOption value='wechat'>
                          {t('WeChat Pay')}
                        </NativeSelectOption>
                      </NativeSelect>
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              {(['payee_name', 'payee_account'] as const).map((name) => (
                <FormField
                  key={name}
                  control={form.control}
                  name={name}
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>
                        {name === 'payee_name'
                          ? t('Payee name')
                          : t('Payee account')}
                      </FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          autoComplete='off'
                          maxLength={name === 'payee_name' ? 128 : 255}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              ))}
            </fieldset>
          </form>
        </Form>
      </Dialog>
      <ConfirmDialog
        open={reviewed !== null}
        onOpenChange={(open) => {
          if (!open && !change.mutation.isPending) setReviewed(null)
        }}
        title={t('Confirm withdrawal')}
        desc={
          <div className='space-y-3'>
            {reviewed && (
              <WithdrawalSummary
                data={reviewed}
                showSiteCurrency
                quotaPerUnit={quotaPerUnit}
              />
            )}
            <p>
              {t(
                'The amount, exchange rate and payee details are saved with this application'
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
                  'The policy or request changed — Cancel this review and get a new quote before submitting again'
                )}
              </p>
            )}
          </div>
        }
        confirmText={t('Verify and apply')}
        isLoading={change.mutation.isPending}
        disabled={stale}
        handleConfirm={() => {
          if (reviewed && !stale) {
            change.submit({ kind: 'create', request: reviewed })
          }
        }}
      />
      <SecureVerificationDialog {...change.verification.dialogProps} />
    </>
  )
}
