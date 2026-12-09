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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import { api } from '@/lib/api'
import { Route as RedemptionsRoute } from '@/routes/_authenticated/redemption-codes/index'

import type { Redemption } from '../../types'
import { RedemptionsProvider } from '../redemptions-provider'
import { RedemptionsTable } from '../redemptions-table'

const clients: QueryClient[] = []
const legacyCode: Redemption = {
  id: 1,
  user_id: 1,
  name: 'legacy code',
  key: 'legacy-code-key',
  kind: '',
  status: 1,
  quota: 500000,
  created_time: 1,
  redeemed_time: 0,
  expired_time: 0,
  used_user_id: 0,
}
const giftCode: Redemption = {
  ...legacyCode,
  id: 2,
  name: 'campaign gift',
  key: 'campaign-gift-key',
  kind: 'gift',
  status: 3,
  redeemed_time: 2,
  used_user_id: 2,
}

afterEach(() => {
  clients.splice(0).forEach((client) => client.clear())
  localStorage.clear()
})

async function renderRedemptions(initialEntry: string) {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    const { searchParams } = new URL(url, 'https://example.test')
    const kind = searchParams.get('kind')
    const items = kind === 'gift' ? [giftCode] : [legacyCode, giftCode]
    return { data: { success: true, data: { items, total: 40 } } }
  })
  const root = createRootRoute()
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
  })
  const redemptions = createRoute({
    getParentRoute: () => authenticated,
    path: 'redemption-codes/',
    validateSearch: RedemptionsRoute.options.validateSearch,
    component: () => (
      <TooltipProvider>
        <RedemptionsProvider>
          <RedemptionsTable />
        </RedemptionsProvider>
      </TooltipProvider>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([authenticated.addChildren([redemptions])]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { get, router }
}

test('shows blank types as recharge and filters gifts on the server without a keyword', async () => {
  const user = userEvent.setup()
  const { get, router } = await renderRedemptions('/redemption-codes/?page=2')
  const row = await screen.findByRole('row', { name: /legacy code/ })
  expect(within(row).getByRole('cell', { name: 'Recharge code' })).toBeVisible()
  expect(get).toHaveBeenCalledWith('/api/redemption/?p=2&page_size=20')

  await user.click(screen.getByRole('button', { name: 'Redemption type' }))
  await user.click(await screen.findByRole('option', { name: /Gift code/ }))

  await waitFor(() => {
    expect(get).toHaveBeenLastCalledWith(
      '/api/redemption/?p=1&page_size=20&kind=gift'
    )
    expect(router.state.location.search).toEqual({ kind: 'gift' })
    expect(
      screen.queryByRole('row', { name: /legacy code/ })
    ).not.toBeInTheDocument()
  })
  const giftRow = screen.getByRole('row', { name: /campaign gift/ })
  expect(within(giftRow).getByRole('cell', { name: 'Gift code' })).toBeVisible()

  await user.click(screen.getByRole('option', { name: 'Clear filters' }))
  expect(await screen.findByRole('row', { name: /legacy code/ })).toBeVisible()
  expect(get).toHaveBeenLastCalledWith('/api/redemption/?p=1&page_size=20')
})

test('restores type and status from the URL and sends both without a keyword', async () => {
  const { get } = await renderRedemptions(
    '/redemption-codes/?kind=gift&status=%5B%223%22%5D'
  )

  expect(
    await screen.findByRole('row', { name: /campaign gift/ })
  ).toBeVisible()
  expect(get).toHaveBeenCalledExactlyOnceWith(
    '/api/redemption/search?keyword=&status=3&kind=gift&p=1&page_size=20'
  )
})

test('does not offer edits for a used redemption code', async () => {
  await renderRedemptions('/redemption-codes/')
  const gift = within(await screen.findByRole('row', { name: /campaign gift/ }))
  expect(gift.getByText('Used')).toBeVisible()
  expect(gift.queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
  const unused = within(screen.getByRole('row', { name: /legacy code/ }))
  expect(unused.getByRole('button', { name: 'Edit' })).toBeEnabled()
})
