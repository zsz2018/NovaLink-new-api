import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { getPaymentIcon } from '../lib/ui'
import type { PaymentMethod } from '../types'

export function EpayChannelPicker(props: {
  methods: PaymentMethod[]
  selected?: string
  onSelect: (value: string) => void
  amount?: number
  minimum?: number
  disabled?: boolean
}) {
  const { t, i18n } = useTranslation()
  const labelId = useId()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  return (
    <div className='space-y-2'>
      <p className='text-sm font-medium' id={labelId}>
        {t('Epay channels')}
      </p>
      <RadioGroup
        aria-labelledby={labelId}
        value={props.selected || ''}
        onValueChange={props.onSelect}
        disabled={props.disabled}
      >
        {props.methods.map((method, index) => {
          const minimum = Math.max(method.min_topup || 0, props.minimum || 0)
          const disabled = props.amount !== undefined && props.amount < minimum
          const id = `${labelId}-${index}`
          return (
            <Label
              htmlFor={id}
              key={method.type}
              className='min-w-0 rounded-md border p-2'
            >
              <RadioGroupItem id={id} value={method.type} disabled={disabled} />
              <span
                aria-hidden='true'
                className='inline-flex shrink-0 empty:hidden'
              >
                {getPaymentIcon(
                  method.type,
                  'size-4',
                  method.icon,
                  method.name
                )}
              </span>
              <span className='flex min-w-0 flex-col gap-1'>
                <span className='break-all'>{method.name}</span>
                {disabled && (
                  <span className='text-muted-foreground text-xs'>
                    {t('Minimum topup amount: {{amount}}', {
                      amount: formatNumber(minimum, locale),
                    })}
                  </span>
                )}
              </span>
            </Label>
          )
        })}
      </RadioGroup>
    </div>
  )
}
