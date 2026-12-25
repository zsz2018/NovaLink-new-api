import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
  useNavigate,
} from '@tanstack/react-router'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ticketListSearchSchema } from '../lib/tickets'
import { TicketList } from '../ticket-list'
import type { Ticket, TicketRequest, TicketView } from '../types'

const ticket: Ticket = {
  id: 17,
  user_id: 21,
  subject: 'Token count mismatch',
  category: 'api_error',
  status: 'pending',
  created_at: 1_780_000_000,
  updated_at: 1_780_000_000,
}

async function renderList(initialPath: string, view: TicketView = 'personal') {
  const path = view === 'admin' ? '/admin/support-tickets' : '/support-tickets'
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  useAuthStore.getState().auth.setUser({
    id: 21,
    username: 'requester',
    role: view === 'admin' ? ROLE.ADMIN : ROLE.USER,
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const root = createRootRoute({ component: Outlet })
  const list = createRoute({
    getParentRoute: () => root,
    path,
    validateSearch: ticketListSearchSchema,
    component: function ListRoute() {
      const navigate = useNavigate()
      return (
        <TicketList
          view={view}
          search={list.useSearch()}
          onSearchChange={(search) => void navigate({ to: path, search })}
        />
      )
    },
  })
  const detail = createRoute({
    getParentRoute: () => root,
    path: `${path}/$id`,
    component: () => <h2>Opened ticket</h2>,
  })
  const router = createRouter({
    routeTree: root.addChildren([list, detail]),
    history: createMemoryHistory({ initialEntries: [initialPath] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return router
}

function listResponse(items: Ticket[], total: number) {
  return {
    data: { success: true, data: { items, total, page: 1, page_size: 20 } },
  }
}

const failedRequest: TicketRequest = {
  request_id: 'Req:17.1',
  model_name: 'model-a',
  created_at: 1_780_000_000,
  type: 5,
}

function requestResponse(items: TicketRequest[], has_more = false) {
  return { data: { success: true, data: { items, has_more } } }
}

async function openTicketForm(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: 'New ticket' }))
  return within(screen.getByRole('dialog', { name: 'New ticket' }))
}

async function fillTicketReport(
  user: ReturnType<typeof userEvent.setup>,
  dialog: ReturnType<typeof within>
) {
  await user.type(
    dialog.getByRole('textbox', { name: 'Issue description' }),
    'Request failed'
  )
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

it('filters by status from the first page and requests the next page with the active filter', async () => {
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValueOnce(listResponse([ticket], 41))
    .mockResolvedValueOnce(listResponse([{ ...ticket, status: 'closed' }], 21))
    .mockResolvedValueOnce(listResponse([], 21))
  const user = userEvent.setup()
  const router = await renderList('/support-tickets?p=2')
  expect(
    await screen.findByRole('link', { name: ticket.subject })
  ).toHaveAttribute('href', '/support-tickets/17?p=2')

  const status = screen.getByRole('combobox', { name: 'Filter by status' })
  status.focus()
  await user.keyboard('{Enter}')
  await user.click(await screen.findByRole('option', { name: 'Closed' }))
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/support-tickets',
      expect.objectContaining({
        params: expect.objectContaining({ p: 1, status: 'closed' }),
      })
    )
  )
  expect(router.state.location.search.status).toBe('closed')

  const next = screen.getByRole('button', { name: 'Go to next page' })
  await waitFor(() => expect(next).toBeEnabled())
  await user.click(next)
  expect(await screen.findByText('No tickets found')).toBeVisible()
  expect(get).toHaveBeenLastCalledWith(
    '/api/support-tickets',
    expect.objectContaining({
      params: expect.objectContaining({
        p: 2,
        page_size: 20,
        status: 'closed',
      }),
    })
  )
})

it('submits an account ticket with a description as its only text field', async () => {
  vi.spyOn(api, 'get').mockResolvedValue(listResponse([], 0))
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: ticket } })
  const user = userEvent.setup()
  const router = await renderList('/support-tickets')

  await user.click(screen.getByRole('button', { name: 'New ticket' }))
  const dialog = within(screen.getByRole('dialog', { name: 'New ticket' }))
  await user.click(dialog.getByRole('button', { name: 'Create ticket' }))
  expect(await dialog.findByText('Enter a description')).toBeVisible()
  const description = dialog.getByRole('textbox', { name: 'Issue description' })
  expect(description).toHaveAttribute('aria-invalid', 'true')
  expect(post).not.toHaveBeenCalled()

  await user.click(dialog.getByRole('combobox', { name: 'Category' }))
  await user.click(await screen.findByRole('option', { name: 'Account' }))
  expect(dialog.getAllByRole('textbox')).toEqual([description])
  await user.type(description, '  Cannot access my account  ')
  expect(
    dialog.queryByRole('button', { name: 'Select a request' })
  ).not.toBeInTheDocument()
  await user.click(dialog.getByRole('button', { name: 'Create ticket' }))
  expect(
    await screen.findByRole('heading', { name: 'Opened ticket' })
  ).toBeVisible()
  expect(router.state.location.pathname).toBe('/support-tickets/17')
  expect(post).toHaveBeenCalledWith('/api/support-tickets', {
    category: 'account',
    body: 'Cannot access my account',
    request_id: '',
  })
})

it('offers the reference support ticket categories', async () => {
  vi.spyOn(api, 'get').mockResolvedValue(listResponse([], 0))
  const user = userEvent.setup()
  await renderList('/support-tickets')

  const dialog = await openTicketForm(user)
  await user.click(dialog.getByRole('combobox', { name: 'Category' }))

  for (const label of [
    'General',
    'Technical support',
    'Billing',
    'Feature request',
    'Issue report',
    'Other',
  ]) {
    expect(await screen.findByRole('option', { name: label })).toBeVisible()
  }
})

it('submits a content report using the dedicated category', async () => {
  vi.spyOn(api, 'get').mockResolvedValue(listResponse([], 0))
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { ...ticket, category: 'report' } },
  })
  const user = userEvent.setup()
  await renderList('/support-tickets')

  const dialog = await openTicketForm(user)
  await user.click(dialog.getByRole('combobox', { name: 'Category' }))
  await user.click(
    await screen.findByRole('option', { name: 'Content report' })
  )
  await user.type(
    dialog.getByRole('textbox', { name: 'Issue description' }),
    'Generated content impersonates me without consent'
  )
  await user.click(dialog.getByRole('button', { name: 'Create ticket' }))

  expect(
    await screen.findByRole('heading', { name: 'Opened ticket' })
  ).toBeVisible()
  expect(post).toHaveBeenCalledWith('/api/support-tickets', {
    category: 'report',
    body: 'Generated content impersonates me without consent',
    request_id: '',
  })
})

it('filters administrator tickets by the content report category', async () => {
  const report = {
    ...ticket,
    category: 'report',
    subject: 'Content complaint',
  } as const
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValueOnce(listResponse([ticket, report], 2))
    .mockResolvedValue(listResponse([report], 1))
  const user = userEvent.setup()
  await renderList('/admin/support-tickets', 'admin')
  expect(
    await screen.findByRole('link', { name: ticket.subject })
  ).toBeVisible()

  await user.click(screen.getByRole('combobox', { name: 'Filter by category' }))
  await user.click(
    await screen.findByRole('option', { name: 'Content report' })
  )

  await waitFor(() =>
    expect(screen.queryByRole('link', { name: ticket.subject })).toBeNull()
  )
  expect(screen.getByRole('link', { name: report.subject })).toBeVisible()
  expect(get).toHaveBeenLastCalledWith(
    '/api/admin/support-tickets',
    expect.objectContaining({
      params: expect.objectContaining({ category: 'report' }),
    })
  )
})

it('opens the log picker from the keyboard and submits the exact request from an older page', async () => {
  const olderRequest: TicketRequest = {
    request_id: 'req:17.1',
    model_name: 'model-b',
    created_at: 1_779_900_000,
    type: 2,
  }
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue(listResponse([], 0))
    .mockResolvedValueOnce(listResponse([], 0))
    .mockResolvedValueOnce(
      requestResponse([failedRequest, failedRequest], true)
    )
    .mockResolvedValueOnce(requestResponse([failedRequest], true))
    .mockResolvedValueOnce(requestResponse([olderRequest]))
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: ticket } })
  const user = userEvent.setup()
  await renderList('/support-tickets')
  expect(get).not.toHaveBeenCalledWith(
    '/api/support-tickets/requests',
    expect.anything()
  )

  const dialog = await openTicketForm(user)
  await fillTicketReport(user, dialog)
  expect(get).not.toHaveBeenCalledWith(
    '/api/support-tickets/requests',
    expect.anything()
  )
  const trigger = dialog.getByRole('button', { name: 'Select a request' })
  expect(trigger).toHaveAttribute('aria-expanded', 'false')
  trigger.focus()
  await user.keyboard('{Enter}')
  const picker = within(
    await screen.findByRole('dialog', { name: 'Select a request' })
  )
  expect(trigger).toHaveAttribute('aria-expanded', 'true')
  expect(get).toHaveBeenCalledWith(
    '/api/support-tickets/requests',
    expect.objectContaining({ params: { p: 1 } })
  )
  const table = within(await picker.findByRole('table'))
  for (const label of ['Time', 'Model', 'Status', 'Request ID']) {
    expect(table.getByRole('columnheader', { name: label })).toBeVisible()
  }
  const failedRow = within(table.getByRole('row', { name: /Req:17\.1/ }))
  expect(failedRow.getByText(/\d{2}:\d{2}:\d{2}/)).toBeVisible()
  expect(failedRow.getByText('model-a')).toBeVisible()
  expect(failedRow.getByText('Error')).toBeVisible()

  const loadOlder = picker.getByRole('button', { name: 'Load older requests' })
  await user.click(loadOlder)
  await waitFor(() =>
    expect(loadOlder).toHaveAttribute('aria-disabled', 'false')
  )
  expect(
    table.getAllByRole('button', { name: 'Select Req:17.1' })
  ).toHaveLength(1)
  await user.click(loadOlder)
  const select = await table.findByRole('button', { name: 'Select req:17.1' })
  const successRow = within(table.getByRole('row', { name: /req:17\.1/ }))
  expect(successRow.getByText('model-b')).toBeVisible()
  expect(successRow.getByText('Success')).toBeVisible()
  expect(loadOlder).toHaveAttribute('aria-disabled', 'true')
  expect(get).toHaveBeenCalledWith(
    '/api/support-tickets/requests',
    expect.objectContaining({ params: { p: 3 } })
  )

  select.focus()
  await user.keyboard('{Enter}')
  expect(
    screen.queryByRole('dialog', { name: 'Select a request' })
  ).not.toBeInTheDocument()
  expect(dialog.getByText('req:17.1')).toBeVisible()
  expect(dialog.getByText('model-b')).toBeVisible()
  expect(dialog.getByText('Success')).toBeVisible()
  expect(dialog.getByText(/\d{2}:\d{2}:\d{2}/)).toBeVisible()
  const change = dialog.getByRole('button', { name: 'Change request' })
  await waitFor(() => expect(change).toHaveFocus())
  await user.click(dialog.getByRole('button', { name: 'Create ticket' }))
  expect(
    await screen.findByRole('heading', { name: 'Opened ticket' })
  ).toBeVisible()
  expect(post).toHaveBeenCalledWith('/api/support-tickets', {
    category: 'api_error',
    body: 'Request failed',
    request_id: 'req:17.1',
  })
})

it('submits a pasted request ID without opening the picker', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue(listResponse([], 0))
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: ticket } })
  const user = userEvent.setup()
  await renderList('/support-tickets')
  const dialog = await openTicketForm(user)
  await fillTicketReport(user, dialog)
  await user.click(
    dialog.getByRole('textbox', { name: 'Request ID (optional)' })
  )
  await user.paste('  Request/é  ')
  await user.click(dialog.getByRole('button', { name: 'Create ticket' }))
  expect(
    await screen.findByRole('heading', { name: 'Opened ticket' })
  ).toBeVisible()
  expect(post).toHaveBeenCalledWith('/api/support-tickets', {
    category: 'api_error',
    body: 'Request failed',
    request_id: 'Request/é',
  })
  expect(get).not.toHaveBeenCalledWith(
    '/api/support-tickets/requests',
    expect.anything()
  )
})

it('searches beyond loaded pages without submitting the outer form', async () => {
  const older = { ...failedRequest, request_id: 'Req:older' }
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url !== '/api/support-tickets/requests') return listResponse([], 0)
    const params = config?.params as { request_id?: string } | undefined
    if (params?.request_id === older.request_id) {
      return requestResponse([older])
    }
    if (params?.request_id) return requestResponse([])
    return requestResponse([failedRequest], true)
  })
  const post = vi.spyOn(api, 'post')
  const user = userEvent.setup()
  await renderList('/support-tickets')
  const dialog = await openTicketForm(user)
  await fillTicketReport(user, dialog)
  await user.click(dialog.getByRole('button', { name: 'Select a request' }))
  const picker = within(
    await screen.findByRole('dialog', { name: 'Select a request' })
  )
  expect(
    await picker.findByRole('button', { name: 'Select Req:17.1' })
  ).toBeVisible()
  const input = picker.getByRole('textbox', { name: 'Filter by request ID' })
  await user.type(input, 'missing{Enter}')
  expect(await picker.findByText('No results found')).toBeVisible()
  expect(
    picker.queryByRole('button', { name: 'Load older requests' })
  ).not.toBeInTheDocument()
  await user.click(picker.getByRole('button', { name: 'Reset' }))
  expect(input).toHaveValue('')
  expect(
    await picker.findByRole('button', { name: 'Select Req:17.1' })
  ).toBeVisible()
  await user.type(input, ' Req:older ')
  await user.click(picker.getByRole('button', { name: 'Search' }))
  const result = await picker.findByRole('button', { name: 'Select Req:older' })
  expect(get).toHaveBeenLastCalledWith(
    '/api/support-tickets/requests',
    expect.objectContaining({
      params: { p: 1, request_id: 'Req:older' },
    })
  )
  expect(post).not.toHaveBeenCalled()
  await user.click(result)
  expect(
    dialog.getByRole('textbox', { name: 'Request ID (optional)' })
  ).toHaveValue('Req:older')
})

it('wraps a long ID on mobile and preserves the attachment when the picker is dismissed', async () => {
  const matchMedia = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...matchMedia(query),
    matches:
      ['(max-width: 640px)', '(max-width: 767px)'].includes(query) ||
      matchMedia(query).matches,
  }))
  const request = {
    ...failedRequest,
    request_id: `Request/é-${'x'.repeat(96)}`,
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) =>
    url === '/api/support-tickets/requests'
      ? requestResponse([request])
      : listResponse([], 0)
  )
  const user = userEvent.setup()
  await renderList('/support-tickets')
  const form = await openTicketForm(user)
  await user.click(form.getByRole('button', { name: 'Select a request' }))
  const picker = within(
    await screen.findByRole('dialog', { name: 'Select a request' })
  )
  const id = await picker.findByText(request.request_id)
  expect(id).toBeVisible()
  expect(id).toHaveClass('wrap-anywhere')
  expect(picker.queryByRole('table')).not.toBeInTheDocument()
  expect(picker.getByText('model-a')).toBeVisible()
  expect(picker.getByText('Error')).toBeVisible()
  await user.click(
    picker.getByRole('button', { name: `Select ${request.request_id}` })
  )
  expect(form.getByText(request.request_id)).toHaveClass('wrap-anywhere')

  const requestInput = form.getByRole('textbox', {
    name: 'Request ID (optional)',
  })
  const change = form.getByRole('button', { name: 'Change request' })
  expect(requestInput.parentElement).toHaveClass('flex-row')
  expect(requestInput.parentElement).toContainElement(change)
  await user.click(change)
  const reopened = within(
    await screen.findByRole('dialog', { name: 'Select a request' })
  )
  expect(await reopened.findByText('Selected')).toBeVisible()
  await user.keyboard('{Escape}')
  expect(
    screen.queryByRole('dialog', { name: 'Select a request' })
  ).not.toBeInTheDocument()
  expect(form.getByText(request.request_id)).toBeVisible()
  await waitFor(() => expect(change).toHaveFocus())
  await user.click(form.getByRole('button', { name: 'Clear' }))
  expect(form.getByText('No request attached')).toBeVisible()
  expect(form.queryByText(request.request_id)).not.toBeInTheDocument()
  expect(
    form.getByRole('textbox', { name: 'Request ID (optional)' })
  ).toHaveFocus()
})

it('clears the selected request when leaving and returning to API error', async () => {
  const request = { ...failedRequest, request_id: 'Request/é' }
  vi.spyOn(api, 'get').mockImplementation(async (url) =>
    url === '/api/support-tickets/requests'
      ? requestResponse([request])
      : listResponse([], 0)
  )
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: ticket } })
  const user = userEvent.setup()
  await renderList('/support-tickets')
  const dialog = await openTicketForm(user)
  await user.click(dialog.getByRole('button', { name: 'Select a request' }))
  await user.click(
    await screen.findByRole('button', { name: 'Select Request/é' })
  )
  expect(dialog.getByText(request.request_id)).toBeVisible()

  const category = dialog.getByRole('combobox', { name: 'Category' })
  await user.click(category)
  await user.click(await screen.findByRole('option', { name: 'Account' }))
  expect(
    dialog.queryByRole('button', { name: 'Select a request' })
  ).not.toBeInTheDocument()
  expect(
    dialog.queryByRole('button', { name: 'Change request' })
  ).not.toBeInTheDocument()
  await user.click(category)
  await user.click(await screen.findByRole('option', { name: 'API error' }))
  expect(dialog.getByText('No request attached')).toBeVisible()
  await fillTicketReport(user, dialog)
  await user.click(dialog.getByRole('button', { name: 'Create ticket' }))
  expect(
    await screen.findByRole('heading', { name: 'Opened ticket' })
  ).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/support-tickets',
    expect.objectContaining({ request_id: '' })
  )
})

it('shows loading and an empty state while an API error ticket can be sent without a request', async () => {
  let resolveRequests: (
    response: ReturnType<typeof requestResponse>
  ) => void = () => {}
  const pending = new Promise<ReturnType<typeof requestResponse>>((resolve) => {
    resolveRequests = resolve
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) =>
    url === '/api/support-tickets/requests' ? pending : listResponse([], 0)
  )
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: ticket } })
  const user = userEvent.setup()
  await renderList('/support-tickets')
  const dialog = await openTicketForm(user)
  await user.click(dialog.getByRole('button', { name: 'Select a request' }))
  const picker = within(
    await screen.findByRole('dialog', { name: 'Select a request' })
  )
  expect(picker.getByRole('status')).toHaveTextContent('Loading...')
  expect(picker.queryByRole('table')).not.toBeInTheDocument()

  resolveRequests(requestResponse([]))
  expect(
    await picker.findByText('No requests found in your usage logs')
  ).toBeVisible()
  await user.keyboard('{Escape}')
  await fillTicketReport(user, dialog)
  await user.click(dialog.getByRole('button', { name: 'Create ticket' }))
  expect(
    await screen.findByRole('heading', { name: 'Opened ticket' })
  ).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/support-tickets',
    expect.objectContaining({ category: 'api_error', request_id: '' })
  )
})

it('keeps loaded options when an older page fails and retries that page', async () => {
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValueOnce(listResponse([], 0))
    .mockResolvedValueOnce(requestResponse([failedRequest], true))
    .mockResolvedValueOnce({
      data: { success: false, message_key: 'Failed to query logs' },
    })
    .mockResolvedValueOnce(
      requestResponse([{ ...failedRequest, request_id: 'req:older' }])
    )
  const user = userEvent.setup()
  await renderList('/support-tickets')
  const dialog = await openTicketForm(user)
  await user.click(dialog.getByRole('button', { name: 'Select a request' }))
  const picker = within(
    await screen.findByRole('dialog', { name: 'Select a request' })
  )
  await user.click(
    await picker.findByRole('button', { name: 'Load older requests' })
  )
  expect(await picker.findByRole('alert')).toHaveTextContent(
    'Failed to query logs'
  )
  expect(picker.getByRole('button', { name: 'Select Req:17.1' })).toBeEnabled()
  await user.click(picker.getByRole('button', { name: 'Retry' }))
  expect(
    await picker.findByRole('button', { name: 'Select req:older' })
  ).toBeVisible()
  expect(picker.queryByRole('alert')).not.toBeInTheDocument()
  expect(get).toHaveBeenLastCalledWith(
    '/api/support-tickets/requests',
    expect.objectContaining({ params: { p: 2 } })
  )
})

it('shows an unavailable request as a field error and refreshes the choices', async () => {
  const rejectedRequest = { ...failedRequest, request_id: 'Request/é' }
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce(listResponse([], 0))
    .mockResolvedValueOnce(requestResponse([rejectedRequest]))
    .mockResolvedValueOnce(requestResponse([]))
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValueOnce({
      response: {
        status: 400,
        data: {
          success: false,
          message_key: 'Select a request from your usage logs',
        },
      },
    })
    .mockResolvedValueOnce({ data: { success: true, data: ticket } })
  const user = userEvent.setup()
  await renderList('/support-tickets')
  const dialog = await openTicketForm(user)
  await user.click(dialog.getByRole('button', { name: 'Select a request' }))
  await user.click(
    await screen.findByRole('button', { name: 'Select Request/é' })
  )
  await fillTicketReport(user, dialog)
  await user.click(dialog.getByRole('button', { name: 'Create ticket' }))
  expect(post).toHaveBeenCalledWith(
    '/api/support-tickets',
    expect.objectContaining({ request_id: 'Request/é' })
  )
  const error = await dialog.findByRole('alert')
  expect(error).toHaveTextContent('Select a request from your usage logs')
  const input = dialog.getByRole('textbox', { name: 'Request ID (optional)' })
  expect(input).toHaveValue('Request/é')
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(input.getAttribute('aria-describedby')?.split(' ')).toContain(error.id)
  await user.click(dialog.getByRole('button', { name: 'Change request' }))
  expect(
    await screen.findByText('No requests found in your usage logs')
  ).toBeVisible()
  await user.keyboard('{Escape}')
  await user.clear(input)
  expect(input).toHaveAttribute('aria-invalid', 'false')
  await user.click(dialog.getByRole('button', { name: 'Create ticket' }))
  expect(
    await screen.findByRole('heading', { name: 'Opened ticket' })
  ).toBeVisible()
  expect(post).toHaveBeenLastCalledWith(
    '/api/support-tickets',
    expect.objectContaining({ request_id: '' })
  )
})

it('offers an accessible ticket link on the mobile admin list and filters by category', async () => {
  const matchMedia = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...matchMedia(query),
    matches: query === '(max-width: 640px)' || matchMedia(query).matches,
  }))
  const get = vi.spyOn(api, 'get').mockResolvedValue(listResponse([ticket], 1))
  const user = userEvent.setup()
  await renderList('/admin/support-tickets', 'admin')

  expect(
    await screen.findByRole('link', { name: ticket.subject })
  ).toHaveAttribute('href', '/admin/support-tickets/17')
  expect(screen.queryByRole('table')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'New ticket' })
  ).not.toBeInTheDocument()
  expect(
    screen.getByText('Awaiting processing', { selector: 'span' })
  ).toBeVisible()
  expect(screen.getByText('21')).toBeVisible()

  await user.click(screen.getByRole('combobox', { name: 'Filter by category' }))
  await user.click(await screen.findByRole('option', { name: 'API error' }))
  await waitFor(() =>
    expect(get).toHaveBeenLastCalledWith(
      '/api/admin/support-tickets',
      expect.objectContaining({
        params: expect.objectContaining({ category: 'api_error', p: 1 }),
      })
    )
  )
})
