import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { InternalAxiosRequestConfig } from 'axios'
import { afterEach, expect, it } from 'vitest'

import type {
  ReferralMode,
  UserReferralReward,
} from '@/features/referrals/types'
import { creditSelf } from '@/features/user-operations/__tests__/fixtures'
import type { UserAnnualLevelProgress } from '@/features/user-operations/types'
import { api } from '@/lib/api'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { AffiliateRewardsCard } from '../components/affiliate-rewards-card'
import { useRedemption } from '../hooks/use-redemption'

const originalAdapter = api.defaults.adapter
const originalConfig = useSystemConfigStore.getState().config
const clients: QueryClient[] = []
afterEach(() => {
  clients.forEach((client) => client.clear())
  clients.length = 0
  api.defaults.adapter = originalAdapter
  useSystemConfigStore.setState({ config: originalConfig })
})

function renderReferrals(
  failInvitees = false,
  beforeInvitees?: (page: number) => Promise<void> | undefined,
  commissionBasis: ReferralMode | null = 'purchase',
  loadPurchases?: (page: number, pageSize: number, lotId?: number) => unknown,
  annual?: {
    progress: UserAnnualLevelProgress
    loadHistory: (page: number, pageSize: number) => unknown
  },
  loadRewards?: (basis: string, page: number) => unknown
) {
  const requests: InternalAxiosRequestConfig[] = []
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  clients.push(client)
  const credit = creditSelf()
  if (annual) credit.snapshot.annual_level = annual.progress
  client.setQueryData(['user-credit', 'self'], credit)
  api.defaults.adapter = async (config) => {
    requests.push(config)
    if (config.url === '/api/user/referral/invitees' && failInvitees) {
      throw new Error('Invitees are unavailable')
    }
    let data: unknown = { items: [], total: 0 }
    if (config.url === '/api/user/referral/invitees') {
      const page = config.params.p
      const pending = beforeInvitees?.(page)
      if (pending) await pending
      const firstPage = page === 1
      data = {
        items: [
          {
            user_id: firstPage ? 77 : 66,
            username: firstPage ? 'invited-user' : '',
            invited_at: 1760000000,
            eligible_purchase_quota: firstPage
              ? 5_000_000
              : 9_007_199_254_740_990,
            eligible_consumption_quota: firstPage ? 125_001 : undefined,
            pending_cashback_quota: firstPage ? 50_001 : 0,
            settled_cashback_quota: firstPage ? 250_000 : 0,
          },
        ],
        total: 11,
      }
    }
    if (config.url === '/api/user/referral/rewards' && loadRewards) {
      data = await loadRewards(config.params.basis, config.params.p)
    }
    if (config.url === '/api/user/referral/purchases' && loadPurchases) {
      data = await loadPurchases(
        config.params.p,
        config.params.page_size,
        config.params.lot_id
      )
    }
    if (config.url === '/api/user/credit/history' && annual) {
      data = await annual.loadHistory(config.params.p, config.params.page_size)
    }
    if (config.url === '/api/user/credit/rewards') {
      data = { items: [], total: 0, counts: { pending: 0, paid: 0, all: 0 } }
    }
    return {
      data: { success: true, data },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }
  }
  render(
    <QueryClientProvider client={client}>
      <AffiliateRewardsCard
        user={null}
        affiliateLink='https://example.test/signup?aff=code'
        onTransfer={() => {}}
        commissionBasis={commissionBasis ?? undefined}
        referralLoading={commissionBasis === null}
      />
    </QueryClientProvider>
  )
  return requests
}

it('keeps the current level and rate visible and loads each record list only when its drawer opens', async () => {
  const requests = renderReferrals()
  expect(screen.getByRole('button', { name: 'Basic' })).toBeVisible()
  expect(screen.getByText(/Commission rate: 0%/)).toBeVisible()
  expect(
    screen.queryByText('Commission settlement delay')
  ).not.toBeInTheDocument()
  expect(screen.queryByRole('table')).not.toBeInTheDocument()
  expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Invitee top-ups' })
  ).not.toBeInTheDocument()
  expect(requests).toHaveLength(0)
  const user = userEvent.setup()
  for (const [name, table, endpoint] of [
    [
      'Commission records',
      'Top-up commission records',
      '/api/user/referral/rewards',
    ],
    ['Invited user list', 'Invited user list', '/api/user/referral/invitees'],
    [
      'Withdrawal records',
      'Withdrawal applications',
      '/api/user/referral/withdrawals',
    ],
  ]) {
    const trigger = screen.getByRole('button', { name })
    await user.click(trigger)
    const drawer = await screen.findByRole('dialog', { name })
    expect(drawer).toHaveAttribute('data-side', 'right')
    expect(drawer).toHaveClass('overflow-hidden')
    expect(
      await within(drawer).findByRole('table', { name: table })
    ).toBeVisible()
    expect(requests.at(-1)?.url).toBe(endpoint)
    expect(requests.at(-1)?.params).toEqual({
      p: 1,
      page_size: 10,
      ...(endpoint.endsWith('/rewards') ? { basis: 'purchase' } : {}),
    })
    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(trigger).toHaveFocus()
  }
})

it('does not load a current purchase view while mode is loading', async () => {
  const requests = renderReferrals(false, undefined, null)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Commission records' }))
  const drawer = within(
    await screen.findByRole('dialog', { name: 'Commission records' })
  )
  expect(
    drawer.getByRole('tab', { name: 'Current referral earnings' })
  ).toHaveAttribute('aria-selected', 'true')
  expect(drawer.queryByRole('table')).not.toBeInTheDocument()
  expect(requests).toHaveLength(0)
})

it('shows mode switch settlements in consumption history and opens the user’s exact lot when off', async () => {
  const reward: UserReferralReward = {
    id: 22,
    user_id: 1,
    related_user_id: 77,
    source_key: 'cutover',
    basis: 'consumption',
    wallet_lot_id: 42,
    cutover_id: 9,
    purchase_quota: 0,
    eligible_consumption_quota: 250_000,
    quota: 17_812,
    percentage: 7.125,
    level_id: 'basic',
    policy_version: 2,
    status: 'available',
    due_at: 1760000000,
    created_at: 1759999990,
    reversed_quota: 0,
    reversed_purchase_quota: 0,
    version: 1,
  }
  const requests = renderReferrals(
    false,
    undefined,
    'off',
    (_page, _size, lotId) => ({
      items:
        lotId === 42
          ? [
              {
                id: 42,
                user_id: 77,
                username: 'invitee',
                credited_at: 1760000000,
                credited_quota: 500_000,
                refunded_quota: 0,
                available_quota: 250_000,
                percentage: 7.125,
                earned_quota: 17_812,
                estimated_quota: 17_812,
              },
            ]
          : [],
      total: lotId === 42 ? 1 : 0,
    }),
    undefined,
    (basis, page) => ({
      items: basis === 'consumption' && page === 1 ? [reward] : [],
      total: basis === 'purchase' ? 11 : 1,
    })
  )
  const user = userEvent.setup()
  expect(
    screen.queryByRole('button', { name: 'Invitee top-ups' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Commission records' }))
  const drawer = within(
    await screen.findByRole('dialog', { name: 'Commission records' })
  )
  expect(
    drawer.getByText('New referral earnings are currently disabled')
  ).toBeVisible()
  expect(requests).toHaveLength(0)
  await user.click(
    drawer.getByRole('tab', { name: 'Top-up commission history' })
  )
  const purchaseTable = await drawer.findByRole('table', {
    name: 'Top-up commission records',
  })
  expect(
    within(purchaseTable).queryByRole('columnheader', { name: 'Top-up lot ID' })
  ).not.toBeInTheDocument()
  await user.click(drawer.getByRole('button', { name: 'Go to next page' }))
  await drawer.findByText('2 / 2')
  await user.click(
    drawer.getByRole('tab', { name: 'Consumption commission history' })
  )
  const trigger = await drawer.findByRole('button', {
    name: 'Open top-up lot 42',
  })
  expect(
    drawer.getByRole('cell', { name: 'Mode switch settlement' })
  ).toBeVisible()
  await user.click(trigger)
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Top-up lot 42' })
  )
  expect(await dialog.findByRole('cell', { name: '7.125%' })).toBeVisible()
  expect(requests.map(({ url, params }) => [url, params])).toEqual([
    ['/api/user/referral/rewards', { basis: 'purchase', p: 1, page_size: 10 }],
    ['/api/user/referral/rewards', { basis: 'purchase', p: 2, page_size: 10 }],
    [
      '/api/user/referral/rewards',
      { basis: 'consumption', p: 1, page_size: 10 },
    ],
    ['/api/user/referral/purchases', { lot_id: 42, p: 1, page_size: 10 }],
  ])
  await user.keyboard('{Escape}')
  await waitFor(() => expect(trigger).toHaveFocus())
})

const annualProgress: UserAnnualLevelProgress = {
  contribution_rule_version: 1,
  levels_enabled: true,
  effective_purchase_quota: 375_000.5,
  next_level_remaining_quota: 124_999.5,
  own_purchase_quota: 250_000,
  own_online_purchase_quota: 150_000,
  own_redemption_purchase_quota: 100_000,
  direct_invitee_purchase_quota: 250_001,
  direct_invitee_contribution_quota: 125_000.5,
  next_level_quota: 500_000,
  next_level_name: 'Trusted',
  retained_until_review: false,
  next_review_at: Date.UTC(2026, 11, 31, 16) / 1000,
  history_since: 1760000000,
}

it('opens weighted contribution progress by keyboard even when referral earnings are off', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'TOKENS' },
  })
  renderReferrals(false, undefined, 'off', undefined, {
    progress: { ...annualProgress, retained_until_review: true },
    loadHistory: () => ({ items: [], total: 0 }),
  })
  const user = userEvent.setup()
  const trigger = screen.getByRole('button', { name: 'Basic' })
  trigger.focus()
  await user.keyboard('{Enter}')
  const drawer = within(
    await screen.findByRole('dialog', { name: 'Level details' })
  )
  const progress = within(
    drawer.getByRole('region', { name: 'Contribution progress' })
  )
  expect(progress.getByText('Current level').parentElement).toHaveTextContent(
    'Basic'
  )
  expect(progress.getByText('Next level: Trusted')).toBeVisible()
  expect(progress.getByText('375,000.5 / 500,000')).toBeVisible()
  expect(
    progress.getByRole('progressbar', { name: 'Contribution progress' })
  ).toHaveAttribute('aria-valuetext', '75%')
  expect(
    progress.getByText('Contribution still needed').parentElement
  ).toHaveTextContent('124,999.5')
  const sources = progress.getByRole('button', {
    name: /Own eligible top-ups \(100%\)/,
  })
  expect(sources).toHaveTextContent('250,000')
  expect(sources).toHaveAttribute('aria-expanded', 'false')
  expect(
    progress.queryByText('Verified online top-ups')
  ).not.toBeInTheDocument()
  sources.focus()
  await user.keyboard('{Enter}')
  expect(sources).toHaveAttribute('aria-expanded', 'true')
  expect(
    progress.getByText('Verified online top-ups').parentElement
  ).toHaveTextContent('150,000')
  expect(
    progress.getByText('Recharge code redemptions').parentElement
  ).toHaveTextContent('100,000')
  expect(
    progress.getByText('Direct invitees’ eligible top-ups').parentElement
  ).toHaveTextContent('250,001')
  expect(
    progress.getByText('Direct invitee contribution (50%)').parentElement
  ).toHaveTextContent('125,000.5')
  expect(
    progress.getByText(
      'Your current level is retained until the next annual review.'
    )
  ).toBeVisible()
  expect(drawer.queryByText('Earnings active')).not.toBeInTheDocument()
  expect(drawer.queryByText('Invited purchasers')).not.toBeInTheDocument()
})

it('refreshes the cached contribution after a successful redemption', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  clients.push(client)
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'USD' },
  })
  const initial = creditSelf()
  initial.snapshot.annual_level = {
    ...annualProgress,
    own_purchase_quota: 150_000,
    own_redemption_purchase_quota: 0,
  }
  client.setQueryData(['user-credit', 'self'], initial)
  const updated = creditSelf()
  updated.snapshot.annual_level = annualProgress
  api.defaults.adapter = async (config) => {
    let data: unknown = null
    if (config.url === '/api/user/topup') data = 100_000
    if (config.url === '/api/user/credit') data = updated
    return {
      data: { success: true, data },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }
  }

  function RedeemCode() {
    const { redeemCode } = useRedemption()
    return (
      <button type='button' onClick={() => void redeemCode('recharge-code')}>
        Redeem code
      </button>
    )
  }
  render(
    <QueryClientProvider client={client}>
      <RedeemCode />
      <AffiliateRewardsCard
        user={null}
        affiliateLink='https://example.test/signup?aff=code'
        onTransfer={() => {}}
        commissionBasis='off'
      />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Redeem code' }))
  await user.click(screen.getByRole('button', { name: 'Basic' }))
  const sources = await screen.findByRole('button', {
    name: /Own eligible top-ups/,
  })
  await user.click(sources)
  await waitFor(() =>
    expect(
      screen.getByText('Recharge code redemptions').parentElement
    ).toHaveTextContent('$0.2')
  )
})

it('does not show 100% while a half-quota gap remains, even if the next level name is absent', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'USD' },
  })
  renderReferrals(false, undefined, 'purchase', undefined, {
    progress: {
      ...annualProgress,
      effective_purchase_quota: 499_999.5,
      direct_invitee_purchase_quota: 499_999,
      direct_invitee_contribution_quota: 249_999.5,
      next_level_remaining_quota: 0.5,
      next_level_name: undefined,
    },
    loadHistory: () => ({ items: [], total: 0 }),
  })
  await userEvent.setup().click(screen.getByRole('button', { name: 'Basic' }))
  const progress = within(
    await screen.findByRole('region', { name: 'Contribution progress' })
  )
  expect(progress.getByText('Next level')).toBeVisible()
  expect(progress.getByText('$0.999999 / $1')).toBeVisible()
  expect(progress.getByRole('progressbar')).toHaveAttribute(
    'aria-valuetext',
    '99.99%'
  )
  expect(
    progress.getByText('Contribution still needed').parentElement
  ).toHaveTextContent('$0.000001')
})

it('does not show the highest level when contribution levels are disabled', async () => {
  renderReferrals(false, undefined, 'off', undefined, {
    progress: {
      ...annualProgress,
      levels_enabled: false,
      next_level_quota: null,
      next_level_remaining_quota: null,
      next_level_name: undefined,
    },
    loadHistory: () => ({ items: [], total: 0 }),
  })
  await userEvent.setup().click(screen.getByRole('button', { name: 'Basic' }))
  const progress = within(
    await screen.findByRole('region', { name: 'Contribution progress' })
  )
  expect(progress.getByText('Contribution levels are disabled')).toBeVisible()
  expect(progress.queryByText('Highest level reached')).not.toBeInTheDocument()
  expect(progress.queryByRole('progressbar')).not.toBeInTheDocument()
})

it('keeps invitee wording when the annual policy is still legacy', async () => {
  renderReferrals(false, undefined, 'off', undefined, {
    progress: {
      contribution_rule_version: 0,
      effective_purchase_quota: 250_000,
      next_level_remaining_quota: 250_000,
      next_review_at: annualProgress.next_review_at,
      history_since: annualProgress.history_since,
    },
    loadHistory: () => ({ items: [], total: 0 }),
  })
  await userEvent.setup().click(screen.getByRole('button', { name: 'Basic' }))
  const drawer = within(
    await screen.findByRole('dialog', { name: 'Level details' })
  )
  expect(drawer.getByText('Effective invitee top-ups')).toBeVisible()
  expect(
    drawer.queryByRole('region', { name: 'Contribution progress' })
  ).not.toBeInTheDocument()
})

it('loads annual history on tab activation and paginates it independently', async () => {
  const requests = renderReferrals(false, undefined, 'consumption', undefined, {
    progress: annualProgress,
    loadHistory: (page, pageSize) => ({
      items: [],
      total: 11,
      page,
      page_size: pageSize,
      history_since: Date.UTC(2026, 0, 1, 0) / 1000,
    }),
  })
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Basic' }))
  const drawer = within(
    await screen.findByRole('dialog', { name: 'Level details' })
  )
  expect(
    drawer.getByRole('tab', { name: 'Upgrade requirements' })
  ).toHaveAttribute('aria-selected', 'true')
  expect(drawer.getByText('Next level: Trusted')).toBeVisible()
  expect(drawer.queryByText('Highest level reached')).not.toBeInTheDocument()
  expect(
    drawer.getByRole('columnheader', {
      name: 'Contribution required for upgrade',
    })
  ).toBeVisible()
  expect(
    drawer.getByText('Next annual review').parentElement
  ).toHaveTextContent(/Jan 1, 2027.*GMT\+8/)
  expect(
    drawer.queryByRole('columnheader', { name: 'Minimum invited purchasers' })
  ).not.toBeInTheDocument()
  expect(requests).toHaveLength(0)
  const historyTab = drawer.getByRole('tab', { name: 'Level change history' })
  historyTab.focus()
  await user.keyboard('{Enter}')
  expect(
    await drawer.findByText(
      /History is available from Jan 1, 2026.*Earlier changes are unavailable/
    )
  ).toBeVisible()
  expect(await drawer.findByText('No Data')).toBeVisible()
  await user.click(drawer.getByRole('button', { name: 'Go to next page' }))
  expect(await drawer.findByText('2 / 2')).toBeVisible()
  await user.click(drawer.getByRole('combobox', { name: 'Rows per page' }))
  await user.click(screen.getByRole('option', { name: '20' }))
  expect(await drawer.findByText('1 / 1')).toBeVisible()
  expect(requests.map(({ url, params }) => [url, params])).toEqual([
    ['/api/user/credit/history', { p: 1, page_size: 10 }],
    ['/api/user/credit/history', { p: 2, page_size: 10 }],
    ['/api/user/credit/history', { p: 1, page_size: 20 }],
  ])
})

it('labels historical and newly redeemed recharge upgrades in level history', async () => {
  const levelChange = {
    effective_at: 1760000000,
    previous_level_name: 'Basic',
    level_name: 'Silver',
    previous_percentage: 0,
    percentage: 5,
  }
  renderReferrals(false, undefined, 'off', undefined, {
    progress: annualProgress,
    loadHistory: () => ({
      items: [
        { ...levelChange, id: 1, reason: 'redemption_backfill' },
        { ...levelChange, id: 2, reason: 'redemption_purchase' },
      ],
      total: 2,
    }),
  })
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Basic' }))
  const drawer = within(
    await screen.findByRole('dialog', { name: 'Level details' })
  )
  await user.click(drawer.getByRole('tab', { name: 'Level change history' }))
  expect(
    await drawer.findByRole('cell', { name: 'Historical recharge redemption' })
  ).toBeVisible()
  expect(
    drawer.getByRole('cell', { name: 'Recharge redemption upgrade' })
  ).toBeVisible()
  expect(
    drawer.queryByRole('button', { name: /Open top-up lot/ })
  ).not.toBeInTheDocument()
})

it('retries a failed history lookup and opens the exact triggering lot with its frozen rate', async () => {
  let fail = true
  const lot = {
    id: 42,
    user_id: 77,
    username: 'invited-user',
    credited_at: 1760000000,
    contribution_expires_at: 1791536000,
    credited_quota: 500_000,
    refunded_quota: 0,
    available_quota: 500_000,
    percentage: 7.125,
    earned_quota: 0,
    estimated_quota: 35_625,
    level_id: 'basic',
  }
  const requests = renderReferrals(
    false,
    undefined,
    'consumption',
    () => ({
      items: [lot, { ...lot, id: 99, username: 'different-lot' }],
      total: 2,
    }),
    {
      progress: {
        ...annualProgress,
        next_level_remaining_quota: null,
        next_level_quota: null,
        next_level_name: undefined,
      },
      loadHistory: () => {
        if (fail) throw new Error('History is temporarily unavailable')
        return {
          items: [
            {
              id: 1,
              effective_at: 1760000000,
              reason: 'purchase',
              previous_level_name: 'Basic',
              level_name: 'Silver',
              previous_percentage: 7.125,
              percentage: 12.5,
              wallet_lot_id: 42,
            },
          ],
          total: 1,
        }
      },
    }
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Basic' }))
  const drawer = within(
    await screen.findByRole('dialog', { name: 'Level details' })
  )
  expect(drawer.getByText('Highest level reached')).toBeVisible()
  await user.click(drawer.getByRole('tab', { name: 'Level change history' }))
  expect(
    await drawer.findByText('History is temporarily unavailable')
  ).toBeVisible()
  fail = false
  await user.click(drawer.getByRole('button', { name: 'Retry' }))
  const row = await drawer.findByRole('row', { name: /Top-up upgrade/ })
  expect(row).toHaveTextContent(/GMT\+8.*Basic.*Silver.*7\.125%.*12\.5%/)
  expect(requests.some((request) => request.url?.endsWith('/purchases'))).toBe(
    false
  )
  const openLot = within(row).getByRole('button', {
    name: 'Open top-up lot 42',
  })
  await user.click(openLot)
  const lotDialog = within(
    await screen.findByRole('dialog', { name: 'Top-up lot 42' })
  )
  expect(await lotDialog.findByRole('cell', { name: '7.125%' })).toBeVisible()
  expect(
    lotDialog.getByRole('columnheader', { name: 'Contribution expires at' })
  ).toBeVisible()
  expect(lotDialog.queryByText('different-lot')).not.toBeInTheDocument()
  expect(requests.at(-1)).toMatchObject({
    url: '/api/user/referral/purchases',
    params: { p: 1, page_size: 10, lot_id: 42 },
  })
  await user.keyboard('{Escape}')
  await waitFor(() => expect(openLot).toHaveFocus())
})

it('shows credited wallet units, the frozen rate and the server estimate for each invitee top-up', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'USD' },
  })
  const requests = renderReferrals(false, undefined, 'consumption', () => {
    const purchase = {
      id: 42,
      user_id: 77,
      username: 'invited-user',
      credited_at: 1760000000,
      credited_quota: 9_007_199_254_740_990,
      refunded_quota: 123,
      available_quota: 456,
      percentage: 7.125,
      earned_quota: 21,
      estimated_quota: 17,
      level_id: 'silver',
      provider: 'private-provider',
      amount_paid: 'private-amount',
    }
    return {
      items: [
        purchase,
        { ...purchase, id: 43, percentage: null, estimated_quota: null },
        { ...purchase, id: 44, percentage: 0, estimated_quota: 0 },
      ],
      total: 3,
    }
  })
  const user = userEvent.setup()
  const trigger = screen.getByRole('button', { name: 'Invitee top-ups' })
  expect(trigger).toHaveAttribute('aria-haspopup', 'dialog')
  expect(trigger).toHaveAttribute('aria-expanded', 'false')
  expect(requests).toHaveLength(0)
  trigger.focus()
  await user.keyboard('{Enter}')
  const drawer = await screen.findByRole('dialog', { name: 'Invitee top-ups' })
  expect(trigger).toHaveAttribute('aria-expanded', 'true')
  const table = await within(drawer).findByRole('table', {
    name: 'Invitee top-ups',
  })
  expect(table.closest('[data-slot="table-container"]')).toHaveClass(
    'overflow-x-auto'
  )
  expect(requests[0]).toMatchObject({
    method: 'get',
    url: '/api/user/referral/purchases',
    params: { p: 1, page_size: 10 },
  })
  const headers = within(table).getAllByRole('columnheader')
  const columnIndex = (name: string) =>
    headers.indexOf(within(table).getByRole('columnheader', { name }))
  const cells = within(
    within(table).getByRole('row', { name: /^42 / })
  ).getAllByRole('cell')
  expect(cells[columnIndex('Username')]).toHaveTextContent('invited-user')
  expect(cells[columnIndex('Credited purchase quota')]).toHaveTextContent(
    /^9,007,199,254,740,990$/
  )
  expect(cells[columnIndex('Refunded quota')]).toHaveTextContent(/^123$/)
  expect(cells[columnIndex('Remaining quota')]).toHaveTextContent(/^456$/)
  expect(cells[columnIndex('Frozen commission rate')]).toHaveTextContent(
    /^7\.125%$/
  )
  expect(cells[columnIndex('User level')]).toHaveTextContent(/^silver$/)
  expect(cells[columnIndex('Net commission')]).toHaveTextContent(/^21$/)
  expect(cells[columnIndex('Estimated commission')]).toHaveTextContent(/^17$/)
  const unknown = within(
    within(table).getByRole('row', { name: /^43 / })
  ).getAllByRole('cell')
  expect(unknown[columnIndex('Frozen commission rate')]).toHaveTextContent(
    /^—$/
  )
  expect(unknown[columnIndex('Estimated commission')]).toHaveTextContent(/^—$/)
  const zero = within(
    within(table).getByRole('row', { name: /^44 / })
  ).getAllByRole('cell')
  expect(zero[columnIndex('Frozen commission rate')]).toHaveTextContent(/^0%$/)
  expect(zero[columnIndex('Estimated commission')]).toHaveTextContent(/^0$/)
  expect(drawer).not.toHaveTextContent(/private-provider|private-amount/)
  expect(
    within(drawer).getByText(/if it all funds eligible usage/)
  ).toBeVisible()
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(trigger).toHaveFocus()
  expect(trigger).toHaveAttribute('aria-expanded', 'false')
})

it('paginates invitee top-ups and returns to page one when page size changes', async () => {
  const requests = renderReferrals(
    false,
    undefined,
    'consumption',
    (page, pageSize) => ({
      items: [],
      total: 11,
      page,
      page_size: pageSize,
    })
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Invitee top-ups' }))
  const drawer = within(
    await screen.findByRole('dialog', { name: 'Invitee top-ups' })
  )
  await user.click(
    await drawer.findByRole('button', { name: 'Go to next page' })
  )
  expect(await drawer.findByText('2 / 2')).toBeVisible()
  await user.click(drawer.getByRole('combobox', { name: 'Rows per page' }))
  await user.click(screen.getByRole('option', { name: '20' }))
  expect(await drawer.findByText('1 / 1')).toBeVisible()
  expect(requests.map((request) => request.params)).toEqual([
    { p: 1, page_size: 10 },
    { p: 2, page_size: 10 },
    { p: 1, page_size: 20 },
  ])
})

it('lets users retry a failed invitee top-up request and displays an empty result on success', async () => {
  let fail = true
  renderReferrals(false, undefined, 'consumption', () => {
    if (fail) throw new Error('Top-ups are unavailable')
    return { items: [], total: 0 }
  })
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Invitee top-ups' }))
  const drawer = within(
    await screen.findByRole('dialog', { name: 'Invitee top-ups' })
  )
  expect(await drawer.findByText('Top-ups are unavailable')).toBeVisible()
  expect(drawer.queryByText('No Data')).not.toBeInTheDocument()
  fail = false
  await user.click(drawer.getByRole('button', { name: 'Retry' }))
  expect(await drawer.findByText('No Data')).toBeVisible()
})

it('puts refresh in the wider withdrawal header and keeps the exchange rate label on one line', async () => {
  const requests = renderReferrals()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Withdrawal records' }))
  const drawer = await screen.findByRole('dialog', {
    name: 'Withdrawal records',
  })
  const table = await within(drawer).findByRole('table', {
    name: 'Withdrawal applications',
  })
  expect(drawer).toHaveClass('sm:max-w-[min(96vw,110rem)]')
  expect(
    within(drawer).queryByText(
      'You can cancel a pending application before an administrator claims it'
    )
  ).not.toBeInTheDocument()
  expect(table).toHaveClass('table-auto')
  const rate = within(table).getByRole('columnheader', {
    name: 'USD/CNY exchange rate',
  })
  expect(within(rate).getByText('USD/CNY exchange rate')).toHaveClass(
    'whitespace-nowrap'
  )

  const refresh = within(drawer).getByRole('button', { name: 'Refresh' })
  const header = refresh.closest('[data-slot="sheet-header"]')
  expect(header).toContainElement(
    within(drawer).getByRole('heading', { name: 'Withdrawal records' })
  )
  await user.click(refresh)
  await waitFor(() => expect(requests).toHaveLength(2))
  expect(requests[1]).toMatchObject({
    url: '/api/user/referral/withdrawals',
    params: { p: 1, page_size: 10 },
  })
})

it('shows eligible consumption beside retained purchase facts after cutover', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'USD' },
  })
  renderReferrals(false, undefined, 'consumption')
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Invited user list' }))
  const table = await screen.findByRole('table', { name: 'Invited user list' })
  for (const name of [
    'Eligible purchase quota',
    'Eligible consumption quota',
    'Pending settlement',
    'Settled earnings',
  ]) {
    expect(within(table).getByRole('columnheader', { name })).toBeVisible()
  }
  const row = within(table).getByRole('row', { name: /^77 / })
  expect(within(row).getByRole('cell', { name: 'invited-user' })).toBeVisible()
  expect(within(row).getByRole('cell', { name: '$10' })).toBeVisible()
  expect(within(row).getByRole('cell', { name: '$0.250002' })).toBeVisible()
})

it('shows per-invitee cashback and refreshes the current page from the drawer header', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'USD' },
  })
  let blockRefresh = false
  let releaseRefresh: (() => void) | undefined
  const requests = renderReferrals(false, (page) => {
    if (!blockRefresh || page !== 2) return
    return new Promise<void>((resolve) => {
      releaseRefresh = resolve
    })
  })
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Invited user list' }))
  const drawer = await screen.findByRole('dialog', {
    name: 'Invited user list',
  })
  const table = await within(drawer).findByRole('table', {
    name: 'Invited user list',
  })
  expect(table.closest('[data-slot="table-container"]')).toHaveClass(
    'overflow-x-auto'
  )
  expect(
    within(table)
      .getAllByRole('columnheader')
      .map((header) => header.textContent)
  ).toEqual([
    'User ID',
    'Username',
    'Invited at',
    'Eligible purchase quota',
    'Pending settlement',
    'Settled earnings',
  ])
  const row = within(table).getByRole('row', { name: /^77 / })
  const cells = within(row).getAllByRole('cell')
  expect(cells[0]).toHaveTextContent(/^77$/)
  expect(cells[1]).toHaveTextContent(/^invited-user$/)
  expect(cells.slice(3).map((cell) => cell.textContent)).toEqual([
    '$10',
    '$0.100002',
    '$0.5',
  ])
  await user.click(
    within(drawer).getByRole('button', { name: 'Go to next page' })
  )
  const secondRow = await within(drawer).findByRole('row', { name: /^66 / })
  expect(within(secondRow).getAllByRole('cell')[1]).toHaveTextContent(/^—$/)
  expect(within(secondRow).getAllByRole('cell', { name: '$0' })).toHaveLength(2)
  expect(within(drawer).getByText('2 / 2')).toBeVisible()

  const refresh = within(drawer).getByRole('button', { name: 'Refresh' })
  expect(refresh.closest('[data-slot="sheet-header"]')).toContainElement(
    within(drawer).getByRole('heading', { name: 'Invited user list' })
  )
  blockRefresh = true
  try {
    await user.click(refresh)
    expect(refresh).toBeDisabled()
    expect(requests.map((request) => request.params.p)).toEqual([1, 2, 2])
  } finally {
    releaseRefresh?.()
  }
  await waitFor(() => expect(refresh).toBeEnabled())
  expect(within(drawer).getByText('2 / 2')).toBeVisible()
  await user.click(
    within(drawer).getByRole('combobox', { name: 'Rows per page' })
  )
  await user.click(screen.getByRole('option', { name: '20' }))
  expect(await within(drawer).findByText('1 / 1')).toBeVisible()
  expect(requests.at(-1)?.params).toEqual({ p: 1, page_size: 20 })
  await user.click(within(drawer).getByRole('button', { name: 'Refresh' }))
  await waitFor(() => expect(requests).toHaveLength(5))
  expect(requests.at(-1)?.params).toEqual({ p: 1, page_size: 20 })
})

it('preserves exact integers in the raw quota display', async () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'TOKENS' },
  })
  renderReferrals()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Invited user list' }))
  const drawer = await screen.findByRole('dialog', {
    name: 'Invited user list',
  })
  await user.click(
    await within(drawer).findByRole('button', { name: 'Go to next page' })
  )
  expect(
    await within(drawer).findByRole('cell', { name: '9,007,199,254,740,990' })
  ).toBeVisible()
})

it('opens upgrade requirements from the current level by keyboard and click, restoring focus after closing', async () => {
  const requests = renderReferrals()
  const user = userEvent.setup()
  const trigger = screen.getByRole('button', { name: 'Basic' })
  expect(trigger).toHaveAttribute('aria-haspopup', 'dialog')
  expect(trigger).toHaveAttribute('aria-expanded', 'false')
  await user.tab()
  await user.tab()
  expect(trigger).toHaveFocus()
  await user.keyboard('{Enter}')
  const keyboardDrawer = await screen.findByRole('dialog', {
    name: 'Level details',
  })
  expect(within(keyboardDrawer).queryByRole('tablist')).not.toBeInTheDocument()
  expect(
    within(keyboardDrawer).queryByRole('table', { name: 'Reward records' })
  ).not.toBeInTheDocument()
  expect(
    within(keyboardDrawer).queryByRole('button', {
      name: 'Details for Reward records',
    })
  ).not.toBeInTheDocument()
  expect(within(keyboardDrawer).getByText('Earnings active')).toBeVisible()
  expect(
    within(keyboardDrawer)
      .getAllByRole('term')
      .map((term) => term.textContent)
  ).toEqual([
    'Commission settlement delay',
    'Commission rate',
    'Invited purchase quota',
  ])
  expect(
    await within(keyboardDrawer).findByRole('table', {
      name: 'Upgrade requirements',
    })
  ).toBeVisible()
  expect(trigger).toHaveAttribute('aria-expanded', 'true')
  expect(
    within(keyboardDrawer).getByRole('columnheader', {
      name: 'Commission settlement delay',
    })
  ).toBeVisible()
  await waitFor(() =>
    expect(keyboardDrawer).toContainElement(
      document.activeElement as HTMLElement
    )
  )
  await user.tab()
  expect(
    within(keyboardDrawer).getByRole('button', { name: 'Close' })
  ).toHaveFocus()
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(trigger).toHaveFocus()
  expect(trigger).toHaveAttribute('aria-expanded', 'false')
  await user.click(trigger)
  const drawer = await screen.findByRole('dialog', { name: 'Level details' })
  expect(
    await within(drawer).findByRole('table', { name: 'Upgrade requirements' })
  ).toBeVisible()
  expect(within(drawer).queryByRole('tablist')).not.toBeInTheDocument()
  expect(requests).toHaveLength(0)
})

it('keeps campaign reward status filters and pagination in commission records', async () => {
  const requests = renderReferrals()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Commission records' }))
  const drawer = await screen.findByRole('dialog', {
    name: 'Commission records',
  })
  await user.click(within(drawer).getByRole('tab', { name: 'Reward records' }))
  expect(
    await within(drawer).findByRole('table', { name: 'Reward records' })
  ).toBeVisible()
  expect(
    within(drawer).getByRole('tab', { name: 'Pending rewards (0)' })
  ).toHaveAttribute('aria-selected', 'true')
  await user.click(
    within(drawer).getByRole('tab', { name: 'Paid rewards (0)' })
  )
  await waitFor(() => expect(requests.at(-1)?.params.status).toBe('paid'))
  await user.click(within(drawer).getByRole('tab', { name: 'All rewards' }))
  await waitFor(() =>
    expect(requests.at(-1)?.params).toEqual({
      p: 1,
      status: 'all',
      page_size: 10,
    })
  )
  expect(
    within(drawer).queryByRole('tab', { name: 'Upgrade requirements' })
  ).not.toBeInTheDocument()
})

it('shows a retryable invitee load error instead of reporting an empty invitation history', async () => {
  renderReferrals(true)
  await userEvent
    .setup()
    .click(screen.getByRole('button', { name: 'Invited user list' }))
  const drawer = await screen.findByRole('dialog', {
    name: 'Invited user list',
  })
  expect(
    await within(drawer).findByText('Invitees are unavailable')
  ).toBeVisible()
  expect(within(drawer).getByRole('button', { name: 'Retry' })).toBeEnabled()
  expect(within(drawer).queryByText('No Data')).not.toBeInTheDocument()
})
