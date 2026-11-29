import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { creditSelf } from '@/features/user-operations/__tests__/fixtures'
import { AffiliateRewardsCard } from '@/features/wallet/components/affiliate-rewards-card'

import {
  PurchaseEarningsActions,
  PurchaseEarningsSummary,
} from '../components/purchase-earnings-card'
import type { ReferralMode, ReferralSelf } from '../types'

const clients: QueryClient[] = []
const cashbackExplanation =
  'Top-up commission is calculated on the amount credited from eligible invitee top-ups'
const transferExplanation =
  'Transferred earnings become wallet balance and can no longer be withdrawn'
const disabledExplanation = 'Withdrawals are currently disabled'

afterEach(() => {
  clients.forEach((client) => client.clear())
  clients.length = 0
})

function renderEarnings(enabled = false, mode: ReferralMode = 'purchase') {
  const data: ReferralSelf = {
    commission_basis: mode,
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
      enabled,
      min_quota: 500000,
      max_quota: 2000000,
      amount_options: [500000, 1000000],
      allow_custom_amount: false,
    },
    exchange_rate: '7.123456',
    quota_per_unit: 500000,
    pending_quota: 0,
  }
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  clients.push(client)
  client.setQueryData(['user', 'referral', 'account'], data)
  client.setQueryData(['user-credit', 'self'], creditSelf())
  render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <AffiliateRewardsCard
          user={null}
          affiliateLink='https://example.test/signup?aff=code'
          onTransfer={() => {}}
          commissionBasis={mode}
          earningsActions={<PurchaseEarningsActions />}
          earningsSummary={<PurchaseEarningsSummary />}
        />
      </TooltipProvider>
    </QueryClientProvider>
  )
}

it('puts purchase and transfer rules in one referral hint and removes the summary refresh button', async () => {
  renderEarnings()
  expect(screen.queryByText(cashbackExplanation)).not.toBeInTheDocument()
  expect(screen.queryByText(transferExplanation)).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Details for Purchase earnings' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Refresh' })
  ).not.toBeInTheDocument()
  const trigger = screen.getByRole('button', {
    name: 'Details for Referral Program',
  })
  const user = userEvent.setup()
  await user.hover(trigger)
  const tooltip = await screen.findByRole('tooltip')
  expect(tooltip).toHaveTextContent(cashbackExplanation)
  expect(tooltip).toHaveTextContent(transferExplanation)
  expect(trigger).toHaveAccessibleDescription(
    `${cashbackExplanation} ${transferExplanation}`
  )
  await user.unhover(trigger)
  await waitFor(() =>
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
  )
  await user.tab()
  expect(trigger).toHaveFocus()
  expect(await screen.findByRole('tooltip')).toHaveTextContent(
    transferExplanation
  )
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
  )
})

it('shows the disabled withdrawal reason only on its button hint and keeps the action disabled', async () => {
  renderEarnings()
  const request = screen.getByRole('button', { name: 'Request withdrawal' })
  expect(request).toBeDisabled()
  expect(screen.queryByText(disabledExplanation)).not.toBeInTheDocument()
  const trigger = screen.getByRole('group', { name: 'Request withdrawal' })
  const user = userEvent.setup()
  await user.hover(trigger)
  const tooltip = await screen.findByRole('tooltip')
  expect(tooltip).toHaveTextContent(disabledExplanation)
  expect(trigger).toHaveAccessibleDescription(disabledExplanation)
  await user.unhover(trigger)
  await waitFor(() =>
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
  )
  await user.click(screen.getByRole('textbox', { name: 'Your Referral Link' }))
  await user.tab({ shift: true })
  expect(trigger).toHaveFocus()
  expect(await screen.findByRole('tooltip')).toHaveTextContent(
    disabledExplanation
  )
  await user.keyboard('{Enter} ')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(request).toBeDisabled()
  expect(
    screen.queryByRole('button', { name: 'My earnings records' })
  ).not.toBeInTheDocument()
})

it.each([
  ['Transfer to wallet', 'purchase'],
  ['Request withdrawal', 'consumption'],
  ['Request withdrawal', 'off'],
] as const)(
  'opens %s with neutral labels in %s mode and restores focus after closing',
  async (name, mode) => {
    renderEarnings(true, mode)
    const user = userEvent.setup()
    const row = screen.getByRole('group', { name: 'Referral Program' })
    const trigger = within(row).getByRole('button', { name })
    await user.click(trigger)
    expect(await screen.findByRole('dialog', { name })).toBeVisible()
    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(trigger).toHaveFocus()
    const summary = screen.getByRole('region', { name: 'Referral earnings' })
    expect(within(summary).getByText('Available earnings')).toBeVisible()
    expect(within(summary).getByText('Lifetime earnings')).toBeVisible()
    expect(
      within(summary).queryByText(/Available cashback|Available commission/)
    ).not.toBeInTheDocument()
  }
)

it('keeps enabled withdrawals available without a disabled-policy hint', async () => {
  renderEarnings(true)
  const request = screen.getByRole('button', { name: 'Request withdrawal' })
  expect(request).toBeEnabled()
  expect(screen.queryByText(disabledExplanation)).not.toBeInTheDocument()
  const user = userEvent.setup()
  await user.hover(request)
  expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
  expect(within(request).getByText('Request withdrawal')).toBeVisible()
})
