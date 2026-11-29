export const INVALID_QUOTA_AMOUNT =
  'Enter a valid amount within the supported range'

function decimalParts(
  text: string
): { digits: bigint; exponent: number } | null {
  if (text.length > 128) return null
  const match = /^(\d*)(?:\.(\d*))?(?:e([+-]?\d+))?$/i.exec(text)
  if (!match || !(match[1] || match[2])) return null
  const exponent = Number(match[3] ?? 0) - (match[2]?.length ?? 0)
  if (!Number.isInteger(exponent) || Math.abs(exponent) > 500) return null
  return { digits: BigInt(match[1] + (match[2] ?? '')), exponent }
}

/** Convert decimal money to quota, rounding only for converted currencies. */
export function parseQuotaAmount(
  text: string,
  quotaPerUnit: number,
  exchangeRate?: number
): number {
  const amount = decimalParts(text)
  const unit = decimalParts(String(quotaPerUnit))
  const rate = decimalParts(String(exchangeRate ?? 1))
  if (!amount || !unit?.digits || !rate?.digits) return Number.NaN

  const exponent = amount.exponent + unit.exponent - rate.exponent
  const scale = 10n ** BigInt(Math.abs(exponent))
  let numerator = amount.digits * unit.digits
  let denominator = rate.digits
  if (exponent >= 0) numerator *= scale
  else denominator *= scale

  const remainder = numerator % denominator
  if (exchangeRate === undefined && remainder !== 0n) return Number.NaN
  const quota =
    numerator / denominator + (remainder * 2n >= denominator ? 1n : 0n)
  if (
    quota > BigInt(Number.MAX_SAFE_INTEGER) ||
    (quota === 0n && amount.digits > 0n)
  ) {
    return Number.NaN
  }
  return Number(quota)
}

/** Format a saved quota for editing, retaining exact decimals when they exist. */
export function quotaAmountInput(
  quota: number,
  quotaPerUnit: number,
  exchangeRate?: number
): string {
  if (!Number.isSafeInteger(quota) || quota < 0) return ''
  if (quota === 0) return '0'

  const rate = exchangeRate ?? 1
  const amount = (quota / quotaPerUnit) * rate
  if (!Number.isFinite(amount)) return ''
  const concise = String(Number(amount.toPrecision(15)))
  if (parseQuotaAmount(concise, quotaPerUnit, exchangeRate) === quota) {
    return concise
  }

  const approximate = String(amount)
  if (parseQuotaAmount(approximate, quotaPerUnit, exchangeRate) === quota) {
    return approximate
  }

  // Floating point can lose a quota near MAX_SAFE_INTEGER. Divide the decimal
  // coefficients directly when neither floating-point representation round-trips.
  const unit = decimalParts(String(quotaPerUnit))
  const multiplier = decimalParts(String(rate))
  if (!unit?.digits || !multiplier?.digits) return ''
  const precision = 80
  const numerator = BigInt(quota) * multiplier.digits * 10n ** BigInt(precision)
  if (exchangeRate === undefined && numerator % unit.digits !== 0n) {
    // An existing quota can have a repeating USD amount. Display its
    // approximation while the form continues to hold the original quota.
    return approximate
  }
  const digits = String(numerator / unit.digits)
  const decimalPoint =
    digits.length + multiplier.exponent - unit.exponent - precision
  const significantDigits = digits.replace(/0+$/, '')
  if (decimalPoint > 0 && decimalPoint <= 21) {
    const whole = significantDigits
      .slice(0, decimalPoint)
      .padEnd(decimalPoint, '0')
    const fraction = significantDigits.slice(decimalPoint)
    return fraction ? `${whole}.${fraction}` : whole
  }
  if (decimalPoint <= 0 && decimalPoint > -6) {
    return `0.${'0'.repeat(-decimalPoint)}${significantDigits}`
  }
  return `${significantDigits[0]}.${significantDigits.slice(1) || '0'}e${decimalPoint - 1}`
}
