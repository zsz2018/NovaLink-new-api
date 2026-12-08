import type { TFunction } from 'i18next'

import { formatLocalCurrencyAmount } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import type { MonitorProfitRow, MonitorProfitTime } from '../types'

export function formatProfitTime(
  time: MonitorProfitTime,
  locale: Intl.LocalesArgument
): string {
  try {
    const clock = new Intl.DateTimeFormat(locale, {
      timeZone: time.timezone,
      weekday: 'short',
      hour: '2-digit',
      minute: '2-digit',
      hourCycle: 'h23',
    }).format(time.unix * 1_000)
    return `${clock} (${time.timezone})`
  } catch {
    return '—'
  }
}

export function formatProfitAmount(
  value: number | null | undefined,
  currency: string,
  locale: Intl.LocalesArgument
): string {
  if (value == null) return '—'
  const amount = formatLocalCurrencyAmount(value, {
    locale,
    showSymbol: false,
    fullPrecision: true,
  })
  return `${amount} ${currency}`
}

export function formatProfitPercent(
  value: number | null | undefined,
  locale: Intl.LocalesArgument
): string {
  if (value == null) return '—'
  return formatNumber(value, locale, { style: 'percent', fullPrecision: true })
}

export function formatUpstreamProfitTier(
  tier: string | undefined,
  t: TFunction,
  locale: Intl.LocalesArgument
): string | undefined {
  if (tier === 'base') return t('Base tier')
  const threshold = /^(context|input) > (\d+)$/.exec(tier ?? '')
  if (!threshold) return tier
  const tokens = formatNumber(Number(threshold[2]), locale)
  return threshold[1] === 'context'
    ? t('Context > {{tokens}}', { tokens })
    : t('Uncached input > {{tokens}}', { tokens })
}

export function upstreamSelectionKey(
  row: Pick<MonitorProfitRow, 'account_id' | 'upstream_group'>
): string {
  return JSON.stringify([row.account_id, row.upstream_group])
}

export function resolveProfitSelection(
  rows: MonitorProfitRow[],
  localGroup: string,
  upstreamKey: string,
  groups = rows.map((row) => row.local_group)
): { localGroup: string; upstreamKey: string } {
  const group = groups.includes(localGroup) ? localGroup : (groups[0] ?? '')
  const candidates = rows.filter((row) => row.local_group === group)
  let key = ''
  if (candidates.some((row) => upstreamSelectionKey(row) === upstreamKey)) {
    key = upstreamKey
  } else if (candidates[0]) key = upstreamSelectionKey(candidates[0])
  return { localGroup: group, upstreamKey: key }
}

export function profitMargin(
  sample: Pick<MonitorProfitRow, 'margin' | 'operating'>,
  includeOperating: boolean
): number | null {
  return includeOperating ? (sample.operating?.margin ?? null) : sample.margin
}

export function sortProfitRows(
  rows: MonitorProfitRow[],
  order: string,
  includeOperating = false
): MonitorProfitRow[] {
  const direction = order.endsWith('asc') ? 1 : -1
  const value = (row: MonitorProfitRow) => {
    if (order.startsWith('net_profit')) return row.operating?.net_profit ?? null
    if (order.startsWith('cost')) return row.cost
    return profitMargin(row, includeOperating)
  }
  return [...rows].sort((left, right) => {
    const leftValue = value(left)
    const rightValue = value(right)
    if (leftValue === null || !Number.isFinite(leftValue)) {
      return rightValue === null || !Number.isFinite(rightValue) ? 0 : 1
    }
    if (rightValue === null || !Number.isFinite(rightValue)) return -1
    return (leftValue - rightValue) * direction
  })
}

export function hasLossMakingTier(
  row: MonitorProfitRow,
  includeOperating = false
): boolean {
  return [row, ...(row.tier_samples ?? [])].some((sample) => {
    const profit = includeOperating
      ? sample.operating?.net_profit
      : sample.profit
    return profit != null && profit < 0
  })
}

export function summarizeProfit(
  rows: MonitorProfitRow[],
  includeOperating = false
) {
  const known = rows.filter((row) =>
    [row.revenue, row.cost, row.profit].every(
      (value) => value !== null && Number.isFinite(value)
    )
  )
  const revenue = known.reduce((sum, row) => sum + (row.revenue ?? 0), 0)
  const cost = known.reduce((sum, row) => sum + (row.cost ?? 0), 0)
  const profit = known.reduce((sum, row) => sum + (row.profit ?? 0), 0)
  return {
    revenue: known.length ? revenue : null,
    cost: known.length ? cost : null,
    profit: known.length ? profit : null,
    margin: known.length && revenue > 0 ? profit / revenue : null,
    coverage: rows.length ? known.length / rows.length : null,
    lossCount: rows.filter((row) => hasLossMakingTier(row, includeOperating))
      .length,
    estimatedCount: known.filter((row) => row.estimated).length,
    knownCount: known.length,
    totalCount: rows.length,
  }
}
