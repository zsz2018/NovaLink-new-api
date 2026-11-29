import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, type InternalAxiosRequestConfig } from 'axios'
import { afterEach, beforeEach, expect, it } from 'vitest'

import { api } from '@/lib/api'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { useAuthStore } from '@/stores/auth-store'

import { getRewards } from '../api'
import { RewardTable } from '../components/reward-table'
import { RewardsPanel } from '../components/rewards-panel'
import type { OperationsHealth, Page, UserReward } from '../types'
import { creditSelf, operationsHealth } from './fixtures'

const originalAdapter = api.defaults.adapter
const clients: QueryClient[] = []
const scope = 'admin.user.reward'
const context = { reward_id: 1, change_hash: 'exact-reward-change' }
let requests: InternalAxiosRequestConfig[]
let rewards: Page<UserReward>
let health: OperationsHealth
let listFailure: string
let actionFailure: string
let actionConflict: boolean
let method: 'session' | 'password'

beforeEach(() => {
  requests = []
  rewards = { items: [creditSelf().rewards[0]], total: 41 }
  health = operationsHealth()
  listFailure = ''
  actionFailure = ''
  actionConflict = false
  method = 'session'
  useAuthStore.getState().auth.setBundle({
    access_token: 'test-access-token',
    token_type: 'Bearer',
    access_expires_at: 9999999999,
    user: { id: 1, username: 'root', role: 100 },
    session: {
      sid: 'test-session',
      current: true,
      login_method: 'password',
      ip: '',
      user_agent: '',
      created_at: 1760000000,
      last_active_at: 1760000000,
      expires_at: 9999999999,
    },
  })
  api.defaults.adapter = async (config) => {
    requests.push(config)
    let data: unknown
    let message = ''
    if (config.url?.endsWith('/operations/rewards')) {
      data = rewards
      message = listFailure
    } else if (config.url?.endsWith('/health')) data = health
    else if (config.url?.endsWith('/events')) {
      data = {
        items: [
          {
            id: 1,
            reward_id: 1,
            actor_id: 7,
            action: 'pause',
            reason: 'Operator wrote manual_review',
            before_status: 'pending',
            after_status: 'paused',
            created_at: 1760000300,
          },
        ],
        total: 21,
      }
    } else if (config.url?.endsWith('/operations/verification')) {
      data = { scope, context }
    } else if (config.url === '/api/verify/methods') {
      data = {
        scope,
        methods: [{ method, available: true }],
        oauth_providers: [],
        password_encryption_enabled: false,
      }
    } else if (config.url === '/api/verify') {
      data = {
        scope,
        method,
        proof_token: 'reward-proof',
        expires_at: 9999999999,
      }
    } else if (config.url?.endsWith('/actions')) {
      message = actionFailure
      if (actionConflict) {
        throw new AxiosError(
          'Reward version changed',
          'ERR_BAD_REQUEST',
          config,
          undefined,
          {
            data: { success: false, message: 'Reward version changed' },
            status: 409,
            statusText: 'Conflict',
            headers: {},
            config,
          }
        )
      }
      if (!message) {
        rewards = {
          items: [
            {
              ...rewards.items[0],
              status: 'paused',
              version: 2,
              wait_reason: 'manual_review',
            },
          ],
          total: 1,
        }
      }
    } else throw new Error(`Unexpected request: ${config.method} ${config.url}`)
    return {
      data: { success: !message, message, data },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }
  }
})

afterEach(() => {
  for (const client of clients) client.clear()
  clients.length = 0
  api.defaults.adapter = originalAdapter
  useAuthStore.getState().auth.reset()
})

function renderRewards() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  return render(
    <QueryClientProvider client={client}>
      <RewardsPanel />
    </QueryClientProvider>
  )
}

it('fills the available reward filter width and lets actions wrap below the fields', async () => {
  renderRewards()
  await screen.findByRole('table', { name: 'Reward records' })
  const form = screen.getByRole('button', { name: 'Filter' }).closest('form')
  expect(form).toHaveClass(
    'grid',
    'min-w-0',
    'grid-cols-1',
    '@xl/operations:grid-cols-2',
    '@5xl/operations:grid-cols-3',
    '@7xl/operations:grid-cols-5'
  )
  for (const label of ['Reward status', 'Reward type']) {
    expect(screen.getByLabelText(label).parentElement).toHaveClass(
      'flex',
      'w-full'
    )
  }
  for (const label of ['User ID', 'Reward start time', 'Reward end time']) {
    expect(screen.getByLabelText(label)).toHaveClass('min-w-0', 'max-w-full')
  }
  expect(
    screen.getByRole('button', { name: 'Filter' }).parentElement
  ).toHaveClass(
    'col-span-full',
    'flex-wrap',
    '[&>button]:w-full',
    '@sm/operations:[&>button]:w-auto',
    '[&>button]:whitespace-normal'
  )
})

it('contains the reward records and health tables and wraps long reward details and actions', async () => {
  const reason = 'UnbrokenRewardReason'.repeat(30)
  rewards.items[0].pause_reason = reason
  renderRewards()
  const table = await screen.findByRole('table', { name: 'Reward records' })
  expect(table).toHaveClass('table-fixed', 'min-w-[80rem]')
  expect(table.closest('[data-slot=table-container]')).toHaveClass(
    'overflow-x-auto'
  )
  expect(table.parentElement?.parentElement).toHaveClass(
    'min-w-0',
    'max-w-full'
  )
  expect(screen.getByText(reason)).toBeVisible()
  expect(screen.getByText(reason).parentElement).toHaveClass(
    '[overflow-wrap:anywhere]',
    'whitespace-normal'
  )
  expect(
    screen.getByRole('button', { name: 'Pause reward' }).parentElement
  ).toHaveClass('flex-wrap', '[&>button]:whitespace-normal')
  const healthTable = await screen.findByRole('table', {
    name: 'Reward processing status',
  })
  expect(healthTable).toHaveClass(
    'table-fixed',
    '[&_.truncate]:whitespace-normal'
  )
  expect(healthTable.parentElement?.parentElement).toHaveClass(
    'min-w-0',
    'max-w-full'
  )
})

it('clears the cache synchronization alert when refreshed health reports no pending syncs', async () => {
  renderRewards()
  const region = within(screen.getByRole('region', { name: 'Reward health' }))
  expect(await region.findByRole('status')).toHaveTextContent(
    'Balance synchronization pending: 3'
  )
  health = { ...health, cache_sync_pending: 0, alerts: [] }

  await userEvent
    .setup()
    .click(region.getByRole('button', { name: 'Refresh reward health' }))

  expect(await region.findByText('No reward alerts')).toBeVisible()
  expect(
    region.getByRole('row', { name: 'Balance synchronization pending 0' })
  ).toBeVisible()
})

it('keeps reward history and action portals independent of the drawer width', async () => {
  const user = userEvent.setup()
  renderRewards()
  await user.click(
    await screen.findByRole('button', { name: 'Reward history' })
  )
  const history = await screen.findByRole('dialog', { name: 'Reward history' })
  expect(history).toHaveClass(
    'min-w-0',
    'sm:max-w-[min(90rem,calc(100vw-2rem))]'
  )
  const table = await within(history).findByRole('table', {
    name: 'Reward history',
  })
  expect(table).toHaveClass(
    'table-fixed',
    'min-w-[56rem]',
    '[&_.truncate]:whitespace-normal'
  )
  expect(
    within(history)
      .getByRole('navigation', { name: 'Page' })
      .closest('[data-slot=table-container]')
  ).toBeNull()
  await user.click(within(history).getByRole('button', { name: 'Close' }))
  await user.click(screen.getByRole('button', { name: 'Pause reward' }))
  const action = await screen.findByRole('dialog', { name: 'Pause reward' })
  expect(action.querySelector('[data-slot=dialog-description]')).toHaveClass(
    '[overflow-wrap:anywhere]'
  )
  expect(action.querySelector('[data-slot=dialog-footer]')).toHaveClass(
    'flex-wrap',
    '[&>button]:whitespace-normal'
  )
  expect(within(action).getByLabelText('Reason')).toHaveClass(
    'min-w-0',
    '[overflow-wrap:anywhere]'
  )
})

it('forwards reward filters and seconds with abortable reads', async () => {
  const signal = new AbortController().signal
  await getRewards(
    {
      p: 3,
      user_id: 12,
      status: 'paused',
      kind: 'inviter',
      start: 1760000000,
      end: 1760000600,
    },
    signal
  )
  expect(requests[0].params).toEqual({
    p: 3,
    page_size: 20,
    user_id: 12,
    status: 'paused',
    kind: 'inviter',
    start: 1760000000,
    end: 1760000600,
  })
  expect(requests[0].signal).toBe(signal)
  expect(requests[0].disableDuplicate).toBe(true)
})

it('resets the reward page for status, kind, user and time filters and clears all filters', async () => {
  const user = userEvent.setup()
  renderRewards()
  const list = () =>
    [...requests]
      .reverse()
      .find((request) => request.url?.endsWith('/operations/rewards'))
  await screen.findByRole('button', { name: 'Pause reward' })
  for (const [label, value, key] of [
    ['Reward status', 'paused', 'status'],
    ['Reward type', 'invitee', 'kind'],
  ]) {
    await user.click(screen.getByRole('button', { name: 'Go to next page' }))
    await waitFor(() => expect(list()?.params.p).toBe(2))
    await user.selectOptions(screen.getByLabelText(label), value)
    await waitFor(() =>
      expect(list()?.params).toMatchObject({ p: 1, [key]: value })
    )
  }
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  await waitFor(() => expect(list()?.params.p).toBe(2))
  fireEvent.change(screen.getByLabelText('User ID'), {
    target: { value: '12' },
  })
  fireEvent.change(screen.getByLabelText('Reward start time'), {
    target: { value: '2026-01-02T12:00' },
  })
  fireEvent.change(screen.getByLabelText('Reward end time'), {
    target: { value: '2026-01-03T12:00' },
  })
  await user.click(screen.getByRole('button', { name: 'Filter' }))
  await waitFor(() =>
    expect(list()?.params).toMatchObject({
      p: 1,
      user_id: 12,
      start: new Date('2026-01-02T12:00').getTime() / 1000,
      end: new Date('2026-01-03T12:00').getTime() / 1000,
    })
  )
  await user.click(screen.getByRole('button', { name: 'Clear filter' }))
  await waitFor(() =>
    expect(list()?.params).toEqual({
      p: 1,
      page_size: 20,
      status: 'all',
      kind: 'all',
    })
  )
})

it('shows only the actions allowed by both reward status and server capabilities', async () => {
  const reward = creditSelf().rewards[0]
  rewards = {
    items: [
      { ...reward, user_id: 11, status: 'pending' },
      { ...reward, id: 2, user_id: 22, status: 'paused' },
      { ...reward, id: 3, user_id: 33, status: 'paid', can_actions: ['pause'] },
      { ...reward, id: 4, user_id: 44, status: 'cancelled' },
      {
        ...reward,
        id: 5,
        user_id: 55,
        status: 'pending',
        can_actions: ['retry', 'resume'],
      },
    ],
    total: 5,
  }
  renderRewards()
  const table = await screen.findByRole('table', { name: 'Reward records' })
  const rows = within(table).getAllByRole('row').slice(1)
  expect(
    within(rows[0])
      .getAllByRole('button')
      .map((button) => button.textContent)
  ).toEqual(['Reward history', 'Pause reward', 'Cancel reward', 'Retry reward'])
  expect(
    within(rows[1])
      .getAllByRole('button')
      .map((button) => button.textContent)
  ).toEqual(['Reward history', 'Resume reward', 'Cancel reward'])
  for (const index of [2, 3]) {
    expect(
      within(rows[index])
        .getAllByRole('button')
        .map((button) => button.textContent)
    ).toEqual(['Reward history'])
  }
  expect(
    within(rows[4])
      .getAllByRole('button')
      .map((button) => button.textContent)
  ).toEqual(['Reward history', 'Retry reward'])
})

it('keeps root reward actions out of read-only administration and wallet reward tables', async () => {
  useAuthStore.getState().auth.setUser({ id: 2, username: 'admin', role: 10 })
  const view = renderRewards()
  await screen.findByRole('button', { name: 'Reward history' })
  expect(
    screen.queryByRole('button', { name: 'Pause reward' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Retry reward' })
  ).not.toBeInTheDocument()
  view.unmount()
  render(
    <RewardTable
      rewards={rewards.items}
      renderActions={() => <button type='button'>Never expose</button>}
    />
  )
  expect(screen.queryByRole('button')).not.toBeInTheDocument()
})

it.each([0, 1])(
  'submits an exact reviewed reward change at version %s with a single-use proof',
  async (version) => {
    rewards.items[0].version = version
    const user = userEvent.setup()
    renderRewards()
    await user.click(
      await screen.findByRole('button', { name: 'Pause reward' })
    )
    await user.type(screen.getByLabelText('Reason'), 'Reviewed the evidence')
    await user.click(
      screen.getByRole('button', { name: 'Review reward action' })
    )
    await user.click(
      await screen.findByRole('button', { name: 'Verify and apply' })
    )
    await waitFor(() =>
      expect(
        requests.some((request) => request.url?.endsWith('/actions'))
      ).toBe(true)
    )
    const change = {
      action: 'pause',
      version,
      reason: 'Reviewed the evidence',
    }
    expect(
      JSON.parse(
        requests.find((request) =>
          request.url?.endsWith('/operations/verification')
        )?.data
      )
    ).toEqual({ kind: 'reward', reward_id: 1, change })
    expect(
      JSON.parse(
        requests.find((request) => request.url === '/api/verify')?.data
      )
    ).toEqual({ method: 'session', scope, context })
    const write = requests.find((request) => request.url?.endsWith('/actions'))
    expect(write).toBeDefined()
    if (!write) throw new Error('Missing reward action request')
    expect(write.url).toBe('/api/user/operations/rewards/1/actions')
    expect(JSON.parse(write.data)).toEqual(change)
    expect(write.headers.get('X-Security-Proof')).toBe('reward-proof')
    expect(write.singleUseAuthorization).toBe(true)
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Pause reward' })
      ).not.toBeInTheDocument()
    )
  }
)

it('keeps the reason after an action conflict and requires a fresh record before resubmission', async () => {
  actionConflict = true
  const user = userEvent.setup()
  renderRewards()
  await user.click(await screen.findByRole('button', { name: 'Pause reward' }))
  await user.type(screen.getByLabelText('Reason'), 'Preserve reviewed reason')
  await user.click(screen.getByRole('button', { name: 'Review reward action' }))
  await user.click(screen.getByRole('button', { name: 'Verify and apply' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Reward version changed'
  )
  expect(screen.getByLabelText('Reason')).toHaveValue(
    'Preserve reviewed reason'
  )
  expect(
    screen.getByRole('button', { name: 'Review reward action' })
  ).toBeDisabled()
  expect(
    requests.filter((request) => request.url?.endsWith('/actions'))
  ).toHaveLength(1)
})

it('does not submit a reward action when step-up verification is cancelled', async () => {
  method = 'password'
  const user = userEvent.setup()
  renderRewards()
  await user.click(await screen.findByRole('button', { name: 'Retry reward' }))
  await user.type(screen.getByLabelText('Reason'), 'Retry processing')
  await user.click(screen.getByRole('button', { name: 'Review reward action' }))
  await user.click(screen.getByRole('button', { name: 'Verify and apply' }))
  const verification = await screen.findByRole('dialog', {
    name: 'Verify user operations change',
  })
  await user.click(within(verification).getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: 'Verify user operations change' })
    ).not.toBeInTheDocument()
  )
  expect(screen.getByLabelText('Reason')).toHaveValue('Retry processing')
  expect(requests.some((request) => request.url?.endsWith('/actions'))).toBe(
    false
  )
})

it('rejects overlong multibyte reasons before preparing any proof', async () => {
  const user = userEvent.setup()
  renderRewards()
  await user.click(await screen.findByRole('button', { name: 'Pause reward' }))
  fireEvent.change(screen.getByLabelText('Reason'), {
    target: { value: '审核'.repeat(34) },
  })
  await user.click(screen.getByRole('button', { name: 'Review reward action' }))
  expect(
    await screen.findByText('Reason must not exceed 200 UTF-8 bytes')
  ).toBeVisible()
  expect(screen.getByLabelText('Reason')).toHaveAttribute(
    'aria-invalid',
    'true'
  )
  expect(
    requests.some((request) =>
      request.url?.endsWith('/operations/verification')
    )
  ).toBe(false)
})

it('shows paused rewards, pending quota, and cache synchronization with the reduced health response', async () => {
  renderRewards()
  const region = within(screen.getByRole('region', { name: 'Reward health' }))
  const table = await region.findByRole('table', {
    name: 'Reward processing status',
  })
  expect(
    within(table).getByRole('row', { name: 'Paused rewards 2' })
  ).toBeVisible()
  expect(
    within(table).getByRole('row', {
      name: 'Balance synchronization pending 3',
    })
  ).toBeVisible()
  expect(
    within(
      within(table).getByRole('row', { name: /^Pending reward amount/ })
    ).getByRole('cell', {
      name: formatQuotaWithCurrency(250000, {
        locale: 'en',
        fullPrecision: true,
      }),
    })
  ).toBeVisible()
  expect(within(table).getAllByRole('row')).toHaveLength(4)
  expect(region.getAllByRole('table')).toHaveLength(1)
})

it('shows a processing failure and its details on the individual reward record', async () => {
  rewards.items[0].wait_reason = 'processing_error'
  rewards.items[0].last_error = 'Reward delivery timed out'
  renderRewards()
  const table = within(
    await screen.findByRole('table', { name: 'Reward records' })
  )
  expect(
    table.getByRole('cell', { name: 'Reward processing failed' })
  ).toBeVisible()
  expect(table.getByText('Reward delivery timed out')).toBeVisible()
})

it('allows administrators to inspect paginated reward history without translating operator reasons', async () => {
  useAuthStore.getState().auth.setUser({ id: 2, username: 'admin', role: 10 })
  const user = userEvent.setup()
  renderRewards()
  await user.click(
    await screen.findByRole('button', { name: 'Reward history' })
  )
  const dialog = await screen.findByRole('dialog', { name: 'Reward history' })
  expect(
    await within(dialog).findByText('Operator wrote manual_review')
  ).toBeVisible()
  await user.click(
    within(dialog).getByRole('button', { name: 'Go to next page' })
  )
  await waitFor(() =>
    expect(
      [...requests]
        .reverse()
        .find((request) => request.url?.endsWith('/1/events'))?.params.p
    ).toBe(2)
  )
})

it('wraps long list errors, retains reward filters and retries with the same filters', async () => {
  const user = userEvent.setup()
  renderRewards()
  await screen.findByRole('button', { name: 'Pause reward' })
  listFailure = 'UnbrokenRewardRecordsUnavailable'.repeat(20)
  await user.selectOptions(screen.getByLabelText('Reward status'), 'paused')
  const error = await screen.findByText(listFailure)
  expect(error).toBeVisible()
  expect(error.closest('[data-slot=empty]')).toHaveClass(
    'max-w-full',
    '[overflow-wrap:anywhere]'
  )
  expect(screen.getByLabelText('Reward status')).toHaveValue('paused')
  listFailure = ''
  rewards = { items: [], total: 0 }
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('No rewards yet')).toBeVisible()
})
