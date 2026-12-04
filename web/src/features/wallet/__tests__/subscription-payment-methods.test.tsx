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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import type { PlanRecord } from '@/features/subscriptions/types'
import { api } from '@/lib/api'

import { SubscriptionPlansCard } from '../components/subscription-plans-card'
import type { TopupInfo } from '../types'

const plan: PlanRecord = {
  plan: {
    id: 1,
    title: 'Monthly plan',
    price_amount: 10,
    currency: 'USD',
    duration_unit: 'month',
    duration_value: 1,
    quota_reset_period: 'never',
    enabled: true,
    sort_order: 0,
    allow_balance_pay: false,
    allow_wallet_overflow: false,
    max_purchase_per_user: 0,
    total_amount: 500000,
    stripe_price_id: 'price_plan',
    creem_product_id: 'creem_plan',
    waffo_pancake_product_id: 'pancake_plan',
  },
}

const topupInfo: TopupInfo = {
  enable_online_topup: false,
  enable_stripe_topup: true,
  enable_creem_topup: true,
  enable_waffo_pancake_topup: true,
  pay_methods: [],
  min_topup: 1,
  stripe_min_topup: 1,
  amount_options: [],
  discount: {},
}

async function openSubscriptionCheckout(info: TopupInfo) {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/subscription/plans') {
      return { data: { success: true, data: [plan] } }
    }
    if (url === '/api/subscription/self') {
      return {
        data: {
          success: true,
          data: { subscriptions: [], all_subscriptions: [] },
        },
      }
    }
    throw new Error(`Unexpected request: ${url}`)
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <SubscriptionPlansCard topupInfo={info} />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Subscribe Now' }))
  return within(screen.getByRole('dialog'))
}

afterEach(() => vi.restoreAllMocks())

it('uses subscription flags for plan checkout even when wallet top-up availability differs', async () => {
  const checkout = await openSubscriptionCheckout({
    ...topupInfo,
    enable_stripe_topup: false,
    enable_stripe_subscription: true,
    enable_creem_subscription: false,
    enable_waffo_pancake_topup: false,
    enable_waffo_pancake_subscription: true,
  })
  expect(checkout.getByRole('button', { name: 'Stripe' })).toBeVisible()
  expect(
    checkout.queryByRole('button', { name: 'Creem' })
  ).not.toBeInTheDocument()
  expect(checkout.getByRole('button', { name: 'Waffo Pancake' })).toBeVisible()
})

it('uses the older top-up flags when subscription flags are absent', async () => {
  const checkout = await openSubscriptionCheckout(topupInfo)
  for (const name of ['Stripe', 'Creem', 'Waffo Pancake']) {
    expect(checkout.getByRole('button', { name })).toBeVisible()
  }
})
