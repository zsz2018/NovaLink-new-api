import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { AlipayDirectDialog } from '../components/dialogs/alipay-direct-dialog'
import { useAlipayDirect } from '../hooks/use-alipay-direct'

const url = 'https://openapi.alipay.com/gateway.do?sign=checkout'
const trade = 'alipay-local-trade'
const order = {
  trade_no: trade,
  status: 'pending',
  amount_fen: 730,
  mode: 'page',
  expires_at: Math.floor(Date.now() / 1000) + 300,
}

function Checkout(props: { returnTrade?: string }) {
  const payment = useAlipayDirect(props.returnTrade, () => undefined, 123)
  return (
    <>
      <button type='button' onClick={() => payment.show({ amount: 1 })}>
        Wallet checkout
      </button>
      <button
        type='button'
        onClick={() => payment.show({ plan_id: 8 })}
        disabled={payment.locked}
      >
        Plan checkout
      </button>
      {payment.trade && (
        <button type='button' onClick={() => payment.show()}>
          Track order
        </button>
      )}
      <AlipayDirectDialog payment={payment} />
    </>
  )
}

function renderCheckout(returnTrade?: string) {
  return render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <Checkout returnTrade={returnTrade} />
    </QueryClientProvider>
  )
}

afterEach(() => {
  sessionStorage.clear()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

it('removes the continue action when a pending checkout expires before the next poll', async () => {
  vi.useFakeTimers({ now: 1700000000000 })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { ...order, expires_at: 1700000002 } },
  })
  renderCheckout(trade)
  await act(() => vi.advanceTimersByTimeAsync(100))
  expect(screen.getByRole('button', { name: 'Continue payment' })).toBeVisible()
  await act(() => vi.advanceTimersByTimeAsync(1900))
  expect(screen.getByText(/Checkout expired/)).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Continue payment' })).toBeNull()
})

it('requires confirming the quoted CNY amount and retries an ambiguous checkout with the same request', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (endpoint: string) => ({
    data: {
      success: true,
      data: endpoint.endsWith('/quote')
        ? { amount_fen: 730, currency: 'CNY' }
        : order,
    },
  }))
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValueOnce(new Error('Connection lost'))
    .mockResolvedValue({
      data: { success: true, data: { ...order, checkout_url: url } },
    })
  const user = userEvent.setup()
  renderCheckout()
  await user.click(screen.getByRole('button', { name: 'Wallet checkout' }))
  await screen.findByText(/7\.30/)
  expect(post).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Confirm Payment' }))
  await screen.findByText('Connection lost')
  await user.click(screen.getByRole('button', { name: 'Retry checkout' }))
  expect(
    await screen.findByRole('link', { name: 'Open Alipay checkout' })
  ).toHaveAttribute('href', url)
  expect(post).toHaveBeenNthCalledWith(
    1,
    '/api/user/alipay-direct/pay',
    expect.objectContaining({
      amount: 1,
      amount_fen: 730,
      request_id: expect.any(String),
    })
  )
  expect(post.mock.calls[1][1]).toEqual(post.mock.calls[0][1])
})

it('opens a return order and refreshes its status without starting another checkout', async () => {
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: order } })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { ...order, status: 'paid' } },
  })
  const user = userEvent.setup()
  renderCheckout(trade)
  expect(await screen.findByText('Awaiting payment')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Confirm Payment' })
  ).not.toBeInTheDocument()
  await user.click(
    screen.getByRole('button', { name: 'Refresh payment status' })
  )
  expect(
    await screen.findByText('Payment received. Awaiting delivery.')
  ).toBeVisible()
  expect(get).toHaveBeenCalledWith(`/api/user/alipay-direct/orders/${trade}`)
  expect(post).toHaveBeenCalledWith(
    `/api/user/alipay-direct/orders/${trade}/refresh`
  )
})

it('continues the same saved order after reload by requesting fresh checkout material', async () => {
  sessionStorage.setItem('alipay-direct-order:123', trade)
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: order },
  })
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { ...order, checkout_url: url } },
  })
  const user = userEvent.setup()
  renderCheckout()
  await user.click(screen.getByRole('button', { name: 'Track order' }))
  expect(await screen.findByText('Awaiting payment')).toBeVisible()
  expect(
    screen.queryByRole('link', { name: 'Open Alipay checkout' })
  ).not.toBeInTheDocument()
  expect(post).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Continue payment' }))
  expect(
    await screen.findByRole('link', { name: 'Open Alipay checkout' })
  ).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    `/api/user/alipay-direct/orders/${trade}/checkout`
  )
  await user.click(screen.getByRole('button', { name: 'Close' }))
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Plan checkout' })).toBeDisabled()
  )
})
