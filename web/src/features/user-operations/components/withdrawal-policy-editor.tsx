import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { AmountOptionsEditor } from '@/components/amount-options-editor'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { FormField, FormItem, FormMessage } from '@/components/ui/form'
import { useQuotaCurrency } from '@/hooks/use-quota-currency'
import { toIntlLocale } from '@/i18n/languages'

import { MAX_WITHDRAWAL_PRESETS } from '../lib/config-schema'
import type { UserCreditConfig } from '../types'
import { ConfigField } from './config-field'

export function WithdrawalPolicyEditor(props: { disabled: boolean }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const currency = useQuotaCurrency()
  const form = useFormContext<UserCreditConfig>()
  const [min, max] = useWatch({
    control: form.control,
    name: ['withdrawal.min_quota', 'withdrawal.max_quota'],
  })
  const outOfRange = (amount: number) =>
    amount < min || (max > 0 && amount > max)
  const limitsMessage = t(
    'Withdrawal presets must be unique and within the configured limits'
  )
  return (
    <Card
      size='sm'
      role='region'
      aria-label={t('Withdrawal policy')}
      className='@container/withdrawal-policy min-w-0 gap-2'
    >
      <CardHeader className='min-w-0 [overflow-wrap:anywhere]'>
        <CardTitle>{t('Withdrawal policy')}</CardTitle>
      </CardHeader>
      <CardContent className='grid min-w-0 grid-cols-1 items-start gap-4 @min-[40rem]/withdrawal-policy:grid-cols-3'>
        <div className='grid min-w-0 gap-2 [&>[data-slot=form-item]]:row-span-1'>
          <ConfigField
            disabled={props.disabled}
            name='withdrawal.enabled'
            label='Enable withdrawals'
            kind='switch'
          />
          <ConfigField
            disabled={props.disabled}
            name='withdrawal.allow_custom_amount'
            label='Custom withdrawal amounts'
            kind='switch'
          />
        </div>
        <div className='grid min-w-0 gap-2 [&>[data-slot=form-item]]:row-span-1 [&>[data-slot=form-item]]:grid-rows-none'>
          <ConfigField
            disabled={props.disabled}
            name='withdrawal.min_quota'
            label='Minimum withdrawal amount ({{unit}})'
            kind='currency'
          />
          <ConfigField
            disabled={props.disabled}
            name='withdrawal.max_quota'
            label='Maximum withdrawal amount ({{unit}})'
            kind='currency'
            description='Zero means unlimited'
          />
        </div>
        <section
          aria-label={t('Withdrawal presets')}
          className='min-w-0 space-y-2'
        >
          <h3 className='text-sm font-medium'>{t('Withdrawal presets')}</h3>
          <FormField
            control={form.control}
            name='withdrawal.amount_options'
            render={({ field, fieldState }) => (
              <FormItem className='min-w-0 scroll-mt-36 @xl/operations:scroll-mt-20'>
                <AmountOptionsEditor
                  key={currency.key}
                  amounts={field.value}
                  onChange={field.onChange}
                  disabled={props.disabled}
                  addLabel={t('Add amount ({{unit}})', { unit: currency.unit })}
                  maxOptions={MAX_WITHDRAWAL_PRESETS}
                  limitMessage={t(
                    'You can configure up to {{count}} withdrawal presets',
                    { count: MAX_WITHDRAWAL_PRESETS }
                  )}
                  invalidMessage={t(
                    'Enter a valid amount within the supported range'
                  )}
                  validateAmount={(amount) =>
                    outOfRange(amount) ? limitsMessage : undefined
                  }
                  formatAmount={(amount) => currency.format(amount, locale)}
                  parseAmount={currency.parse}
                />
                {!fieldState.error && field.value.some(outOfRange) && (
                  <p
                    role='status'
                    className='text-destructive text-sm [overflow-wrap:anywhere]'
                  >
                    {limitsMessage}
                  </p>
                )}
                <FormMessage />
              </FormItem>
            )}
          />
        </section>
      </CardContent>
    </Card>
  )
}
