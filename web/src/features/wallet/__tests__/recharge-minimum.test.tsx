/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { expect, it, vi } from 'vitest'

import { creditSelf } from '@/features/user-operations/__tests__/fixtures'
import { api } from '@/lib/api'

import { RechargeFormCard } from '../components/recharge-form-card'
import { Wallet } from '../index'
import {
  getDefaultPaymentType,
  getLowestTopupAmount,
  getPaymentMinimum,
} from '../lib/payment'

it('enables lower-minimum channels without enabling Official Alipay below its own minimum', async () => {
  const i18n = createInstance()
  await i18n
    .use(initReactI18next)
    .init({ lng: 'en', resources: { en: { translation: {} } } })
  const select = vi.fn()
  const stripe = { type: 'stripe', name: 'Stripe' }
  const pancake = { type: 'waffo_pancake', name: 'Pancake', min_topup: 500000 }
  render(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        topupInfo={{
          enable_online_topup: true,
          min_topup: 2500000,
          epay_pay_methods: [{ type: 'alipay', name: 'Alipay channel' }],
          enable_alipay_direct: true,
          alipay_direct_min_topup: 1000000,
          enable_stripe_topup: true,
          stripe_min_topup: 750000,
          enable_waffo_pancake_topup: true,
          waffo_pancake_min_topup: 500000,
          pay_methods: [stripe, pancake],
          amount_options: [],
          discount: {},
        }}
        presetAmounts={[]}
        selectedPreset={null}
        topupAmount={750000}
        paymentAmount={1.5}
        calculating={false}
        paymentLoading={null}
        redemptionCode=''
        redeeming={false}
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
        onPaymentMethodSelect={select}
        onRedemptionCodeChange={vi.fn()}
        onRedeem={vi.fn()}
      />
    </I18nextProvider>
  )
  expect(screen.getByRole('button', { name: /Alipay/ })).toBeDisabled()
  expect(screen.getByRole('spinbutton')).toHaveAttribute('min', '500000')
  fireEvent.click(screen.getByRole('button', { name: /Stripe/ }))
  expect(select).toHaveBeenCalledWith(stripe)
  fireEvent.click(screen.getByRole('button', { name: /Pancake/ }))
  expect(select).toHaveBeenCalledWith(pancake)
})

it('quotes an eligible method and preserves higher per-method minima', () => {
  const method = { type: 'alipay', name: 'Alipay', min_topup: 30 }
  const info = {
    enable_online_topup: true,
    min_topup: 10,
    enable_stripe_topup: true,
    stripe_min_topup: 5,
    epay_pay_methods: [method],
    pay_methods: [{ type: 'stripe', name: 'Stripe' }],
    amount_options: [],
    discount: {},
  }
  expect(getLowestTopupAmount(info)).toBe(5)
  expect(getPaymentMinimum(info, method)).toBe(30)
  expect(getDefaultPaymentType(info, 4)).toBeUndefined()
  expect(getDefaultPaymentType(info, 10)).toBe('stripe')
  expect(getDefaultPaymentType(info, 30)).toBe('alipay')
})

it('uses the separate Waffo buttons for amounts below the default minimum', () => {
  const info = {
    enable_online_topup: true,
    min_topup: 30,
    enable_stripe_topup: false,
    stripe_min_topup: 1,
    enable_waffo_topup: true,
    waffo_min_topup: 3,
    waffo_pay_methods: [{ name: 'Bank' }],
    epay_pay_methods: [{ type: 'alipay', name: 'Alipay' }],
    pay_methods: [],
    amount_options: [],
    discount: {},
  }
  expect(getDefaultPaymentType(info, 3)).toBe('waffo')
  expect(getDefaultPaymentType(info, 2)).toBeUndefined()
})

it('requires a successful Stripe quote before confirming a preset below the Epay minimum', async ({
  onTestFinished,
}) => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    let data: unknown = {}
    if (url === '/api/user/topup/info') {
      data = {
        enable_online_topup: true,
        min_topup: 10,
        epay_pay_methods: [{ type: 'alipay', name: 'Alipay channel' }],
        enable_stripe_topup: true,
        stripe_min_topup: 5,
        pay_methods: [{ type: 'stripe', name: 'Stripe' }],
        amount_options: [5],
        custom_amount: { enabled: false, min: 1, max: 0 },
        discount: {},
      }
    } else if (url === '/api/subscription/plans') {
      data = []
    } else if (url === '/api/user/aff') {
      data = 'wallet-quote-test'
    } else if (url === '/api/user/credit') {
      data = creditSelf()
    } else if (url === '/api/user/referral') {
      data = {
        commission_basis: 'off',
        account: { available_quota: 0, recovery_quota: 0 },
        policy: { enabled: false },
      }
    }
    return { data: { success: true, data } }
  })
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce({ data: { message: 'success', data: '2' } })
    .mockResolvedValueOnce({
      data: { message: 'error', data: 'Quote unavailable' },
    })
    .mockResolvedValueOnce({ data: { message: 'success', data: '2.5' } })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  onTestFinished(() => {
    client.clear()
    get.mockRestore()
    post.mockRestore()
  })
  render(
    <QueryClientProvider client={client}>
      <Wallet />
    </QueryClientProvider>
  )

  fireEvent.click(await screen.findByRole('button', { name: /^5\b/ }))
  const stripe = screen.getByRole('button', { name: 'Stripe' })
  expect(stripe).toBeEnabled()
  expect(screen.getByRole('button', { name: /^Epay\./ })).toBeDisabled()
  fireEvent.click(stripe)
  await waitFor(() => expect(stripe).toBeEnabled())
  expect(
    screen.queryByRole('alertdialog', { name: 'Confirm Payment' })
  ).not.toBeInTheDocument()

  fireEvent.click(stripe)
  const dialog = await screen.findByRole('alertdialog', {
    name: 'Confirm Payment',
  })
  expect(
    within(dialog).getByRole('button', { name: 'Confirm Payment' })
  ).toBeEnabled()
  expect(post.mock.calls.map(([url, body]) => [url, body])).toEqual(
    Array.from({ length: 3 }, () => ['/api/user/stripe/amount', { amount: 5 }])
  )
})
