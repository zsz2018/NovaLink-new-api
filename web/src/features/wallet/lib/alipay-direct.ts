import { useTranslation } from 'react-i18next'

import type { AlipayStatus } from '../alipay-direct-api'

export function formatAlipayAmount(amountFen: number, locale?: string): string {
  return new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'CNY',
  }).format(amountFen / 100)
}

export function useAlipayStatusLabel(): (status: AlipayStatus) => string {
  const { t } = useTranslation()
  return (status) => {
    switch (status) {
      case 'pending':
        return t('Awaiting payment')
      case 'paid':
        return t('Payment received. Awaiting delivery.')
      case 'complete':
        return t('Payment complete')
      case 'closed':
        return t('Order closed')
      case 'review':
        return t('Order requires review')
    }
  }
}
