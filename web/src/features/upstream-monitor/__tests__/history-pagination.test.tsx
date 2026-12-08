import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { UpstreamMonitor } from '..'
import type {
  MonitorJob,
  MonitorModelSyncEvent,
  MonitorSnapshot,
  MonitorState,
} from '../types'

const state: MonitorState = {
  config: {
    version: 1,
    sites: [],
    accounts: [],
    flows: [],
    bindings: [],
    scenario: {
      currency: 'USD',
      usd_exchange: 1,
      input_tokens: 1000,
      output_tokens: 100,
      cache_read: 0,
      cache_write: 0,
      requests: 1,
      revenue_factor: 1,
      fee_rate: 0,
      fee_bearer: 'self',
      user_group: '',
    },
  },
  devices: [],
  has_active_jobs: false,
  snapshots: [],
  channels: [],
  groups: {},
  profit_rows: [],
  key_ready: true,
}
const oldJob: MonitorJob = {
  id: 'old-job',
  account_id: 'old-account',
  device_id: 'browser',
  flow_id: 'flow',
  mode: 'collect',
  status: 'completed',
  step: 1,
  message: 'Older task',
  created_at: 1,
  updated_at: 1,
  complete: true,
}
const oldSnapshot: MonitorSnapshot = {
  id: 'old-snapshot',
  job_id: oldJob.id,
  account_id: oldJob.account_id,
  confirmed: true,
  complete: true,
  created_at: 1,
  data: {
    account_id: 'older-captured-account',
    balances: [],
    groups: [],
    models: [],
    topups: [],
    warnings: [],
  },
}
const oldEvent: MonitorModelSyncEvent = {
  id: 1,
  policy_id: 'old-policy',
  channel_id: 1,
  account_id: oldJob.account_id,
  token_id: 'old-token',
  snapshot_id: oldSnapshot.id,
  job_id: oldJob.id,
  previous_group: 'group',
  observed_group: 'group',
  status_before: 1,
  status_after: 1,
  action: 'unchanged',
  reason: '',
  added: [],
  removed: [],
  created_at: 1,
}

const client = new QueryClient({
  defaultOptions: { queries: { retry: false } },
})
afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
})

function response<T>(data: T) {
  return { data: { success: true, data } }
}

function paged<T>(params: { p: number; page_size: number }, item: T) {
  return response({
    page: params.p,
    page_size: params.page_size,
    total: params.page_size + 1,
    items: [item],
  })
}

test('tasks and snapshots request independent history pages', async () => {
  const user = userEvent.setup()
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url.endsWith('/state')) return response(state)
    const params = config?.params as { p: number; page_size: number }
    if (url.endsWith('/jobs')) {
      return paged(
        params,
        params.p === 2
          ? oldJob
          : { ...oldJob, account_id: 'recent-task-account' }
      )
    }
    if (url.endsWith('/snapshots')) {
      return paged(
        params,
        params.p === 2
          ? oldSnapshot
          : { ...oldSnapshot, account_id: 'recent-snapshot-account' }
      )
    }
    throw new Error(`Unexpected request: ${url}`)
  })
  render(
    <QueryClientProvider client={client}>
      <UpstreamMonitor />
    </QueryClientProvider>
  )

  await user.click(
    await screen.findByRole('tab', { name: 'Tasks and records' })
  )
  const jobs = within(
    screen.getByRole('region', { name: 'Browser collection tasks' })
  )
  const snapshots = within(
    screen.getByRole('region', { name: 'Structured collection snapshots' })
  )
  expect(await jobs.findByText('recent-task-account')).toBeVisible()
  expect(await snapshots.findByText('recent-snapshot-account')).toBeVisible()
  const next = jobs.getByRole('button', { name: 'Go to next page' })
  next.focus()
  await user.keyboard('{Enter}')
  expect(await jobs.findByText('old-account')).toBeVisible()
  expect(jobs.getByRole('button', { name: 'Go to next page' })).toBeDisabled()
  expect(snapshots.getByText('recent-snapshot-account')).toBeVisible()
  await user.click(snapshots.getByRole('button', { name: 'Go to next page' }))
  expect(await snapshots.findByText('old-account')).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/upstream_monitor/jobs',
    expect.objectContaining({ params: { p: 2, page_size: 20 } })
  )
  expect(get).toHaveBeenCalledWith(
    '/api/upstream_monitor/snapshots',
    expect.objectContaining({ params: { p: 2, page_size: 20 } })
  )
})

test('a historical synchronization can open its snapshot and source task by ID', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url.endsWith('/state')) return response(state)
    if (url.endsWith('/model_sync/history')) {
      const params = config?.params as { p: number; page_size: number }
      return paged(
        params,
        params.p === 2
          ? oldEvent
          : { ...oldEvent, id: 2, policy_id: 'recent-policy' }
      )
    }
    if (url.endsWith(`/snapshots/${oldSnapshot.id}`)) {
      return response(oldSnapshot)
    }
    if (url.endsWith(`/jobs/${oldJob.id}`)) {
      return response({ job: oldJob, recorded_steps: [] })
    }
    throw new Error(`Unexpected request: ${url}`)
  })
  render(
    <QueryClientProvider client={client}>
      <UpstreamMonitor />
    </QueryClientProvider>
  )

  await user.click(
    await screen.findByRole('tab', { name: 'Channel model sync' })
  )
  await user.click(
    await screen.findByRole('button', { name: 'Go to next page' })
  )
  const older = await screen.findByRole('row', { name: /old-policy/ })
  await user.click(
    within(older).getByRole('button', { name: 'View collection result' })
  )
  expect(
    await screen.findByRole('textbox', { name: 'Structured upstream data' })
  ).toHaveValue(JSON.stringify(oldSnapshot.data, null, 2))
  await user.keyboard('{Escape}')
  await user.click(within(older).getByRole('button', { name: 'Source task' }))
  const job = await screen.findByRole('dialog', {
    name: 'Browser task details',
  })
  expect(await within(job).findByText(/Older task/)).toBeVisible()
})
