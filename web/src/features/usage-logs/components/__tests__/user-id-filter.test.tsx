/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { Route } from '@/routes/_authenticated/usage-logs/$section'
import { useAuthStore } from '@/stores/auth-store'

import { usageLogSchema } from '../../data/schema'
import { UsageLogsProvider, useUsageLogsContext } from '../usage-logs-provider'
import { UsageLogsTable } from '../usage-logs-table'

function LogsFixture() {
  const { setViewScope } = useUsageLogsContext()
  return (
    <>
      <button type='button' onClick={() => setViewScope('self')}>
        Only Mine
      </button>
      <UsageLogsTable logCategory='common' />
    </>
  )
}

function renderLogs(initialEntry: string) {
  useAuthStore
    .getState()
    .auth.setUser({ id: 7, username: 'admin', role: ROLE.ADMIN })
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const logs = createRoute({
    getParentRoute: () => auth,
    path: '/usage-logs/$section',
    component: LogsFixture,
    validateSearch: Route.options.validateSearch,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([logs])]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  render(
    <QueryClientProvider client={client}>
      <UsageLogsProvider>
        <RouterProvider router={router} />
      </UsageLogsProvider>
    </QueryClientProvider>
  )
  return router
}

function mockLogRequests(
  waitForTarget: (target: number) => Promise<void> = async () => {}
) {
  return vi.spyOn(api, 'get').mockImplementation(async (url) => {
    const request = new URL(url, 'http://localhost')
    let data: unknown = []
    if (request.pathname.startsWith('/api/log')) {
      const self = request.pathname.includes('/self')
      const target = self ? 7 : Number(request.searchParams.get('user_id'))
      await waitForTarget(target)
      if (request.pathname.endsWith('/stat')) {
        data = { quota: 0, rpm: target + 100, tpm: 0 }
      } else {
        const record = usageLogSchema.parse({
          id: target + 1,
          user_id: target,
          created_at: 1788840000,
          type: 2,
          content: '',
          model_name: `target-model-${target}`,
        })
        data = { items: [record], total: 500 }
      }
    }
    return { data: { success: true, data } }
  })
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
  localStorage.clear()
})

it('restores the ID from the URL and applies or clears it with keyboard search', async () => {
  mockLogRequests()
  const router = renderLogs('/usage-logs/common?userId=12&page=3')
  const user = userEvent.setup()

  await screen.findByText('target-model-12')
  await user.click(screen.getByRole('button', { name: /^Expand/ }))
  const input = screen.getByRole('textbox', { name: 'User ID' })
  expect(input).toHaveValue('12')

  await user.clear(input)
  await user.type(input, '2147483648')
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(input).toHaveAccessibleDescription('Invalid user ID')
  expect(screen.getByRole('button', { name: 'Search' })).toBeDisabled()
  await user.keyboard('{Enter}')
  expect(router.state.location.search).toMatchObject({ userId: '12', page: 3 })

  await user.clear(input)
  await user.type(input, '34{Enter}')
  await screen.findByText('target-model-34')
  expect(router.state.location.search).toMatchObject({ userId: '34', page: 1 })

  await user.clear(input)
  await user.keyboard('{Enter}')
  await screen.findByText('target-model-0')
  expect(router.state.location.search).not.toHaveProperty('userId')
})

it('hides previous rows and statistics while the target or scope changes', async () => {
  let resolveTarget: () => void = () => {}
  let resolveSelf: () => void = () => {}
  const pendingTarget = new Promise<void>((resolve) => {
    resolveTarget = resolve
  })
  const pendingSelf = new Promise<void>((resolve) => {
    resolveSelf = resolve
  })
  const get = mockLogRequests(async (target) => {
    if (target === 34) await pendingTarget
    if (target === 7) await pendingSelf
  })
  const router = renderLogs('/usage-logs/common?userId=12')

  await screen.findByText('target-model-12')
  await screen.findByText('112')
  await act(() => router.history.push('/usage-logs/common?userId=34'))
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      expect.stringMatching(/^\/api\/log\?.*user_id=34/)
    )
  )
  expect(screen.queryByText('target-model-12')).not.toBeInTheDocument()
  expect(screen.queryByText('112')).not.toBeInTheDocument()
  await act(async () => resolveTarget())
  await screen.findByText('target-model-34')
  await screen.findByText('134')

  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Only Mine' }))
  await waitFor(() =>
    expect(get).toHaveBeenCalledWith(
      expect.stringMatching(/^\/api\/log\/self\/stat\?/)
    )
  )
  expect(screen.queryByText('target-model-34')).not.toBeInTheDocument()
  expect(screen.queryByText('134')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: /^Expand/ }))
  expect(
    screen.queryByRole('textbox', { name: 'User ID' })
  ).not.toBeInTheDocument()
  await act(async () => resolveSelf())
  await screen.findByText('target-model-7')
  await screen.findByText('107')
  for (const [url] of get.mock.calls) {
    if (url.startsWith('/api/log/self')) {
      expect(new URL(url, 'http://localhost').searchParams.has('user_id')).toBe(
        false
      )
    }
  }
})

it('rejects a malformed bookmarked ID without loading unfiltered results', async () => {
  const get = mockLogRequests()
  renderLogs('/usage-logs/common?userId=2147483648')

  expect(await screen.findByText('Invalid user ID')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Export' })).toBeDisabled()
  expect(get).not.toHaveBeenCalledWith(expect.stringMatching(/^\/api\/log/))
})
