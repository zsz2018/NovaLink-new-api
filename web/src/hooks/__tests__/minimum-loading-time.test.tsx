import { act, renderHook } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { useMinimumLoadingTime } from '../use-minimum-loading-time'

afterEach(() => {
  vi.useRealTimers()
})

it('holds a short loading indicator for the minimum and restarts it for the next request', () => {
  vi.useFakeTimers()
  const { result, rerender } = renderHook(
    (loading) => useMinimumLoadingTime(loading, 100),
    { initialProps: false }
  )
  expect(result.current).toBe(false)
  rerender(true)
  rerender(false)
  act(() => vi.advanceTimersByTime(80))
  expect(result.current).toBe(true)
  rerender(true)
  rerender(false)
  act(() => vi.advanceTimersByTime(99))
  expect(result.current).toBe(true)
  act(() => vi.advanceTimersByTime(1))
  expect(result.current).toBe(false)
})
