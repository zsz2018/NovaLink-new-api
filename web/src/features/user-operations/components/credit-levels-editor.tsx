import { useFieldArray, useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import { useQuotaCurrency } from '@/hooks/use-quota-currency'
import { getCurrencyDisplay } from '@/lib/currency'

import { SECONDS_PER_MINUTE } from '../lib/delay'
import type { UserCreditConfig } from '../types'
import { ConfigField } from './config-field'

export function CreditLevelsEditor(props: {
  disabled: boolean
  weightedContribution: boolean
}) {
  const { t } = useTranslation()
  const currency = useQuotaCurrency()
  const contributionLabel = props.weightedContribution
    ? 'Contribution required for upgrade ({{unit}})'
    : 'Qualifying top-up amount ({{unit}})'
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
      {props.weightedContribution && (
        <p className='text-muted-foreground text-sm [overflow-wrap:anywhere]'>
          {t(
            'Verified net online top-ups and recharge code redemptions count for 365 days after crediting: your own at 100% and those of direct invitees at 50%. Gift codes are excluded. Reaching a higher threshold can upgrade your level immediately. Automatic downgrades happen at the annual review.'
          )}
        </p>
      )}
      <StaticDataTable
        data={levels.fields}
        getRowKey={(level) => level.fieldKey}
        className='w-full max-w-full min-w-0'
        tableClassName='min-w-[60rem] table-fixed [&_td]:align-top [&_th]:py-2 [&_th]:[overflow-wrap:anywhere] [&_th]:whitespace-normal'
        bodyClassName='[&>tr]:h-auto [&_td]:py-2'
        tableProps={{ 'aria-label': t('User levels') }}
        columns={[
          {
            id: 'id',
            header: t('Level ID'),
            className: 'w-[15%]',
            cell: (_, index) => (
              <ConfigField
                disabled={props.disabled}
                name={`levels.${index}.id`}
                label='Level ID'
                hideLabel
                kind='text'
              />
            ),
          },
          {
            id: 'name',
            header: t('Level name'),
            className: 'w-[18%]',
            cell: (_, index) => (
              <ConfigField
                disabled={props.disabled}
                name={`levels.${index}.name`}
                label='Level name'
                hideLabel
                kind='text'
              />
            ),
          },
          {
            id: 'contribution',
            header: t(contributionLabel, { unit: currency.unit }),
            cell: (_, index) => (
              <ConfigField
                disabled={props.disabled}
                readOnly={index === 0}
                name={`levels.${index}.min_referral_purchase_quota`}
                label={contributionLabel}
                hideLabel
                kind='currency'
              />
            ),
          },
          {
            id: 'rate',
            header: t('Commission rate (0–100)'),
            className: 'w-[16%]',
            cell: (_, index) => (
              <ConfigField
                disabled={props.disabled}
                name={`levels.${index}.referral_percentage`}
                label='Commission rate (0–100)'
                hideLabel
                min={0}
                max={100}
              />
            ),
          },
          {
            id: 'delay',
            header: (
              <div className='space-y-1'>
                <div>{t('Commission settlement delay (minutes)')}</div>
                <div
                  data-table-text='secondary'
                  className='text-muted-foreground'
                >
                  {t('Zero means no extra delay')}
                </div>
              </div>
            ),
            className: 'w-[20%]',
            cell: (_, index) => (
              <ConfigField
                disabled={props.disabled}
                name={`levels.${index}.referral_delay_seconds`}
                label='Commission settlement delay (minutes)'
                hideLabel
                kind='minutes'
                max={525600}
              />
            ),
          },
          {
            id: 'actions',
            header: t('Actions'),
            className: 'w-28',
            cell: (level, index) => (
              <Button
                type='button'
                variant='outline'
                size='sm'
                className='h-auto min-h-8 w-full max-w-full min-w-0 py-1 [overflow-wrap:anywhere] whitespace-normal'
                disabled={index === 0 || props.disabled}
                onClick={() => levels.remove(index)}
                aria-label={t('Remove level {{name}}', { name: level.name })}
              >
                {t('Remove level')}
              </Button>
            ),
          },
        ]}
      />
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
            min_invited_purchasers: props.weightedContribution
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
