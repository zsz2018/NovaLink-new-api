import type { OperationsRange } from '../types'

export type OperationsPeriod =
  | 'today'
  | 'week'
  | 'month'
  | 'quarter'
  | 'half'
  | 'year'
  | 'custom'

/** API offsets are minutes east of UTC, opposite to Date.getTimezoneOffset(). */
export function operationsRange(
  period: OperationsPeriod,
  now: Date,
  customStart?: Date,
  customEnd?: Date
): OperationsRange | null {
  let start = new Date(now.getFullYear(), now.getMonth(), now.getDate())
  // Match usage logs: automatic ranges extend one hour beyond now.
  let end = new Date(now.getTime() + 3600 * 1000)
  switch (period) {
    case 'week':
      start.setDate(start.getDate() - ((start.getDay() + 6) % 7))
      break
    case 'month':
      start.setDate(1)
      break
    case 'quarter':
      start = new Date(now.getFullYear(), now.getMonth() - 2, 1)
      break
    case 'half':
      start = new Date(now.getFullYear(), now.getMonth() - 5, 1)
      break
    case 'year':
      start = new Date(now.getFullYear(), 0, 1)
      break
    case 'custom': {
      if (!customStart || !customEnd) return null
      start = customStart
      end = customEnd
      break
    }
  }
  const startSeconds = Math.floor(start.getTime() / 1000)
  const endSeconds = Math.floor(end.getTime() / 1000)
  if (
    !Number.isFinite(startSeconds) ||
    !Number.isFinite(endSeconds) ||
    startSeconds < 0 ||
    endSeconds <= startSeconds ||
    endSeconds - startSeconds > 732 * 86400
  ) {
    return null
  }
  return {
    start: startSeconds,
    end: endSeconds,
    timezone_offset: -now.getTimezoneOffset(),
  }
}
