import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { describe, expect, test, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import fr from '@/i18n/locales/fr.json'
import zh from '@/i18n/locales/zh.json'

import { BindingDialog } from '../components/binding-dialog'
import { BindingsPanel } from '../components/bindings-panel'
import type {
  MonitorAccount,
  MonitorBinding,
  MonitorSnapshot,
  MonitorState,
} from '../types'

const sync = {
  id: 'verified-sync',
  token_id: '42',
  enabled: true,
  auto_rebind: true,
}
const representative: MonitorBinding = {
  id: 'representative',
  channel_id: 1,
  account_id: 'bee',
  upstream_group: 'shop-a',
  local_model: 'local-gpt',
  upstream_model: '',
  model_sync: sync,
}
const sibling: MonitorBinding = {
  id: 'sibling',
  channel_id: 1,
  account_id: 'bee',
  upstream_group: 'shop-a',
  local_model: 'local-other',
  upstream_model: '',
}

const account: MonitorAccount = {
  id: 'bee',
  site_id: 'site',
  name: 'BeeAPI',
  username: '',
  external_id: '42',
  has_password: false,
  device_id: '',
  flow_id: '',
  interval_minutes: 0,
  enabled: true,
  purchase_factor: 1,
  fee_rate: 0,
  fee_bearer: 'other',
}

function snapshot(
  accountID: string,
  id: string,
  time: number,
  quotes: [string, string][],
  complete = true
): MonitorSnapshot {
  return {
    id,
    job_id: id,
    account_id: accountID,
    created_at: time,
    complete,
    confirmed: complete,
    data: {
      account_id: '42',
      balances: [],
      topups: [],
      warnings: [],
      groups: quotes.map(([name]) => ({
        name,
        display_name: 'Shared display name',
        ratio: 1,
      })),
      models: quotes.map(([group, name]) => ({
        name,
        group,
        currency: 'USD',
        billing_unit: 'token',
        token_unit: 1_000_000,
        input: 1,
        output: 2,
        cache_read: null,
        cache_write: null,
        request_price: null,
        includes_group: false,
        notes: '',
      })),
    },
  }
}

function state(): MonitorState {
  return {
    config: {
      version: 1,
      sites: [],
      accounts: [account, { ...account, id: 'other', name: 'Other upstream' }],
      flows: [],
      bindings: [],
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
        name: 'OpenAI',
        group: 'default',
        models: ' local-gpt, local-other, local-gpt ',
        model_sync_single_key: true,
      },
      { id: 2, name: 'Other channel', group: 'default', models: 'elsewhere' },
    ],
    snapshots: [
      snapshot('bee', 'older', 1, [['old-code', 'old-model']]),
      snapshot('bee', 'partial', 3, [['partial-code', 'partial-model']], false),
      snapshot('other', 'other-snapshot', 4, [['other-code', 'other-model']]),
      snapshot('bee', 'newest', 2, [
        ['shop-a', 'gpt-upstream'],
        ['shop-b', 'other-quote'],
      ]),
    ],
    devices: [],
    has_active_jobs: false,
    groups: {},
    profit_rows: [],
    key_ready: true,
  }
}

function filterState(): MonitorState {
  const input = state()
  input.channels = [
    { id: 1, name: 'OpenAI 主渠道', group: 'default', models: '', status: 1 },
    { id: 2, name: 'Manual channel', group: 'default', models: '', status: 2 },
    {
      id: 3,
      name: 'Auto channel',
      group: 'default',
      models: 'a,batch-model',
      status: 3,
    },
    {
      id: 4,
      name: 'Paused channel',
      group: 'default',
      models: '',
      status: 3,
      model_sync_paused: true,
    },
  ]
  input.config.bindings = [
    representative,
    sibling,
    {
      ...representative,
      id: 'manual',
      channel_id: 2,
      upstream_group: 'shop-b',
      model_sync: undefined,
    },
    {
      ...representative,
      id: 'auto',
      channel_id: 3,
      account_id: 'other',
      local_model: '',
      model_sync: undefined,
    },
    {
      ...representative,
      id: 'paused',
      channel_id: 4,
      account_id: 'other',
      upstream_model: 'paused-upstream',
      model_sync: undefined,
    },
    {
      ...representative,
      id: 'missing',
      channel_id: 99,
      account_id: 'retired-account',
      upstream_group: 'retired-group',
      model_sync: undefined,
    },
  ]
  return input
}

describe('cost binding filters', () => {
  test.each([
    ['  OPENAI 主渠道  ', 2],
    ['local-other', 1],
    ['PAUSED-UPSTREAM', 1],
    ['batch-model', 1],
    ['42', 2],
    ['99', 1],
  ])(
    'searching for %s displays %i matching mappings',
    async (keyword, count) => {
      const user = userEvent.setup()
      render(<BindingsPanel state={filterState()} onSave={vi.fn()} />)
      await user.type(
        screen.getByRole('textbox', {
          name: 'Search channel, model, or token ID...',
        }),
        keyword
      )
      expect(
        within(screen.getByRole('table')).getAllByRole('row')
      ).toHaveLength(count + 1)
    }
  )

  test('account and group filters combine with search and reset restores every mapping', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn()
    render(<BindingsPanel state={filterState()} onSave={onSave} />)
    const table = within(screen.getByRole('table'))
    const search = screen.getByRole('textbox', {
      name: 'Search channel, model, or token ID...',
    })
    expect(
      screen.queryByRole('button', { name: 'Reset' })
    ).not.toBeInTheDocument()
    await user.click(
      screen.getByRole('combobox', { name: 'Upstream accounts' })
    )
    await user.click(screen.getByRole('option', { name: 'BeeAPI' }))
    expect(table.getAllByRole('row')).toHaveLength(4)
    await user.click(screen.getByRole('combobox', { name: 'Upstream groups' }))
    expect(
      screen.queryByRole('option', { name: 'retired-group' })
    ).not.toBeInTheDocument()
    await user.click(
      screen.getByRole('option', { name: 'shop-a (Shared display name)' })
    )
    expect(table.getAllByRole('row')).toHaveLength(3)
    await user.type(search, 'local-other')
    expect(table.getAllByRole('row')).toHaveLength(2)
    expect(
      table.getByRole('cell', { name: 'local-other → Channel mapping' })
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Reset' }))
    expect(search).toHaveValue('')
    expect(search).toHaveFocus()
    expect(table.getAllByRole('row')).toHaveLength(7)
    expect(
      screen.getByRole('combobox', { name: 'Upstream accounts' })
    ).toHaveTextContent('All upstream accounts')
    expect(
      screen.getByRole('combobox', { name: 'Upstream groups' })
    ).toHaveTextContent('All upstream groups')
    expect(
      screen.getByRole('combobox', { name: 'Channel status' })
    ).toHaveTextContent('All statuses')
    expect(onSave).not.toHaveBeenCalled()
  })

  test('changing accounts clears the previous group and shows that account’s groups', async () => {
    const user = userEvent.setup()
    render(<BindingsPanel state={filterState()} onSave={vi.fn()} />)
    await user.click(screen.getByRole('combobox', { name: 'Upstream groups' }))
    await user.click(
      screen.getByRole('option', { name: 'shop-b (Shared display name)' })
    )
    await user.click(
      screen.getByRole('combobox', { name: 'Upstream accounts' })
    )
    await user.click(screen.getByRole('option', { name: 'Other upstream' }))
    expect(
      screen.getByRole('combobox', { name: 'Upstream groups' })
    ).toHaveTextContent('All upstream groups')
    expect(within(screen.getByRole('table')).getAllByRole('row')).toHaveLength(
      3
    )
  })

  test.each([
    ['Enabled', 2],
    ['Manual Disabled', 1],
    ['Auto Disabled', 1],
    ['Paused by model sync', 1],
    ['Unknown', 1],
  ])(
    'selecting %s only displays channels with that visible status',
    async (label, count) => {
      const user = userEvent.setup()
      render(<BindingsPanel state={filterState()} onSave={vi.fn()} />)
      await user.click(screen.getByRole('combobox', { name: 'Channel status' }))
      await user.click(screen.getByRole('option', { name: label }))
      const table = within(screen.getByRole('table'))
      expect(table.getAllByRole('row')).toHaveLength(count + 1)
      expect(table.getAllByText(label, { exact: true })).toHaveLength(count)
    }
  )

  test('unknown accounts and groups remain selectable and unmatched searches show a recoverable empty state', async () => {
    const user = userEvent.setup()
    render(<BindingsPanel state={filterState()} onSave={vi.fn()} />)
    await user.click(
      screen.getByRole('combobox', { name: 'Upstream accounts' })
    )
    await user.click(screen.getByRole('option', { name: 'retired-account' }))
    await user.click(screen.getByRole('combobox', { name: 'Upstream groups' }))
    await user.click(screen.getByRole('option', { name: 'retired-group' }))
    const table = within(screen.getByRole('table'))
    expect(table.getByRole('cell', { name: '99 Unknown' })).toBeVisible()
    await user.type(
      screen.getByRole('textbox', {
        name: 'Search channel, model, or token ID...',
      }),
      'missing-model'
    )
    expect(table.getByText('No matching results')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Add binding' })).toBeEnabled()
    await user.click(screen.getByRole('button', { name: 'Reset' }))
    expect(table.getAllByRole('row')).toHaveLength(7)
  })

  test('an empty configuration shows binding setup guidance and labelled responsive filter controls', () => {
    render(<BindingsPanel state={state()} onSave={vi.fn()} />)
    expect(
      screen.getByText(
        'Bind a channel to an upstream account and group to compare its cost.'
      )
    ).toBeVisible()
    expect(screen.getByRole('group', { name: 'Filters' })).toHaveClass(
      'min-w-0',
      'basis-full',
      'sm:grid-cols-2',
      'lg:grid-cols-4'
    )
    expect(screen.getAllByRole('combobox')).toHaveLength(3)
  })
})

describe('cost binding selectors', () => {
  test('saved groups append distinct display names while preserving codes and missing-name fallbacks', () => {
    const input = state()
    const newest = input.snapshots.find((item) => item.id === 'newest')
    if (!newest) throw new Error('Missing confirmed snapshot')
    newest.data.groups.push({
      name: 'same-code',
      display_name: 'same-code',
      ratio: 1,
    })
    input.config.bindings = ['shop-a', 'same-code', 'retired-code'].map(
      (group) => ({
        id: group,
        channel_id: 1,
        account_id: 'bee',
        upstream_group: group,
        local_model: '',
        upstream_model: '',
      })
    )
    render(<BindingsPanel state={input} onSave={vi.fn()} />)
    expect(
      screen.getByRole('cell', { name: 'shop-a (Shared display name)' })
    ).toBeVisible()
    expect(screen.getByRole('cell', { name: 'same-code' })).toBeVisible()
    expect(screen.getByRole('cell', { name: 'retired-code' })).toBeVisible()
  })
  test('searches confirmed groups by code and saves models from the selected channel and group', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn().mockResolvedValue(undefined)
    render(<BindingsPanel state={state()} onSave={onSave} />)
    await user.click(screen.getByRole('button', { name: 'Add binding' }))
    const group = screen.getByRole('combobox', { name: 'Upstream group' })
    await user.click(group)
    expect(screen.getAllByRole('option')).toHaveLength(2)
    await user.type(group, 'shop-a')
    await user.click(
      screen.getByRole('option', {
        name: 'shop-a (Shared display name) · Upstream ratio 1',
      })
    )
    await user.click(screen.getByRole('combobox', { name: 'Local model' }))
    expect(screen.getAllByRole('option')).toHaveLength(3)
    await user.click(screen.getByRole('option', { name: 'local-gpt' }))
    await user.keyboard('{Escape}')
    await user.click(screen.getByRole('combobox', { name: 'Upstream model' }))
    expect(
      screen.queryByRole('option', { name: 'other-quote' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('option', { name: 'gpt-upstream' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [
            expect.objectContaining({
              channel_id: 1,
              account_id: 'bee',
              upstream_group: 'shop-a',
              local_model: 'local-gpt',
              upstream_model: 'gpt-upstream',
            }),
          ],
        })
      )
    )
  })

  test('group options and selected labels show full captured ratios, preserve zero and keep missing ratios unknown', async () => {
    const user = userEvent.setup()
    const input = state()
    const latest = input.snapshots.find((item) => item.id === 'newest')
    if (!latest) throw new Error('Missing confirmed snapshot')
    latest.data.groups = [
      {
        name: 'shop-a',
        display_name: 'Shared display name',
        ratio: 0.085123456789,
      },
      { name: 'shop-b', display_name: 'Shared display name', ratio: 0 },
      { name: 'unknown', ratio: null },
    ]
    render(<BindingsPanel state={input} onSave={vi.fn()} />)
    await user.click(screen.getByRole('button', { name: 'Add binding' }))
    const group = screen.getByRole('combobox', { name: 'Upstream group' })
    await user.click(group)
    const precise =
      'shop-a (Shared display name) · Upstream ratio 0.085123456789'
    expect(screen.getByRole('option', { name: precise })).toBeVisible()
    expect(
      screen.getByRole('option', {
        name: 'shop-b (Shared display name) · Upstream ratio 0',
      })
    ).toBeVisible()
    expect(
      screen.getByRole('option', { name: 'unknown · Upstream ratio Unknown' })
    ).toBeVisible()
    await user.click(screen.getByRole('option', { name: precise }))
    expect(group).toHaveValue(precise)
  })

  test('selected group ratio labels follow interface language changes without replacing the saved group code', async () => {
    const user = userEvent.setup()
    const input = state()
    const latest = input.snapshots.find((item) => item.id === 'newest')
    if (!latest) throw new Error('Missing confirmed snapshot')
    latest.data.groups[0].ratio = 0.085123456789
    input.config.bindings = [
      {
        id: 'binding',
        channel_id: 1,
        account_id: 'bee',
        upstream_group: 'shop-a',
        local_model: '',
        upstream_model: '',
      },
    ]
    const translations = createInstance()
    await translations.init({
      lng: 'en',
      fallbackLng: 'en',
      keySeparator: false,
      nsSeparator: false,
      resources: { en, fr, zhCN: zh },
    })
    const onSave = vi.fn().mockResolvedValue(undefined)
    render(
      <I18nextProvider i18n={translations}>
        <BindingsPanel state={input} onSave={onSave} />
      </I18nextProvider>
    )
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    const group = screen.getByRole('combobox', { name: 'Upstream group' })
    expect(group).toHaveValue(
      'shop-a (Shared display name) · Upstream ratio 0.085123456789'
    )
    await act(() => translations.changeLanguage('fr'))
    expect(group).toHaveValue(
      'shop-a (Shared display name) · Coefficient fournisseur 0,085123456789'
    )
    await act(() => translations.changeLanguage('zhCN'))
    expect(group).toHaveValue(
      'shop-a (Shared display name) · 上游倍率 0.085123456789'
    )
    await user.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [expect.objectContaining({ upstream_group: 'shop-a' })],
        })
      )
    )
  })

  test('channel search filters names, preserves selection on no match and saves the selected numeric ID', async () => {
    const user = userEvent.setup()
    const input = state()
    input.channels[1].name = '美团 LongChat'
    input.config.bindings = [
      {
        id: 'binding',
        channel_id: 1,
        account_id: 'bee',
        upstream_group: 'shop-a',
        local_model: 'local-gpt',
        upstream_model: 'gpt-upstream',
      },
    ]
    const onSave = vi.fn().mockResolvedValue(undefined)
    render(<BindingsPanel state={input} onSave={onSave} />)
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    const channel = screen.getByRole('combobox', { name: 'Channel' })
    expect(channel).toHaveValue('OpenAI')
    await user.click(channel)
    await user.type(channel, 'no-matching-channel')
    expect(screen.getByText('No results found')).toBeVisible()
    expect(screen.queryByRole('option')).not.toBeInTheDocument()
    await user.keyboard('{Escape}')
    expect(channel).toHaveValue('OpenAI')
    await user.click(channel)
    await user.type(channel, 'LONGchat')
    expect(screen.getAllByRole('option')).toHaveLength(1)
    expect(screen.getByRole('option', { name: '美团 LongChat' })).toBeVisible()
    await user.keyboard('{ArrowDown}{Enter}')
    expect(channel).toHaveValue('美团 LongChat')
    await user.click(screen.getByRole('combobox', { name: 'Local model' }))
    expect(
      screen.getByRole('option', { name: 'All channel models' })
    ).toHaveAttribute('aria-selected', 'true')
    expect(
      screen.queryByRole('option', { name: 'local-gpt' })
    ).not.toBeInTheDocument()
    await user.keyboard('{Escape}')
    expect(
      screen.getByRole('combobox', { name: 'Upstream model' })
    ).toHaveValue('Channel mapping')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [
            expect.objectContaining({
              channel_id: 2,
              upstream_group: 'shop-a',
              local_model: '',
              upstream_model: '',
            }),
          ],
        })
      )
    )
  })

  test('a channel moved out of the quick-binding group after refresh cannot be saved', async () => {
    const user = userEvent.setup()
    const input = state()
    const onSave = vi.fn()
    const onClose = vi.fn()
    const view = render(
      <BindingDialog
        localGroup='default'
        state={input}
        onSave={onSave}
        onClose={onClose}
      />
    )
    await user.click(screen.getByRole('combobox', { name: 'Upstream group' }))
    await user.click(
      screen.getByRole('option', {
        name: 'shop-a (Shared display name) · Upstream ratio 1',
      })
    )
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toBeEnabled()
    view.rerender(
      <BindingDialog
        localGroup='default'
        state={{
          ...input,
          channels: input.channels.map((channel) => ({
            ...channel,
            group: 'another-group',
          })),
        }}
        onSave={onSave}
        onClose={onClose}
      />
    )
    expect(save).toBeDisabled()
    await user.click(save)
    expect(onSave).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()
  })

  test('clears incompatible selections when switching account, channel or model scope', async () => {
    const user = userEvent.setup()
    const input = state()
    input.config.bindings = [
      {
        id: 'binding',
        channel_id: 1,
        account_id: 'bee',
        upstream_group: 'shop-a',
        local_model: 'local-gpt',
        upstream_model: 'gpt-upstream',
      },
    ]
    render(<BindingsPanel state={input} onSave={vi.fn()} />)
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    const local = screen.getByRole('combobox', { name: 'Local model' })
    const upstream = screen.getByRole('combobox', { name: 'Upstream model' })
    await user.click(local)
    await user.click(screen.getByRole('option', { name: 'All channel models' }))
    await user.keyboard('{Escape}')
    expect(upstream).toBeDisabled()
    expect(upstream).toHaveValue('Channel mapping')
    await user.click(screen.getByRole('combobox', { name: 'Channel' }))
    await user.click(screen.getByRole('option', { name: 'Other channel' }))
    await user.click(local)
    expect(
      screen.queryByRole('option', { name: 'local-gpt' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('option', { name: 'elsewhere' }))
    await user.keyboard('{Escape}')
    await user.click(screen.getByRole('combobox', { name: 'Upstream account' }))
    await user.click(screen.getByRole('option', { name: 'Other upstream' }))
    expect(upstream).toBeDisabled()
    const group = screen.getByRole('combobox', { name: 'Upstream group' })
    expect(group).toHaveValue('')
    await user.click(group)
    expect(screen.getAllByRole('option')).toHaveLength(1)
    await user.click(
      screen.getByRole('option', {
        name: 'other-code (Shared display name) · Upstream ratio 1',
      })
    )
    await user.click(upstream)
    expect(screen.getByRole('option', { name: 'other-model' })).toBeVisible()
  })

  test('saves multiple local models with the verified token attached to exactly one cost row', async () => {
    const user = userEvent.setup()
    const input = state()
    input.channels = input.channels.map((channel) => ({
      ...channel,
      models: `${channel.models}, untouched-model`,
    }))
    const onSave = vi.fn().mockResolvedValue(undefined)
    render(<BindingsPanel state={input} onSave={onSave} />)
    await user.click(screen.getByRole('button', { name: 'Add binding' }))
    await user.click(screen.getByRole('combobox', { name: 'Upstream group' }))
    await user.click(
      screen.getByRole('option', {
        name: 'shop-a (Shared display name) · Upstream ratio 1',
      })
    )
    await user.click(screen.getByRole('combobox', { name: 'Local model' }))
    await user.click(screen.getByRole('option', { name: 'local-gpt' }))
    await user.click(screen.getByRole('option', { name: 'local-other' }))
    expect(
      screen.getByRole('option', { name: 'All channel models' })
    ).toHaveAttribute('aria-selected', 'false')
    await user.keyboard('{Escape}')
    expect(
      screen.getByRole('combobox', { name: 'Upstream model' })
    ).toBeDisabled()
    await user.type(
      screen.getByRole('textbox', { name: 'Upstream token ID' }),
      '42'
    )
    await user.click(
      screen.getByRole('checkbox', { name: 'Confirm connection' })
    )
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1))
    const saved = onSave.mock.calls[0]?.[0] as MonitorState['config']
    expect(
      saved.bindings
        .filter((item) => item.model_sync)
        .map((item) => item.model_sync)
    ).toEqual([
      {
        id: expect.any(String),
        token_id: '42',
        enabled: false,
        auto_rebind: false,
      },
    ])
    expect(saved.bindings).toMatchObject([
      {
        channel_id: 1,
        account_id: 'bee',
        upstream_group: 'shop-a',
        local_model: 'local-gpt',
        upstream_model: '',
      },
      {
        channel_id: 1,
        account_id: 'bee',
        upstream_group: 'shop-a',
        local_model: 'local-other',
        upstream_model: '',
      },
    ])
    expect(new Set(saved.bindings.map((binding) => binding.id)).size).toBe(2)
  })

  test('extending a saved binding preserves its explicit upstream model and adds only missing bindings', async () => {
    const user = userEvent.setup()
    const input = state()
    input.channels = input.channels.map((channel) => ({
      ...channel,
      models: `${channel.models}, local-third`,
    }))
    const original = {
      id: 'original',
      channel_id: 1,
      account_id: 'bee',
      upstream_group: 'shop-a',
      local_model: 'local-gpt',
      upstream_model: 'gpt-upstream',
    }
    const existing = {
      ...original,
      id: 'existing',
      local_model: 'local-other',
      upstream_model: '',
    }
    input.config.bindings = [original, existing]
    const onSave = vi.fn().mockResolvedValue(undefined)
    render(<BindingsPanel state={input} onSave={onSave} />)
    const edit = screen.getAllByRole('button', { name: 'Edit' }).at(0)
    expect(edit).toBeDefined()
    if (!edit) throw new Error('Missing edit action')
    await user.click(edit)
    await user.click(screen.getByRole('combobox', { name: 'Local model' }))
    await user.click(screen.getByRole('option', { name: 'local-other' }))
    await user.click(screen.getByRole('option', { name: 'local-third' }))
    await user.keyboard('{Escape}')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1))
    const saved = onSave.mock.calls[0]?.[0] as MonitorState['config']
    expect(saved.bindings).toHaveLength(3)
    expect(saved.bindings).toEqual(
      expect.arrayContaining([
        original,
        existing,
        expect.objectContaining({
          local_model: 'local-third',
          upstream_model: '',
        }),
      ])
    )
  })

  test('moving one mapping to a different group cannot split a shared channel scope', async () => {
    const user = userEvent.setup()
    const input = state()
    input.config.bindings = [representative, sibling]
    const onSave = vi.fn()
    render(<BindingsPanel state={input} onSave={onSave} />)
    const row = within(screen.getByRole('row', { name: /local-gpt/ }))
    await user.click(row.getByRole('button', { name: 'Edit' }))
    await user.click(screen.getByRole('combobox', { name: 'Upstream group' }))
    await user.click(screen.getByRole('option', { name: /shop-b/ }))
    const save = screen.getByRole('button', { name: 'Save' })
    expect(save).toBeDisabled()
    expect(screen.getByRole('alert')).toHaveTextContent(
      'A channel can only be bound to one upstream account and group'
    )
    expect(
      screen.queryByRole('textbox', { name: 'Upstream token ID' })
    ).not.toBeInTheDocument()
    await user.click(save)
    expect(onSave).not.toHaveBeenCalled()
  })

  test('a new mapping must use the channel’s existing account even when another account has the same group code', async () => {
    const user = userEvent.setup()
    const input = state()
    input.config.bindings = [representative]
    input.snapshots.push(
      snapshot('other', 'other-shared-group', 5, [['shop-a', 'other-model']])
    )
    const onSave = vi.fn().mockResolvedValue(undefined)
    render(<BindingsPanel state={input} onSave={onSave} />)
    await user.click(screen.getByRole('button', { name: 'Add binding' }))
    const account = screen.getByRole('combobox', { name: 'Upstream account' })
    const group = screen.getByRole('combobox', { name: 'Upstream group' })
    const save = screen.getByRole('button', { name: 'Save' })
    await user.click(account)
    await user.click(screen.getByRole('option', { name: 'Other upstream' }))
    await user.click(group)
    await user.click(screen.getByRole('option', { name: /shop-a/ }))
    expect(save).toBeDisabled()
    expect(screen.getByRole('alert')).toBeVisible()
    expect(onSave).not.toHaveBeenCalled()

    await user.click(account)
    await user.click(screen.getByRole('option', { name: 'BeeAPI' }))
    await user.click(group)
    await user.click(screen.getByRole('option', { name: /shop-a/ }))
    await user.click(save)
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [
            representative,
            expect.objectContaining({
              channel_id: 1,
              account_id: 'bee',
              upstream_group: 'shop-a',
              local_model: '',
            }),
          ],
        })
      )
    )
  })

  test('a second channel can bind to an upstream account and group already in use', async () => {
    const user = userEvent.setup()
    const input = state()
    input.config.bindings = [representative]
    const onSave = vi.fn().mockResolvedValue(undefined)
    render(<BindingsPanel state={input} onSave={onSave} />)
    await user.click(screen.getByRole('button', { name: 'Add binding' }))
    await user.click(screen.getByRole('combobox', { name: 'Channel' }))
    await user.click(screen.getByRole('option', { name: 'Other channel' }))
    await user.click(screen.getByRole('combobox', { name: 'Upstream group' }))
    await user.click(screen.getByRole('option', { name: /shop-a/ }))
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(onSave).toHaveBeenCalledWith(
        expect.objectContaining({
          bindings: [
            representative,
            expect.objectContaining({
              channel_id: 2,
              account_id: 'bee',
              upstream_group: 'shop-a',
            }),
          ],
        })
      )
    )
  })

  test.each([true, false])(
    'deleting the representative preserves sync only when an equivalent row remains (sibling: %s)',
    async (hasSibling) => {
      const user = userEvent.setup()
      const input = state()
      input.config.bindings = hasSibling
        ? [representative, sibling]
        : [representative]
      const onSave = vi.fn().mockResolvedValue(undefined)
      render(<BindingsPanel state={input} onSave={onSave} />)
      const row = within(screen.getByRole('row', { name: /local-gpt/ }))
      await user.click(row.getByRole('button', { name: 'Delete' }))
      const dialog = within(screen.getByRole('alertdialog'))
      if (!hasSibling) {
        expect(dialog.getByText(/also stops model sync/)).toBeVisible()
      }
      await user.click(dialog.getByRole('button', { name: 'Continue' }))
      await waitFor(() =>
        expect(onSave).toHaveBeenCalledWith(
          expect.objectContaining({
            bindings: hasSibling ? [{ ...sibling, model_sync: sync }] : [],
          })
        )
      )
    }
  )

  test('an empty model selection cannot silently save a whole-channel binding', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn()
    render(<BindingsPanel state={state()} onSave={onSave} />)
    await user.click(screen.getByRole('button', { name: 'Add binding' }))
    await user.click(screen.getByRole('combobox', { name: 'Upstream group' }))
    await user.click(
      screen.getByRole('option', {
        name: 'shop-a (Shared display name) · Upstream ratio 1',
      })
    )
    const models = screen.getByRole('combobox', { name: 'Local model' })
    await user.click(models)
    await user.click(screen.getByRole('option', { name: 'All channel models' }))
    await user.keyboard('{Escape}')
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(onSave).not.toHaveBeenCalled()
    await user.click(models)
    await user.click(screen.getByRole('option', { name: 'local-gpt' }))
    await user.click(screen.getByRole('option', { name: 'All channel models' }))
    expect(screen.getByRole('option', { name: 'local-gpt' })).toHaveAttribute(
      'aria-selected',
      'false'
    )
    await user.keyboard('{Escape}')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(onSave).toHaveBeenCalledTimes(1))
    const saved = onSave.mock.calls[0]?.[0] as MonitorState['config']
    expect(saved.bindings).toMatchObject([
      { local_model: '', upstream_model: '' },
    ])
  })

  test('a missing usable snapshot keeps group selection unavailable and explains the prerequisite', async () => {
    const user = userEvent.setup()
    const input = state()
    input.snapshots = input.snapshots.filter((item) => !item.complete)
    render(<BindingsPanel state={input} onSave={vi.fn()} />)
    await user.click(screen.getByRole('button', { name: 'Add binding' }))
    expect(
      screen.getByRole('combobox', { name: 'Upstream group' })
    ).toBeDisabled()
    expect(
      screen.getByText(
        'Run a complete collection for this account to choose an upstream group.'
      )
    ).toBeVisible()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
  })
})
