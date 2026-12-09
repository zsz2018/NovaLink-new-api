import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { CanceledError, type AxiosAdapter } from 'axios'
import { useState } from 'react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { formatQuotaWithCurrency } from '@/lib/currency'

import UserOperationsDrawer from '..'
import { getCreditConfig } from '../api'
import { OperationsTrend } from '../components/operations-trend'
import { OverviewPanel } from '../components/overview-panel'
import { PaymentsPanel } from '../components/payments-panel'
import { PurchaseSummary } from '../components/purchase-summary'
import { UsageRetention } from '../components/usage-retention'
import type {
  OperationsDay,
  OperationsPayment,
  UserOperationsOverview,
} from '../types'
import { creditConfig } from './fixtures'

const originalAdapter = api.defaults.adapter
afterEach(() => {
  api.defaults.adapter = originalAdapter
  vi.useRealTimers()
})

function overview(): UserOperationsOverview {
  return {
    range: { start: 1, end: 2, timezone_offset: 0 },
    generated_at: 1800000000,
    total_users: 10,
    enabled_users: 8,
    disabled_users: 2,
    new_users: 1,
    active_users: 0,
    inactive_users: 10,
    never_used_users: 2,
    recent_login_users: 4,
    positive_quota: 500000,
    debt_quota: 100000,
    net_quota: 400000,
    affiliate_quota: 50000,
    debt_users: 1,
    consumed_quota: 0,
    requests: 0,
    successful_topups: 3,
    online_topup_quota: 1250000,
    purchased_quota: 1750000,
    purchasing_users: 2,
    redeemed_quota: 500000,
    redemption_count: 1,
    usage_data_available: false,
    usage_granularity: 'hour',
    days: [],
    purchase_summary: {
      purchase_count: 4,
      first_purchase_users: 1,
      first_purchase_count: 1,
      repeat_purchase_users: 2,
      repeat_purchase_count: 3,
      repeat_purchase_rate: 100,
    },
    registration_cohorts: [],
    usage_retention: [],
    effective_invitation_ranking: [],
    effective_invitation_rule:
      'enabled_invitees_with_settled_usage_or_wallet_purchase',
    payments: [
      {
        provider: 'stripe',
        payment_method: 'card',
        recorded_amount: 12.5,
        verified_amount: null,
        currency: null,
        count: 2,
        evidence: 'unknown',
      },
    ],
    consumption_ranking: [],
    topup_ranking: [
      { user_id: 2, username: 'buyer', quota: 1000000, count: 2 },
    ],
    invitation_ranking: [],
  }
}

function operationsDay(overrides: Partial<OperationsDay> = {}): OperationsDay {
  return {
    date: '2026-11-25',
    registrations: 1,
    requests: 2,
    consumed_quota: 1,
    redeemed_quota: 2,
    online_topup_quota: 3,
    purchased_quota: 5,
    payments: [],
    ...overrides,
  }
}

function verifiedPayment(
  overrides: Partial<OperationsPayment> = {}
): OperationsPayment {
  return {
    provider: 'stripe',
    payment_method: 'card',
    recorded_amount: null,
    verified_amount: 0.000123456789,
    currency: 'USD',
    count: 1,
    evidence: 'verified_callback',
    ...overrides,
  }
}

function renderOverview() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <OverviewPanel />
    </QueryClientProvider>
  )
}

function OperationsDrawerPreview() {
  const [open, setOpen] = useState(false)
  return (
    <>
      <button type='button' onClick={() => setOpen(true)}>
        Open operations
      </button>
      <UserOperationsDrawer open={open} onOpenChange={setOpen} />
    </>
  )
}

it('opens operations with responsive header navigation, switches panels and restores focus on Escape', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url.endsWith('/collection-runs') || url.endsWith('/profiles')
          ? { items: [], total: 0 }
          : overview(),
    },
  }))
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const user = userEvent.setup()
  const view = render(
    <QueryClientProvider client={client}>
      <OperationsDrawerPreview />
    </QueryClientProvider>
  )
  const trigger = screen.getByRole('button', { name: 'Open operations' })
  await user.click(trigger)
  const drawer = await screen.findByRole('dialog', {
    name: 'User operations overview',
  })
  expect(drawer).toHaveAttribute('data-side', 'right')
  expect(drawer).toHaveClass('w-full', 'h-dvh', 'sm:max-w-[min(96vw,1800px)]')
  const tabs = within(drawer).getByRole('tablist', {
    name: 'User operations sections',
  })
  expect(tabs.parentElement).toHaveClass(
    'flex',
    'min-w-0',
    'overflow-x-auto',
    'overflow-y-hidden',
    'p-1'
  )
  expect(tabs).toHaveClass('shrink-0')
  const header = tabs.closest('[data-slot="sheet-header"]')
  expect(header).toContainElement(
    within(drawer).getByRole('heading', { name: 'User operations overview' })
  )
  expect(header).toHaveClass(
    'shrink-0',
    'flex-col',
    '@min-[64rem]/operations:flex-row',
    '@min-[64rem]/operations:items-center'
  )
  const titleBlock = within(drawer).getByRole('heading', {
    name: 'User operations overview',
  }).parentElement
  expect(titleBlock).not.toHaveClass('flex-1')
  expect(titleBlock).toHaveClass(
    '@min-[64rem]/operations:w-[clamp(20rem,28cqw,26rem)]',
    '@min-[64rem]/operations:shrink-0'
  )
  const panel = within(drawer).getByRole('tabpanel', { name: 'Overview' })
  expect(panel).toHaveClass(
    'min-h-0',
    'flex-1',
    'overflow-y-auto',
    'overscroll-contain'
  )
  expect(
    within(drawer).getByRole('heading', { name: 'User operations overview' })
  ).toBeVisible()
  await within(panel).findByRole('table', {
    name: 'Recorded payment amounts by provider',
  })
  await user.click(
    within(tabs).getByRole('tab', { name: 'User levels and earnings' })
  )
  const profilesPanel = screen.getByRole('tabpanel', {
    name: 'User levels and earnings',
  })
  expect(profilesPanel).toHaveClass('gap-2', 'py-2', 'sm:py-2')
  await within(profilesPanel).findByRole('table', {
    name: 'User levels and earnings',
  })
  const collectionTab = within(tabs).getByRole('tab', {
    name: 'Collection status',
  })
  await user.click(collectionTab)
  expect(collectionTab).toHaveAttribute('aria-selected', 'true')
  const collectionPanel = screen.getByRole('tabpanel', {
    name: 'Collection status',
  })
  expect(collectionTab).toHaveAttribute('aria-controls', collectionPanel.id)
  await within(collectionPanel).findByRole('table', {
    name: 'Collection status',
  })
  await user.click(within(tabs).getByRole('tab', { name: 'Overview' }))
  expect(screen.getByRole('tabpanel', { name: 'Overview' })).toBeVisible()
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: 'User operations overview' })
    ).not.toBeInTheDocument()
  )
  await waitFor(() => expect(trigger).toHaveFocus())
  view.unmount()
  client.clear()
})

it('pins the configuration toolbar flush with the drawer header without exposing scrolled content at the sides', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('/config') ? creditConfig() : overview(),
    },
  }))
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <OperationsDrawerPreview />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Open operations' }))
  await user.click(
    screen.getByRole('tab', { name: 'User levels and reward rules' })
  )
  const panel = screen.getByRole('tabpanel', {
    name: 'User levels and reward rules',
  })
  const tabs = await within(panel).findByRole('tablist', {
    name: 'Level configuration sections',
  })
  expect(panel).toHaveClass('overflow-y-auto', 'pt-0', 'sm:pt-0')
  expect(tabs.parentElement).toHaveClass('sticky', 'top-0', '-mx-4', 'sm:-mx-6')
  view.unmount()
  client.clear()
})

it('reflows summary cards and rankings against the drawer width while containing long names and exact amounts', async () => {
  const data = overview()
  data.positive_quota = 9007199254740991
  data.topup_ranking[0].username = 'LongAccountName'.repeat(12)
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data } })
  renderOverview()
  const summaryLabel = await screen.findByText('Total users', {
    selector: 'dt',
  })
  expect(summaryLabel.closest('dl')).toHaveClass(
    'grid-cols-1',
    '@min-[22rem]/overview:grid-cols-2',
    '@min-[48rem]/overview:grid-cols-3',
    '@min-[64rem]/overview:grid-cols-4',
    '@min-[88rem]/overview:grid-cols-6'
  )
  const amount = screen.getByText('Positive wallet balances', {
    selector: 'dt',
  }).nextElementSibling
  expect(amount).toHaveTextContent(
    formatQuotaWithCurrency(data.positive_quota, { fullPrecision: true })
  )
  expect(amount).toHaveClass('[overflow-wrap:anywhere]')
  const charts = screen
    .getByRole('region', { name: 'Daily operations trends' })
    .querySelectorAll('[data-slot="card"]')
  expect(charts).toHaveLength(5)
  expect(charts[0].parentElement).toHaveClass('@min-[80rem]/trends:grid-cols-6')
  for (const chart of [...charts].slice(3)) {
    expect(chart).toHaveClass('@min-[80rem]/trends:col-span-3')
  }
  const ranking = screen.getByRole('table', { name: 'Purchased quota ranking' })
  expect(ranking).toHaveTextContent(data.topup_ranking[0].username)
  expect(ranking.closest('[data-slot="card"]')?.parentElement).toHaveClass(
    'grid-cols-1',
    '@min-[48rem]/overview:grid-cols-2',
    '@min-[88rem]/overview:grid-cols-4'
  )
})

it.each([
  {
    label: 'Positive wallet balances',
    description:
      'Sum of all positive user wallet balances — Zero and negative balances are excluded',
    value: '$1',
  },
  {
    label: 'Outstanding debt',
    description:
      'Sum of the absolute values of negative user wallet balances, shown as a positive amount — For example, a wallet balance of -10 counts as 10 of outstanding debt',
    value: '$0.2',
  },
  {
    label: 'Net wallet balance',
    description:
      'Sum of all user wallet balances, including negative balances — Net wallet balance = positive wallet balances - outstanding debt — The result can be negative',
    value: '$0.8',
  },
])(
  'explains $label beside its label on hover and keyboard focus without changing its amount',
  async ({ label, description, value }) => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: overview() },
    })
    renderOverview()
    const term = await screen.findByText(label, { selector: 'dt' })
    expect(term.nextElementSibling).toHaveTextContent(value)
    const trigger = within(term).getByRole('button', {
      name: `Details for ${label}`,
    })
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
    const user = userEvent.setup()
    await user.hover(trigger)
    const tooltip = await screen.findByRole('tooltip')
    expect(tooltip).toHaveTextContent(description)
    expect(tooltip).toHaveTextContent(
      'These are current balances at the latest refresh, regardless of the selected period — Disabled users are included; deleted users are excluded'
    )
    expect(trigger).toHaveAccessibleDescription(
      `${description} These are current balances at the latest refresh, regardless of the selected period — Disabled users are included; deleted users are excluded`
    )
    await user.unhover(trigger)
    await waitFor(() =>
      expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
    )
    act(() => trigger.focus())
    await user.tab({ shift: true })
    await user.tab()
    expect(trigger).toHaveFocus()
    expect(await screen.findByRole('tooltip')).toHaveTextContent(description)
    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
    )
    expect(term.nextElementSibling).toHaveTextContent(value)
  }
)

it('loads a fresh credit policy request when the previous request is cancelled before settling', async () => {
  let markStarted: () => void = () => undefined
  const started = new Promise<void>((resolve) => {
    markStarted = resolve
  })
  const adapter = vi
    .fn<AxiosAdapter>()
    .mockImplementationOnce(
      (config) =>
        new Promise((_, reject) => {
          config.signal?.addEventListener?.('abort', () =>
            reject(new CanceledError('canceled', config))
          )
          markStarted()
        })
    )
    .mockImplementationOnce(async (config) => ({
      data: { success: true, data: creditConfig() },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }))
  api.defaults.adapter = adapter
  const controller = new AbortController()
  const first = getCreditConfig(controller.signal)
  await started
  controller.abort()
  const second = getCreditConfig(new AbortController().signal)
  const results = await Promise.allSettled([first, second])
  expect(results[0].status).toBe('rejected')
  expect(results[1]).toEqual({ status: 'fulfilled', value: creditConfig() })
  expect(adapter).toHaveBeenCalledTimes(2)
})

it('keeps sub-dollar currency values legible on the consumption axis', async () => {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(
    function (this: HTMLElement) {
      return this.tagName === 'SPAN'
        ? new DOMRect(0, 0, 40, 16)
        : new DOMRect(0, 0, 640, 256)
    }
  )
  render(
    <OperationsTrend
      usageAvailable
      days={[
        {
          date: '2026-11-25',
          registrations: 1,
          requests: 2,
          consumed_quota: 5000,
          redeemed_quota: 0,
          online_topup_quota: 0,
          purchased_quota: 0,
          payments: [],
        },
        {
          date: '2026-11-26',
          registrations: 1,
          requests: 3,
          consumed_quota: 20000,
          redeemed_quota: 0,
          online_topup_quota: 0,
          purchased_quota: 0,
          payments: [],
        },
      ]}
    />
  )
  expect(
    await within(screen.getByLabelText('Consumed quota')).findByText('$0.04')
  ).toBeVisible()
})

it('shows only a zero tick when every daily purchase quota value is zero', async () => {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(
    function (this: HTMLElement) {
      return this.tagName === 'SPAN'
        ? new DOMRect(0, 0, 40, 16)
        : new DOMRect(0, 0, 640, 256)
    }
  )
  render(
    <OperationsTrend
      usageAvailable
      days={[
        operationsDay({ online_topup_quota: 0, purchased_quota: 0 }),
        operationsDay({
          date: '2026-11-26',
          online_topup_quota: 0,
          purchased_quota: 0,
        }),
      ]}
    />
  )
  for (const label of [
    'Online top-up credited quota',
    'Total purchased quota',
  ]) {
    const chart = within(screen.getByLabelText(label))
    await waitFor(() => {
      expect(chart.getAllByText(/^\$/).map((tick) => tick.textContent)).toEqual(
        ['$0']
      )
    })
  }
})

it('uses whole-number ticks when daily registrations range from zero to one', async () => {
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(
    function (this: HTMLElement) {
      return this.tagName === 'SPAN'
        ? new DOMRect(0, 0, 40, 16)
        : new DOMRect(0, 0, 640, 256)
    }
  )
  render(
    <OperationsTrend
      usageAvailable
      days={[
        operationsDay({ registrations: 0 }),
        operationsDay({ date: '2026-11-26', registrations: 1 }),
      ]}
    />
  )
  await waitFor(() => {
    const ticks = within(
      screen.getByLabelText('New registrations')
    ).getAllByText(/^\d+(?:\.\d+)?$/)
    for (const tick of ticks) {
      expect(tick).toHaveTextContent(/^\d+$/)
    }
  })
})

it('labels unavailable usage and unknown-currency amounts without fabricating revenue', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: overview() },
  })
  renderOverview()
  const payments = await screen.findByRole('table', {
    name: 'Recorded payment amounts by provider',
  })
  expect(within(payments).getByRole('cell', { name: '12.5' })).toBeVisible()
  expect(within(payments).getByRole('cell', { name: 'Unknown' })).toBeVisible()
  expect(
    screen.getByText(
      'These recorded amounts have unconfirmed currency and are excluded from verified receipts — Amounts cannot be combined across providers'
    )
  ).toBeVisible()
  expect(
    screen.getByText(
      'Usage totals and activity rankings are unavailable for this period — Missing usage is not treated as zero'
    )
  ).toBeVisible()
  expect(
    screen.getByRole('table', { name: 'Purchased quota ranking' })
  ).toHaveTextContent('Credited purchase quota')
  expect(
    screen.getByText('Online top-up credited quota', { selector: 'dt' })
      .nextElementSibling
  ).toHaveTextContent('$2.5')
  expect(
    screen.getByText('Total purchased quota', { selector: 'dt' })
      .nextElementSibling
  ).toHaveTextContent('$3.5')
})

it.each(['refresh', 'period', 'date'] as const)(
  'keeps the layout and previous statistics stable while %s loads through the refresh button',
  async (action) => {
    // Today and Current month have distinct ranges after the first day.
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 10, 26, 12, 30, 15))
    const response = { data: { success: true, data: overview() } }
    const get = vi.spyOn(api, 'get').mockResolvedValue(response)
    renderOverview()
    const summary = await screen.findByText('Total users', { selector: 'dt' })
    const user = userEvent.setup()
    const toolbar = screen.getByRole('group', { name: 'Statistics period' })
    const refresh = within(toolbar).getByRole('button', { name: 'Refresh' })
    const icon = refresh.querySelector('svg')
    expect(icon).not.toBeNull()
    expect(icon).not.toHaveClass('animate-spin')
    expect(refresh).toHaveAttribute('aria-busy', 'false')
    let release: () => void = () => undefined
    const pending = new Promise<void>((resolve) => {
      release = resolve
    })
    get.mockImplementationOnce(async () => {
      await pending
      return response
    })

    if (action === 'refresh') {
      await user.click(refresh)
    } else if (action === 'period') {
      await user.click(within(toolbar).getByRole('button', { name: 'Today' }))
    } else {
      await user.click(within(toolbar).getAllByRole('button')[0])
      fireEvent.change(screen.getByLabelText('Start Time'), {
        target: { value: '2026-11-24T08:15:30' },
      })
      fireEvent.change(screen.getByLabelText('End Time'), {
        target: { value: '2026-11-25T09:30:15' },
      })
      await user.click(screen.getByRole('button', { name: 'Confirm' }))
    }
    await waitFor(() => expect(refresh).toHaveAttribute('aria-busy', 'true'))
    expect(refresh).toBeDisabled()
    expect(icon).toHaveClass('animate-spin')
    expect(refresh.querySelector('svg')).toBe(icon)
    expect(screen.queryByText('Updating...')).not.toBeInTheDocument()
    expect(summary).toBeVisible()
    expect(summary.closest('[aria-busy]')).toHaveAttribute('aria-busy', 'true')
    await user.click(refresh)
    expect(get).toHaveBeenCalledTimes(2)
    await act(async () => release())
    await waitFor(() => expect(refresh).toHaveAttribute('aria-busy', 'false'))
    expect(refresh).toBeEnabled()
    expect(icon).not.toHaveClass('animate-spin')
    expect(summary).toBeVisible()
  }
)

it('clears the refresh button busy state after an update fails and offers retry', async () => {
  const response = { data: { success: true, data: overview() } }
  const get = vi.spyOn(api, 'get').mockResolvedValue(response)
  renderOverview()
  await screen.findByText('Total users', { selector: 'dt' })
  let rejectUpdate: (error: Error) => void = () => undefined
  const pending = new Promise<void>((_, reject) => {
    rejectUpdate = reject
  })
  get.mockImplementationOnce(async () => {
    await pending
    return response
  })
  const user = userEvent.setup()
  const refresh = screen.getByRole('button', { name: 'Refresh' })
  await user.click(refresh)
  await waitFor(() => expect(refresh).toHaveAttribute('aria-busy', 'true'))
  await act(async () =>
    rejectUpdate(new Error('Statistics temporarily unavailable'))
  )
  await screen.findByText('Statistics temporarily unavailable')
  expect(refresh).toHaveAttribute('aria-busy', 'false')
  expect(refresh).toBeEnabled()
  expect(refresh.querySelector('svg')).not.toHaveClass('animate-spin')
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
})

it('shows a retry state when statistics loading fails', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: false, message: 'Statistics temporarily unavailable' },
  })
  renderOverview()
  expect(
    await screen.findByText('Statistics temporarily unavailable')
  ).toBeVisible()
  expect(screen.getByRole('button', { name: 'Retry' })).toBeEnabled()
  expect(
    screen.queryByRole('table', {
      name: 'Recorded payment amounts by provider',
    })
  ).not.toBeInTheDocument()
})

it('starts with filters and summary cards without explanatory rows when usage is available', async () => {
  const data = overview()
  data.usage_data_available = true
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data } })
  renderOverview()
  const summary = await screen.findByText('Total users', { selector: 'dt' })
  expect(screen.getByRole('group', { name: 'Statistics period' })).toBeVisible()
  expect(screen.queryByText('Statistics period')).not.toBeInTheDocument()
  expect(
    screen.queryByText(/Current users and balances as of/)
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText(
      'Usage activity is summarized by hour — Partial hours may be incomplete'
    )
  ).not.toBeInTheDocument()
  expect(summary.closest('dl')?.parentElement?.firstElementChild).toBe(
    summary.closest('dl')
  )
})

it('shows the log date-range picker before inline periods and an aligned refresh action, with wrapping on narrow screens', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: overview() },
  })
  renderOverview()
  await screen.findByRole('table', {
    name: 'Recorded payment amounts by provider',
  })
  const toolbar = screen.getByRole('group', { name: 'Statistics period' })
  expect(toolbar).toHaveClass('flex', 'flex-wrap', 'items-center')
  const buttons = within(toolbar).getAllByRole('button')
  expect(buttons[0]).toHaveAttribute('aria-haspopup', 'dialog')
  expect(buttons.slice(1).map((button) => button.textContent)).toEqual([
    'Today',
    'This week',
    'Current month',
    'Last 3 months',
    'Last 6 months',
    'This year',
    'Refresh',
  ])
  expect(buttons[0]).toHaveClass(
    'w-full',
    'h-auto',
    'min-h-8',
    '@min-[32rem]/overview:w-auto'
  )
  expect(
    within(toolbar).getByRole('button', { name: 'Current month' })
  ).toHaveAttribute('aria-pressed', 'true')
  expect(within(toolbar).queryByRole('combobox')).not.toBeInTheDocument()
})

it('applies each inline period to the displayed date range and refreshes only the new current period', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  const now = new Date(2026, 10, 26, 12, 30, 15)
  vi.setSystemTime(now)
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: overview() },
  })
  renderOverview()
  const user = userEvent.setup()
  await screen.findByRole('table', {
    name: 'Recorded payment amounts by provider',
  })
  for (const [label, start] of [
    ['Today', new Date(2026, 10, 26)],
    ['This week', new Date(2026, 10, 23)],
    ['Current month', new Date(2026, 10, 1)],
    ['Last 3 months', new Date(2026, 8, 1)],
    ['Last 6 months', new Date(2026, 5, 1)],
    ['This year', new Date(2026, 0, 1)],
  ] as const) {
    await user.click(screen.getByRole('button', { name: label }))
    expect(screen.getByRole('button', { name: label })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(
        '/api/user/operations/overview',
        expect.objectContaining({
          params: {
            start: start.getTime() / 1000,
            end: new Date(2026, 10, 26, 13, 30, 15).getTime() / 1000,
            timezone_offset: -now.getTimezoneOffset(),
          },
        })
      )
    )
  }
  const beforeRefresh = get.mock.calls.length
  vi.setSystemTime(new Date(2027, 0, 2, 9, 15, 30))
  await user.click(screen.getByRole('button', { name: 'Refresh' }))
  await waitFor(() => expect(get).toHaveBeenCalledTimes(beforeRefresh + 1))
  expect(get).toHaveBeenLastCalledWith(
    '/api/user/operations/overview',
    expect.objectContaining({
      params: {
        start: new Date(2027, 0, 1).getTime() / 1000,
        end: new Date(2027, 0, 2, 10, 15, 30).getTime() / 1000,
        timezone_offset: -new Date(2027, 0, 2).getTimezoneOffset(),
      },
    })
  )
})

it('offers five rolling-day presets inside the picker without calendar duplicates and applies the chosen range immediately', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  const now = new Date(2026, 10, 26, 12, 30, 15)
  vi.setSystemTime(now)
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: overview() },
  })
  renderOverview()
  await screen.findByRole('table', {
    name: 'Recorded payment amounts by provider',
  })
  const user = userEvent.setup()
  const toolbar = screen.getByRole('group', { name: 'Statistics period' })
  const trigger = within(toolbar).getAllByRole('button')[0]
  for (const [label, start] of [
    ['7 Days', new Date(2026, 10, 20)],
    ['30 Days', new Date(2026, 9, 28)],
    ['90 days', new Date(2026, 7, 29)],
    ['180 days', new Date(2026, 4, 31)],
    ['360 days', new Date(2025, 11, 2)],
  ] as const) {
    await user.click(trigger)
    const popup = screen.getByRole('dialog')
    expect(
      within(popup)
        .getAllByRole('button')
        .map((button) => button.textContent)
    ).toEqual([
      '7 Days',
      '30 Days',
      '90 days',
      '180 days',
      '360 days',
      'Confirm',
    ])
    await user.click(within(popup).getByRole('button', { name: label }))
    await waitFor(() =>
      expect(get).toHaveBeenLastCalledWith(
        '/api/user/operations/overview',
        expect.objectContaining({
          params: {
            start: start.getTime() / 1000,
            end: new Date(2026, 10, 26, 13, 30, 15).getTime() / 1000,
            timezone_offset: -now.getTimezoneOffset(),
          },
        })
      )
    )
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
    expect(
      within(toolbar).queryByRole('button', { pressed: true })
    ).not.toBeInTheDocument()
    await user.click(trigger)
    expect(
      new Date((screen.getByLabelText('Start Time') as HTMLInputElement).value)
    ).toEqual(start)
    expect(
      new Date((screen.getByLabelText('End Time') as HTMLInputElement).value)
    ).toEqual(new Date(2026, 10, 26, 13, 30, 15))
    await user.keyboard('{Escape}')
  }
})

it('keeps date edits as a draft until confirmation, rejects missing or reversed times, and preserves exact custom times on refresh', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: overview() },
  })
  renderOverview()
  await screen.findByRole('table', {
    name: 'Recorded payment amounts by provider',
  })
  const user = userEvent.setup()
  const toolbar = screen.getByRole('group', { name: 'Statistics period' })
  await user.click(within(toolbar).getAllByRole('button')[0])
  expect(screen.getByRole('button', { name: '7 Days' })).toBeVisible()
  fireEvent.change(screen.getByLabelText('Start Time'), {
    target: { value: '2026-11-25T09:30:15' },
  })
  fireEvent.change(screen.getByLabelText('End Time'), { target: { value: '' } })
  expect(get).toHaveBeenCalledTimes(1)
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Choose a valid date range'
  )
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeDisabled()
  expect(get).toHaveBeenCalledTimes(1)

  await user.click(within(toolbar).getAllByRole('button')[0])
  fireEvent.change(screen.getByLabelText('End Time'), {
    target: { value: '2026-11-24T17:45:59' },
  })
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(screen.getByRole('alert')).toBeVisible()
  expect(get).toHaveBeenCalledTimes(1)

  await user.click(within(toolbar).getAllByRole('button')[0])
  fireEvent.change(screen.getByLabelText('End Time'), {
    target: { value: '2026-11-26T17:45:59' },
  })
  await user.click(screen.getByRole('button', { name: 'Confirm' }))
  const expected = {
    start: new Date(2026, 10, 25, 9, 30, 15).getTime() / 1000,
    end: new Date(2026, 10, 26, 17, 45, 59).getTime() / 1000,
    timezone_offset: -new Date().getTimezoneOffset(),
  }
  await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
  expect(get).toHaveBeenLastCalledWith(
    '/api/user/operations/overview',
    expect.objectContaining({ params: expected })
  )
  expect(
    within(toolbar).queryByRole('button', { pressed: true })
  ).not.toBeInTheDocument()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Refresh' }))
  await waitFor(() => expect(get).toHaveBeenCalledTimes(3))
  expect(get).toHaveBeenLastCalledWith(
    '/api/user/operations/overview',
    expect.objectContaining({ params: expected })
  )
})

it('switches daily charts to an exact table with purchase quota and unavailable usage', async () => {
  render(<OperationsTrend usageAvailable={false} days={[operationsDay()]} />)
  const user = userEvent.setup()
  const section = screen.getByRole('region', {
    name: 'Daily operations trends',
  })
  expect(within(section).getByRole('tab', { name: 'Chart' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  await user.click(within(section).getByRole('tab', { name: 'Table' }))
  expect(within(section).getByRole('tab', { name: 'Table' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
  const table = within(section).getByRole('table')
  expect(
    within(table).getByRole('columnheader', {
      name: 'Online top-up credited quota',
    })
  ).toBeVisible()
  expect(within(table).getByRole('cell', { name: '$0.000006' })).toBeVisible()
  expect(within(table).getByRole('cell', { name: '$0.00001' })).toBeVisible()
  expect(within(table).getByRole('cell', { name: '$0.000004' })).toBeVisible()
  expect(
    within(table).getAllByRole('cell', { name: 'Unavailable' })
  ).toHaveLength(2)
  await user.click(within(section).getByRole('tab', { name: 'Chart' }))
  expect(within(section).queryByRole('table')).not.toBeInTheDocument()
  expect(
    within(section).getByLabelText('Online top-up credited quota')
  ).toBeVisible()
  expect(within(section).getByLabelText('Total purchased quota')).toBeVisible()
})

it('shows an empty state for missing daily data and keeps the table view available', async () => {
  render(<OperationsTrend usageAvailable days={[]} />)
  expect(screen.getAllByText('No Data')).toHaveLength(5)
  expect(screen.queryByRole('application')).not.toBeInTheDocument()
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'Table' }))
  expect(within(screen.getByRole('table')).getByText('No Data')).toBeVisible()
})

it('reports successful redemption receipts for the selected period, including a zero total', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(2026, 10, 26, 12, 30, 15))
  const data = { ...overview(), redeemed_quota: 625000, redemption_count: 3 }
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce({ data: { success: true, data } })
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: { ...data, redeemed_quota: 0, redemption_count: 0 },
      },
    })
  renderOverview()

  const receipts = await within(
    await screen.findByRole('region', { name: 'Payment analysis' })
  ).findByRole('region', { name: 'Redemption code receipts' })
  expect(within(receipts).getByText('$1.25')).toBeVisible()
  expect(within(receipts).getByText('3')).toBeVisible()
  expect(screen.getByText('No verified payment receipts')).toBeVisible()

  await userEvent.click(screen.getByRole('button', { name: 'Today' }))
  expect(await within(receipts).findByText('$0')).toBeVisible()
  expect(within(receipts).getByText('0')).toBeVisible()
})

it('shows daily CNY revenue, excluded payments and the redemption trend from the same day rows', () => {
  render(
    <PaymentsPanel
      payments={[]}
      redeemedQuota={500000}
      redemptionCount={1}
      revenueExchangeRate={8}
      days={[
        operationsDay({
          redemption_count: 1,
          revenue: {
            verified_cny: 80,
            redemption_cny: 8,
            total_cny: 88,
            included_count: 2,
            excluded_count: 3,
          },
        }),
        operationsDay({
          date: '2026-11-26',
          redemption_count: 0,
          revenue: {
            verified_cny: 0,
            redemption_cny: 0,
            total_cny: 0,
            included_count: 0,
            excluded_count: 0,
          },
        }),
      ]}
    />
  )
  const table = screen.getByRole('table', { name: 'Daily total revenue' })
  const partialDay = within(table).getByRole('row', { name: /^2026-11-25/ })
  for (const value of ['80', '8', '88', 'Partial total · 3 excluded', '2']) {
    expect(within(partialDay).getByText(value)).toBeVisible()
  }
  expect(
    within(table).getByRole('row', { name: '2026-11-26 0 0 0 0' })
  ).toBeVisible()
  expect(screen.getByText('Site exchange rate: 1 USD = 8 CNY')).toBeVisible()
  expect(
    screen.getByLabelText('Daily redemption code receipts (CNY)')
  ).toBeVisible()
})

it('keeps verified receipt precision and changes both chart and table to the selected currency', async () => {
  const usd = verifiedPayment()
  const cny = verifiedPayment({
    provider: 'epay',
    payment_method: 'alipay',
    currency: 'CNY',
    verified_amount: 12.1234567890123,
  })
  render(
    <PaymentsPanel
      redeemedQuota={0}
      redemptionCount={0}
      payments={[usd, cny]}
      days={[
        operationsDay({ payments: [usd, cny] }),
        operationsDay({ date: '2026-11-26' }),
      ]}
    />
  )
  const user = userEvent.setup()
  const summary = screen.getByRole('table', {
    name: 'Verified payment receipts',
  })
  expect(
    within(summary).getByRole('cell', { name: '12.1234567890123' })
  ).toBeVisible()
  expect(
    within(summary).queryByRole('cell', { name: 'USD' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('combobox', { name: 'Receipt currency' }))
  await user.click(screen.getByRole('option', { name: 'USD' }))
  expect(
    within(summary).getByRole('cell', { name: '0.000123456789' })
  ).toBeVisible()
  expect(
    within(summary).queryByRole('cell', { name: 'CNY' })
  ).not.toBeInTheDocument()
  expect(screen.getByLabelText('stripe / card receipts (USD)')).toBeVisible()
  const tabs = screen.getByRole('tablist', { name: 'Receipt trend display' })
  await user.click(within(tabs).getByRole('tab', { name: 'Table' }))
  const daily = screen.getByRole('table', {
    name: 'Daily verified payment receipts',
  })
  expect(
    within(daily).getByRole('cell', { name: '0.000123456789' })
  ).toBeVisible()
  expect(
    within(daily).getByRole('row', {
      name: '2026-11-26 stripe card Verified provider callback USD 0 0',
    })
  ).toBeVisible()
  expect(
    within(daily).queryByRole('cell', { name: 'CNY' })
  ).not.toBeInTheDocument()
  await user.click(within(tabs).getByRole('tab', { name: 'Chart' }))
  expect(
    screen.queryByRole('table', { name: 'Daily verified payment receipts' })
  ).not.toBeInTheDocument()
  expect(screen.getByLabelText('stripe / card receipts (USD)')).toBeVisible()
})

it('keeps unknown recorded amounts visible without a currency or a verified receipt total', () => {
  const data = overview()
  data.payments[0].recorded_amount = null
  render(
    <PaymentsPanel
      payments={data.payments}
      days={[]}
      redeemedQuota={0}
      redemptionCount={0}
    />
  )
  const recorded = screen.getByRole('table', {
    name: 'Recorded payment amounts by provider',
  })
  expect(
    within(recorded).getAllByRole('cell', { name: 'Unknown' })
  ).toHaveLength(2)
  expect(screen.getByText('No verified payment receipts')).toBeVisible()
  expect(
    screen.queryByRole('combobox', { name: 'Receipt currency' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('tablist', { name: 'Receipt trend display' })
  ).not.toBeInTheDocument()
})

it('shows a verified zero amount and an unknown verified amount as different values', () => {
  render(
    <PaymentsPanel
      redeemedQuota={0}
      redemptionCount={0}
      payments={[
        verifiedPayment({ verified_amount: 0 }),
        verifiedPayment({ provider: 'creem', verified_amount: null }),
      ]}
      days={[]}
    />
  )
  const table = screen.getByRole('table', { name: 'Verified payment receipts' })
  expect(
    within(table).getByRole('row', {
      name: 'stripe card Verified provider callback USD 0 1',
    })
  ).toBeVisible()
  expect(
    within(table).getByRole('row', {
      name: 'creem card Verified provider callback USD Unknown 1',
    })
  ).toBeVisible()
})

it('shows weighted purchase rates with label-adjacent tooltips that explain their actual user denominators', async () => {
  render(
    <PurchaseSummary
      purchasingUsers={4}
      summary={{
        purchase_count: 6,
        first_purchase_users: 3,
        first_purchase_count: 3,
        repeat_purchase_users: 2,
        repeat_purchase_count: 3,
        repeat_purchase_rate: 50,
      }}
      cohorts={[
        {
          date: '2026-11-24',
          registered_users: 1,
          purchasing_users: 1,
          purchase_conversion_rate: 100,
        },
        {
          date: '2026-11-25',
          registered_users: 3,
          purchasing_users: 0,
          purchase_conversion_rate: 0,
        },
      ]}
    />
  )
  const repeatLabel = screen.getByText('Repeat-purchase rate', {
    selector: 'dt',
  })
  const conversionLabel = screen.getByText('Purchase conversion rate', {
    selector: 'dt',
  })
  expect(repeatLabel.nextElementSibling).toHaveTextContent('50%')
  expect(conversionLabel.nextElementSibling).toHaveTextContent('25%')
  expect(
    screen.queryByText(
      'Repeat-purchase rate: 2 of 4 purchasing users in the selected period'
    )
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText(
      '1 of 4 users registered during the period purchased wallet credit by the observation cutoff'
    )
  ).not.toBeInTheDocument()
  const user = userEvent.setup()
  const repeatDetails = within(repeatLabel).getByRole('button', {
    name: 'Repeat-purchase rate details',
  })
  await user.hover(repeatDetails)
  expect(await screen.findByRole('tooltip')).toHaveTextContent(
    'Repeat-purchase rate: 2 of 4 purchasing users in the selected period'
  )
  await user.unhover(repeatDetails)
  await waitFor(() =>
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
  )
  await user.hover(
    within(conversionLabel).getByRole('button', {
      name: 'Purchase conversion rate details',
    })
  )
  expect(await screen.findByRole('tooltip')).toHaveTextContent(
    '1 of 4 users registered during the period purchased wallet credit by the observation cutoff'
  )
  const table = screen.getByRole('table', {
    name: 'Registration purchase conversion',
  })
  expect(
    within(table).getByRole('row', { name: '2026-11-24 1 1 100%' })
  ).toBeVisible()
  expect(
    within(table).getByRole('row', { name: '2026-11-25 3 0 0%' })
  ).toBeVisible()
})

it('shows explicit empty samples and their explanations when no users can form a purchase-rate denominator', async () => {
  render(
    <PurchaseSummary
      purchasingUsers={0}
      summary={{
        purchase_count: 0,
        first_purchase_users: 0,
        first_purchase_count: 0,
        repeat_purchase_users: 0,
        repeat_purchase_count: 0,
        repeat_purchase_rate: null,
      }}
      cohorts={[]}
    />
  )
  expect(
    screen.getByText('Repeat-purchase rate', { selector: 'dt' })
      .nextElementSibling
  ).toHaveTextContent('No purchase data')
  expect(
    screen.getByText('Purchase conversion rate', { selector: 'dt' })
      .nextElementSibling
  ).toHaveTextContent('No registrations')
  expect(screen.queryByText('0%')).not.toBeInTheDocument()
  expect(screen.queryByText('Unavailable')).not.toBeInTheDocument()
  const user = userEvent.setup()
  await user.tab()
  expect(
    screen.getByRole('button', {
      name: 'Details for First and repeat purchases',
    })
  ).toHaveFocus()
  await user.tab()
  expect(
    screen.getByRole('button', { name: 'Repeat-purchase rate details' })
  ).toHaveFocus()
  expect(await screen.findByRole('tooltip')).toHaveTextContent(
    'No users made a wallet purchase during the selected period, so the repeat-purchase rate cannot be calculated'
  )
  await user.keyboard('{Escape}')
  await waitFor(() =>
    expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
  )
  await user.tab()
  expect(
    screen.getByRole('button', { name: 'Purchase conversion rate details' })
  ).toHaveFocus()
  expect(await screen.findByRole('tooltip')).toHaveTextContent(
    'No users registered during the selected period, so the purchase conversion rate cannot be calculated'
  )
})

it('shows zero rates when there are purchasing and registration samples but no repeat purchases or converted users', () => {
  render(
    <PurchaseSummary
      purchasingUsers={2}
      summary={{
        purchase_count: 2,
        first_purchase_users: 2,
        first_purchase_count: 2,
        repeat_purchase_users: 0,
        repeat_purchase_count: 0,
        repeat_purchase_rate: 0,
      }}
      cohorts={[
        {
          date: '2026-11-25',
          registered_users: 2,
          purchasing_users: 0,
          purchase_conversion_rate: 0,
        },
      ]}
    />
  )
  for (const label of ['Repeat-purchase rate', 'Purchase conversion rate']) {
    expect(
      screen.getByText(label, { selector: 'dt' }).nextElementSibling
    ).toHaveTextContent(/^0%$/)
  }
  expect(
    within(
      screen.getByRole('table', { name: 'Registration purchase conversion' })
    ).getByRole('row', { name: '2026-11-25 2 0 0%' })
  ).toBeVisible()
  expect(screen.queryByText('No purchase data')).not.toBeInTheDocument()
  expect(screen.queryByText('No registrations')).not.toBeInTheDocument()
})

it('keeps missing rates unavailable when a denominator exists instead of substituting zero or an empty sample', () => {
  const data = overview()
  render(
    <PurchaseSummary
      purchasingUsers={data.purchasing_users}
      summary={{ ...data.purchase_summary, repeat_purchase_rate: null }}
      cohorts={[
        {
          date: '2026-11-25',
          registered_users: 2,
          purchasing_users: 0,
          purchase_conversion_rate: null,
        },
      ]}
    />
  )
  expect(
    screen.getByText('Repeat-purchase rate', { selector: 'dt' })
      .nextElementSibling
  ).toHaveTextContent(/^Unavailable$/)
  expect(
    within(
      screen.getByRole('table', { name: 'Registration purchase conversion' })
    ).getByRole('cell', { name: 'Unavailable' })
  ).toBeVisible()
  expect(screen.queryByText('No purchase data')).not.toBeInTheDocument()
  expect(screen.queryByText('No registrations')).not.toBeInTheDocument()
})

it('keeps missing and immature retention unavailable while showing partial coverage denominators', () => {
  render(
    <UsageRetention
      rows={[
        {
          day: 1,
          mature_users: 10,
          eligible_users: 0,
          unknown_users: 10,
          retained_users: 0,
          rate: null,
          status: 'unavailable',
          reason: 'usage_history_coverage_unknown',
        },
        {
          day: 7,
          mature_users: 0,
          eligible_users: 0,
          unknown_users: 0,
          retained_users: 0,
          rate: null,
          status: 'immature',
          reason: 'cohort_not_mature',
        },
        {
          day: 30,
          mature_users: 10,
          eligible_users: 4,
          unknown_users: 6,
          retained_users: 1,
          rate: 25,
          status: 'partial',
          reason: 'usage_collection_gap',
        },
      ]}
    />
  )
  const missing = screen.getByRole('region', { name: 'Day 1 usage retention' })
  expect(within(missing).getAllByText('Unavailable')).toHaveLength(2)
  expect(
    within(missing).getByText(
      'Reliable usage history is unavailable for the target day'
    )
  ).toBeVisible()
  const immature = screen.getByRole('region', { name: 'Day 7 usage retention' })
  expect(within(immature).getByText('Not yet mature')).toBeVisible()
  expect(within(immature).getByText('Unavailable')).toBeVisible()
  const partial = screen.getByRole('region', { name: 'Day 30 usage retention' })
  expect(within(partial).getByText('25%')).toBeVisible()
  expect(
    within(partial).getByText('1 retained / 4 users with complete observations')
  ).toBeVisible()
  expect(
    within(partial).getByText(
      '10 mature users; 6 without complete observations'
    )
  ).toBeVisible()
  expect(within(partial).getByText('Partial observations')).toBeVisible()
  expect(screen.queryByText('0%')).not.toBeInTheDocument()
})

it('preserves a measured zero retention rate when complete history is available', () => {
  render(
    <UsageRetention
      rows={[
        {
          day: 1,
          mature_users: 3,
          eligible_users: 3,
          unknown_users: 0,
          retained_users: 0,
          rate: 0,
          status: 'available',
          reason: '',
        },
      ]}
    />
  )
  const day = screen.getByRole('region', { name: 'Day 1 usage retention' })
  expect(within(day).getByText('0%')).toBeVisible()
  expect(within(day).getByText('Complete observations')).toBeVisible()
})

it('shows registered invitation and effective invitation rankings separately', async () => {
  const data = overview()
  data.usage_data_available = true
  data.consumption_ranking = [
    { user_id: 12345, username: 'consumer', quota: 500000, count: 6 },
  ]
  data.invitation_ranking = [
    { user_id: 1, username: 'inviter', quota: 0, count: 8 },
  ]
  data.effective_invitation_ranking = [
    { user_id: 1, username: 'inviter', quota: 0, count: 3 },
  ]
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data } })
  renderOverview()
  const registrations = await screen.findByRole('table', {
    name: 'Invitation ranking',
  })
  const effective = screen.getByRole('table', {
    name: 'Effective invitation ranking',
  })
  expect(within(registrations).getByRole('cell', { name: '8' })).toBeVisible()
  expect(within(effective).getByRole('cell', { name: '3' })).toBeVisible()
  for (const [table, id, username] of [
    [
      screen.getByRole('table', { name: 'Consumption ranking' }),
      '12345',
      'consumer',
    ],
    [
      screen.getByRole('table', { name: 'Purchased quota ranking' }),
      '2',
      'buyer',
    ],
    [registrations, '1', 'inviter'],
    [effective, '1', 'inviter'],
  ] as const) {
    expect(
      within(table).getByRole('columnheader', { name: 'User ID' })
    ).toBeVisible()
    const row = within(table).getByRole('row', {
      name: new RegExp(`^${id} ${username} `),
    })
    const cells = within(row).getAllByRole('cell')
    expect(cells[0]).toHaveTextContent(new RegExp(`^${id}$`))
    expect(cells[1]).toHaveTextContent(username)
  }
  const user = userEvent.setup()
  for (const [label, explanation] of [
    [
      'First and repeat purchases',
      'First and repeat purchases use lifetime wallet purchase and recharge code redemption history. Gift codes and subscriptions are excluded. A user can make both a first and repeat purchase during the period.',
    ],
    [
      'Registration cohort usage retention',
      'Retention means settled paid usage on day 1, 7 or 30 after registration — Only users whose target day has ended and has complete usage history enter the rate',
    ],
    [
      'Invitation ranking',
      'Ranks inviters by users registered during the selected period',
    ],
    [
      'Effective invitation ranking',
      'Counts invited users registered during the period who made a wallet purchase or settled paid usage before the period ends — Both accounts must be enabled — This activity metric differs from the effective paid purchase contributions used for user levels',
    ],
  ]) {
    expect(screen.queryByText(explanation)).not.toBeInTheDocument()
    const trigger = screen.getByRole('button', { name: `Details for ${label}` })
    await user.hover(trigger)
    expect(await screen.findByRole('tooltip')).toHaveTextContent(explanation)
    await user.unhover(trigger)
    await waitFor(() =>
      expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
    )
  }
})

it('keeps verified Alipay callback and provider query receipts distinct in the daily report', async () => {
  const user = userEvent.setup()
  const callback = verifiedPayment({
    provider: 'alipay_direct',
    payment_method: 'alipay',
    currency: 'CNY',
    verified_amount: 7.3,
  })
  const query = {
    ...callback,
    evidence: 'verified_query' as const,
    verified_amount: 14.6,
  }
  render(
    <PaymentsPanel
      payments={[callback, query]}
      days={[operationsDay({ payments: [callback, query] })]}
      redeemedQuota={0}
      redemptionCount={0}
    />
  )
  await user.click(
    within(
      screen.getByRole('tablist', { name: 'Receipt trend display' })
    ).getByRole('tab', { name: 'Table' })
  )
  const daily = screen.getByRole('table', {
    name: 'Daily verified payment receipts',
  })
  expect(
    within(daily).getByRole('row', {
      name: /Alipay \(Official\).*Verified provider callback CNY 7.3/,
    })
  ).toBeVisible()
  expect(
    within(daily).getByRole('row', {
      name: /Alipay \(Official\).*Verified provider query CNY 14.6/,
    })
  ).toBeVisible()
})
