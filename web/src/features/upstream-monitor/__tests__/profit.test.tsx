import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next, { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { UpstreamMonitor } from '..'
import { ProfitDetailBreakdown } from '../components/profit-detail-breakdown'
import { ProfitPanel } from '../components/profit-panel'
import { SitesPanel } from '../components/sites-panel'
import {
  resolveProfitSelection,
  sortProfitRows,
  summarizeProfit,
  upstreamSelectionKey,
} from '../lib/profit'
import type {
  MonitorPriceSource,
  MonitorProfitDetail,
  MonitorProfitRow,
  MonitorState,
} from '../types'

afterEach(() => vi.restoreAllMocks())

const estimateSource: MonitorPriceSource = {
  kind: 'official_estimate',
  catalog_version: 'official-2026-11',
  entry_id: 'vendor/reference-model',
  provider: 'Verified vendor',
  model: 'Reference model',
  source_url: 'https://vendor.example/pricing',
  verified_at: '2026-11-24',
}

const baseRow: MonitorProfitRow = {
  estimated: false,
  local_group: 'standard',
  local_ratio: 1,
  channel_id: 1,
  channel_name: 'Channel A',
  account_id: 'account-a',
  site_name: 'Site A',
  upstream_group: 'base',
  upstream_ratio: 0.5,
  local_model: 'model-a',
  upstream_model: 'source-a',
  revenue: 10,
  cost: 6,
  profit: 4,
  margin: 0.4,
  status: 'ready',
  reason: '',
  snapshot_id: '',
  captured_at: 0,
}

function stateWithRows(rows: MonitorProfitRow[]): MonitorState {
  return {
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
    profit_rows: rows,
    key_ready: true,
  }
}

function renderProfitDetails(row: MonitorProfitRow) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: Infinity } },
  })
  return render(
    <QueryClientProvider client={client}>
      <ProfitPanel state={stateWithRows([row])} onSnapshot={vi.fn()} />
    </QueryClientProvider>
  )
}

describe('group repricing', () => {
  test('group settings open in a right drawer with a wrapping row of controls', async () => {
    const user = userEvent.setup()
    render(
      <ProfitPanel
        state={stateWithRows([baseRow])}
        onSave={vi.fn()}
        onSnapshot={vi.fn()}
      />
    )
    const trigger = screen.getByRole('button', {
      name: /Automatic group repricing/,
    })
    trigger.focus()
    await user.keyboard('{Enter}')

    const drawer = screen.getByRole('dialog', {
      name: 'Automatic group repricing',
    })
    expect(drawer).toHaveAttribute('data-side', 'right')
    expect(drawer).toHaveClass('sm:max-w-4xl')
    expect(trigger).toHaveAttribute('aria-expanded', 'true')
    const controls = within(drawer)
    const save = controls.getByRole('button', { name: 'Save changes' })
    const row = save.parentElement
    expect(row).toHaveClass('flex', 'flex-wrap', 'items-center')
    expect(row).toContainElement(
      controls.getByRole('switch', {
        name: 'Automatically adjust this group ratio',
      })
    )
    expect(row).toContainElement(
      controls.getByRole('spinbutton', {
        name: /Minimum model margin \(.*0\.08.*8%\)/,
      })
    )

    await user.keyboard('{Escape}')
    await waitFor(() => expect(drawer).not.toBeInTheDocument())
    expect(trigger).toHaveFocus()
  })

  test('enabling a group without comparisons saves its exact key only after confirmation', async () => {
    const user = userEvent.setup()
    const state = stateWithRows([])
    state.groups = { Standard: 1, standard: 2 }
    state.config.repricing = { standard: 0.15 }
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: state },
    })
    const save = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={client}>
        <UpstreamMonitor />
      </QueryClientProvider>
    )

    const trigger = await screen.findByRole('button', {
      name: /Automatic group repricing.*Disabled/,
    })
    trigger.focus()
    await user.keyboard('{Enter}')
    const dialog = within(
      screen.getByRole('dialog', { name: 'Automatic group repricing' })
    )
    await user.click(
      dialog.getByRole('switch', {
        name: 'Automatically adjust this group ratio',
      })
    )
    const threshold = dialog.getByRole('spinbutton', {
      name: /^Minimum model margin\b/,
    })
    await user.type(threshold, '0.08')
    await user.click(dialog.getByRole('button', { name: 'Save changes' }))
    const confirmation = within(screen.getByRole('alertdialog'))
    expect(confirmation.getByText(/8%/)).toBeVisible()
    expect(save).not.toHaveBeenCalled()
    await user.click(confirmation.getByRole('button', { name: 'Cancel' }))
    expect(save).not.toHaveBeenCalled()
    await user.click(dialog.getByRole('button', { name: 'Save changes' }))
    await user.click(
      within(screen.getByRole('alertdialog')).getByRole('button', {
        name: 'Save changes',
      })
    )

    expect(save).toHaveBeenCalledExactlyOnceWith(
      '/api/upstream_monitor/config',
      {
        ...state.config,
        repricing: { Standard: 0.08, standard: 0.15 },
      }
    )
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Automatic group repricing' })
      ).not.toBeInTheDocument()
    )
    client.clear()
  })

  test('a saved zero threshold is enabled and disabling it removes only that key', async () => {
    const user = userEvent.setup()
    const state = stateWithRows([baseRow])
    state.config.repricing = { standard: 0, another: 0.1 }
    const onSave = vi.fn(async () => {})
    render(<ProfitPanel state={state} onSave={onSave} onSnapshot={vi.fn()} />)

    await user.click(
      screen.getByRole('button', { name: /Automatic group repricing.*0%/ })
    )
    const toggle = screen.getByRole('switch', {
      name: 'Automatically adjust this group ratio',
    })
    expect(toggle).toBeChecked()
    await user.click(toggle)
    expect(
      screen.getByRole('spinbutton', { name: /^Minimum model margin\b/ })
    ).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    expect(onSave).toHaveBeenCalledExactlyOnceWith({
      ...state.config,
      repricing: { another: 0.1 },
    })
  })

  test('a failed threshold update keeps the draft available to retry', async () => {
    const user = userEvent.setup()
    const state = stateWithRows([baseRow])
    state.config.repricing = { standard: 0.08 }
    const onSave = vi.fn().mockRejectedValueOnce(new Error('Save failed'))
    render(<ProfitPanel state={state} onSave={onSave} onSnapshot={vi.fn()} />)

    await user.click(
      screen.getByRole('button', { name: /Automatic group repricing/ })
    )
    const dialog = within(
      screen.getByRole('dialog', { name: 'Automatic group repricing' })
    )
    const field = dialog.getByRole('spinbutton', {
      name: /^Minimum model margin\b/,
    })
    await user.clear(field)
    await user.type(field, '0.2')
    await user.click(dialog.getByRole('button', { name: 'Save changes' }))
    await user.click(
      within(screen.getByRole('alertdialog')).getByRole('button', {
        name: 'Save changes',
      })
    )

    expect(field).toHaveValue(0.2)
    expect(dialog.getByRole('button', { name: 'Save changes' })).toBeEnabled()
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  test.each(['', '-0.01', '1'])(
    'an enabled threshold of %j cannot be confirmed',
    async (input) => {
      const user = userEvent.setup()
      const onSave = vi.fn(async () => {})
      render(
        <ProfitPanel
          state={stateWithRows([baseRow])}
          onSave={onSave}
          onSnapshot={vi.fn()}
        />
      )
      await user.click(
        screen.getByRole('button', { name: /Automatic group repricing/ })
      )
      await user.click(
        screen.getByRole('switch', {
          name: 'Automatically adjust this group ratio',
        })
      )
      const field = screen.getByRole('spinbutton', {
        name: /^Minimum model margin\b/,
      })
      if (input) await user.type(field, input)
      await user.click(screen.getByRole('button', { name: 'Save changes' }))

      expect(field).toHaveAttribute('aria-invalid', 'true')
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
      expect(onSave).not.toHaveBeenCalled()
    }
  )

  test('the repricing dialog identifies a missing price outside the current profit filters', async () => {
    const user = userEvent.setup()
    const state = stateWithRows([
      {
        ...baseRow,
        snapshot_id: 'confirmed-a',
        tier_samples: [
          {
            input_tokens: 1000,
            context_tokens: 1000,
            local_tier: 'flat',
            upstream_tier: 'base',
            revenue: 10,
            cost: 6,
            profit: 4,
            margin: 0.4,
            status: 'ready',
            reason: '',
          },
          {
            input_tokens: 1001,
            context_tokens: 1001,
            local_tier: 'flat',
            upstream_tier: 'context > 1000',
            revenue: 10,
            cost: 11,
            profit: -1,
            margin: -0.1,
            status: 'ready',
            reason: '',
          },
        ],
      },
      {
        ...baseRow,
        account_id: 'account-b',
        upstream_group: 'another',
        local_model: 'model-missing-price',
        snapshot_id: 'confirmed-b',
        tier_samples: [
          {
            input_tokens: 2001,
            context_tokens: 2001,
            local_tier: 'long',
            upstream_tier: 'context > 2000',
            revenue: null,
            cost: null,
            profit: null,
            margin: null,
            status: 'pending',
            reason: 'A required upstream unit price is unknown',
          },
        ],
      },
    ])
    state.config.repricing = { standard: 0.08 }
    render(<ProfitPanel state={state} onSave={vi.fn()} onSnapshot={vi.fn()} />)

    await user.type(
      screen.getByRole('textbox', { name: 'Filter models or channels...' }),
      'model-a'
    )
    await user.click(
      screen.getByRole('button', { name: /Automatic group repricing/ })
    )

    const dialog = screen.getByRole('dialog', {
      name: 'Automatic group repricing',
    })
    const alert = within(dialog).getByRole('alert')
    expect(alert).toHaveTextContent(
      'The group ratio stays unchanged until the required prices can be verified.'
    )
    expect(alert).toHaveTextContent(
      /model-missing-price.*long.*Context > 2,000/
    )
    expect(alert).toHaveTextContent('A required upstream unit price is unknown')
    expect(alert).not.toHaveTextContent('model-a')
  })

  test('collapsing verification details keeps the warning visible and allows reopening it', async () => {
    const user = userEvent.setup()
    const state = stateWithRows([
      {
        ...baseRow,
        status: 'pending',
        reason: 'A required upstream unit price is unknown',
      },
    ])
    render(<ProfitPanel state={state} onSave={vi.fn()} onSnapshot={vi.fn()} />)

    await user.click(
      screen.getByRole('button', { name: /Automatic group repricing/ })
    )
    const alert = within(screen.getByRole('dialog')).getByRole('alert')
    const disclosure = within(alert)
    const toggle = disclosure.getByRole('button', {
      name: 'Model prices need verification',
      expanded: true,
    })
    expect(disclosure.getByRole('list')).toBeVisible()

    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(disclosure.queryByRole('list')).not.toBeInTheDocument()
    expect(alert).toHaveTextContent('The group ratio stays unchanged')

    toggle.focus()
    await user.keyboard('{Enter}')
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(disclosure.getByRole('list')).toHaveTextContent(
      'A required upstream unit price is unknown'
    )
  })

  test('history shows only selected group decisions with before and after evidence', async () => {
    const user = userEvent.setup()
    const state = stateWithRows([baseRow])
    state.groups = { standard: 1, other: 2 }
    state.repricing_history = [
      {
        group: 'standard',
        snapshot_id: 'current',
        previous_snapshot_id: 'previous',
        action: 'raised',
        reason:
          'Raised to keep every displayed model tier above the configured margin floor',
        old_ratio: 1.0000000000000002,
        new_ratio: 1.2500010000000001,
        threshold: 0.08,
        before_margin: -0.03,
        after_margin: 0.08,
        limiting_model: 'limiting-model',
        limiting_tier: 'long-context',
        limiting_channel_id: 2,
        quote_changes: [
          {
            model: 'quoted-upstream-model',
            upstream_group: 'upstream-standard',
            before: { group_ratio: 0.5 },
            after: { group_ratio: 0.6 },
          },
        ],
        include_operating_costs: true,
        created_at: 100,
      },
      {
        group: 'other',
        snapshot_id: 'unavailable',
        action: 'blocked',
        reason: 'Other group decision',
        old_ratio: 2,
        new_ratio: 2,
        threshold: 0.1,
        include_operating_costs: false,
        created_at: 200,
      },
    ]
    state.snapshots = [
      {
        id: 'current',
        job_id: 'job',
        account_id: 'a',
        confirmed: true,
        complete: true,
        created_at: 100,
        data: {
          account_id: 'a',
          balances: [],
          groups: [],
          models: [],
          topups: [],
          warnings: [],
        },
      },
    ]
    const onSnapshot = vi.fn()
    render(
      <ProfitPanel
        state={state}
        onSave={vi.fn(async () => {})}
        onSnapshot={onSnapshot}
      />
    )

    await user.click(
      screen.getByRole('button', { name: /Automatic group repricing/ })
    )
    const history = within(
      screen.getByRole('table', { name: 'Group repricing history' })
    )
    const event = history.getByRole('row', {
      name: /Raised to keep every displayed model tier/,
    })
    expect(event).toHaveTextContent('1 → 1.250001')
    expect(event).toHaveTextContent('-3% → 8%')
    expect(event).toHaveTextContent('limiting-model · long-context · #2')
    await user.click(
      within(event).getByRole('button', { name: 'Model prices' })
    )
    expect(
      within(event).getByText('quoted-upstream-model · upstream-standard')
    ).toBeVisible()
    expect(within(event).getByText(/"group_ratio": 0\.5/)).toHaveTextContent(
      '"group_ratio": 0.6'
    )
    expect(history.queryByText('Other group decision')).not.toBeInTheDocument()
    await user.click(history.getByRole('button', { name: 'Previous snapshot' }))
    expect(onSnapshot).toHaveBeenCalledExactlyOnceWith('previous')
  })
})

describe('profit comparisons', () => {
  test('an unresolved upstream conflict cannot open purchase cost details', () => {
    const state = stateWithRows([
      {
        ...baseRow,
        binding_id: 'first',
        status: 'pending',
        cost: null,
        profit: null,
        margin: null,
      },
    ])
    const first = {
      id: 'first',
      channel_id: baseRow.channel_id,
      account_id: baseRow.account_id,
      upstream_group: baseRow.upstream_group,
      local_model: '',
      upstream_model: '',
    }
    state.config.bindings = [
      first,
      { ...first, id: 'second', account_id: 'account-b' },
    ]
    render(<ProfitPanel state={state} onSnapshot={vi.fn()} />)
    expect(screen.getByText(baseRow.local_model)).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Profit details' })
    ).not.toBeInTheDocument()
  })

  test('time tiers with identical usage show their own margins and label the summary', () => {
    const peak = { unix: 1736035200, timezone: 'Asia/Shanghai' }
    const offPeak = { unix: 1736006400, timezone: 'Asia/Shanghai' }
    const row = { ...baseRow, pricing_time: peak, upstream_tier: 'Peak' }
    const state = stateWithRows([row])
    const samples = [
      { ...row, input_tokens: 50_000, context_tokens: 50_000, margin: 0.491 },
      {
        ...row,
        input_tokens: 50_000,
        context_tokens: 50_000,
        pricing_time: offPeak,
        upstream_tier: 'Off-peak',
        margin: 0.746,
      },
    ]
    render(
      <ProfitDetailBreakdown
        detail={{
          row,
          scenario: state.config.scenario,
          context_tokens: 50_000,
          components: [],
          tier_samples: samples,
        }}
      />
    )

    const table = within(
      screen.getByRole('table', { name: 'Profit by pricing tier' })
    )
    expect(
      table.getByRole('columnheader', { name: 'Representative time' })
    ).toBeVisible()
    expect(table.getByRole('row', { name: /\/ Peak/ })).toHaveTextContent(
      '49.1%'
    )
    expect(table.getByRole('row', { name: /\/ Off-peak/ })).toHaveTextContent(
      '74.6%'
    )
    expect(
      screen.getByRole('region', { name: 'Lowest-margin pricing period' })
    ).toBeVisible()
  })

  test('operating mode shows each tier margin and keeps null or absent margins unavailable', () => {
    const samples = [
      {
        ...baseRow,
        input_tokens: 100,
        context_tokens: 100,
        local_tier: 'Known tier',
        operating: {
          nominal_sale: 10,
          net_revenue: 5,
          net_profit: 0,
          margin: 0,
        },
      },
      {
        ...baseRow,
        input_tokens: 200,
        context_tokens: 200,
        local_tier: 'Null tier',
        operating: {
          nominal_sale: 10,
          net_revenue: 0,
          net_profit: -6,
          margin: null,
        },
      },
      {
        ...baseRow,
        input_tokens: 300,
        context_tokens: 300,
        local_tier: 'Absent tier',
        operating: { nominal_sale: 10, net_revenue: 5, net_profit: -1 },
      },
    ]
    const row = { ...baseRow, tier_samples: samples }
    const state = stateWithRows([row])
    state.config.scenario.include_operating_costs = true
    const detail = {
      row,
      scenario: state.config.scenario,
      tier_samples: samples,
      context_tokens: 100,
      components: [],
    }
    render(
      <>
        <ProfitPanel state={state} onSnapshot={vi.fn()} />
        <ProfitDetailBreakdown detail={detail} />
      </>
    )

    const comparison = within(
      screen.getByRole('region', { name: 'Models and estimated profit' })
    )
    expect(
      comparison.getByRole('columnheader', { name: 'Operating margin' })
    ).toBeVisible()
    const tierMargins = comparison.getByRole('cell', { name: /Known tier/ })
    expect(tierMargins).toHaveTextContent('Known tier · 0%')
    expect(tierMargins).toHaveTextContent('Null tier · —')
    expect(tierMargins).toHaveTextContent('Absent tier · —')
    expect(tierMargins).not.toHaveTextContent('40%')

    const boundaryTable = within(
      screen.getByRole('table', { name: 'Profit at tier boundaries' })
    )
    expect(
      boundaryTable.getByRole('columnheader', { name: 'Operating margin' })
    ).toBeVisible()
    expect(boundaryTable.getByRole('cell', { name: '0%' })).toBeVisible()
    expect(
      boundaryTable.queryByRole('cell', { name: '40%' })
    ).not.toBeInTheDocument()
  })

  test('operating profit appears beside gross margin and unknown net results sort last', async () => {
    const user = userEvent.setup()
    const state = stateWithRows([
      { ...baseRow, local_model: 'unknown-net' },
      {
        ...baseRow,
        local_model: 'known-net',
        operating: { nominal_sale: 10, net_revenue: 5, net_profit: -1 },
      },
    ])
    const view = render(<ProfitPanel state={state} onSnapshot={vi.fn()} />)
    expect(
      screen.queryByRole('columnheader', {
        name: 'Estimated operating net profit',
      })
    ).not.toBeInTheDocument()
    view.rerender(
      <ProfitPanel
        state={{
          ...state,
          operating_estimate: {
            start: '2026-10-31',
            end: '2026-11-29',
            status: 'partial',
            issues: ['unknown_cash_refund'],
            included: 3,
            excluded: 1,
            gross_receipts_cny: 80,
            paid_face_cny: 100,
            gifts_cny: 10,
            released_commission_cny: 10,
            pending_commission_cny: 3,
            pending_gifts_cny: 2,
            subscription_receipts_cny: 0,
            collection_fees_cny: 0,
            collection_fee_estimated: false,
            factor: 0.5,
          },
        }}
        onSnapshot={vi.fn()}
      />
    )
    expect(screen.getByText('Partial operating estimate')).toBeVisible()
    expect(
      screen.getByRole('columnheader', { name: 'Estimated gross margin' })
    ).toBeVisible()
    expect(screen.getByRole('cell', { name: '-1 USD' })).toBeVisible()
    await user.click(
      screen.getByRole('combobox', { name: 'Sort model comparisons' })
    )
    await user.click(
      screen.getByRole('option', { name: 'Highest operating net profit first' })
    )
    const rows = within(screen.getByRole('table')).getAllByRole('row')
    expect(rows[1]).toHaveTextContent('known-net')
    expect(rows[2]).toHaveTextContent('unknown-net')
  })
  test('the empty comparison describes its purpose without requiring captured prices or manual confirmation', () => {
    render(<ProfitPanel state={stateWithRows([])} onSnapshot={vi.fn()} />)
    expect(
      screen.getByText(
        'Compare channel revenue with upstream procurement costs using captured account data and configured model correspondences.'
      )
    ).toBeVisible()
    expect(
      screen.queryByText(
        'Collect and confirm upstream prices, then bind channels to upstream accounts and groups.'
      )
    ).not.toBeInTheDocument()
  })

  test('mixed ready rows visibly identify estimated costs while keeping pending reasons and mixed totals clear', async () => {
    const translations = createInstance()
    await translations.init({
      lng: 'en',
      fallbackLng: 'en',
      keySeparator: false,
      nsSeparator: false,
      interpolation: { escapeValue: false },
      resources: { en, zhCN: zh },
    })
    const estimated = {
      ...baseRow,
      channel_id: 2,
      local_model: 'estimated-model',
      estimated: true,
      price_source: estimateSource,
    }
    const pending = {
      ...baseRow,
      channel_id: 3,
      local_model: 'pending-model',
      status: 'pending',
      cost: null,
      profit: null,
      margin: null,
      reason: 'Upstream model price is missing',
    }
    render(
      <I18nextProvider i18n={translations}>
        <ProfitPanel
          state={stateWithRows([baseRow, estimated, pending])}
          onSnapshot={vi.fn()}
        />
      </I18nextProvider>
    )
    const actual = within(screen.getByRole('row', { name: /model-a/ }))
    expect(
      actual.queryByText('Official price estimate')
    ).not.toBeInTheDocument()
    const route = within(screen.getByRole('row', { name: /estimated-model/ }))
    expect(route.getByText('Official price estimate')).toBeVisible()
    expect(route.getByText('Estimated margin')).toBeVisible()
    expect(route.getByText('40%')).toBeVisible()
    expect(
      screen.getByRole('row', { name: /pending-model/ })
    ).toHaveTextContent(pending.reason)
    const summary = within(
      screen.getByRole('region', { name: 'Scenario summary' })
    )
    expect(summary.getByText('Estimated procurement cost')).toBeVisible()
    expect(summary.getByText('12')).toBeVisible()
    expect(summary.getByText('Estimated profit')).toBeVisible()
    expect(summary.getByText('8')).toBeVisible()
    expect(
      screen.getByText(
        'Totals include official price estimates. Pending comparisons remain excluded.'
      )
    ).toBeVisible()
    await act(() => translations.changeLanguage('zhCN'))
    expect(route.getByText('官方价格估算')).toBeVisible()
    expect(route.getByText('估算利润率')).toBeVisible()
    expect(summary.getByText('估算采购成本')).toBeVisible()
    expect(summary.getByText('估算利润')).toBeVisible()
    expect(
      screen.getByText(zh.translation['Upstream model price is missing'])
    ).toBeVisible()
  })

  test('estimated profit details label calculation amounts and preserve source metadata in raw JSON and copy', async () => {
    const user = userEvent.setup()
    const clipboard = vi.spyOn(navigator.clipboard, 'writeText')
    const row: MonitorProfitRow = {
      ...baseRow,
      binding_id: 'estimate-binding',
      estimated: true,
      price_source: estimateSource,
    }
    const detail: MonitorProfitDetail = {
      row,
      scenario: stateWithRows([row]).config.scenario,
      context_tokens: 1000,
      upstream: {
        estimated: true,
        price_source: estimateSource,
        currency: 'USD',
        unit: 'token',
        base_amount: 6,
        group_ratio: 1,
        fx_rate: 1,
        factor: 1,
        fee_rate: 0,
        fee_bearer: 'self',
        fee_multiplier: 1,
        amount: 6,
      },
      components: [
        {
          kind: 'input',
          quantity: 1000,
          local_unit_price: 10,
          upstream_unit_price: 6,
          unit_profit: 4,
          unit_margin: 0.4,
          revenue: 10,
          cost: 6,
        },
      ],
      tier_samples: [
        {
          input_tokens: 1000,
          context_tokens: 1000,
          revenue: 10,
          cost: 6,
          profit: 4,
          margin: 0.4,
          status: 'ready',
          reason: '',
        },
      ],
      per_million_context: {
        revenue: 10000,
        cost: 6000,
        profit: 4000,
        margin: 0.4,
      },
    }
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: detail },
    })
    renderProfitDetails(row)
    await user.click(screen.getByRole('button', { name: 'Profit details' }))
    const dialog = within(
      await screen.findByRole('dialog', { name: 'Profit details' })
    )
    const scenario = within(
      await dialog.findByRole('region', { name: 'Scenario result' })
    )
    expect(scenario.getByText('Estimated procurement cost')).toBeVisible()
    expect(scenario.getByText('Estimated profit')).toBeVisible()
    expect(scenario.getByText('Estimated margin')).toBeVisible()
    expect(
      dialog.getByRole('region', { name: 'Official price estimate sources' })
    ).toHaveTextContent('official-2026-11')
    expect(dialog.getByText('2026-11-24')).toBeVisible()
    expect(dialog.getByText('Verified vendor')).toBeVisible()
    expect(dialog.getByText('Reference model')).toBeVisible()
    const tiers = within(
      dialog.getByRole('table', { name: 'Profit at tier boundaries' })
    )
    expect(
      tiers.getByRole('columnheader', { name: 'Estimated procurement cost' })
    ).toBeVisible()
    expect(
      tiers.getByRole('columnheader', { name: 'Estimated profit' })
    ).toBeVisible()
    expect(
      dialog.getByRole('columnheader', {
        name: 'Estimated unit purchase price',
      })
    ).toBeVisible()
    expect(
      dialog.getByRole('columnheader', { name: 'Estimated unit profit' })
    ).toBeVisible()
    expect(
      dialog.getByRole('heading', { name: 'Estimated purchase calculation' })
    ).toBeVisible()
    const jsonTab = dialog.getByRole('tab', { name: 'JSON' })
    jsonTab.focus()
    await user.keyboard('{Enter}')
    const json = JSON.stringify(detail, null, 2)
    expect(
      dialog.getByRole('tabpanel', { name: 'JSON' }).querySelector('code')
        ?.textContent
    ).toBe(json)
    await user.click(dialog.getByRole('button', { name: 'Copy to clipboard' }))
    expect(clipboard).toHaveBeenCalledWith(json)
  })

  test('upstream estimate metadata labels pending detail amounts in both languages without suppressing the reason', async () => {
    const translations = createInstance()
    await translations.init({
      lng: 'en',
      fallbackLng: 'en',
      keySeparator: false,
      nsSeparator: false,
      interpolation: { escapeValue: false },
      resources: { en, zhCN: zh },
    })
    render(
      <I18nextProvider i18n={translations}>
        <ProfitDetailBreakdown
          detail={{
            row: {
              ...baseRow,
              status: 'pending',
              cost: null,
              profit: null,
              margin: null,
              reason: 'Upstream group ratio is unknown',
            },
            scenario: stateWithRows([]).config.scenario,
            context_tokens: 1000,
            components: [],
            upstream: {
              estimated: true,
              price_source: estimateSource,
              currency: 'USD',
              base_amount: 6,
              group_ratio: null,
              fx_rate: 1,
              factor: 1,
              fee_rate: 0,
              fee_bearer: 'self',
              fee_multiplier: 1,
              amount: null,
            },
          }}
        />
      </I18nextProvider>
    )
    const result = screen.getByRole('region', { name: 'Scenario result' })
    expect(result).toHaveTextContent('Estimated procurement cost—')
    expect(screen.getByRole('status')).toHaveTextContent(
      'Upstream group ratio is unknown'
    )
    await act(() => translations.changeLanguage('zhCN'))
    expect(result).toHaveTextContent('估算采购成本—')
    expect(within(result).getByText('估算利润')).toBeVisible()
    expect(screen.getByRole('status')).toHaveTextContent(
      zh.translation['Upstream group ratio is unknown']
    )
    expect(screen.getByText('目录版本')).toBeVisible()
    expect(screen.getByText('official-2026-11')).toBeVisible()
    expect(screen.getByText('核验日期')).toBeVisible()
    expect(screen.getByText('2026-11-24')).toBeVisible()
  })

  test('stored profit reasons change language in the table and breakdown while model, group and unknown diagnostic text stay exact', async () => {
    const translations = createInstance()
    await translations.init({
      lng: 'en',
      fallbackLng: 'en',
      nsSeparator: false,
      keySeparator: false,
      interpolation: { escapeValue: false },
      resources: { en, zhCN: zh },
    })
    const row: MonitorProfitRow = {
      ...baseRow,
      local_group: 'Saved successfully',
      local_model: '<img src=x onerror=alert(1)>',
      reason: 'Upstream billing rule or token unit is unsupported',
      status: 'pending',
      cost: null,
      profit: null,
      margin: null,
      tier_samples: [
        {
          input_tokens: 1000,
          context_tokens: 1000,
          upstream_tier: 'base',
          revenue: null,
          cost: null,
          profit: null,
          margin: null,
          status: 'pending',
          reason: 'Saved successfully',
        },
      ],
    }
    const state = stateWithRows([row])
    render(
      <I18nextProvider i18n={translations}>
        <ProfitPanel state={state} onSnapshot={vi.fn()} />
        <ProfitDetailBreakdown
          detail={{
            row,
            scenario: state.config.scenario,
            context_tokens: 1000,
            components: [],
            tier_samples: row.tier_samples,
          }}
        />
      </I18nextProvider>
    )
    expect(screen.getAllByText(row.reason)).toHaveLength(2)
    await act(async () => {
      await translations.changeLanguage('zhCN')
    })
    expect(
      screen.getAllByText(
        zh.translation[row.reason as keyof typeof zh.translation]
      )
    ).toHaveLength(2)
    expect(
      screen.getByRole('row', { name: /<img src=x onerror=alert\(1\)>/ })
    ).toHaveTextContent('Saved successfully')
    expect(screen.getAllByText('Saved successfully').length).toBeGreaterThan(0)
    expect(screen.queryByText('保存成功')).not.toBeInTheDocument()
    expect(document.querySelector('img')).toBeNull()
    await act(async () => {
      await translations.changeLanguage('en')
    })
    expect(screen.getAllByText(row.reason)).toHaveLength(2)
  })
  test('summary headings contain the units while values retain every significant digit', () => {
    render(
      <ProfitPanel
        state={stateWithRows([
          { ...baseRow, revenue: 0.085, cost: 0.034, profit: 0.051 },
        ])}
        onSnapshot={vi.fn()}
      />
    )
    const summary = within(
      screen.getByRole('region', { name: 'Scenario summary' })
    )
    const revenue = summary.getByText('Scenario net revenue').parentElement
    expect(revenue).toHaveTextContent('Scenario net revenue (USD)')
    expect(revenue?.nextElementSibling).toHaveTextContent(/^0.085$/)
    const margin = summary.getByText('Estimated gross margin').parentElement
    expect(margin).toHaveTextContent('Estimated gross margin (%)')
    expect(margin?.nextElementSibling?.textContent).not.toContain('%')
    const columns = screen.getByTestId('profit-columns')
    expect(columns).toHaveClass('lg:flex-1', 'min-h-0')
    expect(screen.getByTestId('profit-model-scroll')).toHaveClass(
      'min-h-0',
      'overflow-y-auto'
    )
  })

  test('the model sync tab shows history and opens cost bindings on demand', async () => {
    const user = userEvent.setup()
    vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: {
        success: true,
        data: url.endsWith('/model_sync/history')
          ? { page: 1, page_size: 20, items: [], total: 0 }
          : stateWithRows([baseRow]),
      },
    }))
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const view = render(
      <QueryClientProvider client={client}>
        <UpstreamMonitor />
      </QueryClientProvider>
    )
    try {
      await user.click(
        await screen.findByRole('tab', { name: 'Channel model sync' })
      )
      const history = within(screen.getByRole('tabpanel'))
      expect(await history.findByRole('table')).toBeVisible()
      expect(history.getByText('No model sync records yet.')).toBeVisible()
      expect(
        history.queryByRole('columnheader', { name: 'Upstream token ID' })
      ).not.toBeInTheDocument()
      await user.click(
        screen.getByRole('button', { name: 'Channel cost bindings' })
      )
      const bindings = within(
        screen.getByRole('dialog', { name: 'Channel cost bindings' })
      )
      expect(
        bindings.getByRole('columnheader', { name: 'Upstream token ID' })
      ).toBeVisible()
    } finally {
      view.unmount()
      client.clear()
    }
  })

  test('the desktop comparison stays within its tab and refresh precedes the channel bindings drawer', async () => {
    const user = userEvent.setup()
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: stateWithRows([baseRow]) },
    })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, gcTime: Infinity } },
    })
    const view = render(
      <QueryClientProvider client={client}>
        <UpstreamMonitor />
      </QueryClientProvider>
    )
    try {
      const models = await screen.findByRole('region', {
        name: 'Models and estimated profit',
      })
      const tab = screen.getByRole('tabpanel', { name: 'Profit comparison' })
      expect(tab).toHaveClass('lg:overflow-hidden')
      expect(models).toHaveClass('min-h-0', 'flex-col')
      expect(
        screen.queryByRole('heading', { name: 'Channel cost bindings' })
      ).not.toBeInTheDocument()
      const refresh = screen.getByRole('button', { name: 'Refresh' })
      const bindings = screen.getByRole('button', {
        name: 'Channel cost bindings',
      })
      expect(
        refresh.compareDocumentPosition(bindings) &
          Node.DOCUMENT_POSITION_FOLLOWING
      ).toBeTruthy()
      expect(bindings).toHaveAttribute('aria-expanded', 'false')
      await user.click(bindings)
      const drawer = await screen.findByRole('dialog', {
        name: 'Channel cost bindings',
      })
      expect(drawer).toHaveAttribute('data-side', 'right')
      expect(drawer).toHaveClass('w-full', 'sm:w-[95vw]', 'sm:max-w-[96rem]')
      expect(bindings).toHaveAttribute('aria-expanded', 'true')
      expect(
        within(drawer).getByRole('button', { name: 'Add binding' })
      ).toBeVisible()
      await user.keyboard('{Escape}')
      await waitFor(() => expect(drawer).not.toBeInTheDocument())
      expect(bindings).toHaveAttribute('aria-expanded', 'false')
      await waitFor(() => expect(bindings).toHaveFocus())
      expect(models).toBeVisible()
    } finally {
      view.unmount()
      client.clear()
    }
  })

  test('quick binding opens the shared dialog with only exact local-group channels and saves without dropping existing bindings', async () => {
    const user = userEvent.setup()
    const state = stateWithRows([
      baseRow,
      { ...baseRow, local_group: 'premium' },
      { ...baseRow, local_group: 'no-channels' },
    ])
    state.channels = [
      { id: 1, name: 'Standard channel', group: 'standard', models: 'model-a' },
      {
        id: 2,
        name: 'Shared channel',
        group: 'standard, premium',
        models: 'shared-model',
      },
      {
        id: 3,
        name: 'Premium channel',
        group: 'premium',
        models: 'premium-model',
      },
      {
        id: 4,
        name: 'Wrong group',
        group: 'premium-plus',
        models: 'wrong-model',
      },
    ]
    state.config.accounts = [
      {
        id: 'account-a',
        site_id: 'site-a',
        name: 'Account A',
        username: 'operator',
        external_id: '42',
        has_password: true,
        device_id: '',
        flow_id: '',
        interval_minutes: 0,
        enabled: true,
        purchase_factor: 1,
        fee_rate: 0,
        fee_bearer: 'self',
      },
    ]
    const existing = {
      id: 'existing',
      channel_id: 1,
      account_id: 'account-a',
      upstream_group: 'base',
      local_model: 'model-a',
      upstream_model: 'source-a',
    }
    state.config.bindings = [existing]
    state.snapshots = [
      {
        id: 'capture',
        job_id: 'job',
        account_id: 'account-a',
        confirmed: true,
        complete: true,
        created_at: 1,
        data: {
          account_id: '42',
          balances: [],
          models: [],
          groups: [{ name: 'base', ratio: 0.5 }],
          topups: [],
          warnings: [],
        },
      },
    ]
    const get = vi
      .spyOn(api, 'get')
      .mockResolvedValue({ data: { success: true, data: state } })
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, gcTime: Infinity } },
    })
    const view = render(
      <QueryClientProvider client={client}>
        <UpstreamMonitor />
      </QueryClientProvider>
    )
    try {
      const quick = await screen.findByRole('button', {
        name: 'Bind channels in premium',
      })
      expect(
        screen.getByRole('button', { name: 'Bind channels in no-channels' })
      ).toBeDisabled()
      const local = within(screen.getByRole('region', { name: 'Local groups' }))
      expect(
        local.getByRole('button', { name: /^standard/, pressed: true })
      ).toBeVisible()
      quick.focus()
      await user.keyboard('{Enter}')
      const dialog = within(
        await screen.findByRole('dialog', { name: 'Channel cost binding' })
      )
      expect(dialog.getByText('Channels in local group premium')).toBeVisible()
      const channel = dialog.getByRole('combobox', { name: 'Channel' })
      expect(channel).toHaveValue('Shared channel')
      await user.click(channel)
      expect(screen.getAllByRole('option')).toHaveLength(2)
      expect(
        screen.getByRole('option', { name: 'Shared channel' })
      ).toBeVisible()
      expect(
        screen.queryByRole('option', { name: 'Standard channel' })
      ).not.toBeInTheDocument()
      expect(
        screen.queryByRole('option', { name: 'Wrong group' })
      ).not.toBeInTheDocument()
      await user.type(channel, 'premium')
      await user.click(screen.getByRole('option', { name: 'Premium channel' }))
      await user.click(dialog.getByRole('combobox', { name: 'Upstream group' }))
      await user.click(
        screen.getByRole('option', { name: 'base · Upstream ratio 0.5' })
      )
      await user.click(dialog.getByRole('button', { name: 'Save' }))
      await waitFor(() =>
        expect(put).toHaveBeenCalledWith(
          '/api/upstream_monitor/config',
          expect.objectContaining({
            bindings: [
              existing,
              expect.objectContaining({
                channel_id: 3,
                account_id: 'account-a',
                upstream_group: 'base',
                local_model: '',
                upstream_model: '',
              }),
            ],
          })
        )
      )
      await waitFor(() =>
        expect(
          screen.queryByRole('dialog', { name: 'Channel cost binding' })
        ).not.toBeInTheDocument()
      )
      expect(
        local.getByRole('button', { name: /^standard/, pressed: true })
      ).toBeVisible()
      expect(state.config.bindings).toEqual([existing])
      expect(
        get.mock.calls.filter(([url]) => url === '/api/upstream_monitor/state')
          .length
      ).toBeGreaterThan(1)
    } finally {
      view.unmount()
      client.clear()
    }
  })

  test('details show the matched tier, unit prices, and the same trial values in JSON', async () => {
    const user = userEvent.setup()
    const row = {
      ...baseRow,
      binding_id: 'binding-a',
      snapshot_id: 'captured-a',
    }
    const scenario = stateWithRows([row]).config.scenario
    const rates = {
      input: 2,
      output: null,
      cache_read: null,
      cache_write: null,
    }
    const detail: MonitorProfitDetail = {
      row,
      scenario,
      context_tokens: 1000,
      upstream: {
        currency: 'USD',
        unit: 'token',
        token_unit: 1000,
        tier: 'base',
        tier_mode: 'whole_request',
        tier_basis: 'context',
        base_prices: { ...rates, input_threshold: null },
        tiers: [{ ...rates, input: 3, input_threshold: 1000 }],
        base_amount: 2,
        amount: 2,
        group_ratio: 1,
        fx_rate: 1,
        factor: 1,
        fee_rate: 0,
        fee_bearer: 'self',
        fee_multiplier: 1,
      },
      components: [
        {
          kind: 'cache_read',
          quantity: 0,
          local_unit_price: 0,
          upstream_unit_price: null,
          unit_profit: null,
          unit_margin: null,
          revenue: 0,
          cost: null,
        },
      ],
      tier_samples: [
        {
          input_tokens: 1000,
          context_tokens: 1000,
          local_tier: 'standard',
          upstream_tier: 'base',
          revenue: 10,
          cost: 6,
          profit: 4,
          margin: 0.4,
          status: 'ready',
          reason: '',
          components: [
            {
              kind: 'input',
              quantity: 1000,
              local_unit_price: 10,
              upstream_unit_price: 6,
              unit_profit: 4,
              unit_margin: 0.4,
              revenue: 0.01,
              cost: 0.006,
            },
          ],
        },
        {
          input_tokens: 1001,
          context_tokens: 1001,
          local_tier: 'long_context',
          upstream_tier: 'context > 1000',
          revenue: 10,
          cost: 11,
          profit: -1,
          margin: -0.1,
          status: 'ready',
          reason: '',
          components: [
            {
              kind: 'input',
              quantity: 1001,
              local_unit_price: 10,
              upstream_unit_price: 11,
              unit_profit: -1,
              unit_margin: -0.1,
              revenue: 0.01001,
              cost: 0.011011,
            },
          ],
        },
      ],
      per_million_context: {
        revenue: 10000,
        cost: 6000,
        profit: 4000,
        margin: 0.4,
      },
    }
    const trial: MonitorProfitDetail = {
      ...detail,
      upstream: detail.upstream && {
        ...detail.upstream,
        tier: 'context > 1000',
      },
      scenario: { ...scenario, input_tokens: 1001 },
      context_tokens: 1001,
    }
    const get = vi.spyOn(api, 'get').mockImplementation(async (_, config) => {
      const params = config?.params
      const isTrial =
        params !== null &&
        typeof params === 'object' &&
        'input_tokens' in params &&
        params.input_tokens === 1001
      return { data: { success: true, data: isTrial ? trial : detail } }
    })
    renderProfitDetails(row)
    const route = within(screen.getByRole('row', { name: /model-a/ }))
    expect(route.getByRole('button', { name: 'View snapshot' })).toBeVisible()
    await user.click(route.getByRole('button', { name: 'Profit details' }))

    const dialog = within(
      await screen.findByRole('dialog', { name: 'Profit details' })
    )
    const tiers = within(
      await dialog.findByRole('table', { name: 'Captured price tiers' })
    )
    expect(tiers.getByRole('row', { name: /Base tier/ })).toHaveTextContent(
      'Matched'
    )
    expect(dialog.getByText('Per 1,000 tokens')).toBeVisible()
    const samples = within(
      dialog.getByRole('table', { name: 'Profit at tier boundaries' })
    )
    expect(
      samples.getByRole('row', { name: /standard.*Base tier/ })
    ).toHaveTextContent('40%')
    expect(
      samples.getByRole('row', { name: /long_context/ })
    ).toHaveTextContent('-10%')
    const standardPrices = within(
      dialog.getByRole('table', { name: /1,000.*standard.*Base tier/ })
    )
    const longPrices = within(
      dialog.getByRole('table', { name: /1,001.*long_context/ })
    )
    expect(
      standardPrices.getByRole('row', { name: /^Uncached input tokens/ })
    ).toHaveTextContent('6 USD')
    expect(
      longPrices.getByRole('row', { name: /^Uncached input tokens/ })
    ).toHaveTextContent('-10%')
    const priceCells = dialog.getAllByRole('row', {
      name: /^Cache read tokens/,
    })[0]
    expect(within(priceCells).getByText('0 USD')).toBeVisible()
    expect(within(priceCells).getAllByText('—')).toHaveLength(3)
    expect(
      dialog.getByRole('region', { name: 'Per 1M input-context tokens' })
    ).toHaveTextContent('40%')

    const input = dialog.getByRole('spinbutton', {
      name: 'Uncached input tokens',
    })
    await user.clear(input)
    expect(dialog.getByRole('button', { name: 'Apply' })).toBeDisabled()
    await user.type(input, '1001')
    await user.click(dialog.getByRole('button', { name: 'Apply' }))
    expect(
      await dialog.findByRole('row', { name: /> 1,000 Matched/ })
    ).toBeVisible()
    expect(get).toHaveBeenCalledWith('/api/upstream_monitor/profit/detail', {
      params: {
        binding_id: 'binding-a',
        local_group: 'standard',
        local_model: 'model-a',
        input_tokens: 1001,
      },
    })
    const json = dialog.getByRole('tab', { name: 'JSON' })
    json.focus()
    await user.keyboard('{Enter}')
    expect(json).toHaveAttribute('aria-selected', 'true')
    expect(dialog.getByRole('tabpanel', { name: 'JSON' })).toHaveTextContent(
      '"input_tokens": 1001'
    )
    await user.click(dialog.getByRole('button', { name: 'Reset' }))
    await waitFor(() =>
      expect(dialog.getByRole('tabpanel', { name: 'JSON' })).toHaveTextContent(
        '"input_tokens": 1000'
      )
    )
    expect(
      dialog.getByRole('spinbutton', { name: 'Uncached input tokens' })
    ).toHaveValue(1000)
  })

  test('details widen the dialog and reserve more desktop space for the sale tier table', async () => {
    const user = userEvent.setup()
    const row = { ...baseRow, binding_id: 'binding-a' }
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          row,
          scenario: stateWithRows([row]).config.scenario,
          context_tokens: 1000,
          components: [],
          local: {
            currency: 'USD',
            unit: 'token',
            tier: 'long_context',
            expression:
              'len <= 272000 ? tier("standard", p * 5 + c * 10 + cr * 0.2 + cc * 2.5 + cc12h * 7) : tier("long_context", p * 4 + c * 15 + cr * 0.4 + cc * 5 + cc12h * 14)',
            base_amount: 4.015,
            amount: 4.015,
            group_ratio: 1,
            fx_rate: 1,
            factor: 1,
            fee_rate: 0,
            fee_bearer: 'other',
            fee_multiplier: 1,
          },
        } satisfies MonitorProfitDetail,
      },
    })
    renderProfitDetails(row)
    await user.click(screen.getByRole('button', { name: 'Profit details' }))
    const dialog = await screen.findByRole('dialog')
    const tiers = await within(dialog).findByRole('table', {
      name: 'Expression price tiers',
    })
    expect(within(tiers).getAllByRole('columnheader')).toHaveLength(7)
    expect(
      within(tiers).getByRole('columnheader', { name: 'Cache Write (30m)' })
    ).toBeVisible()
    const standard = within(
      within(tiers).getByRole('row', { name: /^standard/ })
    )
    expect(standard.getByText('2.5 USD')).toBeVisible()
    expect(standard.getByText('Cache Write (12h): 7 USD')).toBeVisible()
    expect(dialog).toHaveClass('w-[calc(100%-2rem)]', 'sm:max-w-7xl')
    const sale = within(dialog)
      .getByRole('heading', { name: 'Local sale calculation' })
      .closest('section')
    expect(sale?.parentElement).toHaveClass('xl:grid-cols-[3fr_2fr]')
    expect(sale?.parentElement).not.toHaveClass('lg:grid-cols-2')
  })

  test('bound routes with no confirmed snapshot can display the pending reason', async () => {
    const user = userEvent.setup()
    const row: MonitorProfitRow = {
      ...baseRow,
      binding_id: 'binding-a',
      status: 'pending',
      cost: null,
      profit: null,
      margin: null,
      reason: 'Unconfirmed price',
    }
    const state = stateWithRows([row])
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          row,
          scenario: state.config.scenario,
          context_tokens: 1000,
          components: [],
        } satisfies MonitorProfitDetail,
      },
    })
    renderProfitDetails(row)
    expect(
      screen.queryByRole('button', { name: 'View snapshot' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Profit details' }))
    const dialog = within(await screen.findByRole('dialog'))
    expect(await dialog.findByText(row.reason)).toHaveAttribute(
      'role',
      'status'
    )
    expect(
      dialog.getByRole('region', { name: 'Scenario result' })
    ).toHaveTextContent('Scenario purchase cost—')
  })

  test('a failed detail request preserves the server reason and can be retried', async () => {
    const user = userEvent.setup()
    const row = { ...baseRow, binding_id: 'binding-a' }
    vi.spyOn(api, 'get')
      .mockResolvedValueOnce({
        data: {
          success: false,
          message: 'Procurement route is no longer available',
        },
      })
      .mockResolvedValue({
        data: {
          success: true,
          data: {
            row,
            scenario: stateWithRows([row]).config.scenario,
            context_tokens: 1000,
            components: [],
          } satisfies MonitorProfitDetail,
        },
      })
    renderProfitDetails(row)
    await user.click(screen.getByRole('button', { name: 'Profit details' }))
    const dialog = within(await screen.findByRole('dialog'))
    expect(
      await dialog.findByText('Procurement route is no longer available')
    ).toBeVisible()
    await user.click(dialog.getByRole('button', { name: 'Retry' }))
    expect(
      await dialog.findByRole('region', { name: 'Scenario result' })
    ).toBeVisible()
  })

  test('margin ordering keeps unknown values last in both directions without mutating source rows', () => {
    const rows = [
      { ...baseRow, margin: null },
      { ...baseRow, margin: -0.2 },
      baseRow,
    ]
    expect(
      sortProfitRows(rows, 'margin_desc').map((row) => row.margin)
    ).toEqual([0.4, -0.2, null])
    expect(sortProfitRows(rows, 'margin_asc').map((row) => row.margin)).toEqual(
      [-0.2, 0.4, null]
    )
    expect(rows[0].margin).toBeNull()
  })
  test('weights margins by revenue and excludes missing costs without converting them to zero', () => {
    const summary = summarizeProfit([
      baseRow,
      { ...baseRow, revenue: 90, cost: 81, profit: 9, margin: 0.1 },
      { ...baseRow, revenue: 100, cost: null, profit: null, margin: null },
    ])
    expect(summary).toMatchObject({
      revenue: 100,
      cost: 87,
      profit: 13,
      margin: 0.13,
      coverage: 2 / 3,
      knownCount: 2,
      totalCount: 3,
    })
  })
  test('free or unavailable revenue has no defined margin and zero cost remains valid', () => {
    expect(
      summarizeProfit([
        { ...baseRow, revenue: 0, cost: 0, profit: 0, margin: null },
      ])
    ).toMatchObject({ revenue: 0, cost: 0, margin: null, coverage: 1 })
    expect(summarizeProfit([])).toMatchObject({
      revenue: null,
      cost: null,
      margin: null,
      coverage: null,
    })
  })
  test('a changed local group falls back to one of its own upstream accounts', () => {
    const second = {
      ...baseRow,
      local_group: 'premium',
      account_id: 'account-b',
    }
    expect(
      resolveProfitSelection(
        [baseRow, second],
        'premium',
        upstreamSelectionKey(baseRow)
      )
    ).toEqual({
      localGroup: 'premium',
      upstreamKey: upstreamSelectionKey(second),
    })
    expect(resolveProfitSelection([], 'removed', 'removed')).toEqual({
      localGroup: '',
      upstreamKey: '',
    })
  })
  test('group headers count distinct list entries and update upstream counts when switching local groups', async () => {
    const user = userEvent.setup()
    const second = {
      ...baseRow,
      local_group: 'premium',
      account_id: 'account-b',
      site_name: 'Site B',
      local_model: 'model-b',
    }
    const view = render(
      <ProfitPanel
        state={stateWithRows([
          baseRow,
          { ...baseRow, channel_id: 2, local_model: 'another-model' },
          { ...baseRow, account_id: 'another-account', site_name: 'Site C' },
          second,
        ])}
        onSnapshot={vi.fn()}
      />
    )
    expect(screen.getByText('model-a')).toBeInTheDocument()
    const local = screen.getByRole('region', { name: 'Local groups' })
    const upstream = screen.getByRole('region', { name: 'Upstream groups' })
    expect(
      within(within(local).getByRole('heading')).getByText('2')
    ).toBeVisible()
    expect(
      within(within(upstream).getByRole('heading')).getByText('2')
    ).toBeVisible()
    expect(within(local).getAllByRole('button')).toHaveLength(2)
    expect(within(upstream).getAllByRole('button')).toHaveLength(2)
    const premium = within(local).getByRole('button', { name: /premium/ })
    premium.focus()
    await user.keyboard('{Enter}')
    expect(premium).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByText('model-b')).toBeInTheDocument()
    expect(screen.queryByText('model-a')).not.toBeInTheDocument()
    expect(
      within(upstream).getByRole('button', { pressed: true })
    ).toHaveTextContent('Site B')
    expect(
      within(within(local).getByRole('heading')).getByText('2')
    ).toBeVisible()
    expect(
      within(within(upstream).getByRole('heading')).getByText('1')
    ).toBeVisible()
    expect(screen.getByTestId('profit-columns')).toHaveClass(
      'lg:grid-cols-[20fr_20fr_60fr]'
    )
    view.rerender(
      <ProfitPanel state={stateWithRows([second])} onSnapshot={vi.fn()} />
    )
    expect(
      within(within(local).getByRole('heading')).getByText('1')
    ).toBeVisible()
    expect(
      within(within(upstream).getByRole('heading')).getByText('1')
    ).toBeVisible()
  })
  test('profit list omits repeated account names, channel names and the comparable badge', () => {
    const state = stateWithRows([baseRow])
    state.config.accounts = [
      {
        id: 'account-a',
        site_id: 'site-a',
        name: 'Site A',
        username: 'a',
        external_id: '',
        has_password: false,
        device_id: '',
        flow_id: '',
        interval_minutes: 0,
        enabled: true,
        purchase_factor: 1,
        fee_rate: 0,
        fee_bearer: 'other',
      },
    ]
    const view = render(<ProfitPanel state={state} onSnapshot={vi.fn()} />)
    const upstream = within(
      screen.getByRole('region', { name: 'Upstream groups' })
    )
    expect(
      upstream
        .getByRole('button', { pressed: true })
        .textContent?.match(/Site A/g)
    ).toHaveLength(1)
    const groupButton = within(upstream.getByRole('button', { pressed: true }))
    expect(groupButton.getByText('base')).toBeVisible()
    expect(groupButton.getByText('Site A · Upstream ratio 0.5')).toBeVisible()
    const route = within(screen.getByRole('row', { name: /model-a/ }))
    expect(route.queryByText('Channel A')).not.toBeInTheDocument()
    expect(route.queryByText('Comparable')).not.toBeInTheDocument()
    state.config.accounts = state.config.accounts.map((account) => ({
      ...account,
      name: 'Distinct account',
    }))
    view.rerender(<ProfitPanel state={state} onSnapshot={vi.fn()} />)
    expect(upstream.getByRole('button', { pressed: true })).toHaveTextContent(
      'Distinct account'
    )
  })

  test('local group ratios show at most six decimals without rounding upstream data or small amounts', async () => {
    const row = {
      ...baseRow,
      local_ratio: 0.6063750000000001,
      upstream_ratio: 0.1234567890123456,
      revenue: 0.341275001,
      cost: 0.341275,
      profit: 0.000000001,
      margin: 0.00000000293,
    }
    if (!i18next.hasResourceBundle('fr', 'translation')) {
      i18next.addResourceBundle('fr', 'translation', {})
    }
    render(<ProfitPanel state={stateWithRows([row])} onSnapshot={vi.fn()} />)
    try {
      expect(screen.getByText('Ratio 0.606375 · 1 routes')).toBeVisible()
      expect(
        screen.getByText('Site A · Upstream ratio 0.1234567890123456')
      ).toBeVisible()
      const route = within(screen.getByRole('row', { name: /model-a/ }))
      const summary = within(
        screen.getByRole('region', { name: 'Scenario summary' })
      )
      expect(summary.getByText('0.341275001')).toBeVisible()
      expect(summary.getByText('0.000000001')).toBeVisible()
      expect(route.getByText('0.000000293%')).toBeVisible()

      await act(() => i18next.changeLanguage('fr'))
      expect(screen.getByText('Ratio 0,606375 · 1 routes')).toBeVisible()
      expect(
        screen.getByText('Site A · Upstream ratio 0,1234567890123456')
      ).toBeVisible()
      expect(summary.getByText('0,000000001')).toBeVisible()
    } finally {
      await act(() => i18next.changeLanguage('en'))
    }
  })

  test('the calculation details retain the full ratio and the nonzero digits of small amounts', () => {
    const row = {
      ...baseRow,
      local_ratio: 0.1234567890123456,
      revenue: 8.5e-14,
    }
    const view = render(
      <ProfitDetailBreakdown
        detail={{
          row,
          scenario: stateWithRows([row]).config.scenario,
          context_tokens: 1000,
          local: {
            currency: 'USD',
            unit: 'token',
            base_amount: 6.885e-13,
            group_ratio: row.local_ratio,
            fx_rate: 1,
            factor: 1,
            fee_rate: 0.0029999999999999996,
            fee_bearer: 'other',
            fee_multiplier: 1,
            amount: row.revenue,
          },
          components: [],
        }}
      />
    )
    expect(
      within(screen.getByRole('region', { name: 'Scenario result' })).getByText(
        '0.000000000000085 USD'
      )
    ).toBeVisible()
    expect(view.getByText('0.1234567890123456')).toBeVisible()
    expect(view.getByText('0.29999999999999996%')).toBeVisible()
  })

  test('a tiered comparison labels both sides of the margin comparison', () => {
    render(
      <ProfitPanel
        state={stateWithRows([
          {
            ...baseRow,
            local_tier: 'long<context> & cache',
            upstream_tier: 'context > 272000',
          },
          { ...baseRow, channel_id: 2, local_model: 'flat-model' },
        ])}
        onSnapshot={vi.fn()}
      />
    )
    const route = screen.getByRole('row', { name: /model-a.*source-a/ })
    expect(route).toHaveTextContent('long<context> & cache / Context > 272,000')
    expect(route).toHaveTextContent('40%')
    expect(
      screen.getByRole('row', { name: /flat-model/ })
    ).not.toHaveTextContent('Context > 272,000')
  })
  test('the model list shows all tier margins in one row and includes losses in other tiers', async () => {
    const user = userEvent.setup()
    const row = {
      ...baseRow,
      snapshot_id: 'captured-a',
      binding_id: 'binding-a',
      tier_samples: [
        {
          input_tokens: 500,
          context_tokens: 500,
          local_tier: 'short',
          upstream_tier: 'base',
          revenue: 2,
          cost: 3,
          profit: -1,
          margin: -0.5,
          status: 'ready',
          reason: '',
        },
        {
          input_tokens: 1000,
          context_tokens: 1000,
          local_tier: 'long',
          upstream_tier: 'input > 500',
          revenue: 10,
          cost: 6,
          profit: 4,
          margin: 0.4,
          status: 'ready',
          reason: '',
        },
      ],
    }
    render(<ProfitPanel state={stateWithRows([row])} onSnapshot={vi.fn()} />)
    const route = screen.getByRole('row', { name: /model-a/ })
    expect(screen.getAllByRole('row', { name: /model-a|source-a/ })).toEqual([
      route,
    ])
    expect(route).toHaveTextContent('short · -50%')
    expect(route).toHaveTextContent('long · 40%')
    expect(route).not.toHaveTextContent('USD')
    expect(
      screen.getAllByRole('button', { name: 'Profit details' })
    ).toHaveLength(1)
    expect(
      screen.getByRole('region', { name: 'Scenario summary' })
    ).toHaveTextContent('Estimated gross profit (USD)4')
    expect(
      screen.getByRole('region', { name: 'Scenario summary' })
    ).toHaveTextContent('Loss-making routes1')
    await user.click(screen.getByRole('switch', { name: 'Losses only' }))
    expect(route).toBeVisible()
  })

  test('the group repricing action shares a wrapping header with the model title', () => {
    render(
      <ProfitPanel
        state={stateWithRows([baseRow])}
        onSave={vi.fn()}
        onSnapshot={vi.fn()}
      />
    )
    const models = within(
      screen.getByRole('region', { name: 'Models and estimated profit' })
    )
    const heading = models.getByRole('heading', {
      name: 'Models and estimated profit',
    })
    const header = heading.closest('header')
    expect(header).toHaveClass('flex-wrap')
    expect(header).toContainElement(
      models.getByRole('button', { name: /Automatic group repricing/ })
    )
  })

  test('model search and sorting share one row while the switches can wrap on narrow screens', () => {
    render(
      <ProfitPanel state={stateWithRows([baseRow])} onSnapshot={vi.fn()} />
    )
    const models = within(
      screen.getByRole('region', { name: 'Models and estimated profit' })
    )
    const search = models.getByRole('textbox', {
      name: 'Filter models or channels...',
    })
    const sort = models.getByRole('combobox', {
      name: 'Sort model comparisons',
    })
    const row = search.parentElement
    expect(row).toBe(sort.parentElement)
    expect(row).toHaveClass('grid', 'grid-cols-2', 'min-w-0', 'basis-full')
    expect(row?.parentElement).toHaveClass('flex-wrap')
    expect(models.getByRole('switch', { name: 'Losses only' })).toBeVisible()
    expect(
      models.getByRole('switch', { name: 'All collected upstream models' })
    ).toBeVisible()
  })

  test('evidence puts the timestamp above both action buttons and keeps the buttons on one line', () => {
    render(
      <ProfitPanel
        state={stateWithRows([
          {
            ...baseRow,
            snapshot_id: 'snapshot-a',
            binding_id: 'binding-a',
            captured_at: 1_795_325_169,
          },
        ])}
        onSnapshot={vi.fn()}
      />
    )
    const route = within(screen.getByRole('row', { name: /model-a/ }))
    const snapshot = route.getByRole('button', { name: 'View snapshot' })
    const details = route.getByRole('button', { name: 'Profit details' })
    const actions = snapshot.parentElement
    expect(actions).toBe(details.parentElement)
    expect(actions).toHaveClass('flex', 'flex-nowrap')
    expect(actions).not.toHaveClass('flex-wrap')
    expect(actions?.previousElementSibling).toHaveTextContent(
      /\d{4}-\d{2}-\d{2}/
    )
  })

  test('missing cost displays its reason and loss filtering excludes unknown routes', async () => {
    const user = userEvent.setup()
    render(
      <ProfitPanel
        state={stateWithRows([
          {
            ...baseRow,
            cost: null,
            profit: null,
            margin: null,
            reason: 'Unconfirmed price',
            tier_samples: [
              {
                input_tokens: 1_000,
                context_tokens: 1_000,
                upstream_tier: 'base',
                revenue: null,
                cost: null,
                profit: null,
                margin: null,
                status: 'pending',
                reason: 'Unconfirmed price',
              },
            ],
          },
          {
            ...baseRow,
            channel_id: 2,
            local_model: 'loss-model',
            cost: 12,
            profit: -2,
            margin: -0.2,
          },
        ])}
        onSnapshot={vi.fn()}
      />
    )
    const reason = screen.getByText('Unconfirmed price')
    expect(reason).toBeInTheDocument()
    expect(reason).toHaveClass('basis-full')
    expect(reason.previousElementSibling).toHaveTextContent('Base tier')
    await user.click(screen.getByRole('switch', { name: 'Losses only' }))
    expect(screen.queryByText('model-a')).not.toBeInTheDocument()
    expect(screen.getByText('loss-model')).toBeInTheDocument()
  })
  test('upstream sites show precise exchange rates before compact actions and stack with accounts on narrow screens', () => {
    const state = stateWithRows([])
    state.config.sites = [
      {
        id: 'usd',
        name: 'USD provider',
        origin: 'https://usd.example',
        allowed_origins: [],
        currency: 'USD',
        fx_rate: 7.123456789,
      },
      {
        id: 'small',
        name: 'Small rate',
        origin: 'https://small.example',
        allowed_origins: [],
        currency: 'JPY',
        fx_rate: 0.000123456789,
      },
    ]
    render(<SitesPanel state={state} onSave={vi.fn()} onRun={vi.fn()} />)
    const sites = screen.getByRole('region', { name: 'Upstream sites' })
    const accounts = screen.getByRole('region', { name: 'Upstream accounts' })

    expect(sites.nextElementSibling).toBe(accounts)
    expect(sites.parentElement).toHaveClass(
      'grid-cols-1',
      'xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]'
    )
    const table = within(sites).getByRole('table')
    expect(table).toBeVisible()
    expect(
      within(table)
        .getAllByRole('columnheader')
        .map((header) => header.textContent)
    ).toEqual(['Site name', 'Currency', 'Site exchange rate', 'Actions'])
    expect(within(table).getByText('7.123456789')).toBeVisible()
    expect(within(table).getByText('0.000123456789')).toBeVisible()
    const actions = within(table).getByRole('columnheader', { name: 'Actions' })
    expect(actions).toHaveClass('w-px')
    for (const button of within(table).getAllByRole('button', {
      name: 'Edit',
    })) {
      expect(button.parentElement).toHaveClass('w-max', 'flex-nowrap')
      expect(button.closest('td')).toHaveClass('w-px')
    }
    expect(within(accounts).getByRole('table')).toBeVisible()
  })

  test('upstream account balances retain captured fractional precision, signs and unknown values', () => {
    const state = stateWithRows([])
    state.config.accounts = [
      {
        id: 'account',
        site_id: 'site',
        name: 'Precision account',
        username: 'operator',
        external_id: '42',
        has_password: false,
        device_id: '',
        flow_id: '',
        interval_minutes: 0,
        enabled: true,
        purchase_factor: 1,
        fee_rate: 0,
        fee_bearer: 'self',
      },
    ]
    state.snapshots = [
      {
        id: 'snapshot',
        job_id: 'job',
        account_id: 'account',
        confirmed: true,
        complete: true,
        created_at: 100,
        data: {
          account_id: '42',
          groups: [],
          models: [],
          topups: [],
          warnings: [],
          balances: [
            { kind: 'wallet', amount: 4.000123456, currency: 'USD' },
            { kind: 'available', amount: -0.00022783, currency: 'CNY' },
            { kind: 'tiny', amount: 8.5123456789e-14, currency: 'JPY' },
            { kind: 'zero', amount: 0, currency: 'USD' },
            { kind: 'unknown', amount: null, currency: 'USD' },
          ],
        },
      },
    ]

    render(<SitesPanel state={state} onSave={vi.fn()} onRun={vi.fn()} />)

    const balances = screen.getByRole('cell', { name: /^wallet:/ })
    for (const [label, amount, currency] of [
      ['wallet', '4.000123456', 'USD'],
      ['available', '-0.00022783', 'CNY'],
      ['tiny', '0.000000000000085123456789', 'JPY'],
      ['zero', '0', 'USD'],
    ]) {
      const value = within(balances).getByText(amount, { selector: 'strong' })
      expect(value).toBeVisible()
      expect(value).toHaveClass('text-base!', 'font-semibold!')
      expect(value.closest('p')).toHaveTextContent(
        `${label}: ${amount} ${currency}`
      )
    }
    expect(balances).toHaveTextContent('unknown: — USD')
    expect(within(balances).queryByText('—', { selector: 'strong' })).toBeNull()
  })

  test.each([false, true])(
    'all models with estimates=%s shows labeled unconnected inventory without changing scenario totals',
    async (estimated) => {
      const user = userEvent.setup()
      const state = stateWithRows([
        baseRow,
        {
          ...baseRow,
          estimated,
          price_source: estimated ? estimateSource : undefined,
          channel_id: 2,
        },
      ])
      state.config.accounts = [
        {
          id: 'account-a',
          site_id: 'site-a',
          name: 'Account A',
          username: 'a',
          external_id: '',
          has_password: true,
          device_id: '',
          flow_id: '',
          interval_minutes: 0,
          enabled: true,
          purchase_factor: 1,
          fee_rate: 0,
          fee_bearer: 'self',
        },
      ]
      state.snapshots = [
        {
          id: 'snapshot',
          job_id: 'job',
          account_id: 'account-a',
          confirmed: true,
          created_at: 100,
          complete: true,
          data: {
            account_id: 'a',
            groups: [],
            balances: [{ amount: 60, currency: 'USD', kind: 'wallet' }],
            models: [
              {
                name: 'unconnected-model',
                group: 'base',
                currency: 'USD',
                billing_unit: 'token',
                token_unit: 1e6,
                input: 1,
                output: 2,
                cache_read: null,
                cache_write: null,
                request_price: null,
                includes_group: true,
                notes: '',
              },
            ],
            topups: [],
            warnings: [],
          },
        },
      ]
      state.snapshots[0].data.groups = [
        { name: 'base', display_name: 'Standard plan', ratio: 0.5 },
      ]
      const profit = render(<ProfitPanel state={state} onSnapshot={vi.fn()} />)
      expect(screen.queryByText(/60 USD/)).not.toBeInTheDocument()
      expect(
        screen.getByRole('button', { name: /base \(Standard plan\)/ })
      ).toBeVisible()
      await user.click(
        screen.getByRole('switch', {
          name: 'All collected upstream models',
        })
      )
      const unconnected = screen.getByRole('row', { name: /unconnected-model/ })
      expect(
        within(unconnected).queryByText('Official price estimate')
      ).not.toBeInTheDocument()
      expect(
        screen.getByRole('heading', {
          name: 'Collected models not connected to this local group',
        })
      ).toBeVisible()
      expect(screen.getByText('unconnected-model')).toBeInTheDocument()
      expect(
        screen.getByText('Not connected; excluded from profit totals')
      ).toBeInTheDocument()
      expect(
        screen.getByRole('region', { name: 'Scenario summary' })
      ).toHaveTextContent('Scenario net revenue (USD)20')
      profit.unmount()
      const confirmed = state.snapshots[0]
      state.snapshots.push({
        ...confirmed,
        id: 'partial-newer',
        confirmed: false,
        created_at: 200,
        data: {
          ...confirmed.data,
          balances: [{ amount: 999, currency: 'USD', kind: 'wallet' }],
        },
      })
      render(<SitesPanel state={state} onSave={vi.fn()} onRun={vi.fn()} />)
      const account = screen
        .getByRole('cell', { name: /^Account A · a$/ })
        .closest('tr')
      if (!account) throw new Error('Missing upstream account row')
      expect(
        within(account).getByRole('cell', { name: /wallet.*60 USD/ })
      ).toBeVisible()
      expect(account).not.toHaveTextContent('999')
    }
  )
})
