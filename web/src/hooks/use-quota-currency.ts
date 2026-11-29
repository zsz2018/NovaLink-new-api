import { formatLocalCurrencyAmount, getCurrencyDisplay } from '@/lib/currency'
import { parseQuotaAmount, quotaAmountInput } from '@/lib/quota-amount'
import { useSystemConfigStore } from '@/stores/system-config-store'

/** The current monetary presentation of integer quota, including USD in Token mode. */
export function useQuotaCurrency(quotaPerUnitOverride?: number) {
  const currency = useSystemConfigStore((state) => state.config.currency)
  const { config, meta } = getCurrencyDisplay()
  const quotaPerUnit = quotaPerUnitOverride ?? config.quotaPerUnit
  let exchangeRate: number | undefined
  let unit = 'USD'
  if (currency.quotaDisplayType === 'CNY') {
    unit = 'CNY'
    exchangeRate = currency.usdExchangeRate ?? config.usdExchangeRate
  } else if (meta.kind === 'custom') {
    unit = meta.symbol
    exchangeRate =
      currency.customCurrencyExchangeRate ?? config.customCurrencyExchangeRate
  }
  const rate = exchangeRate ?? 1
  const valid =
    Number.isFinite(rate) &&
    rate > 0 &&
    Number.isFinite(quotaPerUnit) &&
    quotaPerUnit > 0
  const toInput = (quota: number) =>
    valid ? quotaAmountInput(quota, quotaPerUnit, exchangeRate) : ''
  return {
    unit,
    key: JSON.stringify([
      currency.quotaDisplayType,
      unit,
      String(rate),
      String(quotaPerUnit),
    ]),
    format: (quota: number, locale?: string) => {
      const amount = toInput(quota)
      return amount
        ? formatLocalCurrencyAmount(Number(amount), {
            locale,
            fullPrecision: true,
          })
        : '—'
    },
    toInput,
    parse: (text: string) =>
      valid ? parseQuotaAmount(text, quotaPerUnit, exchangeRate) : Number.NaN,
  }
}
