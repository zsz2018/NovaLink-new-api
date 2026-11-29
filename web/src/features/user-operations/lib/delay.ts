export const SECONDS_PER_MINUTE = 60
export const WHOLE_MINUTES_ERROR = 'Use whole minutes for new or changed delays'

/** Format saved durations without discarding fractional-minute legacy values. */
export function formatPolicyDelay(seconds: number, locale?: string): string {
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor((seconds % 3600) / SECONDS_PER_MINUTE)
  const remainder = seconds % SECONDS_PER_MINUTE
  const parts: string[] = []
  if (hours > 0) {
    parts.push(
      new Intl.NumberFormat(locale, { style: 'unit', unit: 'hour' }).format(
        hours
      )
    )
  }
  if (minutes > 0 || seconds === 0) {
    parts.push(
      new Intl.NumberFormat(locale, { style: 'unit', unit: 'minute' }).format(
        minutes
      )
    )
  }
  if (remainder > 0) {
    parts.push(
      new Intl.NumberFormat(locale, { style: 'unit', unit: 'second' }).format(
        remainder
      )
    )
  }
  return parts.join(' ')
}
