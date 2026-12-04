import { useQuery } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { requestPaymentAmount, usePayment } from '../../hooks/use-payment'
import { isRechargeAmountAllowed } from '../../lib/payment'
import type { TopupInfo } from '../../types'
import { EpayChannelPicker } from '../epay-channel-picker'
import { PaymentConfirmDialog } from './payment-confirm-dialog'

export function EpayRechargeDialog(props: {
  info: TopupInfo
  initialAmount: number
  onOpenChange: (open: boolean) => void
  onSuccess: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const inputId = useId()
  const custom = props.info.custom_amount
  const customEnabled = custom?.enabled !== false
  const [amountInput, setAmountInput] = useState(
    String(
      props.initialAmount || Math.max(props.info.min_topup, custom?.min ?? 1)
    )
  )
  const [manualMethod, setManualMethod] = useState('')
  const amount = Number(amountInput)
  const validAmount =
    isRechargeAmountAllowed(props.info, amount) &&
    amount >= props.info.min_topup
  const methods = props.info.epay_pay_methods || []
  const eligible = validAmount
    ? methods.filter((method) => amount >= (method.min_topup || 0))
    : []
  const selected =
    eligible.find((method) => method.type === manualMethod) ??
    (eligible.length === 1 ? eligible[0] : undefined)
  const { processPayment, processing } = usePayment()
  const quote = useQuery({
    queryKey: ['epay-recharge-quote', inputId, amount, selected?.type],
    enabled: !!selected,
    queryFn: async () => {
      const value = await requestPaymentAmount(amount, selected?.type || '')
      if (!(value > 0) || !Number.isFinite(value)) {
        throw new Error('Invalid payment quote')
      }
      return value
    },
    retry: false,
    gcTime: 0,
    meta: { errorToast: false },
  })

  return (
    <PaymentConfirmDialog
      open
      onOpenChange={(open) => {
        if (!processing) props.onOpenChange(open)
      }}
      onConfirm={async () => {
        if (!selected || !quote.isSuccess || quote.isFetching || processing) {
          return
        }
        if (await processPayment(amount, selected.type)) props.onSuccess()
      }}
      topupAmount={amount}
      paymentAmount={selected && !quote.isError ? quote.data || 0 : 0}
      paymentMethod={selected}
      calculating={!!selected && quote.isFetching}
      processing={processing}
      discountRate={props.info.discount?.[amount]}
      quoteError={!!selected && quote.isError}
      onRetryQuote={() => void quote.refetch()}
      channelFields={
        <div className='space-y-4'>
          {customEnabled && (
            <div className='space-y-2'>
              <Label htmlFor={inputId}>{t('Topup Amount')}</Label>
              <Input
                id={inputId}
                type='number'
                step={1}
                min={Math.max(props.info.min_topup, custom?.min ?? 1)}
                max={custom?.max || undefined}
                value={amountInput}
                disabled={processing}
                aria-invalid={!validAmount}
                onChange={(event) => {
                  setAmountInput(event.target.value)
                  setManualMethod('')
                }}
              />
              {custom &&
                amount > 0 &&
                !isRechargeAmountAllowed(props.info, amount) && (
                  <p role='alert' className='text-destructive text-sm'>
                    {t(
                      'Enter a whole amount within the custom top-up limits or choose a preset.'
                    )}
                  </p>
                )}
            </div>
          )}
          {!customEnabled && (
            <div className='flex items-center justify-between gap-2'>
              <span>{t('Topup Amount')}</span>
              <strong>{formatNumber(amount, locale)}</strong>
            </div>
          )}
          <EpayChannelPicker
            methods={methods}
            selected={selected?.type}
            onSelect={setManualMethod}
            amount={validAmount ? amount : 0}
            minimum={Math.max(1, props.info.min_topup)}
            disabled={processing}
          />
        </div>
      }
    />
  )
}
