import { useTranslation } from 'react-i18next'

import { useQuotaCurrency } from '@/hooks/use-quota-currency'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import type { WithdrawalQuote } from '../types'

export function WithdrawalSummary(props: {
  showSiteCurrency?: boolean
  quotaPerUnit?: number
  data: WithdrawalQuote & {
    method?: 'alipay' | 'wechat'
    payee_name?: string
    payee_account?: string
  }
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const currency = useQuotaCurrency(props.quotaPerUnit)
  const data = props.data
  return (
    <dl className='grid min-w-0 gap-2 text-sm [overflow-wrap:anywhere]'>
      <div>
        <dt className='text-muted-foreground'>
          {props.showSiteCurrency
            ? t('Withdrawal amount ({{unit}})', { unit: currency.unit })
            : t('Earnings quota')}
        </dt>
        <dd>
          {props.showSiteCurrency ? (
            currency.format(data.quota, locale)
          ) : (
            <>
              {formatNumber(data.quota, locale)} ·{' '}
              {formatQuotaWithCurrency(data.quota, {
                locale,
                fullPrecision: true,
              })}
            </>
          )}
        </dd>
      </div>
      <div>
        <dt className='text-muted-foreground'>{t('Withdrawal amount')}</dt>
        <dd className='font-semibold tabular-nums'>{data.amount_cny} CNY</dd>
      </div>
      <div>
        <dt className='text-muted-foreground'>{t('USD/CNY exchange rate')}</dt>
        <dd>{data.exchange_rate}</dd>
      </div>
      <div>
        <dt className='text-muted-foreground'>{t('Policy version')}</dt>
        <dd>{formatNumber(data.config_version, locale)}</dd>
      </div>
      {data.method && (
        <div>
          <dt className='text-muted-foreground'>{t('Payment method')}</dt>
          <dd>{data.method === 'alipay' ? t('Alipay') : t('WeChat Pay')}</dd>
        </div>
      )}
      {data.payee_name && (
        <div>
          <dt className='text-muted-foreground'>{t('Payee name')}</dt>
          <dd>{data.payee_name}</dd>
        </div>
      )}
      {data.payee_account && (
        <div>
          <dt className='text-muted-foreground'>{t('Payee account')}</dt>
          <dd>{data.payee_account}</dd>
        </div>
      )}
    </dl>
  )
}
