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
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { DocReader } from '../doc-reader'

const article = {
  id: 1,
  slug: 'start',
  title: 'Start',
  body: '## 创建**密钥**\n\n### 创建密钥\n\n```bash\n# Not a heading\n```',
}
const groups = [
  {
    id: 'intro',
    title: 'Intro',
    articles: [article, { id: 2, slug: 'examples', title: 'Examples' }],
  },
]

afterEach(() => {
  window.history.replaceState(null, '', '/')
})

it('indexes the rendered headings once, keeps duplicate Chinese titles addressable and omits fenced comments', () => {
  window.history.replaceState(
    null,
    '',
    `/docs/start#${encodeURIComponent('创建密钥-2')}`
  )
  const scroll = vi.spyOn(HTMLElement.prototype, 'scrollIntoView')
  render(<DocReader groups={[]} article={article} />)
  const links = within(
    screen.getByRole('navigation', { name: 'On this page' })
  ).getAllByRole('link')
  expect(
    links.map((link) => decodeURIComponent(link.getAttribute('href') ?? ''))
  ).toEqual(['/docs/start#创建密钥', '/docs/start#创建密钥-2'])
  expect(scroll.mock.contexts.at(-1)).toBe(
    screen.getByRole('heading', { name: '创建密钥', level: 3 })
  )
  expect(links[1]).toHaveAttribute('aria-current', 'location')
  act(() => {
    window.history.replaceState(
      null,
      '',
      `/docs/start#${encodeURIComponent('创建密钥')}`
    )
    window.dispatchEvent(new PopStateEvent('popstate'))
  })
  expect(scroll.mock.contexts.at(-1)).toBe(
    screen.getByRole('heading', { name: '创建密钥', level: 2 })
  )
})

it('updates the outline as the author edits and removes it when there are no sections', () => {
  const view = render(
    <DocReader groups={groups} article={article} compact preview />
  )
  expect(
    screen.queryByRole('navigation', { name: 'Document directory' })
  ).toBeNull()
  view.rerender(
    <DocReader
      groups={groups}
      article={{ ...article, body: '## Replacement' }}
      compact
      preview
    />
  )
  expect(screen.getByRole('link', { name: 'Replacement' })).toBeInTheDocument()
  expect(screen.queryByRole('link', { name: '创建密钥' })).toBeNull()
  view.rerender(
    <DocReader
      groups={groups}
      article={{ ...article, body: 'Plain text' }}
      compact
      preview
    />
  )
  expect(screen.queryByRole('navigation', { name: 'On this page' })).toBeNull()
})

it('resolves preview resources against the public article and keeps origin-specific link behavior', () => {
  window.history.replaceState(null, '', '/system-settings/site/docs')
  const onSelect = vi.fn()
  render(
    <DocReader
      preview
      compact
      groups={groups}
      onSelect={onSelect}
      article={{
        ...article,
        body: '![Figure](./figure.png)\n\n[Next](examples#part) · [External](https://example.org) · [Unsafe](javascript:alert)',
      }}
    />
  )
  expect(screen.getByRole('img', { name: 'Figure' })).toHaveAttribute(
    'src',
    `${location.origin}/docs/figure.png`
  )
  const next = screen.getByRole('link', { name: 'Next' })
  expect(next).toHaveAttribute('href', `${location.origin}/docs/examples#part`)
  expect(next).not.toHaveAttribute('target', '_blank')
  expect(screen.getByRole('link', { name: 'External' })).toHaveAttribute(
    'rel',
    'noopener noreferrer'
  )
  expect(screen.queryByRole('link', { name: 'Unsafe' })).toBeNull()
  fireEvent.click(next)
  expect(onSelect).toHaveBeenCalledWith('examples', 'part')
  expect(location.pathname).toBe('/system-settings/site/docs')
})

it('closes the mobile outline and scrolls only its preview when a chapter is selected', async () => {
  const user = userEvent.setup()
  const pageScroll = vi.spyOn(HTMLElement.prototype, 'scrollIntoView')
  const view = render(<DocReader groups={groups} article={article} preview />)
  const viewport = view.container.firstElementChild as HTMLElement
  const heading = screen.getByRole('heading', { name: '创建密钥', level: 3 })
  vi.spyOn(heading, 'getBoundingClientRect').mockReturnValue(
    new DOMRect(0, 240, 80, 20)
  )
  await user.click(screen.getByRole('button', { name: 'On this page' }))
  const drawer = screen.getByRole('dialog', { name: 'On this page' })
  await user.click(within(drawer).getAllByRole('link', { name: '创建密钥' })[1])
  expect(screen.queryByRole('dialog', { name: 'On this page' })).toBeNull()
  expect(viewport.scrollTop).toBe(224)
  expect(pageScroll).not.toHaveBeenCalled()
  expect(location.hash).toBe('')
})

it('copies only the code from its own fenced block', async () => {
  const user = userEvent.setup()
  render(
    <DocReader
      preview
      compact
      groups={groups}
      article={{ ...article, body: '```sh\nfirst\n```\n\n```sh\nsecond\n```' }}
    />
  )
  await user.click(screen.getAllByRole('button', { name: 'Copy code' })[1])
  expect((await navigator.clipboard.readText()).trimEnd()).toBe('second')
})

it('allows keyboard collapse and expansion of the active article group', async () => {
  const user = userEvent.setup()
  render(<DocReader groups={groups} article={article} preview />)
  const current = screen.getByRole('link', { name: 'Start' })
  expect(current).toHaveAttribute('aria-current', 'page')
  const toggle = screen.getByRole('button', { name: 'Intro' })
  toggle.focus()
  await user.keyboard('{Enter}')
  expect(toggle).toHaveAttribute('aria-expanded', 'false')
  expect(screen.queryByRole('link', { name: 'Start' })).toBeNull()
  await user.keyboard('{Enter}')
  expect(screen.getByRole('link', { name: 'Start' })).toBeInTheDocument()
})
