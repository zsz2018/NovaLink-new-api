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
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { PublicDocs } from '../public-docs'

const article = {
  id: 7,
  slug: 'first',
  title: 'First article',
  body: '## Chapter',
}
const populated = { groups: [{ id: 'g', title: 'Group', articles: [article] }] }
const clients: QueryClient[] = []
afterEach(() => {
  clients.splice(0).forEach((client) => client.clear())
})

function openPage(initial: string, read: (url: string) => unknown) {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    let data: unknown = {}
    if (url === '/api/notice') data = ''
    if (url.startsWith('/api/docs')) data = read(url)
    return { data: { success: true, data: await data } }
  })
  const root = createRootRoute()
  const index = createRoute({
    getParentRoute: () => root,
    path: '/docs',
    component: PublicDocs,
  })
  const document = createRoute({
    getParentRoute: () => root,
    path: '/docs/$slug',
    component: () => <PublicDocs slug={document.useParams().slug} />,
  })
  const history = createMemoryHistory({ initialEntries: [initial] })
  const router = createRouter({
    routeTree: root.addChildren([index, document]),
    history,
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  clients.push(client)
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return history
}

it('opens the first published article without adding a back-navigation loop', async () => {
  const history = openPage('/docs', (url) =>
    url === '/api/docs' ? populated : article
  )
  expect(
    await screen.findByRole('heading', { name: 'First article', level: 1 })
  ).toBeInTheDocument()
  expect(history.location.pathname).toBe('/docs/first')
  expect(history.length).toBe(1)
})

it('keeps the directory mounted while a selected article is loading and on back navigation', async () => {
  const user = userEvent.setup()
  const second = {
    id: 8,
    slug: 'second',
    title: 'Second article',
    body: '## Second chapter',
  }
  const advanced = {
    ...article,
    id: 9,
    slug: 'advanced',
    title: 'Advanced article',
  }
  let resolveArticle!: (value: typeof second) => void
  const pending = new Promise<typeof second>((resolve) => {
    resolveArticle = resolve
  })
  const history = openPage('/docs/first', (url) => {
    if (url === '/api/docs') {
      return {
        groups: [
          { id: 'g', title: 'Group', articles: [article, second] },
          { id: 'advanced', title: 'Advanced', articles: [advanced] },
        ],
      }
    }
    if (url === '/api/docs/second') return pending
    return article
  })

  await screen.findByRole('heading', { name: article.title, level: 1 })
  const directory = screen.getByRole('navigation', {
    name: 'Document directory',
  })
  const advancedToggle = within(directory).getByRole('button', {
    name: 'Advanced',
  })
  await user.click(advancedToggle)
  await user.click(within(directory).getByRole('link', { name: second.title }))

  expect(history.location.pathname).toBe('/docs/second')
  expect(directory).toBeInTheDocument()
  expect(advancedToggle).toHaveAttribute('aria-expanded', 'false')
  expect(
    screen.queryByRole('heading', { name: article.title, level: 1 })
  ).toBeNull()

  resolveArticle(second)
  await screen.findByRole('heading', { name: second.title, level: 1 })
  expect(
    within(directory).getByRole('link', { name: second.title })
  ).toHaveAttribute('aria-current', 'page')

  await act(async () => history.back())
  await screen.findByRole('heading', { name: article.title, level: 1 })
  expect(advancedToggle).toHaveAttribute('aria-expanded', 'false')
  expect(
    within(directory).getByRole('link', { name: article.title })
  ).toHaveAttribute('aria-current', 'page')
})

it('finds published documents by title or group and opens a result with the keyboard', async () => {
  const user = userEvent.setup()
  const second = {
    id: 8,
    slug: 'second',
    title: '创建密钥',
    body: '## Second chapter',
  }
  const history = openPage('/docs/first', (url) => {
    if (url === '/api/docs') {
      return {
        groups: [
          ...populated.groups,
          { id: 'api', title: 'API reference', articles: [second] },
        ],
      }
    }
    return url === '/api/docs/second' ? second : article
  })
  await screen.findByRole('heading', { name: article.title, level: 1 })
  const directory = screen.getByRole('navigation', {
    name: 'Document directory',
  })
  await user.click(
    screen.getAllByRole('button', { name: 'Search documents' })[0]
  )
  let dialog = await screen.findByRole('dialog', { name: 'Search documents' })
  let search = within(dialog).getByRole('combobox')
  await user.type(search, '密钥')
  expect(within(dialog).getAllByRole('option')).toHaveLength(1)
  expect(
    within(dialog).getByRole('option', { name: second.title })
  ).toBeInTheDocument()
  await user.keyboard('{Escape}')
  expect(screen.queryByRole('dialog', { name: 'Search documents' })).toBeNull()

  await user.keyboard('{Control>}k{/Control}')
  dialog = await screen.findByRole('dialog', { name: 'Search documents' })
  search = within(dialog).getByRole('combobox')
  await user.type(search, 'missing draft')
  expect(within(dialog).getByText('No results found.')).toBeInTheDocument()
  await user.clear(search)
  await user.type(search, 'API reference')
  expect(within(dialog).getAllByRole('option')).toHaveLength(1)
  await user.keyboard('{Enter}')
  await screen.findByRole('heading', { name: second.title, level: 1 })
  expect(history.location.pathname).toBe('/docs/second')
  expect(directory).toBeInTheDocument()
  expect(screen.queryByRole('dialog', { name: 'Search documents' })).toBeNull()
})

it('keeps the public index accessible with no published articles', async () => {
  const history = openPage('/docs', () => ({ groups: [] }))
  expect(await screen.findByText('No documents yet')).toBeInTheDocument()
  expect(history.location.pathname).toBe('/docs')
})

it('provides a return link on an unavailable article without showing another article at the wrong URL', async () => {
  openPage('/docs/removed', (url) => {
    if (url === '/api/docs') return populated
    throw Object.assign(new Error('Not found'), {
      isAxiosError: true,
      response: { status: 404 },
    })
  })
  expect(await screen.findByText('Document unavailable')).toBeInTheDocument()
  expect(
    screen.getByRole('link', { name: 'Back to documentation' })
  ).toHaveAttribute('href', '/docs')
  expect(
    screen.queryByRole('heading', { name: 'First article', level: 1 })
  ).toBeNull()
})

it('offers retry when the directory request fails and then renders the recovered result', async () => {
  let available = false
  const user = userEvent.setup()
  openPage('/docs', () => {
    if (!available) throw new Error('Offline')
    return { groups: [] }
  })
  const retry = await screen.findByRole('button', { name: 'Retry' })
  available = true
  await user.click(retry)
  expect(await screen.findByText('No documents yet')).toBeInTheDocument()
})
