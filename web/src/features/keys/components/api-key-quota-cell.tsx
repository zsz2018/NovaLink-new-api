/*

Copyright (C) 2023-2026 QuantumNous



This program is free software: you can redistribute it and/or modify

it under the terms of the GNU Affero General Public License as

published by the Free Software Foundation, either version 3 of the

License, or (at your option) any later version.



This program is distributed in the hope that it will be useful,

but WITHOUT ANY WARRANTY; without even the implied warranty of

MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the

GNU Affero General Public License for more details.



You should have received a copy of the GNU Affero General Public License

along with this program. If not, see <https://www.gnu.org/licenses/>.



For commercial licensing, please contact support@quantumnous.com

*/

import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'

import { QuotaDetailsPopover } from '@/components/quota-details-popover'
import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { API_KEY_STATUS } from '../constants'
import { getApiKeyQuotaCurrency } from '../lib/api-key-form'
import type { ApiKey } from '../types'

type ApiKeyQuotaCellProps = {
  apiKey: ApiKey

  now: number

  variant?: 'table' | 'card'
}

function cycleQuotaLabel(
  apiKey: ApiKey,
  t: TFunction,
  locale: string | undefined
): string {
  const count = apiKey.quota_reset_interval ?? 0

  const interval = formatNumber(count, locale)

  switch (apiKey.quota_reset_unit) {
    case 'day':
      if (count === 1) return t('Daily quota')

      if (count === 2) return t('Quota every two days')

      if (count === 7) return t('Weekly quota')

      if (count > 0) return t('Quota every {{interval}} days', { interval })

      break

    case 'week':
      if (count === 1) return t('Weekly quota')

      if (count > 0) return t('Quota every {{interval}} weeks', { interval })

      break

    case 'month':
      if (count === 1) return t('This month’s quota')

      if (count > 0) return t('Quota every {{interval}} months', { interval })

      break

    case 'quarter':
      if (count === 1) return t('This quarter’s quota')

      if (count > 0) return t('Quota every {{interval}} quarters', { interval })

      break

    case 'year':
      if (count === 1) return t('This year’s quota')

      if (count > 0) return t('Quota every {{interval}} years', { interval })

      break
  }

  return t('Quota per period')
}

export function ApiKeyQuotaCell(props: ApiKeyQuotaCellProps) {
  const { t, i18n } = useTranslation()

  useSystemConfigStore((state) => state.config.currency)

  const { quotaPerUnit, symbol: quotaUnit } = getApiKeyQuotaCurrency()

  const used = props.apiKey.used_quota

  const resetAmount = props.apiKey.quota_reset_amount ?? 0

  const isPeriodic = props.apiKey.unlimited_quota && resetAmount > 0

  const isUnlimited = props.apiKey.unlimited_quota && !isPeriodic

  const remaining = isPeriodic
    ? (props.apiKey.quota_cycle_remaining ?? 0)
    : props.apiKey.remain_quota

  const total = isPeriodic ? resetAmount : used + remaining

  const hasProgress = !isUnlimited && total > 0

  const percentage = hasProgress
    ? Math.min(100, Math.max(0, (remaining / total) * 100))
    : 0

  const currencyOptions = { showSymbol: false }

  const formattedUsed = formatBillingCurrencyFromUSD(
    used / quotaPerUnit,
    currencyOptions
  )

  const formattedRemaining = formatBillingCurrencyFromUSD(
    remaining / quotaPerUnit,
    currencyOptions
  )

  const formattedTotal = formatBillingCurrencyFromUSD(
    total / quotaPerUnit,
    currencyOptions
  )

  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const formattedPercentage = new Intl.NumberFormat(locale, {
    maximumFractionDigits: 1,
  }).format(percentage)

  const isInactive =
    props.apiKey.status !== API_KEY_STATUS.ENABLED ||
    remaining <= 0 ||
    (props.apiKey.expired_time !== -1 &&
      props.apiKey.expired_time * 1000 <= props.now)

  let progressColor = 'text-emerald-500'

  if (isInactive) progressColor = 'text-muted-foreground/60'
  else if (percentage <= 10) progressColor = 'text-rose-500'
  else if (percentage <= 30) progressColor = 'text-amber-500'

  const usageDescription = `${t('Used amount')} ${formattedUsed}`

  const remainingDescription = hasProgress
    ? `${t('Remaining')} ${formattedRemaining}; ${t('Remaining percentage')} ${formattedPercentage}%`
    : `${t('Remaining')} ${formattedRemaining}`

  const triggerLabel = isUnlimited
    ? `${t('Unlimited')}; ${usageDescription}`
    : `${remainingDescription}; ${usageDescription}`

  const details = []

  if (!isUnlimited) {
    details.push({ label: t('Remaining'), value: formattedRemaining })
  }

  details.push({ label: t('Used amount'), value: formattedUsed })

  if (isPeriodic) {
    details.push({
      label: cycleQuotaLabel(props.apiKey, t, locale),
      value: formattedTotal,
    })

    if (props.apiKey.quota_reset_at && props.apiKey.quota_reset_at > 0) {
      details.push({
        label: t('Next reset (UTC+8)'),

        value: new Intl.DateTimeFormat(locale, {
          timeZone: 'Etc/GMT-8',

          year: 'numeric',

          month: '2-digit',

          day: '2-digit',

          hour: '2-digit',

          minute: '2-digit',

          hourCycle: 'h23',
        }).format(props.apiKey.quota_reset_at * 1000),
      })
    }
  } else if (!isUnlimited) {
    details.push({ label: t('Current total quota'), value: formattedTotal })
  }

  if (hasProgress) {
    details.push({
      label: t('Remaining percentage'),

      value: `${formattedPercentage}%`,
    })
  }

  let description = t(
    'Total = used + remaining. It is not an initial allocation or a periodic budget; changing the remaining quota changes the total and percentage.'
  )

  if (isPeriodic) {
    description = t(
      'Remaining quota resets each period. Used amount is cumulative across all periods.'
    )
  } else if (isUnlimited) {
    description = t(
      'This API key has no quota limit. Requests still require available wallet or subscription quota.'
    )
  }

  return (
    <QuotaDetailsPopover
      title={`${t('Quota')} (${quotaUnit})`}

      triggerLabel={
        props.variant === 'card'
          ? `${t('Quota')} (${quotaUnit}); ${triggerLabel}`
          : triggerLabel
      }

      details={details}

      description={description}

      className={
        props.variant === 'card' ? 'space-y-2.5' : 'max-w-45 space-y-1.5'
      }

      triggerClassName={props.variant === 'card' ? 'py-0' : undefined}

      afterTrigger={
        !isUnlimited && (
          <Progress
            value={percentage}

            aria-label={t('Remaining percentage')}

            className={cn(
              'w-full [&_[data-slot=progress-indicator]]:bg-current',
              progressColor
            )}
          />
        )
      }
    >
      <span
        data-slot='api-key-quota-values'

        className={cn(
          'grid w-full min-w-0 items-baseline gap-x-2 gap-y-1 text-sm',
          props.variant === 'card'
            ? 'grid-cols-[auto_minmax(0,1fr)]'
            : 'grid-cols-2'
        )}
      >
        {props.variant === 'card' && (
          <span className='text-muted-foreground'>
            {t('Remaining')}
            <span className='ml-1'>({quotaUnit})</span>
          </span>
        )}
        <span
          className={cn(
            'min-w-0 truncate',
            props.variant === 'card'
              ? 'text-right text-sm leading-5 font-normal'
              : 'text-left font-medium',
            !isUnlimited && 'tabular-nums',
            !isUnlimited && remaining < 0 && 'text-destructive',
            remaining === 0 && !isUnlimited && 'text-muted-foreground'
          )}
        >
          {isUnlimited ? t('Unlimited') : formattedRemaining}
        </span>
        {props.variant === 'card' && (
          <span className='text-muted-foreground'>{t('Used amount')}</span>
        )}
        <span
          className={cn(
            'text-muted-foreground min-w-0 truncate text-right tabular-nums',
            props.variant === 'card' && 'text-sm leading-5 font-normal'
          )}
        >
          {formattedUsed}
        </span>
      </span>
    </QuotaDetailsPopover>
  )
}
