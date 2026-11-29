import { useFieldArray, useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { getCurrencyDisplay } from '@/lib/currency'

import { SECONDS_PER_MINUTE } from '../lib/delay'
import type { UserCreditConfig } from '../types'
import { ConfigField } from './config-field'

export function CreditLevelsEditor(props: {
  disabled: boolean
  annualLevelsEnabled?: boolean
}) {
  const { t } = useTranslation()
  const form = useFormContext<UserCreditConfig>()
  const levels = useFieldArray({
    control: form.control,
    name: 'levels',
    keyName: 'fieldKey',
  })
  return (
    <section
      className='flex min-w-0 flex-col gap-4'
      aria-label={t('User levels')}
    >
      {levels.fields.map((level, index) => (
        <Card key={level.fieldKey} size='sm' className='min-w-0 gap-2'>
          <CardHeader className='flex min-w-0 flex-col items-stretch justify-between gap-3 @xl/operations:flex-row @xl/operations:items-start'>
            <CardTitle className='min-w-0 [overflow-wrap:anywhere]'>
              {level.name || t('New level')}
            </CardTitle>
            <Button
              type='button'
              variant='outline'
              size='sm'
              className='h-auto min-h-7 w-full max-w-full min-w-0 py-1.5 [overflow-wrap:anywhere] whitespace-normal @xl/operations:w-auto'
              disabled={index === 0 || props.disabled}
              onClick={() => levels.remove(index)}
              aria-label={t('Remove level {{name}}', { name: level.name })}
            >
              {t('Remove level')}
            </Button>
          </CardHeader>
          <CardContent className='grid min-w-0 grid-cols-[repeat(auto-fit,minmax(min(100%,13rem),1fr))] items-stretch gap-x-4 gap-y-2'>
            <ConfigField
              disabled={props.disabled}
              name={`levels.${index}.id`}
              label='Level ID'
              kind='text'
            />
            <ConfigField
              disabled={props.disabled}
              name={`levels.${index}.name`}
              label='Level name'
              kind='text'
            />
            <ConfigField
              disabled={props.disabled}
              readOnly={index === 0}
              name={`levels.${index}.min_referral_purchase_quota`}
              label='Qualifying top-up amount ({{unit}})'
              kind='currency'
            />
            <ConfigField
              disabled={props.disabled}
              name={`levels.${index}.referral_percentage`}
              label='Commission rate (0–100)'
              min={0}
              max={100}
            />
            <ConfigField
              disabled={props.disabled}
              name={`levels.${index}.referral_delay_seconds`}
              label='Commission settlement delay (minutes)'
              kind='minutes'
              description='Zero means no extra delay'
              max={525600}
            />
          </CardContent>
        </Card>
      ))}
      <Button
        type='button'
        variant='outline'
        className='h-auto min-h-8 w-full max-w-full min-w-0 py-2 [overflow-wrap:anywhere] whitespace-normal @xl/operations:w-fit'
        disabled={props.disabled || levels.fields.length >= 32}
        onClick={() => {
          const previous = form.getValues('levels').at(-1)
          const purchaseQuota = previous?.min_referral_purchase_quota ?? 0
          const quotaPerUsd = Math.ceil(
            getCurrencyDisplay().config.quotaPerUnit
          )
          levels.append({
            id: crypto.randomUUID(),
            name: t('New level'),
            referral_percentage: previous?.referral_percentage ?? 0,
            min_invited_purchasers: props.annualLevelsEnabled
              ? 0
              : (previous?.min_invited_purchasers ?? 0),
            min_referral_purchase_quota: Math.min(
              purchaseQuota + quotaPerUsd,
              Number.MAX_SAFE_INTEGER
            ),
            referral_delay_seconds:
              Math.floor(
                (previous?.referral_delay_seconds ?? 0) / SECONDS_PER_MINUTE
              ) * SECONDS_PER_MINUTE,
          })
        }}
      >
        {t('Add user level')}
      </Button>
    </section>
  )
}
