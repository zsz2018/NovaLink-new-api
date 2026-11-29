import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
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
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import { Route as UsersRoute } from '@/routes/_authenticated/users/index'
import { useAuthStore } from '@/stores/auth-store'

import type { User } from '../../types'
import { UsersProvider } from '../users-provider'
import { UsersTable } from '../users-table'

const clients: QueryClient[] = []
const first: User = {
  id: 2,
  username: 'first-user',
  display_name: '',
  role: 1,
  status: 1,
  quota: 100,
  used_quota: 0,
  request_count: 0,
  group: 'default',
}
const second: User = { ...first, id: 3, username: 'second-user' }

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
  useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role: 100 })
})

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

async function renderUsers() {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url === '/api/group/') {
      return { data: { success: true, data: ['default'] } }
    }
    if (url === '/api/verify/methods') {
      return {
        data: {
          success: true,
          data: {
            scope: 'admin.user.bulk',
            methods: [{ method: '2fa', available: true }],
            oauth_providers: [],
            password_encryption_enabled: false,
          },
        },
      }
    }
    const page = (config?.params as { p?: number } | undefined)?.p ?? 1
    return {
      data: {
        success: true,
        data: {
          items:
            page === 1
              ? [first, second]
              : [{ ...first, id: 4, username: 'next-page-user' }],
          total: 40,
        },
      },
    }
  })
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const users = createRoute({
    getParentRoute: () => auth,
    path: 'users/',
    validateSearch: UsersRoute.options.validateSearch,
    component: () => (
      <TooltipProvider>
        <UsersProvider>
          <UsersTable />
        </UsersProvider>
      </TooltipProvider>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([users])]),
    history: createMemoryHistory({ initialEntries: ['/users/'] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByText('first-user')
  return { client, router, get }
}

async function verify() {
  await userEvent.type(
    await screen.findByLabelText('Authenticator code or backup code'),
    '123456'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Verify' }))
}

it('keeps selection on the same user ID when refreshed rows reorder and binds disable to that ID', async () => {
  const { client } = await renderUsers()
  const post = vi
    .spyOn(api, 'post')
    .mockImplementation(async (url, payload) => {
      if (url === '/api/verify') {
        return {
          data: {
            success: true,
            data: {
              proof_token: 'bulk-proof',
              method: '2fa',
              scope: 'admin.user.bulk',
              expires_at: Date.now() / 1000 + 60,
            },
          },
        }
      }
      const body = payload as { batch_key: string }
      return {
        data: {
          success: true,
          data: {
            batch_key: body.batch_key,
            action: 'disable',
            completed: true,
            results: [{ user_id: 2, success: true, code: 'ok', message: '' }],
          },
        },
      }
    })
  await userEvent.click(
    screen.getAllByRole('checkbox', { name: 'Select row' })[0]
  )
  act(() =>
    client.setQueriesData(
      { queryKey: ['users'] },
      { items: [second, first], total: 40 }
    )
  )
  const selectedRow = screen.getByRole('row', { name: /first-user/ })
  expect(
    within(selectedRow).getByRole('checkbox', { name: 'Select row' })
  ).toBeChecked()
  expect(
    within(screen.getByRole('row', { name: /second-user/ })).getByRole(
      'checkbox',
      { name: 'Select row' }
    )
  ).not.toBeChecked()
  await userEvent.click(screen.getByRole('button', { name: 'Bulk disable' }))
  await userEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  await verify()
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/user/bulk',
      expect.objectContaining({
        user_ids: [2],
        action: 'disable',
        batch_key: expect.any(String),
      }),
      expect.objectContaining({
        headers: { 'X-Security-Proof': 'bulk-proof' },
        singleUseAuthorization: true,
      })
    )
  )
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining({
      scope: 'admin.user.bulk',
      context: { user_ids: [2], action: 'disable' },
    }),
    expect.anything()
  )
})

it('clears selection when pagination or filters change so positions never select another user', async () => {
  const { router } = await renderUsers()
  await userEvent.click(
    screen.getAllByRole('checkbox', { name: 'Select row' })[0]
  )
  expect(screen.getByRole('button', { name: 'Bulk enable' })).toBeEnabled()
  await act(async () => {
    await router.navigate({ to: '/users', search: { page: 2 } })
  })
  await screen.findByText('next-page-user')
  expect(
    screen.queryByRole('button', { name: 'Bulk enable' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('checkbox', { name: 'Select row' })).not.toBeChecked()
  await userEvent.click(screen.getByRole('checkbox', { name: 'Select row' }))
  await act(async () => {
    await router.navigate({ to: '/users', search: { filter: 'first' } })
  })
  await screen.findByText('first-user')
  expect(
    screen.queryByRole('button', { name: 'Bulk enable' })
  ).not.toBeInTheDocument()
  await act(async () => {
    await router.navigate({ to: '/users', search: {} })
  })
  expect(
    screen.getAllByRole('checkbox', { name: 'Select row' })[0]
  ).not.toBeChecked()
})

it('retries an uncertain quota submission with the exact same key and shows each result', async () => {
  await renderUsers()
  const attempts: unknown[] = []
  const post = vi
    .spyOn(api, 'post')
    .mockImplementation(async (url, payload) => {
      if (url === '/api/verify') {
        return {
          data: {
            success: true,
            data: {
              proof_token: 'quota-proof',
              method: '2fa',
              scope: 'admin.user.bulk',
              expires_at: Date.now() / 1000 + 60,
            },
          },
        }
      }
      attempts.push(payload)
      if (attempts.length === 1) throw new Error('network timeout')
      return {
        data: {
          success: true,
          data: {
            completed: true,
            results: [
              {
                user_id: 2,
                success: true,
                code: 'ok',
                message: '',
                before_quota: 100,
                after_quota: 101,
              },
              {
                user_id: 3,
                success: false,
                code: 'quota_limit_exceeded',
                message: 'Wallet quota limit exceeded',
              },
            ],
          },
        },
      }
    })
  await userEvent.click(screen.getByRole('checkbox', { name: 'Select all' }))
  await userEvent.click(screen.getByRole('button', { name: 'Bulk add quota' }))
  const amount = screen.getByRole('spinbutton', { name: /Amount/ })
  await userEvent.type(amount, '-1')
  await userEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(post).not.toHaveBeenCalled()
  await userEvent.clear(amount)
  await userEvent.type(amount, '9007199254740992')
  await userEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  expect(screen.getByRole('spinbutton', { name: /Amount/ })).toHaveAttribute(
    'aria-invalid',
    'true'
  )
  expect(post).not.toHaveBeenCalled()
  await userEvent.clear(amount)
  await userEvent.type(amount, '1')
  await userEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  await verify()
  await userEvent.click(
    await screen.findByRole('button', { name: 'Retry batch' })
  )
  await screen.findByText('Wallet quota limit exceeded')
  expect(attempts).toHaveLength(2)
  expect(attempts[1]).toEqual(attempts[0])
  expect(post.mock.calls.filter(([url]) => url === '/api/verify')).toHaveLength(
    1
  )
  expect(post).toHaveBeenLastCalledWith('/api/user/bulk', attempts[0], {})
  expect(screen.getByText('1 / 2')).toBeInTheDocument()
})

it('cancelling bulk verification preserves the confirmation and sends no management request', async () => {
  await renderUsers()
  const post = vi.spyOn(api, 'post')
  await userEvent.click(
    screen.getAllByRole('checkbox', { name: 'Select row' })[0]
  )
  await userEvent.click(screen.getByRole('button', { name: 'Bulk enable' }))
  expect(
    screen.getByRole('list', { name: 'Selected users' })
  ).toHaveTextContent('first-user (ID: 2)')
  await userEvent.click(screen.getByRole('button', { name: 'Confirm' }))
  await screen.findByLabelText('Authenticator code or backup code')
  await userEvent.keyboard('{Escape}')
  await screen.findByRole('alertdialog')
  expect(post).not.toHaveBeenCalled()
})
