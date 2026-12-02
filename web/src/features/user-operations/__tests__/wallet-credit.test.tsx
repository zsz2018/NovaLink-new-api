import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { InternalAxiosRequestConfig } from 'axios'
import i18next from 'i18next'
import { afterEach, expect, it } from 'vitest'

import { api } from '@/lib/api'

import {
  WalletCreditDetails,
  WalletCreditRecords,
} from '../components/wallet-credit-details'
import type { UserReward } from '../types'
import { creditSelf } from './fixtures'

const clients: QueryClient[] = []
const originalAdapter = api.defaults.adapter

afterEach(async () => {
  clients.forEach((client) => client.clear())
  clients.length = 0
  api.defaults.adapter = originalAdapter
  await i18next.changeLanguage('en')
})

function renderRewards(data = creditSelf()) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  clients.push(client)
  const counts = {
    pending: data.rewards.filter((reward) => reward.status === 'pending')
      .length,
    paid: data.rewards.filter((reward) => reward.status === 'paid').length,
    all: data.rewards.length,
  }
  for (const status of ['pending', 'paid', 'all']) {
    const items = data.rewards.filter(
      (reward) => status === 'all' || reward.status === status
    )
    client.setQueryData(['user-credit', 'self-rewards', status, 1, 10], {
      items,
      total: items.length,
      counts,
    })
  }
  return render(
    <QueryClientProvider client={client}>
      <WalletCreditRecords />
    </QueryClientProvider>
  )
}

function renderPagedRewards(
  reply: (config: InternalAxiosRequestConfig) => unknown
) {
  const requests: InternalAxiosRequestConfig[] = []
  api.defaults.adapter = async (config) => {
    requests.push(config)
    const data =
      config.url === '/api/user/credit' ? creditSelf() : reply(config)
    return {
      data: { success: true, data },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }
  }
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  clients.push(client)
  render(
    <QueryClientProvider client={client}>
      <WalletCreditRecords />
    </QueryClientProvider>
  )
  return requests
}

function rewardPageRows(ids: number[], status = 'pending'): UserReward[] {
  return ids.map((id) => ({
    ...creditSelf().rewards[0],
    id,
    status,
    quota: id * 500000,
  }))
}

it('separates pending and paid campaign rewards with release dates and destinations', async () => {
  renderRewards()
  expect(
    screen.getByRole('tab', { name: 'Pending rewards (1)' })
  ).toHaveAttribute('aria-selected', 'true')
  expect(
    screen.getByRole('table', { name: 'Reward records' })
  ).toHaveTextContent('Inviter reward')
  expect(
    screen.getByRole('table', { name: 'Reward records' })
  ).not.toHaveTextContent('First purchase reward')
  expect(
    screen.queryByRole('columnheader', { name: 'Early release eligibility' })
  ).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('tab', { name: 'Paid rewards (1)' }))
  expect(
    await screen.findByRole('cell', { name: 'First purchase reward' })
  ).toBeVisible()
  expect(
    screen.getByRole('table', { name: 'Reward records' })
  ).toHaveTextContent('Wallet balance')
})

it('labels first subscription rewards using the backend reward kind', () => {
  const data = creditSelf()
  data.rewards = [{ ...data.rewards[0], kind: 'first_subscription' }]
  renderRewards(data)
  expect(
    screen.getByRole('cell', { name: 'Subscription reward' })
  ).toBeVisible()
})

it('omits invitee counts from level requirements even when annual progress is absent', async () => {
  render(<WalletCreditDetails data={creditSelf()} />)
  expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('table', { name: 'Reward records' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Details for Reward records' })
  ).not.toBeInTheDocument()
  const table = await screen.findByRole('table', {
    name: 'Upgrade requirements',
  })
  const explanation =
    'Meet every requirement for a level to upgrade automatically — An administrator may apply a level override'
  expect(screen.queryByText(explanation)).not.toBeInTheDocument()
  await userEvent
    .setup()
    .hover(
      screen.getByRole('button', { name: 'Details for Upgrade requirements' })
    )
  expect(await screen.findByRole('tooltip')).toHaveTextContent(explanation)
  expect(table).toHaveTextContent('Trusted')
  expect(
    within(table).queryByRole('columnheader', {
      name: 'Minimum invited purchasers',
    })
  ).not.toBeInTheDocument()
  expect(screen.queryByText('Invited purchasers')).not.toBeInTheDocument()
  expect(table).toHaveTextContent('Current level')
  expect(
    within(table)
      .getAllByRole('columnheader')
      .map((header) => header.textContent)
  ).toEqual([
    'User level',
    'Minimum invited purchase quota',
    'Commission rate',
    'Commission settlement delay',
  ])
})

it('keeps level benefits and purchase quota above requirements without an invitee count metric', () => {
  const data = creditSelf()
  data.snapshot.benefits.referral_delay_seconds = 3600
  data.snapshot.benefits.referral_percentage = 7.125
  data.snapshot.invited_purchasers = 2
  data.snapshot.referral_purchase_quota = 1250000
  render(<WalletCreditDetails data={data} />)

  expect(screen.getByText('Earnings active')).toBeVisible()
  expect(screen.queryByText('Invited purchasers')).not.toBeInTheDocument()
  const metrics = screen.getByText('Invited purchase quota').closest('dl')
  expect(metrics).toHaveClass('grid-cols-1', 'sm:grid-cols-2', 'lg:grid-cols-3')
  expect(
    screen.getAllByRole('definition').map((value) => value.textContent)
  ).toEqual(['1 hr', '7.125%', '$2.5'])
  const table = screen.getByRole('table', { name: 'Upgrade requirements' })
  expect(
    (metrics?.compareDocumentPosition(table) ?? 0) &
      Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  expect(screen.getAllByText('Basic')).toHaveLength(2)
  expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
})

it('updates the overview earnings status when earnings are paused', () => {
  const data = creditSelf()
  const view = render(<WalletCreditDetails data={data} />)
  expect(screen.getByText('Earnings active')).toBeVisible()
  view.rerender(
    <WalletCreditDetails
      data={{ ...data, snapshot: { ...data.snapshot, earnings_paused: true } }}
    />
  )
  expect(screen.getByText('Earnings paused')).toBeVisible()
  expect(screen.queryByText('Earnings active')).not.toBeInTheDocument()
  expect(
    screen.getByText(
      'Pausing earnings stops reward payouts and spending while preserving invitation relationships'
    )
  ).toBeVisible()
  expect(
    screen.getAllByRole('definition').map((value) => value.textContent)
  ).toEqual(['0 min', '0%', '$0'])
  expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
})

it('shows an empty requirements table when no levels are configured', () => {
  const data = creditSelf()
  data.levels = []
  render(<WalletCreditDetails data={data} />)
  expect(
    within(
      screen.getByRole('table', { name: 'Upgrade requirements' })
    ).getByText('No Data')
  ).toBeVisible()
  expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
})

it('keeps the reward tab strip horizontal so it cannot capture vertical page scrolling', () => {
  renderRewards()
  const strip = screen.getByRole('tablist', {
    name: 'Reward records',
  }).parentElement
  expect(strip).toHaveClass('overflow-x-auto', 'overflow-y-hidden')
  expect(strip).not.toHaveClass('overflow-y-auto', 'overflow-auto')
})

it('queries ten newest rewards per page and uses server totals to reach older records', async () => {
  const counts = { pending: 62, paid: 3, all: 66 }
  const requests = renderPagedRewards((config) => {
    expect(config.url).toBe('/api/user/credit/rewards')
    return {
      items: rewardPageRows(
        config.params.p === 1 ? [62, 61, 60, 59, 58, 57, 56, 55, 54, 53] : [52]
      ),
      total: 62,
      counts,
    }
  })
  const table = await screen.findByRole('table', { name: 'Reward records' })
  expect(within(table).getAllByRole('row')).toHaveLength(11)
  expect(within(table).getByRole('cell', { name: '$62' })).toBeVisible()
  expect(
    within(table).queryByRole('cell', { name: '$52' })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('tab', { name: 'Pending rewards (62)' })
  ).toHaveAttribute('aria-selected', 'true')
  expect(screen.getByText('1 / 7')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Go to previous page' })
  ).toBeDisabled()
  await userEvent
    .setup()
    .click(screen.getByRole('button', { name: 'Go to next page' }))
  expect(await screen.findByRole('cell', { name: '$52' })).toBeVisible()
  expect(screen.getByText('2 / 7')).toBeVisible()
  const pages = requests.filter(
    (request) => request.url === '/api/user/credit/rewards'
  )
  expect(pages.map((request) => request.params)).toEqual([
    { p: 1, page_size: 10, status: 'pending' },
    { p: 2, page_size: 10, status: 'pending' },
  ])
  expect(pages[0].signal).toBeInstanceOf(AbortSignal)
  expect(pages[0].disableDuplicate).toBe(true)
})

it('starts each selected status on page one and queries all statuses without a fifty-record cap', async () => {
  const counts = { pending: 11, paid: 3, all: 15 }
  const requests = renderPagedRewards((config) => {
    let id = config.params.p === 2 ? 11 : 12
    if (config.params.status === 'paid') id = 90
    return {
      items: rewardPageRows(
        [id],
        config.params.status === 'all' ? 'paused' : config.params.status
      ),
      total: counts[config.params.status as keyof typeof counts],
      counts,
    }
  })
  await screen.findByRole('table', { name: 'Reward records' })
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  await screen.findByText('2 / 2')
  await user.click(screen.getByRole('tab', { name: 'Paid rewards (3)' }))
  expect(await screen.findByRole('cell', { name: '$90' })).toBeVisible()
  expect(screen.getByText('1 / 1')).toBeVisible()
  await user.click(screen.getByRole('tab', { name: 'All rewards' }))
  expect(await screen.findByRole('cell', { name: 'Paused' })).toBeVisible()
  expect(screen.getByText('1 / 2')).toBeVisible()
  expect(
    screen.queryByRole('tab', { name: 'Upgrade requirements' })
  ).not.toBeInTheDocument()
  expect(
    requests
      .filter((request) => request.url === '/api/user/credit/rewards')
      .map((request) => request.params)
  ).toEqual([
    { p: 1, page_size: 10, status: 'pending' },
    { p: 2, page_size: 10, status: 'pending' },
    { p: 1, page_size: 10, status: 'paid' },
    { p: 1, page_size: 10, status: 'all' },
  ])
})

it('refreshes the active page and returns to a valid page when the total shrinks', async () => {
  let reduced = false
  const requests = renderPagedRewards((config) => ({
    items:
      reduced && config.params.p === 2
        ? []
        : rewardPageRows([config.params.p === 2 ? 11 : 12]),
    total: reduced ? 1 : 11,
    counts: { pending: reduced ? 1 : 11, paid: 0, all: reduced ? 1 : 11 },
  }))
  await screen.findByRole('table', { name: 'Reward records' })
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  await screen.findByText('2 / 2')
  reduced = true
  await user.click(screen.getByRole('button', { name: 'Refresh' }))
  await waitFor(() => expect(screen.getByText('1 / 1')).toBeVisible())
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeDisabled()
  expect(
    requests
      .filter((request) => request.url === '/api/user/credit/rewards')
      .map((request) => request.params.p)
  ).toEqual([1, 2, 2, 1])
})

it('shows an empty page explicitly and keeps failed reward queries retryable', async () => {
  let failed = true
  renderPagedRewards(() => {
    if (failed) throw new Error('Reward list is unavailable')
    return { items: [], total: 0, counts: { pending: 0, paid: 0, all: 0 } }
  })
  expect(await screen.findByText('Reward list is unavailable')).toBeVisible()
  expect(screen.queryByText('No rewards yet')).not.toBeInTheDocument()
  failed = false
  await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('No rewards yet')).toBeVisible()
  expect(screen.getByText('1 / 1')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Go to previous page' })
  ).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeDisabled()
})

it('formats requirement progress after switching between the supported Chinese interface codes', async () => {
  const data = creditSelf()
  data.snapshot.referral_purchase_quota = 6172500000
  await i18next.changeLanguage('zhCN')
  render(<WalletCreditDetails data={data} />)
  expect(screen.getByRole('cell', { name: '$12,345 / $0' })).toBeVisible()
  await i18next.changeLanguage('zhTW')
  expect(screen.getByRole('cell', { name: '$12,345 / $0' })).toBeVisible()
})
