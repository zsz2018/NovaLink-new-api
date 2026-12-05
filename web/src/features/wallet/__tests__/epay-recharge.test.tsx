import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { EpayRechargeDialog } from '../components/dialogs/epay-recharge-dialog'
import type { TopupInfo } from '../types'

const info: TopupInfo = {
  enable_online_topup: true,
  enable_stripe_topup: false,
  pay_methods: [],
  min_topup: 1,
  stripe_min_topup: 5,
  amount_options: [],
  discount: {},
  epay_pay_methods: [
    { type: 'alipay', name: 'Wallet channel' },
    { type: 'wxpay', name: 'Second channel', min_topup: 10 },
  ],
}

afterEach(() => vi.restoreAllMocks())

it('shows configured channel icons alongside their accessible names', async () => {
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { message: 'success', data: '7.30' },
  })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <EpayRechargeDialog
        info={{
          ...info,
          epay_pay_methods: [
            { type: 'alipay', name: 'Alipay channel', icon: 'SiAlipay' },
            { type: 'wxpay', name: 'WeChat channel', icon: 'SiWechat' },
          ],
        }}
        initialAmount={1}
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />
    </QueryClientProvider>
  )

  for (const name of ['Alipay channel', 'WeChat channel']) {
    const icon = (await screen.findByTitle(name)).closest('svg')
    expect(icon).toBeVisible()
    expect(icon?.closest('label')).toContainElement(
      screen.getByRole('radio', { name })
    )
  }
})

it('selects the only eligible channel and discards the old quote after changing the amount', async () => {
  const request = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { message: 'success', data: '7.30' } })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <EpayRechargeDialog
        info={info}
        initialAmount={1}
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />
    </QueryClientProvider>
  )
  expect(screen.getByRole('radio', { name: 'Wallet channel' })).toBeChecked()
  expect(screen.getByRole('radio', { name: /Second channel/ })).toHaveAttribute(
    'aria-disabled',
    'true'
  )
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Confirm Payment' })
    ).toBeEnabled()
  )
  const amount = screen.getByRole('spinbutton', { name: 'Topup Amount' })
  await user.clear(amount)
  await user.type(amount, '10')
  expect(
    screen.getByRole('radio', { name: 'Wallet channel' })
  ).not.toBeChecked()
  expect(
    screen.getByRole('radio', { name: 'Second channel' })
  ).not.toHaveAttribute('aria-disabled', 'true')
  expect(screen.getByRole('button', { name: 'Confirm Payment' })).toBeDisabled()
  expect(request).toHaveBeenCalledWith(
    '/api/user/amount',
    { amount: 1 },
    expect.any(Object)
  )
})

it('keeps confirmation disabled when its quote fails', async () => {
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { message: 'error', data: 'not available' },
  })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <EpayRechargeDialog
        info={info}
        initialAmount={1}
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />
    </QueryClientProvider>
  )
  expect(
    await screen.findByText('Could not get a payment quote.')
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Confirm Payment' })).toBeDisabled()
})

it('keeps the selected preset read-only when custom top-ups are disabled', async () => {
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { message: 'success', data: '7.30' },
  })
  const presetOnly = {
    ...info,
    amount_options: [1],
    custom_amount: { enabled: false, min: 1, max: 0 },
  }
  render(
    <QueryClientProvider client={new QueryClient()}>
      <EpayRechargeDialog
        info={presetOnly}
        initialAmount={1}
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />
    </QueryClientProvider>
  )
  expect(screen.queryByRole('spinbutton')).not.toBeInTheDocument()
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Confirm Payment' })
    ).toBeEnabled()
  )
})

it('blocks quotes outside the custom range while accepting a preset outside that range', async () => {
  const request = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { message: 'success', data: '7.30' } })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <EpayRechargeDialog
        info={{
          ...info,
          custom_amount: { enabled: true, min: 3, max: 5 },
          amount_options: [1],
        }}
        initialAmount={1}
        onOpenChange={() => undefined}
        onSuccess={() => undefined}
      />
    </QueryClientProvider>
  )
  const confirm = screen.getByRole('button', { name: 'Confirm Payment' })
  await waitFor(() => expect(confirm).toBeEnabled())
  const amount = screen.getByRole('spinbutton', { name: 'Topup Amount' })
  await user.clear(amount)
  await user.type(amount, '6')
  expect(confirm).toBeDisabled()
  expect(screen.getByRole('alert')).toHaveTextContent(
    'within the custom top-up limits'
  )
  expect(request).toHaveBeenCalledTimes(1)
})
