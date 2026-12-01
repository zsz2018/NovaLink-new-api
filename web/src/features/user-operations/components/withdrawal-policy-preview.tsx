import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { previewWithdrawal } from '@/features/referrals/api'
import { WithdrawalSummary } from '@/features/referrals/components/withdrawal-summary'
import { rawQuotaSchema } from '@/features/referrals/lib/withdrawal'
import { useQuotaCurrency } from '@/hooks/use-quota-currency'
import { toIntlLocale } from '@/i18n/languages'
import { getCurrencyDisplay } from '@/lib/currency'
import { ROLE } from '@/lib/roles'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import {
  annualCreditConfigSchema,
  creditConfigSchema,
} from '../lib/config-schema'
import type { UserCreditConfig } from '../types'

export function WithdrawalQuotePreview(props: {
  config: UserCreditConfig
  weightedContribution?: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const isRoot = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const inputId = useId()
  const currency = useQuotaCurrency()
  const [amount, setAmount] = useState<{
    quota: number
    draft?: { key: string; text: string }
  }>(() => ({ quota: getCurrencyDisplay().config.quotaPerUnit }))
  const { quota, draft } = amount
  if (draft && draft.key !== currency.key) setAmount({ quota })
  const presets = [...new Set(props.config.withdrawal.amount_options)].sort(
    (a, b) => a - b
  )
  const policySchema = props.weightedContribution
    ? annualCreditConfigSchema
    : creditConfigSchema
  const validAmount = rawQuotaSchema.safeParse(quota).success
  const valid = validAmount && policySchema.safeParse(props.config).success
  const sequence = useRef(0)
  const [request, setRequest] = useState<{
    config: UserCreditConfig
    quota: number
    sequence: number
  } | null>(null)
  const current =
    request !== null &&
    request.quota === quota &&
    JSON.stringify(request.config) === JSON.stringify(props.config)
  if (request && !current) setRequest(null)
  const query = useQuery({
    queryKey: ['user-operations', 'withdrawal-preview', inputId, request],
    queryFn: ({ signal }) => {
      if (!request) throw new Error('No quote requested')
      return previewWithdrawal(request.config, request.quota, signal)
    },
    enabled: current && valid,
    retry: false,
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    meta: { errorToast: false },
  })
  const requestQuote = () => {
    if (!valid || query.isFetching) return
    setRequest({
      quota,
      config: structuredClone(props.config),
      sequence: ++sequence.current,
    })
  }
  return (
    <section
      aria-label={t('Read-only CNY quote preview')}
      className='min-w-0 space-y-3 rounded-lg border p-3 [overflow-wrap:anywhere]'
    >
      <p className='text-sm font-medium'>{t('Read-only CNY quote preview')}</p>
      <p className='text-muted-foreground text-sm'>
        {t(
          'This preview uses the current draft and site-wide exchange rate, including when withdrawals are disabled — It does not check balance or create an application'
        )}
      </p>
      {isRoot && (
        <Link
          to='/system-settings/billing/$section'
          params={{ section: 'currency' }}
          target='_blank'
          rel='noopener noreferrer'
          title={t('Open in new tab')}
          className='text-primary inline-block text-sm underline underline-offset-4'
        >
          {t('Currency & Display')}
        </Link>
      )}
      {presets.length > 0 && (
        <div
          role='group'
          aria-label={t('Withdrawal presets')}
          className='flex min-w-0 flex-wrap gap-2'
        >
          {presets.map((preset) => (
            <Button
              key={preset}
              type='button'
              size='sm'
              variant={quota === preset ? 'secondary' : 'outline'}
              aria-pressed={quota === preset}
              className='h-auto min-h-7 max-w-full [overflow-wrap:anywhere] whitespace-normal'
              onClick={() => {
                setAmount({ quota: preset })
                if (quota !== preset) setRequest(null)
              }}
            >
              {currency.format(preset, locale)}
            </Button>
          ))}
        </div>
      )}
      <div className='space-y-2'>
        <Label htmlFor={inputId}>
          {t('Preview amount ({{unit}})', { unit: currency.unit })}
        </Label>
        <Input
          id={inputId}
          type='number'
          min='0'
          step='any'
          value={
            draft?.key === currency.key ? draft.text : currency.toInput(quota)
          }
          onChange={(event) => {
            const text = event.target.value
            setAmount({
              quota: currency.parse(text),
              draft: { key: currency.key, text },
            })
            setRequest(null)
          }}
          onKeyDown={(event) => {
            if (event.key === 'Enter') {
              event.preventDefault()
              requestQuote()
            }
          }}
          aria-invalid={!validAmount}
          aria-describedby={!validAmount ? `${inputId}-error` : undefined}
        />
        {!validAmount && (
          <p id={`${inputId}-error`} className='text-destructive text-sm'>
            {t('Enter a valid amount within the supported range')}
          </p>
        )}
      </div>
      <Button
        type='button'
        variant='outline'
        disabled={!valid || query.isFetching}
        onClick={requestQuote}
      >
        {query.isFetching ? t('Loading...') : t('Preview CNY quote')}
      </Button>
      {current && query.isError && (
        <p role='alert' className='text-destructive'>
          {getServerErrorMessage(query.error)}
        </p>
      )}
      {current && query.data && !query.isError && !query.isFetching && (
        <WithdrawalSummary data={query.data} showSiteCurrency />
      )}
    </section>
  )
}
