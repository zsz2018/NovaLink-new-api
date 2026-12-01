import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterContextProvider,
} from '@tanstack/react-router'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, type InternalAxiosRequestConfig } from 'axios'
import { afterAll, afterEach, beforeAll, beforeEach, expect, it } from 'vitest'

import type { ReferralMode } from '@/features/referrals/types'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { CreditConfigForm } from '../components/config-panel'
import type {
  CommissionCutoverPreview,
  CommissionCutoverStatus,
  ReferralModeHistoryPage,
} from '../types'
import { configPreview, creditConfig } from './fixtures'

const getAnimationsDescriptor = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'getAnimations'
)
beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'getAnimations', {
    configurable: true,
    value: () => [],
  })
})
afterAll(() => {
  if (getAnimationsDescriptor) {
    Object.defineProperty(
      HTMLElement.prototype,
      'getAnimations',
      getAnimationsDescriptor
    )
  } else {
    Reflect.deleteProperty(HTMLElement.prototype, 'getAnimations')
  }
})

const originalAdapter = api.defaults.adapter
const clients: QueryClient[] = []
let requests: InternalAxiosRequestConfig[]
let historyRequests: InternalAxiosRequestConfig[]
let historyPage: ReferralModeHistoryPage
let olderHistoryPage: ReferralModeHistoryPage
let historyAfterSave: ReferralModeHistoryPage | undefined
let historyFailure: string
let previewFailure: string
let saveFailure: string
let previewData: ReturnType<typeof configPreview>
let waitForNextPreviewPage: Promise<void> | undefined
let saveConflict: string
let latestPolicy: ReturnType<typeof creditConfig> | undefined
const staleMessage =
  'Commission settlement preview changed or expired; preview again'
const cutover: CommissionCutoverPreview = {
  from_mode: 'off',
  to_mode: 'purchase',
  eligible_lot_count: 1,
  inviter_count: 1,
  scheduled_quota: 100_000,
  first_due_at: 1760003600,
  last_due_at: 1760003600,
  blocking_hold_count: 0,
  excluded_cashback_count: 2,
  items: [
    {
      lot_id: 42,
      principal: 500_000,
      percentage: 20,
      quota: 100_000,
      delay_seconds: 3600,
      due_at: 1760003600,
    },
  ],
  token: 'reviewed-cutover',
}
beforeEach(() => {
  requests = []
  historyRequests = []
  historyPage = { items: [] }
  olderHistoryPage = { items: [] }
  historyAfterSave = undefined
  historyFailure = ''
  previewFailure = ''
  saveFailure = ''
  previewData = configPreview()
  waitForNextPreviewPage = undefined
  saveConflict = ''
  latestPolicy = undefined
  useAuthStore.getState().auth.setBundle({
    access_token: 'test-access-token',
    token_type: 'Bearer',
    access_expires_at: 9999999999,
    user: { id: 1, username: 'root', role: 100 },
    session: {
      sid: 'test-session',
      current: true,
      login_method: 'password',
      ip: '',
      user_agent: '',
      created_at: 1760000000,
      last_active_at: 1760000000,
      expires_at: 9999999999,
    },
  })
  api.defaults.adapter = async (config) => {
    if (config.url?.endsWith('/config/referral-mode-history')) {
      historyRequests.push(config)
      return {
        data: {
          success: !historyFailure,
          message: historyFailure,
          data: config.params?.before_version ? olderHistoryPage : historyPage,
        },
        status: 200,
        statusText: 'OK',
        headers: {},
        config,
      }
    }
    requests.push(config)
    let data: unknown
    let message = ''
    const scope = 'admin.user.credit_config'
    if (config.url?.endsWith('/config/preview')) {
      data = previewData
      if (config.params.p === 2 && previewData.commission_cutover) {
        await waitForNextPreviewPage
        data = {
          ...previewData,
          commission_cutover: {
            ...previewData.commission_cutover,
            items: [{ ...cutover.items[0], lot_id: 43 }],
            token: 'page-two-cutover',
          },
        }
      }
      message = previewFailure
    } else if (config.url?.endsWith('/operations/verification')) {
      data = { scope, context: { version: 7, policy_hash: 'reviewed-config' } }
    } else if (config.url === '/api/verify/methods') {
      data = {
        scope,
        methods: [{ method: 'session', available: true }],
        oauth_providers: [],
        password_encryption_enabled: false,
      }
    } else if (config.url === '/api/verify') {
      data = {
        scope,
        method: 'session',
        proof_token: 'config-proof',
        expires_at: 9999999999,
      }
    } else if (config.url?.endsWith('/operations/config')) {
      message = saveFailure
      if (config.method === 'get') {
        data = {
          ...latestPolicy,
          commission_basis: 'off',
        }
      } else if (saveConflict) {
        const conflictMessage =
          saveConflict === 'user_credit_config_conflict'
            ? 'user credit configuration changed; reload before saving'
            : staleMessage
        throw new AxiosError(
          conflictMessage,
          'ERR_BAD_REQUEST',
          config,
          undefined,
          {
            status: 409,
            statusText: 'Conflict',
            headers: {},
            config,
            data: {
              success: false,
              message: conflictMessage,
              code: saveConflict,
            },
          }
        )
      }
      if (config.method === 'put' && !message && historyAfterSave) {
        historyPage = historyAfterSave
      }
    } else throw new Error(`Unexpected request ${config.url}`)
    return {
      data: { success: !message, message, data },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }
  }
})
afterEach(() => {
  for (const client of clients) client.clear()
  clients.length = 0
  api.defaults.adapter = originalAdapter
  useAuthStore.getState().auth.reset()
})

function renderForm(
  config = creditConfig(),
  commissionBasis?: ReferralMode,
  annualLevelsEnabled?: boolean,
  commissionCutover?: CommissionCutoverStatus
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  const router = createRouter({
    routeTree: createRootRoute(),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  return render(
    <QueryClientProvider client={client}>
      <RouterContextProvider router={router}>
        <CreditConfigForm
          config={config}
          commissionBasis={commissionBasis}
          annualLevelsEnabled={annualLevelsEnabled}
          commissionCutover={commissionCutover}
        />
      </RouterContextProvider>
    </QueryClientProvider>
  )
}

it('groups level fields in one locally scrolling table and fits rule fields to their card width', () => {
  renderForm()
  const table = screen.getByRole('table', { name: 'User levels' })
  expect(table).toHaveClass('table-fixed', 'min-w-[60rem]')
  expect(table.closest('[data-slot="table-container"]')).toHaveClass(
    'overflow-x-auto'
  )
  expect(screen.getByLabelText('Level name').closest('table')).toBe(table)
  expect(
    screen.getByLabelText('Qualifying top-up amount (USD)').closest('table')
  ).toBe(table)
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  for (const label of ['Enable level benefits', 'Fixed reward (USD)']) {
    for (const field of screen.getAllByLabelText(label)) {
      expect(field.closest('[data-slot="card-content"]')).toHaveClass(
        'min-w-0',
        'grid-cols-[repeat(auto-fit,minmax(min(100%,15rem),1fr))]'
      )
    }
  }
})

it('keeps table fields accessibly labelled and preserves drafts across configuration sections', () => {
  renderForm()
  for (const label of [
    'Level ID',
    'Commission rate (0–100)',
    'Commission settlement delay (minutes)',
  ]) {
    const field = screen.getByLabelText(label)
    const item = field.closest('[data-slot="form-item"]')
    expect(item).not.toHaveClass('row-span-3', 'grid-rows-subgrid')
    expect(item?.querySelector('label')).toHaveClass('sr-only')
  }
  const levelName = screen.getByLabelText('Level name')
  const levels = screen.getByRole('region', { name: 'User levels' })
  expect(within(levels).getByLabelText('Commission rate (0–100)')).toBeVisible()
  expect(
    within(levels).getByLabelText('Qualifying top-up amount (USD)')
  ).toBeVisible()
  expect(levelName.closest('[data-slot="scroll-area"]')).toBeNull()
  expect(levelName.closest('tbody')).toHaveClass('[&>tr]:h-auto', '[&_td]:py-2')
  fireEvent.change(levelName, { target: { value: 'Retained draft' } })
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const rule = within(
    screen.getByRole('region', { name: 'First purchase reward' })
  ).getByLabelText('Payout delay (minutes)')
  expect(rule.closest('[data-slot="scroll-area"]')).toBeNull()
  fireEvent.click(screen.getByRole('tab', { name: 'User levels' }))
  expect(screen.getByLabelText('Level name')).toHaveValue('Retained draft')
})

it('keeps long level names editable and their remove actions within the same table row', () => {
  const config = creditConfig()
  const longName = 'LongUnbrokenLevelName'.repeat(5)
  config.levels[0].name = longName
  renderForm(config)
  const name = screen.getByRole('textbox', { name: 'Level name' })
  expect(name).toHaveValue(longName)
  const remove = screen.getByRole('button', {
    name: `Remove level ${longName}`,
  })
  expect(remove.closest('tr')).toBe(name.closest('tr'))
  expect(remove).toHaveClass('w-full', 'min-w-0', 'whitespace-normal')
})

it('keeps policy actions and field controls shrinkable with wrapping labels and errors', async () => {
  renderForm()
  const tabs = screen.getByRole('tablist', {
    name: 'Level configuration sections',
  })
  const actions = screen.getByRole('button', {
    name: 'Review and save policy',
  }).parentElement
  expect(actions?.parentElement).toContainElement(tabs)
  expect(actions?.parentElement).toHaveClass('flex-wrap', 'sticky', 'top-0')
  expect(actions).toHaveClass(
    'flex-wrap',
    'justify-end',
    '[&_button]:whitespace-normal'
  )
  const activePanel = screen.getByRole('tabpanel', { name: 'User levels' })
  expect(
    (actions?.compareDocumentPosition(activePanel) ?? 0) &
      Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  for (const name of [
    'Preview impact',
    'Reset changes',
    'Review and save policy',
  ]) {
    expect(actions).toContainElement(screen.getByRole('button', { name }))
  }
  const name = screen.getByLabelText('Level name')
  expect(name).toHaveClass('w-full', 'min-w-0')
  fireEvent.change(name, { target: { value: '' } })
  fireEvent.click(
    screen.getByRole('button', { name: 'Review and save policy' })
  )
  const error = await screen.findByText('Required')
  expect(error).toHaveClass('min-w-0', '[overflow-wrap:anywhere]')
  expect(name).toHaveAccessibleDescription('Required')
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  expect(
    screen
      .getByRole('switch', { name: 'Enable level benefits' })
      .closest('[data-slot="form-item"]')
  ).toHaveClass('grid-cols-[minmax(0,1fr)_auto]', 'items-center')
  expect(
    screen.queryByLabelText('Excluded redemption batches')
  ).not.toBeInTheDocument()
})

it('wraps long preview names and notes inside fixed tables and uses a local dialog container', async () => {
  const longName = 'LongUnbrokenPreviewLevel'.repeat(6)
  previewData.levels[0].name = longName
  previewData.notes = ['LongUnbrokenPreviewNote'.repeat(8)]
  renderForm()
  fireEvent.change(screen.getByLabelText('Level name'), {
    target: { value: 'Changed' },
  })
  fireEvent.click(
    screen.getByRole('button', { name: 'Review and save policy' })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Save level and reward policy',
  })
  const distribution = await within(dialog).findByRole('table', {
    name: 'Estimated level distribution',
  })
  const preview = within(dialog).getByRole('region', {
    name: 'Policy impact preview',
  })
  expect(preview).toHaveClass('@container/policy-preview', 'min-w-0')
  expect(
    distribution.closest('[data-slot="table-container"]')?.parentElement
      ?.parentElement
  ).toHaveClass('grid-cols-1', '@3xl/policy-preview:grid-cols-2')
  for (const table of within(preview).getAllByRole('table')) {
    expect(table).toHaveClass('table-fixed')
    for (const header of within(table).getAllByRole('columnheader')) {
      expect(header).toHaveClass(
        'whitespace-normal',
        '[overflow-wrap:anywhere]'
      )
    }
  }
  expect(within(distribution).getByText(longName)).toHaveClass(
    'block',
    'whitespace-normal',
    '[overflow-wrap:anywhere]'
  )
  expect(within(preview).getByText(previewData.notes[0])).toHaveClass(
    '[overflow-wrap:anywhere]'
  )
  const save = within(dialog).getByRole('button', { name: 'Verify and save' })
  expect(save.parentElement).toHaveClass(
    'grid-cols-[repeat(auto-fit,minmax(min(100%,12rem),1fr))]'
  )
  for (const button of [
    save,
    within(dialog).getByRole('button', { name: 'Cancel' }),
  ]) {
    expect(button).toHaveClass(
      'w-full',
      'h-auto',
      'min-w-0',
      'whitespace-normal'
    )
  }
})

it('adds and removes credit levels while keeping the base level', async () => {
  renderForm()
  expect(
    screen.getByRole('button', { name: 'Remove level Basic' })
  ).toBeDisabled()
  fireEvent.click(screen.getByRole('button', { name: 'Add user level' }))
  expect(
    await screen.findByRole('button', { name: 'Remove level New level' })
  ).toBeEnabled()
  fireEvent.click(
    screen.getByRole('button', { name: 'Remove level New level' })
  )
  expect(
    screen.queryByRole('button', { name: 'Remove level New level' })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Remove level Basic' })
  ).toBeDisabled()
})

it('groups withdrawal switches, amount limits and presets in reading order', async () => {
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const policy = screen.getByRole('region', { name: 'Withdrawal policy' })
  const fields = within(policy)
  const enable = fields.getByRole('switch', { name: 'Enable withdrawals' })
  const custom = fields.getByRole('switch', {
    name: 'Custom withdrawal amounts',
  })
  const min = fields.getByLabelText('Minimum withdrawal amount (USD)')
  const max = fields.getByLabelText('Maximum withdrawal amount (USD)')
  const presets = fields.getByRole('region', { name: 'Withdrawal presets' })
  const columns = presets.parentElement?.children
  expect(columns).toHaveLength(3)
  expect(columns?.[0]).toContainElement(enable)
  expect(columns?.[0]).toContainElement(custom)
  expect(columns?.[1]).toContainElement(min)
  expect(columns?.[1]).toContainElement(max)
  expect(columns?.[2]).toBe(presets)
  expect(enable.compareDocumentPosition(custom)).toBe(
    Node.DOCUMENT_POSITION_FOLLOWING
  )
  expect(min.compareDocumentPosition(max)).toBe(
    Node.DOCUMENT_POSITION_FOLLOWING
  )

  const user = userEvent.setup()
  enable.focus()
  await user.keyboard(' ')
  expect(enable).toBeChecked()
  await user.tab()
  expect(custom).toHaveFocus()
  await user.tab()
  expect(min).toHaveFocus()
})

it('collapses the empty helper row for policy switches', () => {
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const rules = screen.getByRole('tabpanel', { name: 'Reward rules' })
  for (const toggle of within(rules).getAllByRole('switch')) {
    const row = toggle.closest('[data-slot="form-item"]')
    const helper = row?.lastElementChild
    expect(helper).toBeEmptyDOMElement()
    expect(helper).toHaveClass('empty:hidden')
  }
})

it('shows the withdrawal quote and currency link only in the policy review', async () => {
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  expect(
    screen.queryByRole('region', { name: 'Read-only CNY quote preview' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('link', { name: 'Currency & Display' })
  ).not.toBeInTheDocument()

  fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Policy impact preview',
  })
  const quote = within(dialog).getByRole('region', {
    name: 'Read-only CNY quote preview',
  })
  const link = within(quote).getByRole('link', { name: 'Currency & Display' })
  expect(link).toHaveAttribute('href', '/system-settings/billing/currency')
  expect(link).toHaveAttribute('target', '_blank')
  expect(link).toHaveAttribute('rel', 'noopener noreferrer')
})

it('shows only the history empty state when no referral mode changes are recorded', async () => {
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const history = screen.getByRole('region', { name: 'Referral mode history' })
  expect(await within(history).findByText('No records')).toBeVisible()
  expect(
    within(history).queryByText(
      'Only recorded or verifiable published mode changes are shown.'
    )
  ).not.toBeInTheDocument()
  expect(
    screen.queryByLabelText('Cashback effective from (Unix seconds)')
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText('Saved referral mode effective time')
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText('No mode change time recorded')
  ).not.toBeInTheDocument()
})

it('shows the saved referral mode time once in the published history', async () => {
  const effectiveAt = 1760000000
  const config = creditConfig()
  config.referral = {
    ...config.referral,
    mode: 'purchase',
    mode_effective_from: effectiveAt,
  }
  historyPage = {
    items: [
      {
        config_version: config.version,
        from_mode: 'off',
        to_mode: 'purchase',
        effective_at: effectiveAt,
      },
    ],
  }
  renderForm(config)
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))

  const history = screen.getByRole('region', { name: 'Referral mode history' })
  const timestamp = await within(history).findByRole('time')
  expect(timestamp).toBeVisible()
  expect(timestamp).toHaveAttribute('datetime', '2025-10-09T08:53:20.000Z')
  expect(screen.getAllByText(timestamp.textContent ?? '')).toHaveLength(1)
  expect(
    screen.queryByText('Saved referral mode effective time')
  ).not.toBeInTheDocument()
})

it.each([
  {
    mode: 'purchase',
    label: 'Top-up commission',
    switchLabel: 'Enable top-up commission',
    firstRule:
      'Top-up commission is earned when an invitee’s eligible top-up is credited, at the inviter’s commission rate at that time',
  },
  {
    mode: 'consumption',
    label: 'Consumption commission',
    switchLabel: 'Enable consumption commission',
    firstRule:
      'Consumption commission is earned when an invitee spends eligible top-up funds, at the rate locked in by the inviter’s level when the top-up was credited',
  },
] as const)(
  'shows $label rules only in its help tooltip without toggling the switch',
  async ({ mode, label, switchLabel, firstRule }) => {
    const config = creditConfig()
    config.referral = { mode, enabled: false, effective_from: 0 }
    renderForm(config)
    const user = userEvent.setup()
    await user.click(screen.getByRole('tab', { name: 'Reward rules' }))
    const help = screen.getByRole('button', { name: `Details for ${label}` })
    const modeSwitch = screen.getByRole('switch', { name: switchLabel })
    const exclusiveRule =
      'Enable either top-up commission or consumption commission, or turn both off'
    expect(screen.queryByText(exclusiveRule)).not.toBeInTheDocument()
    expect(screen.queryByText(firstRule)).not.toBeInTheDocument()
    expect(
      screen.queryByText(/Every real external wallet payment/)
    ).not.toBeInTheDocument()
    await user.hover(help)
    const tooltip = await screen.findByRole('tooltip')
    const rules = within(tooltip).getAllByRole('listitem')
    expect(rules).toHaveLength(3)
    expect(rules[0]).toHaveTextContent(firstRule)
    expect(rules[1]).toHaveTextContent(
      'The top-up that triggers a level upgrade keeps the pre-upgrade commission rate'
    )
    expect(rules[2]).toHaveTextContent(exclusiveRule)
    await user.unhover(help)
    act(() => modeSwitch.focus())
    await user.tab({ shift: true })
    expect(help).toHaveFocus()
    expect(await screen.findByRole('tooltip')).toBeVisible()
    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(screen.queryByRole('tooltip')).not.toBeInTheDocument()
    )
    expect(modeSwitch).toBeChecked()
  }
)

it('switches between exclusive referral rules and saves an explicit off mode', async () => {
  const config = creditConfig()
  config.referral = { mode: 'purchase', enabled: false, effective_from: 0 }
  renderForm(config)
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const history = screen.getByRole('region', { name: 'Referral mode history' })
  await within(history).findByText('No records')
  historyAfterSave = {
    items: [
      {
        config_version: 8,
        from_mode: 'purchase',
        to_mode: 'off',
        effective_at: 1760000000,
      },
    ],
  }
  const purchase = screen.getByRole('switch', {
    name: 'Enable top-up commission',
  })
  const consumption = screen.getByRole('switch', {
    name: 'Enable consumption commission',
  })
  expect(purchase).toBeChecked()
  expect(consumption).not.toBeChecked()
  fireEvent.click(consumption)
  expect(purchase).not.toBeChecked()
  expect(consumption).toBeChecked()
  fireEvent.click(purchase)
  expect(purchase).toBeChecked()
  expect(consumption).not.toBeChecked()
  fireEvent.click(purchase)
  expect(purchase).not.toBeChecked()
  expect(consumption).not.toBeChecked()
  expect(
    screen.queryByRole('button', {
      name: 'View level rates and settlement delays',
    })
  ).not.toBeInTheDocument()
  fireEvent.click(
    screen.getByRole('button', { name: 'Review and save policy' })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Save level and reward policy',
  })
  await within(dialog).findByRole('table', { name: 'Estimated policy changes' })
  expect(historyRequests).toHaveLength(1)
  fireEvent.click(
    within(dialog).getByRole('button', { name: 'Verify and save' })
  )
  await waitFor(() =>
    expect(
      requests.some((request) => request.url?.endsWith('/operations/config'))
    ).toBe(true)
  )
  const preview = requests.find((request) =>
    request.url?.endsWith('/config/preview')
  )
  const write = requests.find((request) =>
    request.url?.endsWith('/operations/config')
  )
  expect(JSON.parse(preview?.data).referral).toEqual({
    mode: 'off',
    effective_from: 0,
  })
  expect(JSON.parse(write?.data).referral).toEqual({
    mode: 'off',
    effective_from: 0,
  })
  expect(
    await within(history).findByText('Top-up commission → Off')
  ).toBeInTheDocument()
  expect(historyRequests).toHaveLength(2)
})

it('loads older published changes by version and retries the same cursor on failure', async () => {
  historyPage = {
    items: [
      {
        config_version: 7,
        from_mode: 'consumption',
        to_mode: 'off',
        effective_at: 1760000000,
        actor_name: 'root',
      },
    ],
    next_before_version: 7,
  }
  olderHistoryPage = {
    items: [
      {
        config_version: 6,
        from_mode: 'purchase',
        to_mode: 'consumption',
        effective_at: 1760000000,
        actor_id: 4,
      },
    ],
  }
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const history = screen.getByRole('region', { name: 'Referral mode history' })
  expect(
    await within(history).findByText('Consumption commission → Off')
  ).toBeVisible()
  expect(within(history).getByText('root')).toBeVisible()
  expect(historyRequests[0].params).toBeUndefined()
  historyFailure = 'Invalid referral mode history cursor'
  fireEvent.click(
    within(history).getByRole('button', { name: 'Load more changes' })
  )
  expect(await within(history).findByText(historyFailure)).toBeVisible()
  expect(within(history).getByText('Policy version 7')).toBeVisible()
  historyFailure = ''
  fireEvent.click(within(history).getByRole('button', { name: 'Retry' }))
  expect(await within(history).findByText('Policy version 6')).toBeVisible()
  expect(within(history).getByText('Operator ID 4')).toBeVisible()
  expect(historyRequests.slice(1).map((request) => request.params)).toEqual([
    { before_version: 7 },
    { before_version: 7 },
  ])
})

it('allows both modes to be drafted without a manual wallet setup', () => {
  renderForm(creditConfig(), 'off')
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const purchase = screen.getByRole('switch', {
    name: 'Enable top-up commission',
  })
  const consumption = screen.getByRole('switch', {
    name: 'Enable consumption commission',
  })
  expect(consumption).not.toHaveAttribute('aria-disabled', 'true')
  fireEvent.click(consumption)
  expect(consumption).toBeChecked()
  fireEvent.click(purchase)
  expect(purchase).toBeChecked()
  expect(
    screen.queryByRole('button', {
      name: 'View level rates and settlement delays',
    })
  ).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('tab', { name: 'User levels' }))
  expect(screen.getByRole('tab', { name: 'User levels' })).toHaveAttribute(
    'aria-selected',
    'true'
  )
})

it('adds unique sorted USD presets with Enter and removes the selected amount', () => {
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const presets = screen.getByRole('region', { name: 'Withdrawal presets' })
  const input = within(presets).getByLabelText('Add amount (USD)')
  input.focus()
  for (const amount of ['2.5', '1.5', '2.5']) {
    fireEvent.change(input, { target: { value: amount } })
    fireEvent.keyDown(input, { key: 'Enter' })
  }
  expect(input).toHaveFocus()
  expect(
    within(presets)
      .getAllByRole('listitem')
      .map((item) => item.textContent)
  ).toEqual(['$1', '$1.5', '$2.5'])
  fireEvent.click(
    within(presets).getByRole('button', { name: 'Remove amount $1.5' })
  )
  expect(
    within(presets)
      .getAllByRole('listitem')
      .map((item) => item.textContent)
  ).toEqual(['$1', '$2.5'])
  expect(requests).toHaveLength(0)
})

it('shows the preset capacity and flags presets above a revised maximum', () => {
  const config = creditConfig()
  config.withdrawal.amount_options = Array.from(
    { length: 32 },
    (_, index) => (index + 1) * 500_000
  )
  renderForm(config)
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const presets = screen.getByRole('region', { name: 'Withdrawal presets' })
  const input = within(presets).getByLabelText('Add amount (USD)')
  expect(
    within(presets).getByText('You can configure up to 32 withdrawal presets')
  ).toBeVisible()
  fireEvent.change(input, { target: { value: '33' } })
  expect(within(presets).getByRole('button', { name: 'Add' })).toBeDisabled()
  fireEvent.change(screen.getByLabelText('Maximum withdrawal amount (USD)'), {
    target: { value: '2' },
  })
  expect(
    within(presets).getAllByText(
      'Withdrawal presets must be unique and within the configured limits'
    )
  ).toHaveLength(2)
  expect(input).toHaveAttribute('aria-invalid', 'true')
})

it('places the four reward rules in the same responsive grid and reading order', () => {
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const referral = screen.getByRole('region', {
    name: 'Referral earnings policy',
  })
  const withdrawal = screen.getByRole('region', { name: 'Withdrawal policy' })
  const firstPurchase = screen.getByRole('region', {
    name: 'First purchase reward',
  })
  const subscription = screen.getByRole('region', {
    name: 'Subscription reward',
  })
  const grid = referral.parentElement
  expect([...(grid?.children ?? [])]).toEqual([
    referral,
    withdrawal,
    firstPurchase,
    subscription,
  ])
  expect(grid).toHaveClass(
    'grid-cols-1',
    '@min-[44rem]/reward-rules:grid-cols-2',
    '@min-[80rem]/reward-rules:grid-cols-4'
  )
  expect(grid?.parentElement).toHaveClass('@container/reward-rules')
  expect(grid).not.toContainElement(
    screen.getByRole('switch', { name: 'Enable level benefits' })
  )
  expect(
    within(firstPurchase).getByLabelText('Payout delay (minutes)')
  ).toHaveValue(5)
  expect(
    within(subscription).getByLabelText('Payout delay (minutes)')
  ).toHaveValue(5)
  expect(
    screen.queryByRole('switch', { name: 'Enable invitation rewards' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByLabelText('Invitation reward delay (minutes)')
  ).not.toBeInTheDocument()
})

it('sizes referral history and withdrawal groups to their own cards', () => {
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const referral = screen.getByRole('region', {
    name: 'Referral earnings policy',
  })
  const withdrawal = screen.getByRole('region', { name: 'Withdrawal policy' })
  expect(referral).toHaveClass('@container/referral-policy')
  expect(withdrawal).toHaveClass('@container/withdrawal-policy')
  expect(
    within(referral).getByRole('region', { name: 'Referral mode history' })
      .parentElement
  ).toHaveClass(
    'grid-cols-1',
    '@min-[36rem]/referral-policy:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]'
  )
  expect(
    within(withdrawal).getByRole('region', { name: 'Withdrawal presets' })
      .parentElement
  ).toHaveClass('grid-cols-1', '@min-[40rem]/withdrawal-policy:grid-cols-3')
  expect(
    within(withdrawal).queryByText(
      /Withdrawals use the site-wide USDExchangeRate/
    )
  ).not.toBeInTheDocument()
})

it('preserves an untouched legacy delay while sending edited minutes as seconds', async () => {
  const config = creditConfig()
  config.first_purchase.delay_seconds = 73
  renderForm(config)
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  expect(
    within(
      screen.getByRole('region', { name: 'First purchase reward' })
    ).getByLabelText('Payout delay (minutes)')
  ).toHaveAccessibleDescription(/1 min.*13 sec/)
  fireEvent.change(
    within(
      screen.getByRole('region', { name: 'Subscription reward' })
    ).getByLabelText('Payout delay (minutes)'),
    { target: { value: '2' } }
  )
  fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
  await screen.findByRole('table', { name: 'Estimated level distribution' })
  const preview = requests.find((request) =>
    request.url?.endsWith('/config/preview')
  )
  expect(JSON.parse(preview?.data).first_purchase.delay_seconds).toBe(73)
  expect(JSON.parse(preview?.data).subscription.delay_seconds).toBe(120)
})

it('rejects fractional edits even when their seconds match a saved legacy delay', async () => {
  const config = creditConfig()
  config.first_purchase.delay_seconds = 90
  renderForm(config)
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const input = within(
    screen.getByRole('region', { name: 'First purchase reward' })
  ).getByLabelText('Payout delay (minutes)')
  fireEvent.change(input, { target: { value: '1.5' } })
  fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
  expect(
    await screen.findByText('Use whole minutes for new or changed delays')
  ).toBeVisible()
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(requests).toHaveLength(0)
})

it.each(['off', 'purchase', 'consumption'] as const)(
  'shows a fixed zero base-level recharge amount in %s mode',
  (mode) => {
    renderForm(creditConfig(), mode, mode === 'consumption')
    expect(
      screen.queryByLabelText('Minimum invited purchasers')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByLabelText('Minimum invited purchase quota')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('region', { name: 'Upgrade requirements' })
    ).not.toBeInTheDocument()
    const amount = screen.getByLabelText(
      mode === 'consumption'
        ? 'Contribution required for upgrade (USD)'
        : 'Qualifying top-up amount (USD)'
    )
    expect(amount).toHaveValue(0)
    expect(amount).toHaveAttribute('readonly')
    expect(screen.getByLabelText('Commission rate (0–100)')).toBeVisible()
    expect(
      screen.getByLabelText('Commission settlement delay (minutes)')
    ).toBeVisible()
  }
)

it('previews the complete changed policy without requesting a proof or saving', async () => {
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  fireEvent.change(
    within(
      screen.getByRole('region', { name: 'First purchase reward' })
    ).getByLabelText('Payout delay (minutes)'),
    { target: { value: '35' } }
  )
  fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Policy impact preview',
  })
  expect(
    await within(dialog).findByRole('table', {
      name: 'Estimated policy changes',
    })
  ).toBeVisible()
  const preview = requests.find((request) =>
    request.url?.endsWith('/config/preview')
  )
  expect(preview).toBeDefined()
  const submittedPolicy = JSON.parse(preview?.data ?? '{}')
  expect(submittedPolicy.first_purchase.delay_seconds).toBe(2100)
  expect(submittedPolicy).not.toHaveProperty('reward_control')
  expect(
    requests.some((request) =>
      request.url?.endsWith('/operations/verification')
    )
  ).toBe(false)
  expect(
    requests.some((request) => request.url?.endsWith('/operations/config'))
  ).toBe(false)
})

it('requires preview before saving and binds the unchanged complete policy to proof', async () => {
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  fireEvent.change(
    within(
      screen.getByRole('region', { name: 'First purchase reward' })
    ).getByLabelText('Payout delay (minutes)'),
    { target: { value: '35' } }
  )
  fireEvent.click(
    screen.getByRole('button', { name: 'Review and save policy' })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Save level and reward policy',
  })
  await within(dialog).findByRole('table', { name: 'Estimated policy changes' })
  fireEvent.click(
    within(dialog).getByRole('button', { name: 'Verify and save' })
  )
  await waitFor(() =>
    expect(
      requests.some((request) => request.url?.endsWith('/operations/config'))
    ).toBe(true)
  )
  const verification = requests.find((request) =>
    request.url?.endsWith('/operations/verification')
  )
  const write = requests.find((request) =>
    request.url?.endsWith('/operations/config')
  )
  expect(verification).toBeDefined()
  expect(write).toBeDefined()
  expect(JSON.parse(verification?.data ?? '{}')).toEqual({
    kind: 'config',
    config: JSON.parse(write?.data ?? '{}'),
  })
})

it('keeps the changed policy open when preview fails', async () => {
  previewFailure = 'Policy preview unavailable'
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const delay = within(
    screen.getByRole('region', { name: 'First purchase reward' })
  ).getByLabelText('Payout delay (minutes)')
  fireEvent.change(delay, { target: { value: '35' } })
  fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
  expect(await screen.findByText(previewFailure)).toBeVisible()
  expect(delay).toHaveValue(35)
})

it('preserves policy form values and the review when a protected save fails', async () => {
  saveFailure = 'Policy version changed'
  renderForm()
  fireEvent.change(screen.getByLabelText('Level name'), {
    target: { value: 'Reviewed name' },
  })
  fireEvent.click(
    screen.getByRole('button', { name: 'Review and save policy' })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Save level and reward policy',
  })
  await within(dialog).findByRole('table', { name: 'Estimated policy changes' })
  fireEvent.click(
    within(dialog).getByRole('button', { name: 'Verify and save' })
  )
  expect(await within(dialog).findByRole('alert')).toHaveTextContent(
    saveFailure
  )
  expect(screen.getByLabelText('Level name')).toHaveValue('Reviewed name')
})

it('allows read-only administrators to preview the persisted policy without enabling editing', async () => {
  useAuthStore.getState().auth.setUser({ id: 2, username: 'admin', role: 10 })
  renderForm()
  fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Policy impact preview',
  })
  expect(
    await within(dialog).findByRole('table', {
      name: 'Estimated level distribution',
    })
  ).toBeVisible()
  expect(
    within(dialog).queryByRole('button', { name: 'Verify and save' })
  ).not.toBeInTheDocument()
  expect(
    requests.filter((request) => request.url?.endsWith('/config/preview'))
  ).toHaveLength(1)
})

it('disables policy editing while allowing read-only administrators to inspect rules', async () => {
  useAuthStore.getState().auth.setUser({ id: 2, username: 'admin', role: 10 })
  renderForm()
  expect(screen.getByLabelText('Level name')).toBeDisabled()
  expect(
    screen.getByRole('button', { name: 'Review and save policy' })
  ).toBeDisabled()
  expect(screen.getByRole('status')).toHaveTextContent(
    'Only root administrators'
  )
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  expect(await screen.findByText('First purchase reward')).toBeVisible()
  expect(
    within(
      screen.getByRole('region', { name: 'First purchase reward' })
    ).getByLabelText('Payout delay (minutes)')
  ).toBeDisabled()
  expect(
    screen.getByRole('switch', { name: 'Enable top-up commission' })
  ).toHaveAttribute('aria-disabled', 'true')
  expect(
    screen.queryByRole('link', { name: 'Currency & Display' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('region', { name: 'Referral mode history' })
  ).not.toBeInTheDocument()
  expect(historyRequests).toHaveLength(0)
})

it('inherits the last level settlement delay and raises a contribution requirement when adding a level', async () => {
  const config = creditConfig()
  config.levels[0].referral_delay_seconds = 86400
  renderForm(config)
  fireEvent.click(screen.getByRole('button', { name: 'Add user level' }))
  expect(
    screen.getAllByLabelText('Commission settlement delay (minutes)')[1]
  ).toHaveValue(1440)
  const [, amount] = screen.getAllByLabelText(
    'Contribution required for upgrade (USD)'
  )
  expect(amount).toHaveValue(1)
  expect(screen.getAllByLabelText('Level name')[1]).toBeVisible()
  screen.getAllByLabelText('Level name')[1].focus()
  await userEvent.tab()
  expect(amount).toHaveFocus()
  fireEvent.change(amount, { target: { value: '12.5' } })
  expect(
    screen.queryByLabelText('Minimum invited purchasers')
  ).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Policy impact preview',
  })
  await within(dialog).findByRole('table', {
    name: 'Estimated level distribution',
  })
  const preview = requests.find((request) =>
    request.url?.endsWith('/config/preview')
  )
  expect(JSON.parse(preview?.data).levels[1]).toMatchObject({
    referral_delay_seconds: 86400,
    min_invited_purchasers: 0,
    min_referral_purchase_quota: 6250000,
  })
})

it.each([
  ['CNY', 'CNY', 7, 14],
  ['CUSTOM', '€', 2, 4],
  ['TOKENS', 'USD', 1, 2],
] as const)(
  'edits contribution requirements in the monetary unit for %s',
  async (type, unit, savedAmount, enteredAmount) => {
    const store = useSystemConfigStore.getState()
    const previous = store.config.currency
    const config = creditConfig()
    config.levels.push({
      ...config.levels[0],
      id: 'silver',
      min_referral_purchase_quota: 500000,
    })
    const view = renderForm(config)
    try {
      act(() =>
        store.setConfig({
          currency: {
            ...previous,
            quotaDisplayType: type,
            quotaPerUnit: 500000,
            usdExchangeRate: 7,
            customCurrencySymbol: '€',
            customCurrencyExchangeRate: 2,
          },
        })
      )
      const [, amount] = screen.getAllByLabelText(
        `Contribution required for upgrade (${unit})`
      )
      expect(amount).toHaveValue(savedAmount)
      fireEvent.change(amount, { target: { value: String(enteredAmount) } })
      fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
      await screen.findByRole('table', { name: 'Estimated level distribution' })
      const preview = requests.find((request) =>
        request.url?.endsWith('/config/preview')
      )
      expect(
        JSON.parse(preview?.data).levels[1].min_referral_purchase_quota
      ).toBe(1000000)
    } finally {
      view.unmount()
      store.setConfig({ currency: previous })
    }
  }
)

it('converts campaign reward amounts and keeps the edited quota when the site currency changes', async () => {
  const store = useSystemConfigStore.getState()
  const previous = store.config.currency
  const config = creditConfig()
  config.first_purchase.fixed_quota = 500000
  config.subscription.min_purchase_quota = 1000000
  const view = renderForm(config)
  try {
    act(() =>
      store.setConfig({
        currency: {
          ...previous,
          quotaDisplayType: 'CNY',
          quotaPerUnit: 500000,
          usdExchangeRate: 7,
        },
      })
    )
    fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
    const firstPurchase = within(
      screen.getByRole('region', { name: 'First purchase reward' })
    )
    const subscription = within(
      screen.getByRole('region', { name: 'Subscription reward' })
    )
    for (const card of [firstPurchase, subscription]) {
      expect(card.getByLabelText('Fixed reward (CNY)')).toBeVisible()
      expect(card.getByLabelText('Reward cap (CNY)')).toBeVisible()
      expect(card.getByLabelText('Minimum purchase amount (CNY)')).toBeVisible()
    }
    const fixed = firstPurchase.getByLabelText('Fixed reward (CNY)')
    const minimum = subscription.getByLabelText('Minimum purchase amount (CNY)')
    expect(fixed).toHaveValue(7)
    expect(minimum).toHaveValue(14)
    fireEvent.change(fixed, { target: { value: '21' } })
    act(() =>
      store.setConfig({
        currency: {
          ...previous,
          quotaDisplayType: 'CUSTOM',
          quotaPerUnit: 500000,
          customCurrencySymbol: '€',
          customCurrencyExchangeRate: 2,
        },
      })
    )
    const [converted] = screen.getAllByLabelText('Fixed reward (€)')
    expect(converted).toHaveValue(6)
    fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
    await screen.findByRole('table', { name: 'Estimated level distribution' })
    const preview = requests.find((request) =>
      request.url?.endsWith('/config/preview')
    )
    const payload = JSON.parse(preview?.data ?? '{}')
    expect(payload.first_purchase.fixed_quota).toBe(1500000)
    expect(payload.subscription.min_purchase_quota).toBe(1000000)
  } finally {
    view.unmount()
    store.setConfig({ currency: previous })
  }
})

it('shows rate and delay restrictions only on invalid level fields', async () => {
  const config = creditConfig()
  config.levels[0].referral_percentage = 10
  config.levels[0].referral_delay_seconds = 120
  renderForm(config)
  fireEvent.click(screen.getByRole('button', { name: 'Add user level' }))
  const [, rate] = screen.getAllByLabelText('Commission rate (0–100)')
  const [, delay] = screen.getAllByLabelText(
    'Commission settlement delay (minutes)'
  )
  expect(
    screen.queryByText(/Higher levels must offer at least/)
  ).not.toBeInTheDocument()
  expect(rate).not.toHaveAttribute('aria-invalid', 'true')
  expect(delay).not.toHaveAttribute('aria-invalid', 'true')
  fireEvent.change(rate, { target: { value: '9' } })
  fireEvent.change(delay, { target: { value: '3' } })
  fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
  await waitFor(() => expect(rate).toHaveAttribute('aria-invalid', 'true'))
  expect(delay).toHaveAttribute('aria-invalid', 'true')
  expect(rate).toHaveAccessibleDescription(
    'Commission rate cannot be lower than the previous level'
  )
  expect(delay).toHaveAccessibleDescription(
    /Commission settlement delays must be nonincreasing/
  )
  expect(requests).toHaveLength(0)
})

it('offers a reviewed save without field edits when it activates weighted contribution', async () => {
  renderForm(creditConfig(), 'off', true)
  const review = screen.getByRole('button', { name: 'Review and save policy' })
  expect(review).toBeEnabled()
  fireEvent.click(review)
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Save level and reward policy' })
  )
  expect(
    dialog.getByText(
      'Preview uses the weighted contribution rule. Saving the policy activates it.'
    )
  ).toBeVisible()
  const table = await dialog.findByRole('table', {
    name: 'Estimated policy changes',
  })
  const retained = within(table).getByRole('row', {
    name: /Users retaining their level until the next annual review/,
  })
  expect(within(retained).getByRole('cell', { name: '2' })).toBeVisible()
  const preview = requests.find((request) =>
    request.url?.endsWith('/config/preview')
  )
  expect(JSON.parse(preview?.data)).not.toHaveProperty(
    'contribution_rule_version'
  )
})

it('lets a root administrator publish an unchanged enabled multi-level legacy policy', async () => {
  const config = creditConfig()
  config.levels.push({
    ...config.levels[0],
    id: 'silver',
    name: 'Silver',
    min_invited_purchasers: 2,
    min_referral_purchase_quota: 500000,
  })
  renderForm(config, 'off', false)
  const notice =
    'Preview uses the weighted contribution rule. Saving the policy activates it.'
  expect(screen.getByText(notice, { exact: false })).toBeVisible()
  expect(screen.getByRole('button', { name: 'Reset changes' })).toBeDisabled()
  const review = screen.getByRole('button', { name: 'Review and save policy' })
  expect(review).toBeEnabled()
  fireEvent.click(review)

  const dialog = within(
    await screen.findByRole('dialog', { name: 'Save level and reward policy' })
  )
  expect(dialog.getByText(notice)).toBeVisible()
  await dialog.findByRole('table', { name: 'Estimated level distribution' })
  fireEvent.click(dialog.getByRole('button', { name: 'Verify and save' }))

  const reviewedPolicy = {
    ...config,
    referral: { mode: 'off', effective_from: 0 },
  }
  await waitFor(() =>
    expect(
      requests.find(
        (request) =>
          request.url?.endsWith('/operations/config') &&
          request.method === 'put'
      )
    ).toBeDefined()
  )
  const preview = requests.find((request) =>
    request.url?.endsWith('/config/preview')
  )
  const save = requests.find(
    (request) =>
      request.url?.endsWith('/operations/config') && request.method === 'put'
  )
  expect(JSON.parse(preview?.data)).toEqual(reviewedPolicy)
  expect(JSON.parse(save?.data)).toEqual(reviewedPolicy)
})

it('switches an enabled multi-level draft to weighted validation and restores legacy rules when disabled', async () => {
  const config = creditConfig()
  config.enabled = false
  config.levels.push({
    ...config.levels[0],
    id: 'silver',
    name: 'Silver',
    min_invited_purchasers: 2,
  })
  renderForm(config, 'off', false)
  const editable = { selector: 'input:not([readonly])' }
  const notice = /Preview uses the weighted contribution rule/
  const preview = screen.getByRole('button', { name: 'Preview impact' })
  expect(
    screen.getByLabelText('Qualifying top-up amount (USD)', editable)
  ).toBeVisible()
  expect(screen.queryByText(notice)).not.toBeInTheDocument()

  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const enableLevels = screen.getByRole('switch', {
    name: 'Enable level benefits',
  })
  fireEvent.click(enableLevels)
  expect(screen.getByText(notice)).toBeVisible()
  fireEvent.click(screen.getByRole('tab', { name: 'User levels' }))
  const amount = screen.getByLabelText(
    'Contribution required for upgrade (USD)',
    editable
  )
  expect(amount).toBeVisible()
  fireEvent.click(preview)
  await waitFor(() =>
    expect(amount).toHaveAccessibleDescription(
      'Contribution required for upgrade must be higher than for the previous level'
    )
  )
  expect(requests).toHaveLength(0)

  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  fireEvent.click(enableLevels)
  expect(screen.queryByText(notice)).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('tab', { name: 'User levels' }))
  const legacyAmount = screen.getByLabelText(
    'Qualifying top-up amount (USD)',
    editable
  )
  expect(legacyAmount).toBeVisible()
  await waitFor(() => expect(legacyAmount).not.toBeInvalid())
  fireEvent.click(preview)
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Policy impact preview' })
  )
  await dialog.findByRole('table', { name: 'Estimated level distribution' })
  expect(dialog.queryByText(notice)).not.toBeInTheDocument()
})

it('previews annual level thresholds without editing the historical purchaser count', async () => {
  const config = creditConfig()
  config.levels.push({
    ...config.levels[0],
    id: 'silver',
    name: 'Silver',
    min_invited_purchasers: 2,
    min_referral_purchase_quota: 100,
  })
  renderForm(config, 'consumption', true)
  expect(
    screen.getByLabelText('Contribution required for upgrade (USD)', {
      selector: 'input:not([readonly])',
    })
  ).toBeVisible()
  expect(screen.getByText(/count for 365 days after crediting/)).toBeVisible()
  expect(
    screen.queryByLabelText('Minimum invited purchasers')
  ).not.toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Add user level' }))
  fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Policy impact preview',
  })
  await within(dialog).findByRole('table', {
    name: 'Estimated level distribution',
  })
  const preview = requests.find((request) =>
    request.url?.endsWith('/config/preview')
  )
  const levels = JSON.parse(preview?.data).levels
  expect(levels[1]).toMatchObject({
    min_invited_purchasers: 2,
    min_referral_purchase_quota: 100,
  })
  expect(levels[2]).toMatchObject({
    min_invited_purchasers: 0,
    min_referral_purchase_quota: 500100,
  })
})

it('keeps readonly custom policy switches unchanged when clicked and permits a complete preview', async () => {
  useAuthStore.getState().auth.setUser({ id: 2, username: 'admin', role: 10 })
  renderForm()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const cashback = screen.getByRole('switch', {
    name: 'Enable top-up commission',
  })
  expect(cashback).toHaveAttribute('aria-disabled', 'true')
  fireEvent.click(cashback)
  expect(cashback).not.toBeChecked()
  fireEvent.click(screen.getByRole('button', { name: 'Preview impact' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Policy impact preview',
  })
  await within(dialog).findByRole('table', {
    name: 'Estimated level distribution',
  })
  const preview = requests.find((request) =>
    request.url?.endsWith('/config/preview')
  )
  expect(JSON.parse(preview?.data)).toEqual({
    ...creditConfig(),
    referral: { mode: 'off', effective_from: 0 },
  })
})

function openPurchasePreview(save: boolean) {
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  fireEvent.click(
    screen.getByRole('switch', { name: 'Enable top-up commission' })
  )
  fireEvent.click(
    screen.getByRole('button', {
      name: save ? 'Review and save policy' : 'Preview impact',
    })
  )
  return screen.findByRole('dialog', {
    name: save ? 'Save level and reward policy' : 'Policy impact preview',
  })
}

it('keeps the settlement summary visible during pagination and confirms the loaded page token', async () => {
  previewData.commission_cutover = {
    ...cutover,
    eligible_lot_count: 11,
    from_mode: 'consumption',
  }
  let releasePage: (() => void) | undefined
  waitForNextPreviewPage = new Promise<void>((resolve) => {
    releasePage = resolve
  })
  renderForm({
    ...creditConfig(),
    referral: { mode: 'consumption', effective_from: 0 },
  })

  const dialog = within(await openPurchasePreview(true))
  expect(
    await dialog.findByRole('table', { name: 'Top-up lots to settle' })
  ).toBeVisible()
  const confirm = dialog.getByRole('button', {
    name: 'Confirm settlement and save policy',
  })
  fireEvent.click(dialog.getByRole('button', { name: 'Go to next page' }))
  expect(
    dialog.getByText('Consumption commission → Top-up commission')
  ).toBeVisible()
  expect(confirm).toBeDisabled()
  expect(
    requests.some((request) =>
      request.url?.endsWith('/operations/verification')
    )
  ).toBe(false)

  releasePage?.()
  expect(await dialog.findByRole('cell', { name: '43' })).toBeVisible()
  expect(confirm).toBeEnabled()
  fireEvent.click(confirm)
  await waitFor(() =>
    expect(requests.some((request) => request.method === 'put')).toBe(true)
  )
  const write = requests.find((request) => request.method === 'put')
  const verify = requests.find((request) =>
    request.url?.endsWith('/operations/verification')
  )
  const preview = requests.find(
    (request) =>
      request.url?.endsWith('/config/preview') && request.params.p === 2
  )
  expect(preview?.params).toEqual({ p: 2, page_size: 10 })
  expect(JSON.parse(write?.data)).toEqual(JSON.parse(preview?.data))
  expect(JSON.parse(verify?.data)).toEqual({
    kind: 'config',
    config: JSON.parse(write?.data),
    cutover_preview: 'page-two-cutover',
  })
  expect(write?.headers.get('X-Referral-Cutover-Preview')).toBe(
    'page-two-cutover'
  )
  expect(write?.headers.get('X-Security-Proof')).toBe('config-proof')
})

it('shows a manual settlement preview without offering confirmation', async () => {
  previewData.commission_cutover = {
    ...cutover,
    eligible_lot_count: 0,
    items: [],
  }
  renderForm()

  const dialog = within(await openPurchasePreview(false))
  expect(await dialog.findByText('No Data')).toBeVisible()
  expect(dialog.getByText('Off → Top-up commission')).toBeVisible()
  expect(
    dialog.queryByRole('button', { name: 'Confirm settlement and save policy' })
  ).not.toBeInTheDocument()
  expect(
    requests.every((request) => request.url?.endsWith('/config/preview'))
  ).toBe(true)
})

it('blocks settlement confirmation while wallet reservations remain', async () => {
  previewData.commission_cutover = {
    ...cutover,
    token: undefined,
    blocking_hold_count: 1,
  }
  renderForm()

  const dialog = within(await openPurchasePreview(true))
  expect(
    await dialog.findByText(
      'Wallet reservations must finish before switching commission mode'
    )
  ).toBeVisible()
  const confirm = dialog.getByRole('button', {
    name: 'Confirm settlement and save policy',
  })
  expect(confirm).toBeDisabled()
  fireEvent.click(confirm)
  expect(dialog.getByRole('button', { name: 'Preview again' })).toBeEnabled()
  expect(
    requests.every((request) => request.url?.endsWith('/config/preview'))
  ).toBe(true)
})

it('preserves the draft after a stale cutover and requires a fresh explicit confirmation', async () => {
  previewData.commission_cutover = cutover
  saveConflict = 'referral_cutover_preview_stale'
  renderForm()
  fireEvent.change(screen.getByLabelText('Level name'), {
    target: { value: 'Kept draft' },
  })

  const dialog = within(await openPurchasePreview(true))
  const confirm = await dialog.findByRole('button', {
    name: 'Confirm settlement and save policy',
  })
  fireEvent.click(confirm)
  expect(await dialog.findByRole('alert')).toHaveTextContent(staleMessage)
  expect(confirm).toBeDisabled()

  previewData = {
    ...previewData,
    commission_cutover: { ...cutover, token: 'fresh-cutover' },
  }
  fireEvent.click(dialog.getByRole('button', { name: 'Preview again' }))
  await waitFor(() => expect(confirm).toBeEnabled())
  expect(requests.filter((request) => request.method === 'put')).toHaveLength(1)
  const previews = requests.filter((request) =>
    request.url?.endsWith('/config/preview')
  )
  expect(previews).toHaveLength(2)
  expect(JSON.parse(previews[1].data).levels[0].name).toBe('Kept draft')
})

it('shows overdue lot details and keeps consumption locked even after the release time', () => {
  renderForm(creditConfig(), 'off', false, {
    id: 5,
    from_mode: 'consumption',
    to_mode: 'purchase',
    effective_at: 1760000000,
    scheduled_quota: 100_000,
    pending_count: 1,
    pending_quota: 50_000,
    next_due_at: 0,
    overdue_count: 1,
    blocked_account_count: 0,
    held_account_count: 1,
    overdue_items: [
      {
        lot_id: 42,
        due_at: 1760003600,
        quota: 50_000,
        reason: 'earnings_hold',
      },
    ],
  })
  const status = within(
    screen.getByRole('region', { name: 'Latest mode switch settlement' })
  )
  expect(status.getByText('Accounts with earnings on hold')).toBeVisible()
  const lot = within(
    status.getByRole('table', { name: 'Overdue settlements' })
  ).getByRole('row', { name: /^42 / })
  expect(
    within(lot).getByRole('cell', { name: 'Earnings paused' })
  ).toBeVisible()
  fireEvent.click(screen.getByRole('tab', { name: 'Reward rules' }))
  const consumption = screen.getByRole('switch', {
    name: 'Enable consumption commission',
  })
  expect(consumption).toHaveAttribute('aria-disabled', 'true')
  expect(consumption).toHaveAccessibleDescription(
    'Consumption commission remains locked until mode switch settlements are complete'
  )
})

it('refreshes a changed policy version and carries only draft edits into a new confirmation', async () => {
  const baseline = creditConfig()
  latestPolicy = structuredClone(baseline)
  latestPolicy.version++
  latestPolicy.levels[0].referral_percentage = 8
  latestPolicy.subscription.max_reward_quota = 300
  saveConflict = 'user_credit_config_conflict'
  previewData.commission_cutover = cutover
  renderForm(baseline)
  const client = clients.at(-1)
  const configKey = ['user-operations', 'config']
  client?.setQueryDefaults(configKey, { staleTime: 10_000 })
  client?.setQueryData(configKey, {
    ...baseline,
    commission_basis: 'off',
  })
  fireEvent.change(screen.getByLabelText('Level name'), {
    target: { value: 'My draft name' },
  })

  const dialog = within(await openPurchasePreview(true))
  const confirm = await dialog.findByRole('button', {
    name: 'Confirm settlement and save policy',
  })
  fireEvent.click(confirm)
  const refresh = await dialog.findByRole('button', {
    name: 'Refresh policy and preview again',
  })
  expect(confirm).toBeDisabled()
  fireEvent.click(refresh)

  await waitFor(() => {
    const previews = requests.filter((request) =>
      request.url?.endsWith('/config/preview')
    )
    expect(previews).toHaveLength(2)
    expect(JSON.parse(previews[1].data)).toMatchObject({
      version: baseline.version + 1,
      referral: { mode: 'purchase' },
      levels: [{ name: 'My draft name', referral_percentage: 8 }],
      subscription: { max_reward_quota: 300 },
    })
  })
  const refreshed = within(
    await screen.findByRole('dialog', { name: 'Save level and reward policy' })
  )
  await waitFor(() =>
    expect(
      refreshed.getByRole('button', {
        name: 'Confirm settlement and save policy',
      })
    ).toBeEnabled()
  )
  expect(requests.filter((request) => request.method === 'put')).toHaveLength(1)
})
