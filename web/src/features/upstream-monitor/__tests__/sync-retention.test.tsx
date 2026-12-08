import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { monitorHistoryQueryKey } from '../api'
import { ModelSyncRetention } from '../components/model-sync-retention'

const initial = { automatic: false, mode: 'age', value: 30 }
const retentionPath = '/api/upstream_monitor/model_sync/retention'
const cleanupPath = '/api/upstream_monitor/model_sync/history/cleanup'
const modelHistoryKey = [
  ...monitorHistoryQueryKey,
  'model_sync/history',
  { pageIndex: 0, pageSize: 20 },
]
const taskHistoryKey = [
  ...monitorHistoryQueryKey,
  'jobs',
  { pageIndex: 0, pageSize: 20 },
]

const client = new QueryClient({
  defaultOptions: { queries: { retry: false } },
})
afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
})

function renderRetention() {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: initial },
  })
  render(
    <QueryClientProvider client={client}>
      <ModelSyncRetention />
    </QueryClientProvider>
  )
}

test('manual cleanup uses the chosen count and only starts after confirmation', async () => {
  const user = userEvent.setup()
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: { deleted: 16 } } })
  const put = vi.spyOn(api, 'put')
  client.setQueryData(modelHistoryKey, [])
  client.setQueryData(taskHistoryKey, [])
  renderRetention()
  await user.click(screen.getByRole('button', { name: 'History cleanup' }))
  const mode = await screen.findByRole('combobox', { name: 'Retention rule' })
  await user.click(mode)
  await user.click(
    await screen.findByRole('option', { name: 'By record count' })
  )
  const input = screen.getByRole('spinbutton', { name: 'Records to keep' })
  await user.clear(input)
  await user.type(input, '5')
  await user.click(screen.getByRole('button', { name: 'Clean up now' }))
  let confirmation = within(await screen.findByRole('alertdialog'))
  expect(
    confirmation.getByText('Keep the newest 5 model sync records.')
  ).toBeVisible()
  expect(post).not.toHaveBeenCalled()
  await user.click(confirmation.getByRole('button', { name: 'Cancel' }))
  expect(post).not.toHaveBeenCalled()

  await user.click(screen.getByRole('button', { name: 'Clean up now' }))
  confirmation = within(await screen.findByRole('alertdialog'))
  await user.click(confirmation.getByRole('button', { name: 'Delete' }))
  await waitFor(() =>
    expect(client.getQueryState(modelHistoryKey)?.isInvalidated).toBe(true)
  )
  expect(post).toHaveBeenCalledExactlyOnceWith(cleanupPath, {
    mode: 'count',
    value: 5,
  })
  expect(put).not.toHaveBeenCalled()
  expect(client.getQueryState(taskHistoryKey)?.isInvalidated).toBe(false)
})

test('saving automatic cleanup requires confirmation and saves the day rule', async () => {
  const user = userEvent.setup()
  const settings = { automatic: true, mode: 'age', value: 180 }
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true, data: settings } })
  renderRetention()
  await user.click(screen.getByRole('button', { name: 'History cleanup' }))
  const automatic = await screen.findByRole('switch', {
    name: 'Automatic history cleanup',
  })
  expect(automatic).not.toBeChecked()
  await user.click(automatic)
  const days = screen.getByRole('spinbutton', { name: 'Retention days' })
  await user.clear(days)
  await user.type(days, '180')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  const confirmation = within(
    await screen.findByRole('alertdialog', {
      name: 'Save the automatic history cleanup rule?',
    })
  )
  expect(
    confirmation.getByText('Delete model sync records older than 180 days.')
  ).toBeVisible()
  expect(put).not.toHaveBeenCalled()
  await user.click(confirmation.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  )
  expect(put).toHaveBeenCalledExactlyOnceWith(retentionPath, settings)
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
})

test('an invalid day range cannot open the deletion confirmation', async () => {
  const user = userEvent.setup()
  renderRetention()
  await user.click(screen.getByRole('button', { name: 'History cleanup' }))
  const days = await screen.findByRole('spinbutton', { name: 'Retention days' })
  await user.clear(days)
  await user.type(days, '3651')
  await user.click(screen.getByRole('button', { name: 'Clean up now' }))
  expect(
    await screen.findByText('Value is outside the allowed range')
  ).toBeVisible()
  expect(days).toHaveAttribute('aria-invalid', 'true')
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
})
