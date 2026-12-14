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

import { SiteDocsAdmin } from '..'
import type {
  AdminArticle,
  AdminDirectory,
  ArticleInput,
  DirectoryInput,
} from '../../types'

const clients: QueryClient[] = []
afterEach(() => {
  cleanup()
  for (const client of clients.splice(0)) client.clear()
  vi.restoreAllMocks()
})

async function renderWorkspace(empty = false) {
  const guide: AdminArticle = {
    id: 1,
    slug: 'start',
    title: 'Quick start',
    body: '## Create a key\nExample',
    version: 2,
    slug_locked: true,
    status: 'published',
  }
  const directory: AdminDirectory = {
    revision: 3,
    groups: empty
      ? []
      : [
          { id: 'intro', title: 'Introduction', articles: [guide] },
          { id: 'api', title: 'API', articles: [] },
        ],
  }
  const response = (data: unknown) => ({ data: { success: true, data } })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/directory')) return response(directory)
    if (url.endsWith('/articles/1')) return response(guide)
    if (url.endsWith('/articles/2')) {
      return response({
        id: 2,
        title: 'New guide',
        slug: 'new-guide',
        body: '',
        status: 'draft',
        slug_locked: false,
        version: 1,
      })
    }
    if (url === '/api/docs') return response({ groups: [directory.groups[0]] })
    throw new Error(url)
  })
  const put = vi.spyOn(api, 'put').mockImplementation(async (url, data) => {
    if (url.endsWith('/directory')) {
      const payload = data as DirectoryInput
      directory.groups = payload.groups.map((group) => ({
        ...group,
        articles: group.article_ids.length ? [guide] : [],
      }))
      directory.revision += 1
      return response(directory)
    }
    const input = data as ArticleInput
    return response({
      ...guide,
      ...input,
      version: 3,
      status: input.publish ? 'published' : 'modified',
    })
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  const root = createRootRoute()
  const route = createRoute({
    getParentRoute: () => root,
    path: '/',
    component: SiteDocsAdmin,
  })
  const router = createRouter({
    routeTree: root.addChildren([route]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { user: userEvent.setup(), put }
}

async function workspace() {
  const { user, put } = await renderWorkspace()
  await user.click(await screen.findByRole('button', { name: /Quick start/ }))
  const title = await screen.findByRole('textbox', { name: 'Document title' })
  return { user, title, put }
}

it('opens a group name field directly from the empty workspace and uses the group after saving', async () => {
  const { user } = await renderWorkspace(true)
  await user.click(await screen.findByRole('button', { name: 'Add group' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Manage document directory',
  })
  await user.type(
    within(dialog).getByRole('textbox', { name: 'Group name' }),
    'Integration'
  )
  await user.click(
    within(dialog).getByRole('button', { name: 'Save directory' })
  )
  expect(
    await screen.findByRole('button', { name: 'New document in Integration' })
  ).toBeVisible()
})

it('keeps the desktop directory beside the editor and scrolls long documents inside the panes', async () => {
  const { title } = await workspace()
  const directory = screen.getByRole('navigation', {
    name: 'Document directory',
  })
  const workspaceGrid = directory.parentElement
  expect(workspaceGrid).toHaveClass('lg:grid')
  expect(workspaceGrid).toContainElement(title)
  expect(workspaceGrid).toContainElement(screen.getByLabelText('Live preview'))
  expect(directory).toHaveClass('overflow-y-auto', 'lg:row-start-3')
  expect(
    screen.getByRole('button', { name: 'Document directory' }).closest('header')
  ).toHaveClass('lg:row-start-1')
  expect(title.closest('.flex-wrap')).toHaveClass('lg:row-start-1')
  expect(screen.getByLabelText('Live preview').closest('.grid')).toHaveClass(
    'lg:row-start-3'
  )
  const markdown = screen.getByRole('textbox', { name: 'Markdown content' })
  expect(markdown).toHaveClass('h-full')
  expect(
    screen.getByLabelText('Live preview').querySelector('.overflow-y-auto')
  ).toHaveClass('h-full')
})

it('offers a focusable vertical divider between the editor and preview on a wide screen', async () => {
  const matchMedia = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => {
    const media = matchMedia(query)
    return query === '(min-width: 80rem)' ? { ...media, matches: true } : media
  })
  await workspace()
  const divider = screen.getByRole('separator', { name: 'Drag to resize' })
  expect(divider).toHaveAttribute('aria-orientation', 'vertical')
  expect(divider.tabIndex).toBe(0)
  expect(divider.previousElementSibling).toContainElement(
    screen.getByRole('textbox', { name: 'Markdown content' })
  )
  expect(divider.nextElementSibling).toContainElement(
    screen.getByLabelText('Live preview')
  )
})

it('keeps the preview switch accessible without a resize handle on a narrow screen', async () => {
  const { user } = await workspace()
  expect(screen.queryByRole('separator', { name: 'Drag to resize' })).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Preview' }))
  expect(screen.getByRole('button', { name: 'Preview' })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(screen.getByLabelText('Live preview')).toBeVisible()
})

it('places the title, address and primary actions in one bottom-aligned row that can wrap', async () => {
  const { title } = await workspace()
  const row = title.closest<HTMLElement>('.flex-wrap')
  expect(row).toHaveClass('flex', 'items-end')
  expect(row).toContainElement(
    screen.getByRole('textbox', { name: 'Document address' })
  )
  for (const name of ['Save draft', 'Publish document', 'Full page preview']) {
    expect(row).toContainElement(screen.getByRole('button', { name }))
  }
})

it('orders the published document actions from copying the link through toggling the outline', async () => {
  await workspace()
  const copy = screen.getByRole('button', { name: 'Copy document link' })
  const toolbar = copy.parentElement
  expect(toolbar).toBeInTheDocument()
  expect(within(toolbar ?? document.body).getAllByRole('button')).toEqual([
    copy,
    screen.getByRole('button', { name: 'Save draft' }),
    screen.getByRole('button', { name: 'Publish document' }),
    screen.getByRole('button', { name: 'Full page preview' }),
    screen.getByRole('button', { name: 'View published document' }),
    screen.getByRole('button', { name: 'Unpublish' }),
    screen.getByRole('button', { name: 'On this page' }),
  ])
})

it('toggles the live chapter outline from the preview toolbar without changing the draft or document directory', async () => {
  const { user, put } = await workspace()
  await user.click(screen.getByRole('button', { name: 'Preview' }))
  const toggle = screen.getByRole('button', { name: 'On this page' })
  const preview = within(screen.getByLabelText('Live preview'))
  expect(toggle).toHaveAttribute('aria-expanded', 'true')
  const panel = preview
    .getByRole('link', { name: 'Create a key' })
    .closest('aside')
  expect(panel).toHaveAttribute('id', toggle.getAttribute('aria-controls'))
  await user.click(toggle)
  expect(toggle).toHaveAttribute('aria-expanded', 'false')
  expect(preview.queryByRole('navigation', { name: 'On this page' })).toBeNull()
  expect(preview.getByRole('heading', { name: 'Create a key' })).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Document directory' })
  ).toHaveAttribute('aria-expanded', 'true')
  await user.keyboard('{Enter}')
  expect(toggle).toHaveAttribute('aria-expanded', 'true')
  expect(preview.getByRole('link', { name: 'Create a key' })).toBeVisible()
  expect(put).not.toHaveBeenCalled()
})

it('saves directory moves while keeping the current article edits local', async () => {
  const { user, title, put } = await workspace()
  await user.type(title, ' draft')
  await user.click(
    screen.getByRole('button', { name: 'Manage document directory' })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Manage document directory',
  })
  expect(
    within(dialog).getAllByRole('button', { name: 'Delete group' })[0]
  ).toBeDisabled()
  await user.selectOptions(
    within(dialog).getByRole('combobox', { name: 'Group for Quick start' }),
    'api'
  )
  await user.click(
    within(dialog).getByRole('button', { name: 'Save directory' })
  )
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(put.mock.calls).toEqual([
    [
      '/api/option/site-docs/directory',
      {
        revision: 3,
        groups: [
          { id: 'intro', title: 'Introduction', article_ids: [] },
          { id: 'api', title: 'API', article_ids: [1] },
        ],
      },
    ],
  ])
  expect(title).toHaveValue('Quick start draft')
  expect(screen.getByRole('button', { name: 'Save draft' })).toBeEnabled()
})

it('can continue editing or save as draft before switching documents', async () => {
  const { user, title, put } = await workspace()
  await user.type(title, ' draft')
  const add = screen.getByRole('button', { name: 'New document in API' })
  await user.click(add)
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Continue editing',
    })
  )
  expect(title).toHaveValue('Quick start draft')
  await user.click(add)
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Save and leave',
    })
  )
  await waitFor(() =>
    expect(screen.getByRole('textbox', { name: 'Document title' })).toHaveValue(
      ''
    )
  )
  expect(put).toHaveBeenCalledWith('/api/option/site-docs/articles/1', {
    slug: 'start',
    title: 'Quick start draft',
    body: '## Create a key\nExample',
    version: 2,
    publish: false,
  })
})

it('retains edited text after a publish conflict until the operator confirms a reload', async () => {
  const { user, title, put } = await workspace()
  put.mockRejectedValueOnce(
    Object.assign(new Error('Version conflict'), { status: 409 })
  )
  await user.type(title, ' v2')
  await user.click(screen.getByRole('button', { name: 'Publish document' }))
  await user.click(
    await screen.findByRole('button', { name: 'Reload latest version' })
  )
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Cancel',
    })
  )
  expect(title).toHaveValue('Quick start v2')
  expect(
    screen.getByRole('textbox', { name: 'Document address' })
  ).toHaveAttribute('readonly')
})

it('shows a duplicate address beside the field and accepts a corrected address for an empty draft', async () => {
  const { user } = await workspace()
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValueOnce({
      response: {
        status: 409,
        data: { message_key: 'This document address is already in use' },
      },
    })
    .mockResolvedValueOnce({
      data: {
        success: true,
        data: {
          id: 2,
          title: 'New guide',
          slug: 'new-guide',
          body: '',
          status: 'draft',
          slug_locked: false,
          version: 1,
        },
      },
    })
  await user.click(screen.getByRole('button', { name: 'New document in API' }))
  await user.type(
    screen.getByRole('textbox', { name: 'Document title' }),
    'New guide'
  )
  const slug = screen.getByRole('textbox', { name: 'Document address' })
  await user.type(slug, 'start')
  await user.click(screen.getByRole('button', { name: 'Save draft' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'This document address is already in use'
  )
  expect(slug).toHaveAttribute('aria-invalid', 'true')
  await user.clear(slug)
  await user.type(slug, 'new-guide')
  await user.click(screen.getByRole('button', { name: 'Save draft' }))
  await waitFor(() =>
    expect(post).toHaveBeenLastCalledWith('/api/option/site-docs/articles', {
      group_id: 'api',
      title: 'New guide',
      slug: 'new-guide',
      body: '',
      publish: false,
    })
  )
})

it('previews an unsaved article in its group without publishing it', async () => {
  const { user, put } = await workspace()
  await user.click(screen.getByRole('button', { name: 'New document in API' }))
  await user.type(
    screen.getByRole('textbox', { name: 'Document title' }),
    'Error handling'
  )
  await user.click(screen.getByRole('button', { name: 'Full page preview' }))
  const preview = await screen.findByRole('dialog', {
    name: 'Full page preview',
  })
  expect(
    await within(preview).findByRole('heading', { name: 'Error handling' })
  ).toBeVisible()
  expect(within(preview).getByText('API')).toBeInTheDocument()
  expect(put).not.toHaveBeenCalled()
})
