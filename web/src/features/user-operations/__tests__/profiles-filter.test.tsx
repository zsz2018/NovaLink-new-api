import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  CanceledError,
  type AxiosAdapter,
  type InternalAxiosRequestConfig,
} from 'axios'
import i18next from 'i18next'
import { afterEach, beforeEach, expect, it } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { getCreditProfiles } from '../api'
import { ProfilesPanel } from '../components/profiles-panel'
import type { Page, UserCreditProfile } from '../types'
import { creditConfig } from './fixtures'

const originalAdapter = api.defaults.adapter
const clients: QueryClient[] = []
let requests: InternalAxiosRequestConfig[]
let profiles: Page<UserCreditProfile>
let failure: string

beforeEach(() => {
  requests = []
  failure = ''
  profiles = {
    items: [
      {
        user_id: 12,
        username: 'invitation-owner',
        status: 1,
        level_id: 'basic',
        level_name: 'Custom level name',
        level_override: '',
        invited_purchasers: 2,
        referral_purchase_quota: 500000,
        available_quota: 100000,
        frozen_quota: 50000,
        recovery_quota: 25000,
        earnings_paused: true,
      },
    ],
    total: 41,
  }
  useAuthStore.getState().auth.setUser({ id: 2, username: 'admin', role: 10 })
  api.defaults.adapter = async (config) => {
    const isProfiles = config.url?.endsWith('/profiles')
    if (isProfiles) requests.push(config)
    return {
      data: {
        success: !isProfiles || !failure,
        message: failure,
        data: isProfiles ? profiles : creditConfig(),
      },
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
  i18next.removeResourceBundle('en', 'translation')
})

function renderProfiles() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  return render(
    <QueryClientProvider client={client}>
      <ProfilesPanel />
    </QueryClientProvider>
  )
}

it('bounds the profile filters and keeps compact rows with long names in a local table', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  const username = 'LongUnbrokenUsername'.repeat(25)
  profiles.items[0].username = username
  renderProfiles()
  const table = await screen.findByRole('table', {
    name: 'User levels and earnings',
  })
  expect(screen.getByPlaceholderText('Search users').parentElement).toHaveClass(
    'grid',
    'min-w-0',
    'grid-cols-1',
    '@xl/operations:grid-cols-3',
    'max-w-3xl',
    '[&>input]:w-full'
  )
  const filters = screen.getByPlaceholderText('Search users').parentElement
  expect(filters).not.toHaveClass('mb-4')
  expect(filters).toHaveClass('[&>div:last-child:empty]:hidden')
  expect(
    screen.queryByText(
      'Levels follow direct invitation purchase contributions — Earnings pauses affect payouts and spending; manage account access in user management'
    )
  ).not.toBeInTheDocument()
  for (const [name, width] of [
    ['User', 'w-64'],
    ['Account status', 'w-24'],
    ['User level', 'w-24'],
    ['Level override', 'w-28'],
    ['Earnings status', 'w-28'],
    ['Actions', 'w-36'],
  ]) {
    expect(within(table).getByRole('columnheader', { name })).toHaveClass(width)
  }
  for (const name of ['Earnings status', 'Account status']) {
    expect(screen.getByRole('combobox', { name }).parentElement).toHaveClass(
      'flex',
      'w-full',
      'min-w-0'
    )
  }
  expect(table).toHaveClass(
    'table-fixed',
    'min-w-[80rem]',
    '[&_td]:align-middle',
    '[&_.truncate]:whitespace-normal'
  )
  expect(screen.getByText(new RegExp(username)).closest('tbody')).toHaveClass(
    '[&>tr]:h-auto',
    '[&_td]:py-1'
  )
  expect(table.closest('[data-slot=table-container]')).toHaveClass(
    'overflow-x-auto'
  )
  expect(table.parentElement?.parentElement).toHaveClass(
    'min-w-0',
    'max-w-full'
  )
  expect(screen.getByText(new RegExp(username))).toHaveClass(
    '[overflow-wrap:anywhere]'
  )
  expect(
    screen
      .getByRole('navigation', { name: 'Page' })
      .closest('[data-slot=table-container]')
  ).toBeNull()
})

it('lets the profile adjustment portal wrap long usernames and arrange fields by its own width', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  const user = userEvent.setup()
  renderProfiles()
  await user.click(
    await screen.findByRole('button', { name: 'Adjust level and earnings' })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Adjust level and earnings',
  })
  expect(dialog.querySelector('[data-slot=dialog-description]')).toHaveClass(
    '[overflow-wrap:anywhere]'
  )
  expect(dialog.querySelector('fieldset')).toHaveClass(
    'min-w-0',
    'grid',
    'grid-cols-[repeat(auto-fit,minmax(min(100%,16rem),1fr))]'
  )
  expect(
    within(dialog).getByLabelText('Reason').closest('[data-slot=form-item]')
  ).toHaveClass('col-span-full')
  expect(dialog.querySelector('[data-slot=dialog-footer]')).toHaveClass(
    'flex-wrap',
    '[&>button]:whitespace-normal'
  )
})

it('defaults profile requests to all statuses and forwards every server filter with cancellation', async () => {
  const signal = new AbortController().signal
  await getCreditProfiles({ p: 1 }, signal)
  expect(requests[0].params).toEqual({
    p: 1,
    page_size: 20,
    keyword: '',
    status: 'all',
    earnings_status: 'all',
  })
  await getCreditProfiles(
    {
      p: 3,
      keyword: 'owner',
      status: 'disabled',
      earnings_status: 'paused',
    },
    signal
  )
  expect(requests[1].params).toEqual({
    p: 3,
    page_size: 20,
    keyword: 'owner',
    status: 'disabled',
    earnings_status: 'paused',
  })
  expect(requests[1].signal).toBe(signal)
  expect(requests[1].disableDuplicate).toBe(true)
})

it('shows effective level names, account status and earnings pauses independently without exposing root actions', async () => {
  i18next.addResource(
    'en',
    'translation',
    'Custom level name',
    'Do not translate operator names'
  )
  renderProfiles()
  const row = await screen.findByRole('row', { name: /invitation-owner/ })
  expect(within(row).getByText('Custom level name')).toBeVisible()
  expect(within(row).getByText('Enabled')).toBeVisible()
  expect(within(row).getByText('Earnings paused')).toBeVisible()
  expect(within(row).getByText('Automatic level')).toBeVisible()
  expect(
    screen.queryByText('Do not translate operator names')
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Adjust level and earnings' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Risk events' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('combobox', { name: 'Earnings status' })).toHaveValue(
    'all'
  )
  expect(
    screen.queryByRole('combobox', { name: 'Risk level' })
  ).not.toBeInTheDocument()
})

it('resets to page one when searching or changing any filter and resets all filters together', async () => {
  const user = userEvent.setup()
  renderProfiles()
  await screen.findByRole('row', { name: /invitation-owner/ })
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  await waitFor(() => expect(requests.at(-1)?.params.p).toBe(2))
  await user.type(screen.getByPlaceholderText('Search users'), 'owner')
  await waitFor(() =>
    expect(requests.at(-1)?.params).toMatchObject({ p: 1, keyword: 'owner' })
  )

  for (const [label, value, param] of [
    ['Earnings status', 'paused', 'earnings_status'],
    ['Account status', 'disabled', 'status'],
  ]) {
    await user.click(
      await screen.findByRole('button', { name: 'Go to next page' })
    )
    await waitFor(() => expect(requests.at(-1)?.params.p).toBe(2))
    await user.selectOptions(
      screen.getByRole('combobox', { name: label }),
      value
    )
    await waitFor(() =>
      expect(requests.at(-1)?.params).toMatchObject({ p: 1, [param]: value })
    )
  }
  expect(requests.at(-1)?.params).toEqual({
    p: 1,
    page_size: 20,
    keyword: 'owner',
    status: 'disabled',
    earnings_status: 'paused',
  })
  await user.click(screen.getByRole('button', { name: 'Reset' }))
  await waitFor(() =>
    expect(requests.at(-1)?.params).toEqual({
      p: 1,
      page_size: 20,
      keyword: '',
      status: 'all',
      earnings_status: 'all',
    })
  )
  expect(screen.getByPlaceholderText('Search users')).toHaveValue('')
  expect(screen.getByRole('combobox', { name: 'Earnings status' })).toHaveValue(
    'all'
  )
  expect(screen.getByRole('combobox', { name: 'Account status' })).toHaveValue(
    'all'
  )
})

it('keeps filters available on empty results and failed requests and retries the current selection', async () => {
  const user = userEvent.setup()
  profiles = { items: [], total: 0 }
  renderProfiles()
  expect(await screen.findByText('No Data')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeDisabled()
  failure = 'User earnings are temporarily unavailable'
  await user.selectOptions(
    screen.getByRole('combobox', { name: 'Earnings status' }),
    'paused'
  )
  expect(await screen.findByText(failure)).toBeVisible()
  expect(screen.getByRole('combobox', { name: 'Earnings status' })).toHaveValue(
    'paused'
  )
  failure = ''
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('No Data')).toBeVisible()
  expect(requests.at(-1)?.params).toMatchObject({
    p: 1,
    earnings_status: 'paused',
  })
})

it('cancels stale profile requests on filter changes and replaces loading with the current result', async () => {
  const user = userEvent.setup()
  const adapter = api.defaults.adapter as AxiosAdapter
  let aborted = false
  api.defaults.adapter = (config) => {
    if (config.url?.endsWith('/profiles') && config.params.status === 'all') {
      return new Promise((_, reject) => {
        config.signal?.addEventListener?.('abort', () => {
          aborted = true
          reject(new CanceledError('canceled', config))
        })
      })
    }
    return adapter(config)
  }
  renderProfiles()
  expect(await screen.findByText('Loading...')).toBeVisible()
  await user.selectOptions(
    screen.getByRole('combobox', { name: 'Account status' }),
    'enabled'
  )
  expect(
    await screen.findByRole('row', { name: /invitation-owner/ })
  ).toBeVisible()
  expect(aborted).toBe(true)
  expect(screen.queryByText('Loading...')).not.toBeInTheDocument()
  expect(
    screen.queryByText('Oops! Something went wrong')
  ).not.toBeInTheDocument()
  expect(requests.at(-1)?.params).toMatchObject({ p: 1, status: 'enabled' })
})

it.each([true, false])(
  'preserves the current pause unless explicitly changed and submits earnings_paused=%s with the exact root proof',
  async (paused) => {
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
    profiles.items[0].status = 2
    const original = api.defaults.adapter as AxiosAdapter
    api.defaults.adapter = async (config) => {
      if (
        config.url?.endsWith('/profiles') ||
        config.url?.endsWith('/operations/config')
      ) {
        return original(config)
      }
      requests.push(config)
      let data: unknown
      const scope = 'admin.user.credit'
      if (config.url?.endsWith('/operations/verification')) {
        data = {
          scope,
          context: { user_id: 12, change_hash: 'profile-change' },
        }
      } else if (config.url === '/api/verify/methods') {
        data = {
          scope,
          methods: [{ method: 'session', available: true }],
          oauth_providers: [],
          password_encryption_enabled: false,
        }
      } else if (config.url === '/api/verify') {
        data = {
          scope,
          method: 'session',
          proof_token: 'profile-proof',
          expires_at: 9999999999,
        }
      } else if (!config.url?.endsWith('/profiles/12')) {
        throw new Error(`Unexpected request ${config.url}`)
      }
      return {
        data: { success: true, data },
        status: 200,
        statusText: 'OK',
        headers: {},
        config,
      }
    }
    const user = userEvent.setup()
    renderProfiles()
    await user.click(
      await screen.findByRole('button', { name: 'Adjust level and earnings' })
    )
    const dialog = screen.getByRole('dialog', {
      name: 'Adjust level and earnings',
    })
    const pause = within(dialog).getByRole('switch', { name: 'Pause earnings' })
    expect(pause).toBeChecked()
    expect(
      within(dialog).queryByLabelText('Enable user account')
    ).not.toBeInTheDocument()
    expect(
      within(dialog).queryByLabelText('Score adjustment')
    ).not.toBeInTheDocument()
    if (!paused) await user.click(pause)
    await user.type(
      within(dialog).getByLabelText('Reason'),
      'Reviewed earnings'
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Verify and save' })
    )
    await waitFor(() =>
      expect(
        requests.some((request) => request.url?.endsWith('/profiles/12'))
      ).toBe(true)
    )
    const expected = {
      level_override: '',
      earnings_paused: paused,
      reason: 'Reviewed earnings',
    }
    const preparation = requests.find((request) =>
      request.url?.endsWith('/operations/verification')
    )
    expect(JSON.parse(preparation?.data)).toEqual({
      kind: 'profile',
      user_id: 12,
      change: expected,
    })
    const write = requests.find((request) =>
      request.url?.endsWith('/profiles/12')
    )
    expect(JSON.parse(write?.data)).toEqual(expected)
    expect(write?.headers.get('X-Security-Proof')).toBe('profile-proof')
    expect(write?.singleUseAuthorization).toBe(true)
  }
)

it('disables the open profile switch and level selector when root permissions are removed', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
  const user = userEvent.setup()
  renderProfiles()
  await user.click(
    await screen.findByRole('button', { name: 'Adjust level and earnings' })
  )
  const dialog = screen.getByRole('dialog', {
    name: 'Adjust level and earnings',
  })
  act(() =>
    useAuthStore.getState().auth.setUser({ id: 2, username: 'admin', role: 10 })
  )
  const pause = within(dialog).getByRole('switch', { name: 'Pause earnings' })
  expect(pause).toHaveAttribute('aria-disabled', 'true')
  expect(
    within(dialog).getByRole('combobox', { name: 'Level override' })
  ).toBeDisabled()
  expect(
    within(dialog).getByRole('button', { name: 'Verify and save' })
  ).toBeDisabled()
  await user.click(pause)
  expect(pause).toBeChecked()
})
