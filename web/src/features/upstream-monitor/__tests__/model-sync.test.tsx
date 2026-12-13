import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next, { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { BindingsPanel } from '../components/bindings-panel'
import { ModelSyncHistory } from '../components/model-sync-history'
import { SitesPanel } from '../components/sites-panel'
import type {
  MonitorBinding,
  MonitorModelSyncEvent,
  MonitorModelSyncPolicy,
  MonitorModelSyncPreview,
  MonitorState,
} from '../types'

function renderHistory(
  state: MonitorState,
  items: MonitorModelSyncEvent[],
  translations = i18next
) {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { page: 1, page_size: 20, total: items.length, items },
    },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={translations}>
        <ModelSyncHistory state={state} onJob={vi.fn()} onSnapshot={vi.fn()} />
      </I18nextProvider>
    </QueryClientProvider>
  )
}

const policy: MonitorModelSyncPolicy = {
  id: 'original-policy',
  token_id: '42',
  enabled: false,
  auto_rebind: false,
}

const relation: MonitorBinding = {
  id: 'cost-a',
  channel_id: 1,
  account_id: 'account',
  upstream_group: 'group-a',
  local_model: 'local',
  upstream_model: '',
}
const selected = { ...relation, model_sync: policy }
const alternative = { ...relation, id: 'cost-b', upstream_group: 'group-b' }

function monitorState(bindings: MonitorBinding[] = [selected]): MonitorState {
  return {
    config: {
      version: 7,
      sites: [],
      accounts: [
        {
          id: 'account',
          site_id: 'site',
          name: 'Shop account',
          username: '',
          external_id: '2',
          has_password: false,
          device_id: 'browser',
          flow_id: 'newapi',
          interval_minutes: 0,
          enabled: true,
          purchase_factor: 1,
          fee_rate: 0,
          fee_bearer: 'other',
        },
      ],
      flows: [
        {
          id: 'newapi',
          site_id: 'site',
          name: 'NewAPI flow',
          revision: 1,
          steps: [],
          capture_seconds: 5,
          extraction: {
            version: 1,
            adapter: 'newapi',
            requests: [
              {
                id: 'request',
                method: 'GET',
                url: 'https://upstream.example/api/token/',
                page_urls: ['https://upstream.example/home'],
              },
            ],
            mappings: [],
          },
        },
      ],
      bindings,
      scenario: {
        currency: 'USD',
        usd_exchange: 1,
        input_tokens: 1,
        output_tokens: 1,
        cache_read: 0,
        cache_write: 0,
        requests: 1,
        revenue_factor: 1,
        fee_rate: 0,
        fee_bearer: 'other',
        user_group: '',
      },
    },
    channels: [
      {
        id: 1,
        name: 'Dedicated',
        group: 'default',
        models: 'local,second',
        status: 3,
        model_sync_paused: true,
        model_sync_single_key: true,
      },
      {
        id: 2,
        name: 'Multi key',
        group: 'default',
        models: '',
        status: 3,
        model_sync_single_key: false,
      },
      {
        id: 3,
        name: 'Spare channel',
        group: 'default',
        models: '',
        model_sync_single_key: true,
      },
    ],
    snapshots: [
      {
        id: 'snapshot',
        job_id: 'job',
        account_id: 'account',
        created_at: 1,
        complete: true,
        confirmed: true,
        data: {
          account_id: '2',
          balances: [],
          topups: [],
          warnings: [],
          models: [],
          groups: [{ name: 'group-a', display_name: 'Main group', ratio: 1 }],
        },
      },
    ],
    devices: [
      {
        id: 'browser',
        name: 'Browser One',
        created_at: 0,
        last_seen_at: 0,
        revoked_at: 0,
        expires_at: 9999999999,
      },
    ],
    has_active_jobs: false,
    groups: {},
    profit_rows: [],
    model_sync_confirmations: { [policy.id]: true },
    key_ready: true,
  }
}

function renderPanel(state: MonitorState) {
  const onSave = vi.fn().mockResolvedValue(undefined)
  const client = new QueryClient({
    defaultOptions: {
      queries: { gcTime: Infinity },
      mutations: { gcTime: Infinity },
    },
  })
  const panel = (next: MonitorState) => (
    <QueryClientProvider client={client}>
      <BindingsPanel state={next} onSave={onSave} />
    </QueryClientProvider>
  )
  const rendered = render(panel(state))
  return {
    onSave,
    update: (next: MonitorState) => rendered.rerender(panel(next)),
  }
}

const availableModel = 'vendor/Model:2026-12'
const unavailableModel = 'vendor/Retired:2025-09'
const previewRequest = {
  version: 7,
  policy_id: policy.id,
  enabled: false,
  auto_rebind: false,
}
const catalogueRequest = { ...previewRequest, allowed_models: [] }
const previewURL = '/api/upstream_monitor/model_sync/preview'

function modelSyncPreview(data: Partial<MonitorModelSyncPreview> = {}) {
  return {
    data: {
      success: true,
      data: {
        group: 'group-a',
        catalogue: [availableModel, 'other/Model:2026-12'],
        available: [availableModel],
        action: 'detected',
        reason: 'Model synchronization is in detection mode',
        added: [],
        removed: [],
        ...data,
      },
    },
  }
}

async function openModelSync(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: 'Model sync policy' }))
  return within(screen.getByRole('dialog', { name: 'Model sync policy' }))
}

afterEach(() => vi.restoreAllMocks())

describe('channel model sync', () => {
  test('cost bindings show the shared upstream token ID for each mapping', () => {
    const state = monitorState([
      selected,
      { ...relation, id: 'sibling', local_model: 'second' },
      { ...alternative, channel_id: 2 },
    ])
    render(<BindingsPanel state={state} onSave={vi.fn()} />)
    expect(
      screen.getByRole('columnheader', { name: 'Upstream token ID' })
    ).toBeVisible()
    expect(screen.getAllByRole('cell', { name: '42' })).toHaveLength(2)
    const unconfigured = screen.getByRole('row', { name: /group-b/ })
    expect(within(unconfigured).getByRole('cell', { name: '—' })).toBeVisible()
  })

  test('shows actual channel status and a valid model sync policy in cost bindings', () => {
    renderPanel(
      monitorState([
        { ...relation, id: 'sibling', local_model: 'second' },
        selected,
        { ...relation, id: 'multi', channel_id: 2 },
        { ...relation, id: 'missing', channel_id: 404 },
      ])
    )
    const table = within(screen.getByRole('table'))
    const row = within(
      table.getByRole('row', { name: /Dedicated.*Main group.*local →/ })
    )
    expect(row.getByRole('cell', { name: '42' })).toBeVisible()
    expect(row.getByText('Paused by model sync')).toBeVisible()
    expect(row.getByText('Detection mode')).toBeVisible()
    expect(
      row.queryByRole('button', { name: 'Recheck now' })
    ).not.toBeInTheDocument()
    const multi = within(table.getByRole('row', { name: /Multi key/ }))
    expect(multi.getByText('Auto Disabled')).toBeVisible()
    expect(
      multi.queryByRole('button', { name: 'Model sync policy' })
    ).not.toBeInTheDocument()
    expect(table.getByRole('row', { name: /404 Unknown/ })).toBeVisible()
  })

  test('shows both conflicting rows and restores sync after an explicit deletion', async () => {
    const user = userEvent.setup()
    const state = monitorState([selected, alternative])
    const { onSave, update } = renderPanel(state)
    expect(screen.getByRole('alert')).toHaveTextContent(
      'A channel can only be bound to one upstream account and group'
    )
    const original = within(screen.getByRole('row', { name: /Main group/ }))
    const conflict = within(screen.getByRole('row', { name: /group-b/ }))
    expect(original.getByText('Binding conflict')).toBeVisible()
    expect(conflict.getByText('Binding conflict')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Model sync policy' })
    ).not.toBeInTheDocument()
    expect(onSave).not.toHaveBeenCalled()
    await user.click(conflict.getByRole('button', { name: 'Delete' }))
    const confirmation = within(screen.getByRole('alertdialog'))
    expect(onSave).not.toHaveBeenCalled()
    await user.click(confirmation.getByRole('button', { name: 'Continue' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({ bindings: [selected] })
      )
    )
    update({
      ...state,
      config: { ...state.config, version: 8, bindings: [selected] },
    })
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Model sync policy' })
    ).toBeEnabled()
  })

  test('reassigns a conflicting row to a saved scope without a current snapshot or policy change', async () => {
    const user = userEvent.setup()
    const second = { ...alternative, local_model: 'second' }
    const { onSave } = renderPanel({
      ...monitorState([selected, second]),
      snapshots: [],
    })
    const row = within(screen.getByRole('row', { name: /group-b/ }))
    await user.click(row.getByRole('button', { name: 'Edit' }))
    const dialog = within(screen.getByRole('dialog'))
    expect(
      dialog.queryByRole('textbox', { name: 'Upstream token ID' })
    ).not.toBeInTheDocument()
    const group = dialog.getByRole('combobox', { name: 'Upstream group' })
    expect(group).toHaveValue('group-b')
    await user.click(group)
    await user.click(screen.getByRole('option', { name: 'group-a' }))
    expect(
      dialog.queryByRole('textbox', { name: 'Upstream token ID' })
    ).not.toBeInTheDocument()
    expect(onSave).not.toHaveBeenCalled()
    await user.click(dialog.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [selected, { ...second, upstream_group: 'group-a' }],
        })
      )
    )
  })

  test('reassigning a conflicting row onto an identical mapping does not silently delete it', async () => {
    const user = userEvent.setup()
    const { onSave } = renderPanel(monitorState([selected, alternative]))
    const row = within(screen.getByRole('row', { name: /group-b/ }))
    await user.click(row.getByRole('button', { name: 'Edit' }))
    const dialog = within(screen.getByRole('dialog'))
    await user.click(dialog.getByRole('combobox', { name: 'Upstream group' }))
    await user.click(screen.getByRole('option', { name: /Main group/ }))
    await user.click(dialog.getByRole('button', { name: 'Save' }))
    expect(await dialog.findByText(/This mapping already exists/)).toBeVisible()
    expect(onSave).not.toHaveBeenCalled()
  })

  test('clearing a token removes sync without deleting the cost rows', async () => {
    const user = userEvent.setup()
    const sibling = { ...relation, id: 'sibling', local_model: 'second' }
    const { onSave } = renderPanel(monitorState([selected, sibling]))
    const row = within(screen.getByRole('row', { name: /local →/ }))
    await user.click(row.getByRole('button', { name: 'Edit' }))
    const dialog = within(screen.getByRole('dialog'))
    await user.clear(dialog.getByRole('textbox', { name: 'Upstream token ID' }))
    expect(dialog.queryByRole('checkbox')).not.toBeInTheDocument()
    await user.click(dialog.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({ bindings: [sibling, relation] })
      )
    )
  })

  test('editing a token requires fresh confirmation and keeps the write settings', async () => {
    const user = userEvent.setup()
    const active = {
      ...policy,
      enabled: true,
      auto_rebind: true,
      allowed_models: ['vendor/Model:2026-12'],
    }
    const { onSave } = renderPanel(
      monitorState([{ ...relation, model_sync: active }])
    )
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    const dialog = within(screen.getByRole('dialog'))
    expect(
      dialog.getByRole('checkbox', { name: 'Token binding confirmed' })
    ).toBeChecked()
    await user.type(
      dialog.getByRole('textbox', { name: 'Upstream token ID' }),
      '9'
    )
    const confirmation = dialog.getByRole('checkbox', {
      name: 'Reconfirm connection',
    })
    expect(confirmation).not.toBeChecked()
    await user.click(confirmation)
    await user.click(dialog.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [
            {
              ...relation,
              model_sync: {
                ...active,
                id: expect.not.stringMatching(/^original-policy$/),
                token_id: '429',
              },
            },
          ],
        })
      )
    )
  })

  test('reopening a confirmed binding shows saved confirmation without renewing the policy', async () => {
    const user = userEvent.setup()
    const { onSave } = renderPanel(monitorState())
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    const dialog = within(screen.getByRole('dialog'))
    expect(
      dialog.getByRole('checkbox', { name: 'Token binding confirmed' })
    ).toBeChecked()
    await user.click(dialog.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({ bindings: [selected] })
      )
    )
  })

  test('the model sync feature description appears beside the token ID only while editing', async () => {
    const user = userEvent.setup()
    renderPanel(monitorState())
    const description = /detect upstream group and model changes/
    expect(screen.queryByRole('note')).not.toBeInTheDocument()
    expect(screen.queryByText(description)).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Edit' }))
    expect(
      screen.getByRole('textbox', { name: 'Upstream token ID' })
    ).toHaveAccessibleDescription(description)
  })

  test('hovering over unavailable detection explains that the default flow is missing', async () => {
    const user = userEvent.setup()
    const state = monitorState()
    state.config.accounts = state.config.accounts.map((account) => ({
      ...account,
      flow_id: '',
    }))
    renderPanel(state)
    const message = /Set a saved default collection flow/
    expect(screen.queryByText(message)).not.toBeInTheDocument()
    await user.hover(screen.getByText('Detection unavailable'))
    expect(await screen.findByRole('tooltip')).toHaveTextContent(message)
  })

  test('focusing the detection status explains that a revoked browser leaves only manual detection', async () => {
    const user = userEvent.setup()
    const state = monitorState()
    state.config.accounts = state.config.accounts.map((account) => ({
      ...account,
      interval_minutes: 10,
    }))
    const { update } = renderPanel(state)
    const badge = screen.getByText('Ready to detect')
    expect(
      screen.queryByText(/Manual and scheduled runs/)
    ).not.toBeInTheDocument()
    screen.getByRole('button', { name: 'Add binding' }).focus()
    await user.tab()
    expect(badge).toHaveFocus()
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      /Manual and scheduled runs/
    )

    update({
      ...state,
      devices: state.devices.map((device) => ({ ...device, revoked_at: 1 })),
    })
    expect(screen.getByRole('tooltip')).toHaveTextContent(
      /Use the default flow for manual detection/
    )
  })

  test('automatic rebinding is explained in the channel changes badge tooltip', async () => {
    const user = userEvent.setup()
    renderPanel(
      monitorState([
        {
          ...selected,
          model_sync: { ...policy, enabled: true, auto_rebind: true },
        },
      ])
    )
    const explanation = /Automatic upstream group rebinding is enabled/
    expect(screen.queryByText(explanation)).not.toBeInTheDocument()
    await user.hover(screen.getByText('Apply channel changes'))
    expect(await screen.findByRole('tooltip')).toHaveTextContent(explanation)
  })

  test('a recorded check replaces the empty result status for the current association', async () => {
    const user = userEvent.setup()
    const state = monitorState()
    const { update } = renderPanel(state)
    const empty = screen.getByText('No check result yet')
    await user.hover(empty)
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      /records a model sync check for this binding/
    )

    const event: MonitorModelSyncEvent = {
      id: 1,
      policy_id: policy.id,
      channel_id: relation.channel_id,
      account_id: relation.account_id,
      token_id: policy.token_id,
      snapshot_id: 'snapshot',
      job_id: 'job',
      previous_group: relation.upstream_group,
      observed_group: relation.upstream_group,
      status_before: 1,
      status_after: 1,
      action: 'unchanged',
      reason: 'Channel models are current',
      added: [],
      removed: [],
      created_at: 1700000000,
    }
    update({
      ...state,
      model_sync_latest: [{ ...event, policy_id: 'old-policy' }],
    })
    expect(empty).toBeVisible()
    update({ ...state, model_sync_latest: [event] })
    expect(empty).not.toBeInTheDocument()
    expect(
      screen.queryByText(/Unchanged|Channel models are current/)
    ).not.toBeInTheDocument()
    expect(screen.getByText(/^Check time: /)).toBeVisible()

    update({
      ...state,
      model_sync_latest: [
        { ...event, reason: 'Backup collection is detection-only' },
      ],
    })
    expect(screen.getByText(/^Check time: /)).toBeVisible()
    expect(
      screen.queryByText(/Unchanged|Backup collection is detection-only/)
    ).not.toBeInTheDocument()
  })

  test('reconfirming an unchanged token renews its policy ID', async () => {
    const user = userEvent.setup()
    const { onSave } = renderPanel(monitorState())
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    const dialog = within(screen.getByRole('dialog'))
    await user.click(
      dialog.getByRole('button', { name: 'Reconfirm connection' })
    )
    await user.click(
      dialog.getByRole('checkbox', { name: 'Reconfirm connection' })
    )
    await user.click(dialog.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [
            {
              ...relation,
              model_sync: {
                ...policy,
                id: expect.not.stringMatching(/^original-policy$/),
              },
            },
          ],
        })
      )
    )
  })

  test('a pasted API key is rejected before the configuration is sent', async () => {
    const user = userEvent.setup()
    const { onSave } = renderPanel(monitorState())
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    const dialog = within(screen.getByRole('dialog'))
    const token = dialog.getByRole('textbox', { name: 'Upstream token ID' })
    await user.clear(token)
    await user.type(token, 'sk-example-secret')
    await user.click(
      dialog.getByRole('checkbox', { name: 'Reconfirm connection' })
    )
    await user.click(dialog.getByRole('button', { name: 'Save' }))
    expect(
      await dialog.findByText('Enter a valid upstream token ID.')
    ).toBeVisible()
    expect(onSave).not.toHaveBeenCalled()
  })

  test('switch explanations are collapsed by default and can be opened with the keyboard', async () => {
    const user = userEvent.setup()
    const { onSave } = renderPanel(monitorState())
    await user.click(screen.getByRole('button', { name: 'Model sync policy' }))
    const dialog = within(
      screen.getByRole('dialog', { name: 'Model sync policy' })
    )
    const help = dialog.getByRole('button', { name: 'Switch explanations' })
    expect(help).toHaveAttribute('aria-expanded', 'false')
    expect(dialog.queryByRole('definition')).not.toBeInTheDocument()

    await user.tab()
    expect(help).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(help).toHaveAttribute('aria-expanded', 'true')
    const explanations = dialog.getAllByRole('definition')
    expect(explanations[0]).toHaveTextContent(/pause.*resume.*record/i)
    expect(explanations[1]).toHaveTextContent(
      /cost binding.*requires automatic channel updates/i
    )

    await user.keyboard(' ')
    expect(help).toHaveAttribute('aria-expanded', 'false')
    expect(dialog.queryByRole('definition')).not.toBeInTheDocument()
    expect(onSave).not.toHaveBeenCalled()
  })

  test('a rejected config save keeps the policy editor and draft open', async () => {
    const user = userEvent.setup()
    const { onSave } = renderPanel(monitorState())
    onSave.mockRejectedValueOnce(
      new Error('Monitor configuration changed; reload before saving')
    )
    await user.click(screen.getByRole('button', { name: 'Model sync policy' }))
    const dialog = within(screen.getByRole('dialog'))
    const enabled = dialog.getByRole('switch', {
      name: 'Automatically update channel models and status',
    })
    await user.click(enabled)
    await user.click(dialog.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1))
    expect(
      await dialog.findByRole('switch', {
        name: 'Automatically update channel models and status',
        checked: true,
      })
    ).toBeVisible()
    expect(dialog.getByRole('button', { name: 'Save' })).toBeEnabled()
  })

  test('write opt-in and group rebind are independent and preserve the confirmed policy ID', async () => {
    const user = userEvent.setup()
    const { onSave } = renderPanel(monitorState())
    await user.click(screen.getByRole('button', { name: 'Model sync policy' }))
    const dialog = within(screen.getByRole('dialog'))
    await user.click(
      dialog.getByRole('switch', {
        name: 'Automatically update channel models and status',
      })
    )
    const rebind = dialog.getByRole('switch', {
      name: 'Automatically rebind the upstream group',
    })
    expect(rebind).not.toBeChecked()
    await user.click(rebind)
    await user.click(dialog.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [
            {
              ...relation,
              model_sync: { ...policy, enabled: true, auto_rebind: true },
            },
          ],
        })
      )
    )
  })

  test('entering allowlist mode requires an explicit preview of exact IDs before saving', async () => {
    const user = userEvent.setup()
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValueOnce(
        modelSyncPreview({
          catalogue: ['other/Model:2026-12'],
          available: [availableModel, 'codex-auto-review'],
        })
      )
      .mockResolvedValueOnce(
        modelSyncPreview({ added: ['public-alias'], removed: ['local'] })
      )
    const { onSave } = renderPanel(monitorState())
    const dialog = await openModelSync(user)
    const scope = dialog.getByRole('combobox', { name: 'Model scope' })
    const save = dialog.getByRole('button', { name: 'Save' })
    expect(scope).toHaveTextContent('All verified upstream models')
    expect(save).toBeEnabled()
    expect(post).not.toHaveBeenCalled()

    scope.focus()
    await user.keyboard('{Enter}')
    await user.click(
      screen.getByRole('option', { name: 'Only allowlisted models' })
    )
    await waitFor(() =>
      expect(
        dialog.getByRole('button', { name: 'Select all captured models' })
      ).toBeEnabled()
    )
    expect(save).toBeDisabled()
    const models = dialog.getByRole('combobox', { name: 'Allowed models' })
    await user.type(models, 'vendor/')
    expect(models).toHaveAttribute('aria-expanded', 'true')
    expect(
      screen.queryByRole('option', { name: 'other/Model:2026-12' })
    ).not.toBeInTheDocument()
    const apiModel = screen.getByRole('option', { name: availableModel })
    expect(apiModel).toHaveAccessibleDescription('Available to this channel')
    await user.click(apiModel)
    expect(dialog.getByText(availableModel)).toBeVisible()

    await user.click(dialog.getByRole('button', { name: 'Preview changes' }))
    expect(await dialog.findByText('public-alias')).toBeVisible()
    expect(dialog.getByText('local')).toBeVisible()
    expect(post.mock.calls.map(([url, body]) => [url, body])).toEqual([
      [previewURL, catalogueRequest],
      [previewURL, { ...previewRequest, allowed_models: [availableModel] }],
    ])
    expect(onSave).not.toHaveBeenCalled()
    await user.click(save)
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [
            {
              ...relation,
              model_sync: { ...policy, allowed_models: [availableModel] },
            },
          ],
        })
      )
    )
  })

  test('retrying catalogue loading shows the candidate group and channel availability', async () => {
    const user = userEvent.setup()
    const active = {
      ...policy,
      enabled: true,
      auto_rebind: true,
      allowed_models: [availableModel],
    }
    const post = vi
      .spyOn(api, 'post')
      .mockRejectedValueOnce(new Error('Catalogue request failed'))
      .mockResolvedValueOnce(modelSyncPreview({ group: 'candidate-group' }))
    renderPanel(monitorState([{ ...relation, model_sync: active }]))
    const dialog = await openModelSync(user)
    const picker = dialog.getByRole('combobox', { name: 'Allowed models' })
    expect(await dialog.findByRole('alert')).toHaveTextContent(
      'Catalogue request failed'
    )
    expect(dialog.getByText(availableModel)).toBeVisible()
    await user.click(dialog.getByRole('button', { name: 'Retry' }))
    expect(await dialog.findByText('candidate-group')).toBeVisible()
    expect(post.mock.lastCall?.[1]).toEqual({
      ...catalogueRequest,
      enabled: true,
      auto_rebind: true,
    })
    await user.click(picker)
    expect(
      screen.getByRole('option', { name: availableModel })
    ).toHaveAccessibleDescription('Available to this channel')
    expect(
      screen.getByRole('option', { name: 'other/Model:2026-12' })
    ).toHaveAccessibleDescription('Temporarily unavailable')
  })

  test('bulk selection keeps uncaptured choices and invalidates an in-flight preview', async () => {
    const user = userEvent.setup()
    let resolvePreview!: (value: ReturnType<typeof modelSyncPreview>) => void
    const pendingPreview = new Promise<ReturnType<typeof modelSyncPreview>>(
      (resolve) => {
        resolvePreview = resolve
      }
    )
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValueOnce(modelSyncPreview())
      .mockReturnValueOnce(pendingPreview)
      .mockResolvedValueOnce(modelSyncPreview({ added: ['current-result'] }))
    const { onSave } = renderPanel(
      monitorState([
        {
          ...relation,
          model_sync: { ...policy, allowed_models: [unavailableModel] },
        },
      ])
    )
    const dialog = await openModelSync(user)
    const selectAll = dialog.getByRole('button', {
      name: 'Select all captured models',
    })
    await waitFor(() => expect(selectAll).toBeEnabled())
    await user.click(dialog.getByRole('combobox', { name: 'Allowed models' }))
    const missing = screen.getByRole('option', {
      name: unavailableModel,
      selected: true,
    })
    expect(missing).toHaveAccessibleDescription('Temporarily unavailable')
    await user.keyboard('{Escape}')
    await user.click(selectAll)
    const save = dialog.getByRole('button', { name: 'Save' })
    const preview = dialog.getByRole('button', { name: 'Preview changes' })
    await user.click(preview)
    await waitFor(() => expect(preview).toBeDisabled())
    expect(post.mock.lastCall?.[1]).toEqual({
      ...previewRequest,
      allowed_models: [unavailableModel, availableModel, 'other/Model:2026-12'],
    })

    await user.click(dialog.getByRole('button', { name: 'Clear selection' }))
    await act(async () =>
      resolvePreview(modelSyncPreview({ added: ['stale-result'] }))
    )
    expect(dialog.queryByText('stale-result')).not.toBeInTheDocument()
    expect(save).toBeDisabled()
    await user.click(preview)
    expect(await dialog.findByText('current-result')).toBeVisible()
    expect(post.mock.lastCall?.[1]).toEqual({
      ...previewRequest,
      allowed_models: [],
    })
    expect(onSave).not.toHaveBeenCalled()
  })

  test('clearing the allowlist can preview a pause and saves an explicit empty array', async () => {
    const user = userEvent.setup()
    const active = {
      ...policy,
      enabled: true,
      allowed_models: [availableModel],
    }
    vi.spyOn(api, 'post')
      .mockResolvedValueOnce(modelSyncPreview())
      .mockResolvedValueOnce(
        modelSyncPreview({
          catalogue: [],
          available: [],
          action: 'paused',
          reason: 'No allowed channel models are available',
        })
      )
    const { onSave } = renderPanel(
      monitorState([{ ...relation, model_sync: active }])
    )
    const dialog = await openModelSync(user)
    await user.click(dialog.getByRole('button', { name: 'Clear selection' }))
    expect(
      dialog.getByText(/An empty allowlist can pause the channel/)
    ).toBeVisible()
    await user.click(dialog.getByRole('button', { name: 'Preview changes' }))
    expect(await dialog.findByText('Paused')).toBeVisible()
    expect(dialog.getByText('No models to remove')).toBeVisible()
    expect(
      dialog.queryByText('Model changes could not be verified.')
    ).not.toBeInTheDocument()
    await user.click(dialog.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [
            { ...relation, model_sync: { ...active, allowed_models: [] } },
          ],
        })
      )
    )
  })

  test('leaving allowlist mode can retry a failed preview and acknowledge unverified changes', async () => {
    const user = userEvent.setup()
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValueOnce(
        modelSyncPreview({ catalogue: [], available: null })
      )
      .mockResolvedValueOnce({
        data: {
          success: false,
          message: 'The model synchronization policy was not found',
        },
      })
      .mockResolvedValueOnce(
        modelSyncPreview({
          catalogue: [],
          available: null,
          action: 'attention',
          reason: 'Model synchronization requires a verified collection',
        })
      )
    const { onSave } = renderPanel(
      monitorState([
        {
          ...relation,
          model_sync: { ...policy, allowed_models: [unavailableModel] },
        },
      ])
    )
    const dialog = await openModelSync(user)
    expect(
      await dialog.findByText('No group models were captured.')
    ).toBeVisible()
    expect(dialog.getByText(unavailableModel)).toBeVisible()
    expect(
      dialog.queryByTitle('Temporarily unavailable')
    ).not.toBeInTheDocument()
    await user.click(dialog.getByRole('combobox', { name: 'Model scope' }))
    await user.click(
      screen.getByRole('option', { name: 'All verified upstream models' })
    )
    const save = dialog.getByRole('button', { name: 'Save' })
    await user.click(dialog.getByRole('button', { name: 'Preview changes' }))
    expect(await dialog.findByRole('alert')).toHaveTextContent(
      'The model synchronization policy was not found'
    )
    expect(save).toBeDisabled()
    await user.click(dialog.getByRole('button', { name: 'Retry preview' }))
    expect(
      await dialog.findByText('Model changes could not be verified.')
    ).toBeVisible()
    expect(dialog.queryByText('Would remove')).not.toBeInTheDocument()
    expect(save).toBeDisabled()
    const acknowledge = dialog.getByRole('checkbox', {
      name: 'Save this scope with model changes still unverified.',
    })
    acknowledge.focus()
    await user.keyboard(' ')
    expect(acknowledge).toBeChecked()
    expect(post.mock.lastCall?.[1]).toEqual(previewRequest)
    await user.click(save)
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({ bindings: [selected] })
      )
    )
  })

  test('a refreshed server version blocks editing over a verified group rebind', async () => {
    const user = userEvent.setup()
    const state = monitorState()
    const { onSave, update } = renderPanel(state)
    await user.click(screen.getByRole('button', { name: 'Model sync policy' }))
    const dialog = within(screen.getByRole('dialog'))
    const rebound = { ...selected, upstream_group: 'new-group' }
    update({
      ...state,
      config: { ...state.config, version: 8, bindings: [rebound] },
    })
    expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(dialog.getByRole('status')).toHaveTextContent(
      'The monitor configuration changed.'
    )
    expect(onSave).not.toHaveBeenCalled()
    await user.click(dialog.getByRole('button', { name: 'Cancel' }))
    expect(screen.getByRole('cell', { name: 'new-group' })).toBeVisible()
  })

  test('history shows captured-source differences alongside routing changes', async () => {
    const user = userEvent.setup()
    const state = monitorState()
    const event: MonitorModelSyncEvent = {
      id: 2,
      policy_id: policy.id,
      channel_id: 1,
      account_id: 'account',
      token_id: '42',
      snapshot_id: 'snapshot',
      job_id: 'job',
      previous_group: 'old-group',
      observed_group: 'group-a',
      status_before: 3,
      status_after: 1,
      action: 'resumed',
      reason: 'The upstream model list has recovered',
      added: ['chat-new'],
      removed: ['chat-old'],
      inventory_difference: { captured_only: ['square-only-model'] },
      created_at: 1700000001,
    }
    renderHistory(state, [
      {
        ...event,
        id: 3,
        created_at: 1700000002,
        action: 'unchanged',
        reason: 'Backup collection is detection-only',
        observed_group: event.previous_group,
        status_after: event.status_before,
        added: [],
        removed: [],
        inventory_difference: undefined,
      },
      event,
      { ...event, id: 1, created_at: 1700000000, action: 'detected' },
      {
        ...event,
        id: 4,
        created_at: 1699999999,
        action: 'attention',
        reason: 'The channel model list disagrees with the captured group',
        previous_group: event.observed_group,
        status_before: event.status_after,
        added: [],
        removed: [],
        inventory_difference: { api_only: ['api-only-model'] },
      },
    ])
    const history = await screen.findByRole('table')
    expect(
      screen.queryByRole('button', { name: 'Edit' })
    ).not.toBeInTheDocument()
    const [, unchanged, newest, previous, blocked] =
      within(history).getAllByRole('row')
    expect(within(unchanged).getByText('Unchanged')).toBeVisible()
    expect(
      within(unchanged).getAllByRole('cell', { name: 'No changes' })
    ).toHaveLength(3)
    expect(
      within(unchanged).queryByText('Backup collection is detection-only')
    ).not.toBeInTheDocument()
    expect(within(newest).getByText('Resumed')).toBeVisible()
    expect(within(newest).getByText('After: group-a')).toBeVisible()
    expect(within(previous).getByText('Would add')).toBeVisible()
    expect(within(previous).getByText('Would remove')).toBeVisible()
    const differences = within(newest).getByRole('button', {
      name: 'Model list differences',
    })
    expect(differences).toHaveAttribute('aria-expanded', 'false')
    differences.focus()
    await user.keyboard('{Enter}')
    expect(differences).toHaveAttribute('aria-expanded', 'true')
    expect(within(newest).getByText('Only in the captured group')).toBeVisible()
    expect(within(newest).getByText('square-only-model')).toBeVisible()
    expect(within(blocked).getByText('Needs attention')).toBeVisible()
    await user.click(
      within(blocked).getByRole('button', { name: 'Model list differences' })
    )
    expect(within(blocked).getByText('Only in the channel API')).toBeVisible()
    expect(within(blocked).getByText('api-only-model')).toBeVisible()
    expect(
      within(unchanged).queryByRole('button', {
        name: 'Model list differences',
      })
    ).not.toBeInTheDocument()
    for (const text of [
      'Auto Disabled',
      'Enabled',
      'chat-new',
      'chat-old',
      'old-group',
      'group-a',
      event.reason,
    ]) {
      expect(within(newest).getByText(text, { exact: false })).toBeVisible()
    }
  })

  test('history keeps the full account and policy IDs on separate unwrapped lines', async () => {
    const state = monitorState()
    const accountID = '95c94ea2-ae50-4336-9419-cf833f60f7a7'
    const policyID = '02b68183-81d9-4bf9-8c81-a4dad4b5208a'
    state.config.accounts = state.config.accounts.map((account) => ({
      ...account,
      id: accountID,
    }))
    renderHistory(state, [
      {
        id: 1,
        policy_id: policyID,
        channel_id: relation.channel_id,
        account_id: accountID,
        token_id: policy.token_id,
        snapshot_id: 'snapshot',
        job_id: 'job',
        previous_group: relation.upstream_group,
        observed_group: relation.upstream_group,
        status_before: 1,
        status_after: 1,
        action: 'unchanged',
        reason: 'Channel models are current',
        added: [],
        removed: [],
        created_at: 1700000000,
      },
    ])
    const cell = await screen.findByRole('cell', {
      name: /Dedicated.*Shop account/,
    })
    expect(within(cell).getByText(`Shop account (${accountID})`)).toBeVisible()
    const policyLine = within(cell).getByText(`Policy ID: ${policyID}`)
    expect(policyLine).toBeVisible()
    expect(policyLine.parentElement).toHaveClass('whitespace-nowrap')
  })

  test.each([
    {
      action: 'attention',
      reason: 'A channel can only be bound to one upstream account and group',
      translated: '一个渠道只能绑定一个上游账号及其分组',
      statusAfter: 1,
    },
    {
      action: 'paused',
      reason: 'The bound upstream group is no longer available',
      translated: '绑定的上游分组已不可用',
      statusAfter: 3,
    },
  ] as const)('history translates the $action event reason', async (event) => {
    const translations = createInstance()
    await translations.init({
      lng: 'zhCN',
      keySeparator: false,
      nsSeparator: false,
      resources: { zhCN: zh },
    })
    renderHistory(
      monitorState([selected, alternative]),
      [
        {
          id: 1,
          policy_id: policy.id,
          channel_id: 1,
          account_id: 'account',
          token_id: '42',
          snapshot_id: 'snapshot',
          job_id: 'job',
          previous_group: 'group-a',
          observed_group: '',
          status_before: 1,
          status_after: event.statusAfter,
          action: event.action,
          reason: event.reason,
          added: [],
          removed: [],
          created_at: 1700000000,
        },
      ],
      translations
    )
    expect(await screen.findByText(event.translated)).toBeVisible()
  })

  test('deleting an account removes its policies from the same config update', async () => {
    const user = userEvent.setup()
    const state = monitorState()
    const onSave = vi.fn().mockResolvedValue(undefined)
    render(<SitesPanel state={state} onSave={onSave} onRun={vi.fn()} />)
    const accountRow = screen.getByRole('row', { name: /Shop account/ })
    await user.click(within(accountRow).getByRole('button', { name: 'Delete' }))
    const dialog = within(screen.getByRole('alertdialog'))
    expect(
      dialog.getByText(
        /also removes its channel bindings and model sync policies/
      )
    ).toBeVisible()
    await user.click(dialog.getByRole('button', { name: 'Continue' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({ accounts: [], bindings: [] })
      )
    )
  })
})
