import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { AnnouncementsSection } from '../announcements-section'

const animations = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'getAnimations'
)

beforeEach(() => {
  Object.defineProperty(HTMLElement.prototype, 'getAnimations', {
    configurable: true,
    value: () => [],
  })
})

afterEach(() => {
  vi.restoreAllMocks()
  if (animations) {
    Object.defineProperty(HTMLElement.prototype, 'getAnimations', animations)
  } else {
    Reflect.deleteProperty(HTMLElement.prototype, 'getAnimations')
  }
})

test('automatic announcements appear as one entry with their full details', async () => {
  const user = userEvent.setup()
  const queryClient = new QueryClient()
  const details = [
    'Model pricing and availability update',
    '',
    '- Group retail multiplier 1 → 1.25',
    '- Models disabled — old-model',
    '- Models enabled — new-model',
  ].join('\n')
  render(
    <QueryClientProvider client={queryClient}>
      <AnnouncementsSection
        enabled
        data='[]'
        automaticData={JSON.stringify([
          {
            id: 'monitor:batch',
            content: details,
            publishDate: '2026-12-07T00:00:00Z',
            type: 'warning',
          },
        ])}
      />
    </QueryClientProvider>
  )

  const row = screen.getByRole('row', {
    name: /Model pricing and availability update/,
  })
  expect(within(row).queryByRole('checkbox')).not.toBeInTheDocument()
  expect(within(row).getByText('Automatic (upstream monitor)')).toBeVisible()
  expect(within(row).getByRole('button', { name: 'Edit' })).toBeEnabled()
  await user.click(within(row).getByRole('button', { name: 'View' }))
  const announcement = within(
    screen.getByRole('dialog', { name: 'Announcement Details' })
  )
  expect(
    announcement.getByText('Group retail multiplier 1 → 1.25')
  ).toBeVisible()
  expect(announcement.getByText('Models disabled — old-model')).toBeVisible()
  expect(announcement.getByText('Models enabled — new-model')).toBeVisible()
})

function renderAutomaticAnnouncement(originalContent?: string) {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AnnouncementsSection
        enabled
        data='[{"id":1,"content":"Maintenance","publishDate":"2026-12-06T00:00:00Z","type":"default"}]'
        automaticData={JSON.stringify([
          {
            id: 'monitor:batch',
            content: originalContent ? 'Corrected notice' : 'Recorded change',
            originalContent,
            publishDate: '2026-12-07T00:00:00Z',
            type: 'warning',
          },
        ])}
      />
    </QueryClientProvider>
  )
}

test('saving an automatic announcement sends only the revised public text', async () => {
  const user = userEvent.setup()
  const save = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  renderAutomaticAnnouncement()
  const row = screen.getByRole('row', { name: /Recorded change/ })
  expect(
    within(await screen.findByRole('row', { name: /Maintenance/ })).getByText(
      'Manual'
    )
  ).toBeVisible()
  await user.click(within(row).getByRole('button', { name: 'Edit' }))
  const editor = within(
    screen.getByRole('dialog', { name: 'Edit Announcement' })
  )
  const content = editor.getByRole('textbox', { name: 'Content' })
  expect(content).toHaveValue('Recorded change')
  expect(editor.getByRole('button', { name: 'Save changes' })).toBeDisabled()
  await user.clear(content)
  await user.type(content, 'Clarified notice')
  await user.click(editor.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(save).toHaveBeenCalledWith(
    '/api/option/monitor-announcements/monitor%3Abatch',
    { content: 'Clarified notice' }
  )
})

test('an edited announcement keeps its source and restores the original only on save', async () => {
  const user = userEvent.setup()
  const save = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const original = `Recorded change\n\n${'model-name '.repeat(4600).trimEnd()}`
  renderAutomaticAnnouncement(original)
  const row = within(screen.getByRole('row', { name: /Corrected notice/ }))
  expect(row.getByText('Automatic (upstream monitor)')).toBeVisible()
  expect(row.getByText('Manually edited')).toBeVisible()
  await user.click(row.getByRole('button', { name: 'View' }))
  expect(
    within(
      screen.getByRole('dialog', { name: 'Announcement Details' })
    ).getByText('Recorded change')
  ).toBeVisible()
  await user.keyboard('{Escape}')
  await user.click(row.getByRole('button', { name: 'Edit' }))
  const editor = within(
    screen.getByRole('dialog', { name: 'Edit Announcement' })
  )
  await user.click(
    editor.getByRole('button', { name: 'Restore original text' })
  )
  expect(editor.getByRole('textbox')).toHaveValue(original)
  expect(save).not.toHaveBeenCalled()
  await user.click(editor.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(save).toHaveBeenCalledWith(
    '/api/option/monitor-announcements/monitor%3Abatch',
    { restore: true }
  )
})

test('a failed save keeps the edit available for retry', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'put').mockResolvedValue({
    data: { success: false, message: 'Failed to save announcements' },
  })
  renderAutomaticAnnouncement()
  await user.click(
    within(screen.getByRole('row', { name: /Recorded change/ })).getByRole(
      'button',
      { name: 'Edit' }
    )
  )
  const editor = within(
    screen.getByRole('dialog', { name: 'Edit Announcement' })
  )
  const content = editor.getByRole('textbox', { name: 'Content' })
  await user.type(content, ' with clarification')
  await user.click(editor.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(editor.getByRole('button', { name: 'Save changes' })).toBeEnabled()
  )
  expect(content).toHaveValue('Recorded change with clarification')
})
