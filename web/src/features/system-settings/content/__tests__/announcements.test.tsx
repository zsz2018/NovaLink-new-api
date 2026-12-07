import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test } from 'vitest'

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
  expect(
    within(row).queryByRole('button', { name: 'Edit' })
  ).not.toBeInTheDocument()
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
