import { useTranslation } from 'react-i18next'

import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { formatProfitAmount, formatProfitPercent } from '../lib/profit'
import type { MonitorOperatingEstimate, MonitorOperatingResult } from '../types'

export function OperatingEstimate(props: {
  estimate: MonitorOperatingEstimate
  result?: MonitorOperatingResult
  currency: string
  compact?: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { estimate } = props
  let status = t('Operating estimate available')
  if (estimate.status === 'partial') status = t('Partial operating estimate')
  if (estimate.status === 'pending') status = t('Operating data needed')
  const cny = (value: number | null) => formatProfitAmount(value, 'CNY', locale)

  return (
    <section
      aria-label={t('Estimated operating net profit')}
      className='space-y-2 rounded-lg border p-3'
    >
      <p className='flex flex-wrap items-baseline gap-x-2 text-sm'>
        <span className='font-medium'>{status}</span>
        <span className='text-muted-foreground text-xs'>
          {t('{{start}} to {{end}} (Beijing time)', {
            start: estimate.start,
            end: estimate.end,
          })}
        </span>
      </p>
      <p className='text-muted-foreground text-xs'>
        {t('{{included}} included · {{excluded}} excluded', {
          included: formatNumber(estimate.included, locale),
          excluded: formatNumber(estimate.excluded, locale),
        })}
      </p>
      {!props.compact && (
        <>
          <dl className='grid gap-2 text-sm sm:grid-cols-2 lg:grid-cols-3'>
            {[
              [
                t('Estimated operating net profit'),
                formatProfitAmount(
                  props.result?.net_profit,
                  props.currency,
                  locale
                ),
              ],
              [
                t('Adjusted operating revenue'),
                formatProfitAmount(
                  props.result?.net_revenue,
                  props.currency,
                  locale
                ),
              ],
              [
                t('Scenario face value'),
                formatProfitAmount(
                  props.result?.nominal_sale,
                  props.currency,
                  locale
                ),
              ],
              [
                t('Operating revenue factor'),
                formatProfitPercent(estimate.factor, locale),
              ],
              [t('Included gross receipts'), cny(estimate.gross_receipts_cny)],
              [t('Paid quota face value'), cny(estimate.paid_face_cny)],
              [t('Issued gift face value'), cny(estimate.gifts_cny)],
              [
                t('Net released commissions'),
                cny(estimate.released_commission_cny),
              ],
              [t('Pending commissions'), cny(estimate.pending_commission_cny)],
              [t('Pending gifts'), cny(estimate.pending_gifts_cny)],
              [
                t('Subscription receipts outside the estimate'),
                cny(estimate.subscription_receipts_cny),
              ],
              [
                estimate.collection_fee_estimated
                  ? t('Estimated collection fees')
                  : t('Collection fees'),
                cny(estimate.collection_fees_cny),
              ],
            ].map(([label, value]) => (
              <div key={label} className='min-w-0'>
                <dt className='text-muted-foreground text-xs'>{label}</dt>
                <dd className='wrap-anywhere tabular-nums'>{value}</dd>
              </div>
            ))}
          </dl>
          {estimate.issues.length > 0 && (
            <ul className='text-muted-foreground list-disc space-y-1 pl-5 text-xs'>
              {estimate.issues.map((issue) => (
                <li key={issue}>{operatingIssue(issue, t)}</li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  )
}

function operatingIssue(
  issue: string,
  t: ReturnType<typeof useTranslation>['t']
) {
  switch (issue) {
    case 'no_paid_face':
      return t('No verified payment with a usable face value')
    case 'unknown_collection_fee':
      return t('Collection fee bearer is unknown')
    case 'invalid_operating_factor':
      return t('Operating revenue factor is unavailable')
    case 'missing_verified_receipt':
      return t('Some payments lack verified receipts')
    case 'unsupported_receipt_currency':
      return t('Some receipt currencies are unsupported')
    case 'missing_paid_face':
      return t('Some payments lack a verified quota face value')
    case 'redemption_cash_unknown':
      return t('Redeemed codes are valued at face value')
    case 'subscription_face_unknown':
      return t('Subscription quota face value is unavailable')
    case 'gift_history_unknown':
      return t('Historical gift records are incomplete')
    case 'commission_history_unknown':
      return t('Historical commission records are incomplete')
    case 'cash_refund_coverage_unknown':
      return t('Cash refund records are unavailable')
    case 'cash_refund_amount_unknown':
      return t('Some quota refunds lack a verified cash amount')
    case 'payment_fee_coverage_unknown':
      return t('Actual payment fees are unavailable')
    case 'quota_face_unavailable':
      return t('Quota face value cannot be converted to CNY')
    default:
      return t('Some operating records are incomplete')
  }
}
