import { QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, AxiosHeaders } from 'axios'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { AnimatedOutlet } from '@/components/page-transition'
import { UsageLogsProvider } from '@/features/usage-logs/components/usage-logs-provider'
import { UsageLogsTable } from '@/features/usage-logs/components/usage-logs-table'
import { api } from '@/lib/api'
import { createAppQueryClient } from '@/lib/query-client'
import { ROLE } from '@/lib/roles'
import { Route as DrawerRoute } from '@/routes/_authenticated/support-tickets/$id'
import { Route as ListRoute } from '@/routes/_authenticated/support-tickets/route'
import { Route as UsageLogsRoute } from '@/routes/_authenticated/usage-logs/$section'
import { useAuthStore } from '@/stores/auth-store'

import { ticketKeys } from '../api'
import { TicketDetail } from '../ticket-detail'
import type {
  Ticket,
  TicketMessage,
  TicketStatus,
  TicketStatusAction,
  TicketView,
} from '../types'

const createdAt = 1_780_000_000
const requestId = 'Gateway:AbC_42+%'
const ticket: Ticket = {
  id: 17,
  user_id: 21,
  category: 'api_error',
  request_id: requestId,
  subject: 'Unexpected API response',
  status: 'pending',
  created_at: createdAt,
  updated_at: createdAt,
}

function message(
  sequence: number,
  body: string,
  sender_role: TicketMessage['sender_role'] = 'support'
): TicketMessage {
  return { sequence, sender_role, body, created_at: createdAt }
}

function conversation(
  messages: TicketMessage[],
  status: TicketStatus = 'pending',
  has_more = false
) {
  return {
    data: {
      success: true,
      data: { ticket: { ...ticket, status }, messages, has_more },
    },
  }
}

async function renderConversation(view: TicketView = 'personal') {
  useAuthStore.getState().auth.setUser({
    id: 21,
    username: 'requester',
    role: view === 'admin' ? ROLE.ADMIN : ROLE.USER,
  })
  const onInternalServerError = vi.fn()
  const client = createAppQueryClient(onInternalServerError)
  const root = createRootRoute()
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
  })
  const ticketRoute = createRoute({
    getParentRoute: () => authenticated,
    path: '/',
    component: () => (
      <TicketDetail id={ticket.id} view={view} onClose={() => {}} />
    ),
  })
  const logs = createRoute({
    getParentRoute: () => authenticated,
    path: '/usage-logs/$section',
    validateSearch: UsageLogsRoute.options.validateSearch,
    component: () => (
      <UsageLogsProvider>
        <UsageLogsTable logCategory='common' />
      </UsageLogsProvider>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([
      authenticated.addChildren([ticketRoute, logs]),
    ]),
    history: createMemoryHistory(),
  })
  await router.load()
  const rendered = render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { ...rendered, client, onInternalServerError, router }
}

async function renderTicketRoutes(initialPath: string) {
  const matchMedia = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...matchMedia(query),
    matches: false,
  }))
  useAuthStore
    .getState()
    .auth.setUser({ id: 21, username: 'requester', role: ROLE.USER })
  const root = createRootRoute({ component: AnimatedOutlet })
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
  })
  const list = createRoute({
    getParentRoute: () => authenticated,
    path: '/support-tickets',
    validateSearch: ListRoute.options.validateSearch,
    component: ListRoute.options.component,
  })
  const detail = createRoute({
    getParentRoute: () => list,
    path: '/$id',
    staticData: DrawerRoute.options.staticData,
    component: DrawerRoute.options.component,
  })
  const router = createRouter({
    routeTree: root.addChildren([
      authenticated.addChildren([list.addChildren([detail])]),
    ]),
    history: createMemoryHistory({ initialEntries: [initialPath] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={createAppQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return router
}

function transcript() {
  return within(screen.getByRole('log', { name: 'Ticket conversation' }))
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

describe('ticket drawer navigation', () => {
  it('opens a direct URL and closes to the same mounted, filtered list', async () => {
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url.endsWith('/17')) {
        return conversation([message(1, 'Original report')])
      }
      return {
        data: {
          success: true,
          data: { items: [ticket], total: 41, page: 2, page_size: 20 },
        },
      }
    })
    const user = userEvent.setup()
    const router = await renderTicketRoutes(
      '/support-tickets/17?p=2&status=pending'
    )
    expect(await screen.findByText('Original report')).toBeVisible()
    const backgroundLink = await screen.findByText(ticket.subject, {
      selector: 'a',
    })
    expect(get).toHaveBeenCalledWith(
      '/api/support-tickets',
      expect.objectContaining({
        params: { p: 2, page_size: 20, status: 'pending' },
      })
    )
    expect(screen.getByRole('dialog', { name: ticket.subject })).toBeVisible()

    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    expect(router.state.location.pathname).toBe('/support-tickets')
    expect(router.state.location.search).toEqual({ p: 2, status: 'pending' })
    const link = screen.getByRole('link', { name: ticket.subject })
    expect(link).toBe(backgroundLink)

    await user.click(link)
    expect(
      await screen.findByRole('dialog', { name: ticket.subject })
    ).toBeVisible()
    expect(link).toBeInTheDocument()
  })
})

describe('ticket conversation', () => {
  it('acknowledges an unread completion only after the owner can see the result', async () => {
    const visibility = vi
      .spyOn(document, 'visibilityState', 'get')
      .mockReturnValue('hidden')
    const completed = conversation([message(2, 'Resolved')], 'completed')
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        ...completed.data,
        data: { ...completed.data.data, unread_completion_version: 0 },
      },
    })
    const patch = vi.spyOn(api, 'patch').mockImplementation(async () => {
      expect(screen.getByText('This support ticket is completed')).toBeVisible()
      expect(transcript().getByText('Resolved')).toBeVisible()
      return { data: { success: true } }
    })
    await renderConversation()

    expect(
      await screen.findByText('This support ticket is completed')
    ).toBeVisible()
    expect(patch).not.toHaveBeenCalled()

    visibility.mockReturnValue('visible')
    fireEvent(document, new Event('visibilitychange', { bubbles: true }))
    await waitFor(() =>
      expect(patch).toHaveBeenCalledWith(
        '/api/support-tickets/17/completion-read',
        { version: 0 },
        expect.anything()
      )
    )
  })

  it('acknowledges a completion that arrives in an open drawer after a transient failure', async () => {
    const completed = conversation([message(2, 'Resolved')], 'completed')
    const get = vi
      .spyOn(api, 'get')
      .mockResolvedValueOnce(
        conversation([message(1, 'Original report', 'user')])
      )
      .mockResolvedValue({
        data: {
          ...completed.data,
          data: { ...completed.data.data, unread_completion_version: 1 },
        },
      })
    const patch = vi
      .spyOn(api, 'patch')
      .mockRejectedValueOnce(new Error('Connection interrupted'))
      .mockResolvedValue({ data: { success: true } })
    const { client } = await renderConversation()
    const countsKey = ticketKeys('personal', ticket.user_id).counts
    client.setQueryData(countsKey, 1)
    expect(await screen.findByText('Original report')).toBeVisible()
    expect(patch).not.toHaveBeenCalled()

    act(() => window.dispatchEvent(new Event('focus')))
    expect(await transcript().findByText('Resolved')).toBeVisible()
    await waitFor(() => expect(patch).toHaveBeenCalledTimes(1))
    expect(client.getQueryState(countsKey)?.isInvalidated).toBe(false)

    act(() => window.dispatchEvent(new Event('focus')))
    await waitFor(() =>
      expect(client.getQueryState(countsKey)?.isInvalidated).toBe(true)
    )
    expect(get).toHaveBeenLastCalledWith(
      '/api/support-tickets/17',
      expect.objectContaining({ params: { after: 2 } })
    )
    expect(patch).toHaveBeenCalledTimes(2)
  })

  it('renders plain text and prepends earlier messages without losing the current thread', async () => {
    const literal = '<strong>Unexpected error</strong>'
    const get = vi
      .spyOn(api, 'get')
      .mockResolvedValueOnce(
        conversation([message(51, literal)], 'pending', true)
      )
    get.mockResolvedValueOnce(
      conversation([message(50, 'Original report', 'user')])
    )
    const user = userEvent.setup()
    await renderConversation()

    const content = await screen.findByText(literal)
    expect(content.tagName).toBe('P')
    expect(content).toHaveClass(
      'whitespace-pre-wrap',
      '[overflow-wrap:anywhere]'
    )
    const log = screen.getByRole('log', { name: 'Ticket conversation' })
    const viewport = log.querySelector('[tabindex="0"]')
    expect(viewport).toBeInTheDocument()
    const load = screen.getByRole('button', { name: 'Load earlier messages' })
    load.focus()
    await user.keyboard('{Enter}')

    await transcript().findByText('Original report')
    expect(viewport).toHaveFocus()
    expect(get).toHaveBeenLastCalledWith(
      '/api/support-tickets/17',
      expect.objectContaining({ params: { before: 51 } })
    )
    expect(
      transcript()
        .getAllByRole('listitem')
        .map((row) => row.querySelector('p')?.textContent)
    ).toEqual(['Original report', literal])
    expect(
      screen.queryByRole('button', { name: 'Load earlier messages' })
    ).not.toBeInTheDocument()
  })

  it('retrieves concurrent replies in sequence after sending from the admin view', async () => {
    const get = vi
      .spyOn(api, 'get')
      .mockResolvedValueOnce(
        conversation([message(12, 'Original report', 'user')])
      )
      .mockResolvedValueOnce(
        conversation(
          [
            message(13, 'One more detail', 'user'),
            message(14, 'We have a fix'),
          ],
          'in_progress'
        )
      )
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: message(14, 'We have a fix') },
    })
    const user = userEvent.setup()
    await renderConversation('admin')

    await user.type(
      await screen.findByRole('textbox', { name: 'Reply' }),
      'We have a fix'
    )
    await user.click(screen.getByRole('button', { name: 'Send reply' }))

    expect(await transcript().findByText('One more detail')).toBeVisible()
    expect(transcript().getByText('We have a fix')).toBeVisible()
    expect(post).toHaveBeenCalledWith(
      '/api/admin/support-tickets/17/messages',
      { body: 'We have a fix' }
    )
    expect(get).toHaveBeenLastCalledWith(
      '/api/admin/support-tickets/17',
      expect.objectContaining({ params: { after: 12 } })
    )
    expect(screen.getByText('In progress')).toBeVisible()
  })

  it('uses sender names and local initials, with fallbacks and compact bubbles', async () => {
    const longBody = 'a'.repeat(500)
    vi.spyOn(api, 'get').mockResolvedValue(
      conversation([
        { ...message(1, 'Short', 'user'), sender_name: 'Jing Zhao' },
        message(2, longBody),
      ])
    )
    await renderConversation()

    const log = within(
      await screen.findByRole('log', { name: 'Ticket conversation' })
    )
    const first = within(log.getAllByRole('listitem')[0])
    expect(first.getByText('Jing Zhao')).toBeVisible()
    expect(first.getByText('J')).toHaveAttribute('data-slot', 'avatar-fallback')
    expect(first.getByText('Short')).toHaveClass('w-fit', 'max-w-full')
    expect(transcript().getByText('Support team')).toBeVisible()
    expect(transcript().getByText(longBody)).toHaveClass(
      '[overflow-wrap:anywhere]'
    )
    expect(
      transcript().queryByRole('img', { hidden: true })
    ).not.toBeInTheDocument()
  })

  it('inserts a newline with Shift+Enter and waits for IME composition before sending on Enter', async () => {
    vi.spyOn(api, 'get').mockResolvedValue(
      conversation([message(1, 'Original report', 'user')])
    )
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: message(2, '你好\nDetails', 'user') },
    })
    const user = userEvent.setup()
    await renderConversation()
    const drawer = within(
      await screen.findByRole('dialog', { name: ticket.subject })
    )
    const composer = drawer.getByRole('textbox', { name: 'Reply' })

    expect(drawer.getByRole('button', { name: 'Send reply' })).toBeDisabled()
    await user.type(composer, '你好')
    fireEvent.compositionStart(composer)
    expect(fireEvent.keyDown(composer, { key: 'Enter' })).toBe(true)
    fireEvent.compositionEnd(composer)
    expect(
      fireEvent.keyDown(composer, { key: 'Enter', isComposing: true })
    ).toBe(true)
    expect(post).not.toHaveBeenCalled()
    await user.keyboard('{Shift>}{Enter}{/Shift}Details')
    expect(composer).toHaveValue('你好\nDetails')
    expect(post).not.toHaveBeenCalled()

    await user.keyboard('{Enter}')
    await waitFor(() => expect(composer).toHaveValue(''))
    expect(post).toHaveBeenCalledExactlyOnceWith(
      '/api/support-tickets/17/messages',
      { body: '你好\nDetails' }
    )
  })

  it('retains the draft when a reply fails validation on the server', async () => {
    vi.spyOn(api, 'get').mockResolvedValue(
      conversation([message(1, 'Original report', 'user')])
    )
    vi.spyOn(api, 'post').mockRejectedValue(
      new AxiosError(
        'Request failed with status code 400',
        'ERR_BAD_REQUEST',
        undefined,
        undefined,
        {
          data: {
            success: false,
            message_key: 'Invalid support ticket message',
          },
          status: 400,
          statusText: 'Bad request',
          headers: {},
          config: { headers: new AxiosHeaders() },
        }
      )
    )
    const user = userEvent.setup()
    await renderConversation()
    const composer = await screen.findByRole('textbox', { name: 'Reply' })
    await user.type(composer, 'Please investigate{Enter}')

    expect(
      await screen.findByText('Invalid support ticket message')
    ).toBeVisible()
    expect(composer).toHaveValue('Please investigate')
    expect(composer).toHaveAttribute('aria-invalid', 'true')
  })

  it('lets staff start and complete a ticket, invalidates both view counts, and blocks replies until reopened', async () => {
    let status: TicketStatus = 'pending'
    vi.spyOn(api, 'get').mockImplementation(async () =>
      conversation([message(1, 'Original report', 'user')], status)
    )
    const statuses = {
      start: 'in_progress',
      complete: 'completed',
      reopen: 'pending',
      close: 'closed',
    } satisfies Record<TicketStatusAction, TicketStatus>
    const patch = vi
      .spyOn(api, 'patch')
      .mockImplementation(async (_url, data) => {
        status = statuses[(data as { action: TicketStatusAction }).action]
        return { data: { success: true, data: { ...ticket, status } } }
      })
    const user = userEvent.setup()
    const { client } = await renderConversation('admin')
    for (const view of ['personal', 'admin'] as const) {
      client.setQueryData(ticketKeys(view, 21).counts, { active: 1 })
    }

    await user.click(
      await screen.findByRole('button', { name: 'Start processing' })
    )
    expect(await screen.findByText('In progress')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Start processing' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Complete ticket' }))
    const confirm = within(
      screen.getByRole('alertdialog', { name: 'Complete ticket' })
    )
    await user.click(confirm.getByRole('button', { name: 'Complete ticket' }))

    expect(
      await screen.findByText('This support ticket is completed')
    ).toBeVisible()
    expect(
      screen.queryByRole('textbox', { name: 'Reply' })
    ).not.toBeInTheDocument()
    for (const view of ['personal', 'admin'] as const) {
      expect(
        client.getQueryState(ticketKeys(view, 21).counts)?.isInvalidated
      ).toBe(true)
    }
    await user.click(screen.getByRole('button', { name: 'Reopen ticket' }))
    const reopen = within(
      screen.getByRole('alertdialog', { name: 'Reopen ticket' })
    )
    await user.click(reopen.getByRole('button', { name: 'Reopen ticket' }))
    expect(await screen.findByRole('textbox', { name: 'Reply' })).toBeEnabled()
    expect(patch.mock.calls).toEqual([
      ['/api/admin/support-tickets/17/status', { action: 'start' }],
      ['/api/admin/support-tickets/17/status', { action: 'complete' }],
      ['/api/admin/support-tickets/17/status', { action: 'reopen' }],
    ])
  })

  it('requires confirmation for close and reopen, with replies disabled while closed', async () => {
    let status: TicketStatus = 'pending'
    vi.spyOn(api, 'get').mockImplementation(async () =>
      conversation([message(1, 'Original report', 'user')], status)
    )
    const patch = vi
      .spyOn(api, 'patch')
      .mockImplementation(async (_url, data) => {
        status =
          (data as { action: string }).action === 'close' ? 'closed' : 'pending'
        return { data: { success: true, data: { ...ticket, status } } }
      })
    const user = userEvent.setup()
    await renderConversation()

    await user.click(
      await screen.findByRole('button', { name: 'Close ticket' })
    )
    const close = within(
      screen.getByRole('alertdialog', { name: 'Close ticket' })
    )
    expect(patch).not.toHaveBeenCalled()
    await user.click(close.getByRole('button', { name: 'Close ticket' }))
    expect(
      await screen.findByText('This support ticket is closed')
    ).toBeVisible()
    expect(
      screen.queryByRole('textbox', { name: 'Reply' })
    ).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Reopen ticket' }))
    const reopen = within(
      screen.getByRole('alertdialog', { name: 'Reopen ticket' })
    )
    await user.click(reopen.getByRole('button', { name: 'Reopen ticket' }))
    expect(await screen.findByRole('textbox', { name: 'Reply' })).toBeEnabled()
    expect(patch.mock.calls).toEqual([
      ['/api/support-tickets/17/status', { action: 'close' }],
      ['/api/support-tickets/17/status', { action: 'reopen' }],
    ])
  })

  it('catches up across visible ticks, recovers quietly on focus, and aborts on unmount', async () => {
    vi.useFakeTimers()
    const toastError = vi.spyOn(toast, 'error')
    const get = vi
      .spyOn(api, 'get')
      .mockResolvedValueOnce(
        conversation([message(1, 'Original report', 'user')])
      )
      .mockResolvedValueOnce(
        conversation([message(2, 'First update')], 'in_progress', true)
      )
      .mockResolvedValueOnce(
        conversation([message(3, 'Second update')], 'in_progress')
      )
      .mockRejectedValueOnce(
        new AxiosError(
          'Unable to process the support ticket',
          'ERR_BAD_RESPONSE',
          undefined,
          undefined,
          {
            data: { message: 'Unable to process the support ticket' },
            status: 500,
            statusText: 'Server error',
            headers: {},
            config: { headers: new AxiosHeaders() },
          }
        )
      )
      .mockResolvedValueOnce(conversation([], 'closed'))
      .mockImplementation(() => new Promise(() => {}))
    const { unmount, onInternalServerError } = await renderConversation()

    await act(() => vi.advanceTimersByTimeAsync(10))
    expect(screen.getByText('Original report')).toBeVisible()
    const visibility = vi.spyOn(document, 'visibilityState', 'get')
    visibility.mockReturnValue('hidden')
    await act(() => vi.advanceTimersByTimeAsync(5000))
    expect(get).toHaveBeenCalledTimes(1)
    visibility.mockReturnValue('visible')
    await act(() => vi.advanceTimersByTimeAsync(5000))
    expect(screen.getByText('First update')).toBeVisible()
    await act(() => vi.advanceTimersByTimeAsync(5000))
    expect(screen.getByText('Second update')).toBeVisible()
    await act(() => vi.advanceTimersByTimeAsync(5000))
    expect(screen.getByRole('status')).toHaveTextContent(
      'Ticket updates are temporarily unavailable'
    )
    expect(toastError).not.toHaveBeenCalled()
    expect(onInternalServerError).not.toHaveBeenCalled()

    await act(async () => {
      window.dispatchEvent(new Event('focus'))
      await vi.advanceTimersByTimeAsync(10)
    })
    expect(
      screen.queryByText(/updates are temporarily unavailable/)
    ).not.toBeInTheDocument()
    expect(screen.getByText('This support ticket is closed')).toBeVisible()
    expect(screen.getByText('Second update')).toBeVisible()
    expect(
      get.mock.calls.slice(1, 5).map(([, config]) => config?.params)
    ).toEqual([{ after: 1 }, { after: 2 }, { after: 3 }, { after: 3 }])

    await act(() => vi.advanceTimersByTimeAsync(5000))
    const signal = get.mock.calls[5][1]?.signal
    expect(signal?.aborted).toBe(false)
    unmount()
    expect(signal?.aborted).toBe(true)
  })

  it('lets administrators copy the request ID from the drawer and the read-only details', async () => {
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url.endsWith('/request')) {
        return {
          data: {
            success: true,
            data: {
              request_id: ticket.request_id,
              model_name: 'sample-model',
              created_at: createdAt,
              type: 5,
            },
          },
        }
      }
      return conversation([message(1, 'Original report')])
    })
    const user = userEvent.setup()
    const copy = vi.spyOn(navigator.clipboard, 'writeText')
    await renderConversation('admin')
    const copyButton = await screen.findByRole('button', {
      name: 'Copy request ID',
    })
    await user.click(copyButton)
    expect(copy).toHaveBeenCalledWith(ticket.request_id)
    expect(get).toHaveBeenCalledTimes(1)

    await user.click(screen.getByRole('button', { name: ticket.request_id }))
    const details = within(
      screen.getByRole('dialog', { name: 'Request details' })
    )
    expect(await details.findByText('sample-model')).toBeVisible()
    expect(details.getByText(requestId)).toBeVisible()
    expect(details.getByText('Error')).toBeVisible()
    expect(
      details.getByText('Time').nextElementSibling?.querySelector('time')
    ).toHaveAttribute('datetime', new Date(createdAt * 1000).toISOString())
    expect(get).toHaveBeenLastCalledWith(
      '/api/admin/support-tickets/17/request',
      expect.anything()
    )

    copy.mockClear()
    await user.click(details.getByRole('button', { name: 'Copy request ID' }))
    expect(copy).toHaveBeenCalledExactlyOnceWith(requestId)
  })

  it('opens administrator usage logs filtered to the exact request ID without a default date cutoff', async () => {
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
      const { pathname } = new URL(url, 'http://localhost')
      if (pathname === '/api/admin/support-tickets/17') {
        return conversation([message(1, 'Original report')])
      }
      if (pathname === '/api/log') {
        return { data: { success: true, data: { items: [], total: 0 } } }
      }
      return { data: { success: true, data: [] } }
    })
    const user = userEvent.setup()
    const { router } = await renderConversation('admin')
    const link = await screen.findByRole('link', { name: 'Open in Usage Logs' })

    link.focus()
    await user.keyboard('{Enter}')

    expect(router.state.location.pathname).toBe('/usage-logs/common')
    expect(router.state.location.search).toMatchObject({ requestId })
    await waitFor(() => {
      const paths = get.mock.calls.map(
        ([url]) => new URL(url, 'http://localhost')
      )
      const params = paths.find(
        (url) => url.pathname === '/api/log'
      )?.searchParams
      expect(params?.get('request_id')).toBe(requestId)
      expect(params?.has('start_timestamp')).toBe(false)
      expect(params?.has('end_timestamp')).toBe(false)
    })
    expect(get).not.toHaveBeenCalledWith(
      '/api/admin/support-tickets/17/request',
      expect.anything()
    )
  })

  it('lets the ticket owner copy the request ID even when retention removed the details', async () => {
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url.endsWith('/request')) {
        return { data: { success: true, data: null } }
      }
      return conversation([message(1, 'Original report')])
    })
    const user = userEvent.setup()
    const copy = vi.spyOn(navigator.clipboard, 'writeText')
    await renderConversation()
    const request = await screen.findByRole('button', {
      name: ticket.request_id,
    })
    expect(
      screen.queryByRole('button', { name: 'Copy request ID' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: 'Open in Usage Logs' })
    ).not.toBeInTheDocument()
    await user.click(request)
    const details = within(
      screen.getByRole('dialog', { name: 'Request details' })
    )
    expect(
      await details.findByText('Request details are no longer available')
    ).toBeVisible()
    expect(details.getByText(requestId)).toBeVisible()
    expect(get).toHaveBeenLastCalledWith(
      '/api/support-tickets/17/request',
      expect.anything()
    )
    const copyButton = details.getByRole('button', { name: 'Copy request ID' })
    copyButton.focus()
    await user.keyboard('{Enter}')
    expect(copy).toHaveBeenCalledExactlyOnceWith(requestId)
    expect(
      details.queryByRole('link', { name: 'Open in Usage Logs' })
    ).not.toBeInTheDocument()

    await user.keyboard('{Escape}')
    expect(screen.getByRole('dialog', { name: ticket.subject })).toBeVisible()
    expect(request).toHaveFocus()
  })

  it('renders an inline not-found error when the ticket cannot be opened', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: false, message: 'Support ticket not found' },
    })
    await renderConversation()
    await waitFor(() =>
      expect(screen.getByText('Support ticket not found')).toBeVisible()
    )
    expect(screen.queryByRole('log')).not.toBeInTheDocument()
  })
})
