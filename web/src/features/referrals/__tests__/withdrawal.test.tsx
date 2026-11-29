import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { ReferralWithdrawalDialog } from '../components/withdrawal-dialog'
import { withdrawalActions } from '../lib/withdrawal'
import type { ReferralSelf, UserWithdrawal } from '../types'

export function referralSelf(): ReferralSelf {
  return {
    commission_basis: 'purchase',
    account: {
      user_id: 12,
      available_quota: 5000000,
      frozen_quota: 0,
      earned_quota: 5000000,
      transferred_quota: 0,
      paid_quota: 0,
      recovery_quota: 0,
    },
    policy: {
      enabled: true,
      min_quota: 500000,
      max_quota: 2000000,
      amount_options: [500000, 1000000],
      allow_custom_amount: false,
    },
    exchange_rate: '7.123456',
    quota_per_unit: 500000,
    pending_quota: 0,
  }
}

const clients: QueryClient[] = []
afterEach(() => {
  clients.forEach((client) => client.clear())
  clients.length = 0
})
function dialog(data = referralSelf()) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  return render(
    <QueryClientProvider client={client}>
      <ReferralWithdrawalDialog data={data} onClose={() => {}} />
    </QueryClientProvider>
  )
}

it('requires a fresh server quote for the selected preset and shows exact CNY with frozen payee details before submission', async () => {
  const post = vi.spyOn(api, 'post').mockImplementation(async (url, body) => {
    if (url === '/api/user/referral/quote') {
      return {
        data: {
          success: true,
          data: {
            quota: (body as { quota: number }).quota,
            amount_cny: '7.123456000000000001',
            exchange_rate: '7.123456',
            config_version: 7,
          },
        },
      }
    }
    throw new Error('Review must not submit')
  })
  dialog()
  expect(
    screen.queryByLabelText('Withdrawal amount (USD)')
  ).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: '$1' }))
  fireEvent.change(screen.getByLabelText('Payee name'), {
    target: { value: '张三' },
  })
  fireEvent.change(screen.getByLabelText('Payee account'), {
    target: { value: 'payee@example.com' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }))
  expect(await screen.findByText('7.123456000000000001 CNY')).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: 'Review withdrawal' }))
  const confirmation = await screen.findByRole('alertdialog')
  expect(within(confirmation).getByText('payee@example.com')).toBeVisible()
  expect(within(confirmation).getByText('张三')).toBeVisible()
  expect(
    within(confirmation).getByText('7.123456000000000001 CNY')
  ).toBeVisible()
  expect(post).toHaveBeenCalledTimes(1)
})

it('discards a quote when the amount changes and prevents review until a new quote arrives', async () => {
  vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        quota: 500000,
        amount_cny: '7.12',
        exchange_rate: '7.12',
        config_version: 7,
      },
    },
  })
  dialog()
  fireEvent.click(screen.getByRole('button', { name: '$1' }))
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }))
  await screen.findByText('7.12 CNY')
  fireEvent.click(screen.getByRole('button', { name: '$2' }))
  expect(screen.queryByText('7.12 CNY')).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Review withdrawal' })
  ).toBeDisabled()
})

it('requests a new quote when returning to the original preset or reopening the dialog', async () => {
  const post = vi.spyOn(api, 'post')
  for (const amount_cny of ['7.11', '7.12', '7.13']) {
    post.mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          quota: 500_000,
          amount_cny,
          exchange_rate: amount_cny,
          config_version: 7,
        },
      },
    })
  }
  const client = new QueryClient()
  clients.push(client)
  const data = referralSelf()
  const view = render(
    <QueryClientProvider client={client}>
      <ReferralWithdrawalDialog data={data} onClose={() => {}} />
    </QueryClientProvider>
  )
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }))
  expect(await screen.findByText('7.11 CNY')).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: '$2' }))
  fireEvent.click(screen.getByRole('button', { name: '$1' }))
  expect(screen.queryByText('7.11 CNY')).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }))
  expect(await screen.findByText('7.12 CNY')).toBeVisible()
  view.rerender(
    <QueryClientProvider client={client}>{null}</QueryClientProvider>
  )
  view.rerender(
    <QueryClientProvider client={client}>
      <ReferralWithdrawalDialog data={data} onClose={() => {}} />
    </QueryClientProvider>
  )
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }))
  expect(await screen.findByText('7.13 CNY')).toBeVisible()
  expect(post).toHaveBeenCalledTimes(3)
})

it('converts custom input with the referral quota rate and preserves its quota through a rate change', async () => {
  const original = useSystemConfigStore.getState().config
  const currency = {
    ...DEFAULT_CURRENCY_CONFIG,
    quotaDisplayType: 'CUSTOM' as const,
    customCurrencySymbol: 'PTS',
    customCurrencyExchangeRate: 4,
  }
  useSystemConfigStore.getState().setConfig({ currency })
  const data = referralSelf()
  data.quota_per_unit = 250_000
  data.policy.allow_custom_amount = true
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        quota: 625_000,
        amount_cny: '17.809999999',
        exchange_rate: '7.123456',
        config_version: 7,
      },
    },
  })
  try {
    dialog(data)
    const preset = screen.getByRole('button', { name: 'PTS 8' })
    expect(preset).toHaveAttribute('aria-pressed', 'true')
    const input = screen.getByLabelText('Withdrawal amount (PTS)')
    expect(input).toHaveValue(8)
    fireEvent.change(input, { target: { value: '0.0000001' } })
    expect(input).toHaveAccessibleDescription(
      'Enter a valid amount within the supported range'
    )
    fireEvent.change(input, { target: { value: '10.000' } })
    act(() => {
      useSystemConfigStore.getState().setConfig({
        currency: {
          ...currency,
          customCurrencySymbol: 'CR',
          customCurrencyExchangeRate: 6,
        },
      })
    })
    expect(screen.getByLabelText('Withdrawal amount (CR)')).toHaveValue(15)
    fireEvent.click(
      screen.getByRole('button', { name: 'Get withdrawal quote' })
    )
    expect(await screen.findByText('17.809999999 CNY')).toBeVisible()
    expect(screen.getByText('CR 15')).toBeVisible()
    expect(post).toHaveBeenCalledWith(
      '/api/user/referral/quote',
      { quota: 625_000 },
      expect.anything()
    )
    fireEvent.change(screen.getByLabelText('Payee name'), {
      target: { value: '张三' },
    })
    fireEvent.change(screen.getByLabelText('Payee account'), {
      target: { value: 'payee@example.com' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Review withdrawal' }))
    const confirmation = await screen.findByRole('alertdialog')
    expect(within(confirmation).getByText('CR 15')).toBeVisible()
    expect(within(confirmation).getByText('17.809999999 CNY')).toBeVisible()
  } finally {
    useSystemConfigStore.getState().setConfig(original)
  }
})

it('disables a closed withdrawal policy and exposes invalid custom quotas accessibly', async () => {
  const data = referralSelf()
  data.policy.enabled = false
  data.policy.allow_custom_amount = true
  dialog(data)
  fireEvent.change(screen.getByLabelText('Withdrawal amount (USD)'), {
    target: { value: '0.5' },
  })
  await waitFor(() =>
    expect(screen.getByLabelText('Withdrawal amount (USD)')).toHaveAttribute(
      'aria-invalid',
      'true'
    )
  )
  expect(
    screen.getByRole('button', { name: 'Get withdrawal quote' })
  ).toBeDisabled()
  expect(screen.getByText('Withdrawals are currently disabled')).toBeVisible()
})

it('stops on a changed policy and requires an explicit new quote before another review', async () => {
  const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url.endsWith('/quote')) {
      return {
        data: {
          success: true,
          data: {
            quota: 500000,
            amount_cny: '7.12',
            exchange_rate: '7.12',
            config_version: 7,
          },
        },
      }
    }
    return { data: { success: false, status: 409, message: 'Policy changed' } }
  })
  dialog()
  fireEvent.change(screen.getByLabelText('Payee name'), {
    target: { value: '张三' },
  })
  fireEvent.change(screen.getByLabelText('Payee account'), {
    target: { value: 'person@example.com' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }))
  await screen.findByText('7.12 CNY')
  fireEvent.click(screen.getByRole('button', { name: 'Review withdrawal' }))
  const confirmation = await screen.findByRole('alertdialog')
  fireEvent.click(
    within(confirmation).getByRole('button', { name: 'Verify and apply' })
  )
  expect(await within(confirmation).findByText('Policy changed')).toBeVisible()
  expect(
    within(confirmation).getByRole('button', { name: 'Verify and apply' })
  ).toBeDisabled()
  expect(post).toHaveBeenCalledWith(
    '/api/user/referral/verification',
    {
      kind: 'create',
      request: {
        quota: 500_000,
        amount_cny: '7.12',
        exchange_rate: '7.12',
        config_version: 7,
        request_id: expect.any(String),
        method: 'alipay',
        payee_name: '张三',
        payee_account: 'person@example.com',
      },
    },
    expect.anything()
  )
  expect(post.mock.calls.some(([url]) => url.endsWith('/changes'))).toBe(false)
  fireEvent.click(within(confirmation).getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  )
  fireEvent.click(screen.getByRole('button', { name: 'Get withdrawal quote' }))
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Review withdrawal' })
    ).toBeEnabled()
  )
  expect(
    post.mock.calls.filter(([url]) => url.endsWith('/verification'))
  ).toHaveLength(1)
})

it('only lets the assigned root pay or reject a claimed request and requires a fresh pending state to claim', () => {
  const withdrawal = { status: 'pending', assigned_to: 0 } as UserWithdrawal
  expect(withdrawalActions(withdrawal, { id: 1, role: 10 })).toEqual([])
  expect(withdrawalActions(withdrawal, { id: 1, role: 100 })).toEqual(['claim'])
  withdrawal.status = 'paying'
  withdrawal.assigned_to = 1
  expect(withdrawalActions(withdrawal, { id: 1, role: 100 })).toEqual([
    'pay',
    'reject',
  ])
  expect(withdrawalActions(withdrawal, { id: 2, role: 100 })).toEqual([])
  withdrawal.status = 'paid'
  expect(withdrawalActions(withdrawal, { id: 1, role: 100 })).toEqual([])
})

it('keeps USD denominations and the original preset quota when wallet display uses tokens', async () => {
  const original = useSystemConfigStore.getState().config
  useSystemConfigStore.getState().setConfig({
    currency: { ...original.currency, quotaDisplayType: 'TOKENS' },
  })
  const data = referralSelf()
  data.quota_per_unit = 300_000
  data.policy.amount_options = [500_001]
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        quota: 500_001,
        amount_cny: '11.87',
        exchange_rate: '7.123456',
        config_version: 7,
      },
    },
  })
  try {
    dialog(data)
    expect(screen.getByRole('button', { name: /^\$1\.66667/ })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    fireEvent.click(
      screen.getByRole('button', { name: 'Get withdrawal quote' })
    )
    expect(await screen.findByText('11.87 CNY')).toBeVisible()
    expect(post).toHaveBeenCalledWith(
      '/api/user/referral/quote',
      { quota: 500_001 },
      expect.anything()
    )
  } finally {
    useSystemConfigStore.getState().setConfig(original)
  }
})
