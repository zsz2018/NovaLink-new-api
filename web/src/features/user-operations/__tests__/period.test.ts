import { describe, expect, it } from 'vitest'

import { operationsRange } from '../lib/period'

describe('operations date ranges', () => {
  const now = new Date(2026, 10, 26, 12, 30)
  it('starts the current week on Monday and sends minutes east of UTC', () => {
    expect(operationsRange('week', now)).toEqual({
      start: new Date(2026, 10, 23).getTime() / 1000,
      end: new Date(2026, 10, 26, 13, 30).getTime() / 1000,
      timezone_offset: -now.getTimezoneOffset(),
    })
  })
  it('extends automatic end times across midnight without moving the start or mutating now', () => {
    const late = new Date(2026, 11, 31, 23, 30, 15)
    expect(operationsRange('today', late)).toEqual({
      start: new Date(2026, 11, 31).getTime() / 1000,
      end: new Date(2027, 0, 1, 0, 30, 15).getTime() / 1000,
      timezone_offset: -late.getTimezoneOffset(),
    })
    expect(late).toEqual(new Date(2026, 11, 31, 23, 30, 15))
  })
  it('preserves confirmed custom times with an exclusive API end boundary', () => {
    expect(
      operationsRange(
        'custom',
        now,
        new Date(2026, 10, 1, 8, 15, 30),
        new Date(2026, 10, 26, 23, 59, 59)
      )
    ).toEqual({
      start: new Date(2026, 10, 1, 8, 15, 30).getTime() / 1000,
      end: new Date(2026, 10, 26, 23, 59, 59).getTime() / 1000,
      timezone_offset: -now.getTimezoneOffset(),
    })
  })
  it('treats a next-day midnight end as the full previous day without adding another day', () => {
    expect(
      operationsRange(
        'custom',
        now,
        new Date(2026, 10, 26),
        new Date(2026, 10, 27)
      )
    ).toMatchObject({
      start: new Date(2026, 10, 26).getTime() / 1000,
      end: new Date(2026, 10, 27).getTime() / 1000,
    })
  })
  it('rejects missing, invalid, equal, reversed and overly long custom ranges', () => {
    expect(operationsRange('custom', now)).toBeNull()
    expect(operationsRange('custom', now, new Date(2026, 10, 1))).toBeNull()
    expect(operationsRange('custom', now, new Date('invalid'), now)).toBeNull()
    expect(operationsRange('custom', now, now, now)).toBeNull()
    expect(
      operationsRange(
        'custom',
        now,
        new Date(2026, 10, 26),
        new Date(2026, 10, 1)
      )
    ).toBeNull()
    expect(operationsRange('custom', now, new Date(2020, 0, 1), now)).toBeNull()
  })
})
