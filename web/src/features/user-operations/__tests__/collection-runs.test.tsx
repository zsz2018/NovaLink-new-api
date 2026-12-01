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
import type { AxiosAdapter, InternalAxiosRequestConfig } from 'axios'
import i18next from 'i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { toIntlLocale } from '@/i18n/languages'
import en from '@/i18n/locales/en.json'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { CollectionRunsPanel } from '../components/collection-runs-panel'
import type { CollectionRun, Page } from '../types'

const originalAdapter = api.defaults.adapter
const clients: QueryClient[] = []
const scope = 'admin.user.collection_run'
const context = { run_id: 'interrupted-run', change_hash: 'server-change-hash' }
const stoppedLabel = 'I have confirmed that this collection process has stopped'
let requests: InternalAxiosRequestConfig[]
let runs: Page<CollectionRun>
let listFailure: string
let closeFailure: string
let method: 'session' | 'password'

function interruptedRun(): CollectionRun {
  return {
    id: 'interrupted-run',
    started_at: 1760000000,
    last_coverage_at: 1760000300,
    closed_at: 0,
    status: 'stale',
    can_close: true,
  }
}

beforeEach(() => {
  requests = []
  runs = { items: [interruptedRun()], total: 1 }
  listFailure = ''
  closeFailure = ''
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
    if (config.url?.endsWith('/collection-runs')) {
      data = runs
      message = listFailure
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
        proof_token: 'collection-proof',
        expires_at: 9999999999,
      }
    } else if (config.url?.endsWith('/close')) {
      message = closeFailure
      if (!message) {
        runs = {
          items: [
            {
              ...interruptedRun(),
              status: 'closed',
              can_close: false,
              closed_at: 1760000600,
            },
          ],
          total: 1,
        }
      }
    } else {
      throw new Error(`Unexpected request: ${config.method} ${config.url}`)
    }
    return {
      data: { success: !message, message, data },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }
  }
})

afterEach(async () => {
  for (const client of clients) client.clear()
  clients.length = 0
  api.defaults.adapter = originalAdapter
  useAuthStore.getState().auth.reset()
  await i18next.changeLanguage('en')
})

function renderPanel() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  return render(
    <QueryClientProvider client={client}>
      <CollectionRunsPanel />
    </QueryClientProvider>
  )
}

async function openCloseForm() {
  await userEvent
    .setup()
    .click(await screen.findByRole('button', { name: 'Close collection run' }))
  return screen.findByRole('dialog', { name: 'Close collection run' })
}

async function reviewClose(
  reason = 'Operator verified the old process has stopped'
) {
  const dialog = await openCloseForm()
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Reason' }), {
    target: { value: reason },
  })
  fireEvent.click(within(dialog).getByRole('checkbox', { name: stoppedLabel }))
  fireEvent.click(
    within(dialog).getByRole('button', { name: 'Review closure' })
  )
  return screen.findByRole('alertdialog', {
    name: 'Close this collection run?',
  })
}

it('keeps long run identifiers in a locally scrolling table and wraps narrow refresh and closure actions', async () => {
  runs.items[0].id = 'LongUnbrokenCollectionIdentifier'.repeat(20)
  renderPanel()
  const table = await screen.findByRole('table', { name: 'Collection status' })
  expect(table).toHaveClass(
    'table-fixed',
    'min-w-[56rem]',
    '[&_td]:align-middle',
    '[&_.truncate]:whitespace-normal'
  )
  expect(screen.getByText(runs.items[0].id).closest('tbody')).toHaveClass(
    '[&>tr]:h-auto',
    '[&_td]:py-1.5'
  )
  expect(table.closest('[data-slot=table-container]')).toHaveClass(
    'overflow-x-auto'
  )
  expect(table.parentElement?.parentElement).toHaveClass(
    'min-w-0',
    'max-w-full'
  )
  expect(screen.getByText(runs.items[0].id)).toHaveClass(
    '[overflow-wrap:anywhere]'
  )
  expect(screen.getByRole('button', { name: 'Refresh' })).toHaveClass(
    'w-full',
    '@sm/operations:w-auto',
    'whitespace-normal'
  )
  expect(
    screen.getByRole('button', { name: 'Close collection run' })
  ).toHaveClass('max-w-full', 'whitespace-normal')
  const dialog = await openCloseForm()
  expect(within(dialog).getByText(new RegExp(runs.items[0].id))).toHaveClass(
    '[overflow-wrap:anywhere]'
  )
  expect(dialog.querySelector('[data-slot=dialog-footer]')).toHaveClass(
    'flex-wrap',
    '[&>button]:whitespace-normal'
  )
  expect(within(dialog).getByText(stoppedLabel)).toHaveClass(
    'min-w-0',
    '[overflow-wrap:anywhere]'
  )
})

it('paginates server results and refreshes the selected page without sending a write', async () => {
  const user = userEvent.setup()
  runs.total = 41
  renderPanel()
  await screen.findByRole('row', { name: /interrupted-run/ })
  expect(requests[0].params).toEqual({ p: 1, page_size: 20 })
  expect(requests[0].signal).toBeInstanceOf(AbortSignal)
  expect(requests[0].disableDuplicate).toBe(true)
  runs = { items: [{ ...interruptedRun(), id: 'page-two-run' }], total: 41 }
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  expect(await screen.findByRole('row', { name: /page-two-run/ })).toBeVisible()
  expect(requests.at(-1)?.params).toEqual({ p: 2, page_size: 20 })
  runs = { items: [{ ...interruptedRun(), id: 'refreshed-run' }], total: 41 }
  await user.click(screen.getByRole('button', { name: 'Refresh' }))
  expect(
    await screen.findByRole('row', { name: /refreshed-run/ })
  ).toBeVisible()
  expect(requests.at(-1)?.params).toEqual({ p: 2, page_size: 20 })
  expect(requests.every((request) => request.method === 'get')).toBe(true)
})

it('allows an administrator to read runs while hiding every close action', async () => {
  useAuthStore.getState().auth.setUser({ id: 2, username: 'admin', role: 10 })
  renderPanel()
  expect(
    await screen.findByRole('row', { name: /interrupted-run/ })
  ).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Close collection run' })
  ).not.toBeInTheDocument()
  expect(requests.every((request) => request.method === 'get')).toBe(true)
})

it('only offers root closure for stale runs explicitly allowed by the server', async () => {
  runs.items.push(
    {
      ...interruptedRun(),
      id: 'healthy-run',
      status: 'running',
      can_close: true,
    },
    {
      ...interruptedRun(),
      id: 'closed-run',
      status: 'closed',
      closed_at: 1760000600,
      can_close: true,
    },
    { ...interruptedRun(), id: 'ineligible-run', can_close: false }
  )
  runs.total = 4
  renderPanel()
  await screen.findByRole('row', { name: /interrupted-run/ })
  expect(
    screen.getAllByRole('button', { name: 'Close collection run' })
  ).toHaveLength(1)
  for (const id of ['healthy-run', 'closed-run', 'ineligible-run']) {
    expect(
      within(screen.getByRole('row', { name: new RegExp(id) })).queryByRole(
        'button'
      )
    ).not.toBeInTheDocument()
  }
})

it('requires a manually checked stopped-process confirmation before preparing a change', async () => {
  renderPanel()
  const dialog = await openCloseForm()
  const checkbox = within(dialog).getByRole('checkbox', { name: stoppedLabel })
  expect(checkbox).not.toBeChecked()
  fireEvent.change(within(dialog).getByRole('textbox', { name: 'Reason' }), {
    target: { value: 'Process was terminated' },
  })
  fireEvent.click(
    within(dialog).getByRole('button', { name: 'Review closure' })
  )
  await waitFor(() => expect(checkbox).toHaveAttribute('aria-invalid', 'true'))
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  expect(requests.every((request) => request.method === 'get')).toBe(true)
})

it.each([
  ['whitespace-only', '   ', 'Reason is required'],
  ['over 200 UTF-8 bytes', '界'.repeat(67), 'Reason must not exceed 200 bytes'],
])(
  'rejects a %s reason without preparing or submitting closure',
  async (_, reason, error) => {
    renderPanel()
    const dialog = await openCloseForm()
    const input = within(dialog).getByRole('textbox', { name: 'Reason' })
    fireEvent.change(input, { target: { value: reason } })
    fireEvent.click(
      within(dialog).getByRole('checkbox', { name: stoppedLabel })
    )
    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Review closure' })
    )
    expect(await within(dialog).findByText(error)).toBeVisible()
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(requests.every((request) => request.method === 'get')).toBe(true)
  }
)

it('accepts exactly 200 UTF-8 bytes and sends the reviewed CAS payload with a one-use proof', async () => {
  const reason = `${'界'.repeat(66)}ab`
  renderPanel()
  const confirmation = await reviewClose(`  ${reason}  `)
  expect(within(confirmation).getByText(reason)).toBeVisible()
  fireEvent.click(
    within(confirmation).getByRole('button', { name: 'Verify and close' })
  )
  await waitFor(() =>
    expect(requests.map((request) => request.url)).toContain(
      '/api/user/operations/collection-runs/interrupted-run/close'
    )
  )
  expect(await screen.findByText('Closed')).toBeVisible()
  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: 'Close collection run' })
    ).not.toBeInTheDocument()
  )
  const change = {
    last_coverage_at: 1760000300,
    confirmed_stopped: true,
    reason,
  }
  const preparation = requests.find((request) =>
    request.url?.endsWith('/operations/verification')
  )
  expect(JSON.parse(preparation?.data)).toEqual({
    kind: 'collection_run',
    run_id: 'interrupted-run',
    change,
  })
  const proof = requests.find((request) => request.url === '/api/verify')
  expect(JSON.parse(proof?.data)).toEqual({ method: 'session', scope, context })
  const close = requests.find((request) =>
    request.url?.endsWith('/interrupted-run/close')
  )
  expect(JSON.parse(close?.data)).toEqual(change)
  expect(close?.headers.get('X-Security-Proof')).toBe('collection-proof')
  expect(close?.singleUseAuthorization).toBe(true)
  expect(close?.signal).toBeInstanceOf(AbortSignal)
  expect(await screen.findByText('Closed')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Close collection run' })
  ).not.toBeInTheDocument()
})

it('cancels review without preparing a change and retains the form for correction', async () => {
  const user = userEvent.setup()
  renderPanel()
  const confirmation = await reviewClose(
    'Confirmed through the process manager'
  )
  await user.click(within(confirmation).getByRole('button', { name: 'Cancel' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Close collection run',
  })
  expect(within(dialog).getByRole('textbox', { name: 'Reason' })).toHaveValue(
    'Confirmed through the process manager'
  )
  expect(requests.every((request) => request.method === 'get')).toBe(true)
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(
    screen.getByRole('button', { name: 'Close collection run' })
  ).toHaveFocus()
})

it('cancels sensitive verification without closing the run or losing the reviewed form', async () => {
  method = 'password'
  renderPanel()
  const confirmation = await reviewClose(
    'Confirmed through the process manager'
  )
  fireEvent.click(
    within(confirmation).getByRole('button', { name: 'Verify and close' })
  )
  const verification = await screen.findByRole('dialog', {
    name: 'Verify user operations change',
  })
  fireEvent.click(within(verification).getByRole('button', { name: 'Cancel' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Close collection run',
  })
  await waitFor(() =>
    expect(
      within(dialog).getByRole('button', { name: 'Review closure' })
    ).toBeEnabled()
  )
  expect(within(dialog).getByRole('textbox', { name: 'Reason' })).toHaveValue(
    'Confirmed through the process manager'
  )
  expect(requests.some((request) => request.url?.endsWith('/close'))).toBe(
    false
  )
})

it('locks reviewed fields and cancellation while the protected closure is pending', async () => {
  const adapter = api.defaults.adapter as AxiosAdapter
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  api.defaults.adapter = async (config) => {
    if (config.url?.endsWith('/close')) await pending
    return adapter(config)
  }
  renderPanel()
  const confirmation = await reviewClose()
  fireEvent.click(
    within(confirmation).getByRole('button', { name: 'Verify and close' })
  )
  const saving = await screen.findByRole('button', { name: 'Saving...' })
  expect(saving).toBeDisabled()
  const dialog = screen.getByRole('dialog', { name: 'Close collection run' })
  expect(within(dialog).getByRole('textbox', { name: 'Reason' })).toBeDisabled()
  expect(
    within(dialog).getByRole('checkbox', { name: stoppedLabel })
  ).toHaveAttribute('aria-disabled', 'true')
  expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeDisabled()
  expect(
    within(dialog).queryByRole('button', { name: /^Close$/ })
  ).not.toBeInTheDocument()
  await act(async () => {
    release()
  })
  expect(await screen.findByText('Closed')).toBeVisible()
  expect(
    requests.filter((request) => request.url?.endsWith('/close'))
  ).toHaveLength(1)
})

it.each([
  [
    'The collection record changed. Refresh it before trying again.',
    'The collection record changed — Refresh it before trying again',
  ],
  [
    'Collection coverage changed. Refresh and review the run again.',
    'Collection coverage changed. Refresh and review the run again.',
  ],
])(
  'shows closure failure %s consistently and preserves the form',
  async (raw, displayed) => {
    using notify = vi.spyOn(toast, 'error').mockReturnValue('closure-error')
    closeFailure = raw
    const translation = en.translation[raw as keyof typeof en.translation]
    if (translation) i18next.addResource('en', 'translation', raw, translation)
    renderPanel()
    const confirmation = await reviewClose(
      'Confirmed through the process manager'
    )
    fireEvent.click(
      within(confirmation).getByRole('button', { name: 'Verify and close' })
    )
    const dialog = await screen.findByRole('dialog', {
      name: 'Close collection run',
    })
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      displayed
    )
    expect(notify).toHaveBeenCalledExactlyOnceWith(displayed)
    expect(within(dialog).getByRole('textbox', { name: 'Reason' })).toHaveValue(
      'Confirmed through the process manager'
    )
    expect(
      within(dialog).getByRole('checkbox', { name: stoppedLabel })
    ).toBeChecked()
    expect(
      within(dialog).getByRole('button', { name: 'Review closure' })
    ).toBeEnabled()
    expect(
      requests.filter((request) => request.url?.endsWith('/close'))
    ).toHaveLength(1)
  }
)

it('shows loading, empty and server error states and retries without losing Refresh', async () => {
  const adapter = api.defaults.adapter as AxiosAdapter
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  api.defaults.adapter = async (config) => {
    await pending
    return adapter(config)
  }
  runs = { items: [], total: 0 }
  renderPanel()
  expect(screen.getByText('Loading...')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeDisabled()
  await act(async () => {
    release()
  })
  expect(await screen.findByText('No Data')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Go to next page' })).toBeDisabled()
  listFailure = 'Collection status is temporarily unavailable'
  fireEvent.click(screen.getByRole('button', { name: 'Refresh' }))
  expect(await screen.findByText(listFailure)).toBeVisible()
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeEnabled()
  listFailure = ''
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('No Data')).toBeVisible()
  expect(requests.at(-1)?.params).toEqual({ p: 1, page_size: 20 })
})

it('formats all collection times with the current interface locale and updates when language changes', async () => {
  runs = {
    items: [
      {
        ...interruptedRun(),
        status: 'closed',
        can_close: false,
        closed_at: 1760000600,
      },
    ],
    total: 1,
  }
  await i18next.changeLanguage('zhCN')
  renderPanel()
  const row = await screen.findByRole('row', { name: /interrupted-run/ })
  for (const language of [
    'zhCN',
    'zhTW',
    'en',
    'fr',
    'ru',
    'ja',
    'vi',
    'invalid_locale',
  ]) {
    await act(async () => {
      await i18next.changeLanguage(language)
    })
    const locale = toIntlLocale(i18next.resolvedLanguage || i18next.language)
    const date = new Intl.DateTimeFormat(locale, {
      dateStyle: 'medium',
      timeStyle: 'short',
    })
    for (const timestamp of [1760000000, 1760000300, 1760000600]) {
      expect(within(row).getByText(date.format(timestamp * 1000))).toBeVisible()
    }
  }
})
