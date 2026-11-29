import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { creditSelf } from '@/features/user-operations/__tests__/fixtures'
import { AffiliateRewardsCard } from '@/features/wallet/components/affiliate-rewards-card'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { PurchaseEarningsActions } from '../components/purchase-earnings-card'
import { ReferralRecords } from '../components/referral-records'
import { WithdrawalActionDialog } from '../components/withdrawal-action-dialog'
import type { UserReferralReward, UserWithdrawal } from '../types'

const clients: QueryClient[] = []
const withdrawal: UserWithdrawal = {
  id: 5,
  user_id: 12,
  request_id: 'application',
  quota: 500000,
  amount_cny: '7.12',
  exchange_rate: '7.1234',
  config_version: 7,
  method: 'alipay',
  payee_name: '张三',
  payee_account: 'person@example.com',
  status: 'paying',
  version: 2,
  assigned_to: 1,
  created_at: 1760000000,
  updated_at: 1760001000,
  paid_at: 0,
  payment_reference: '',
  reason: '',
}
beforeEach(() =>
  useAuthStore.getState().auth.setBundle({
    user: { id: 1, username: 'root', role: 100 },
    access_token: 'test-access-token',
    token_type: 'Bearer',
    access_expires_at: 9999999999,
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
)
afterEach(() => {
  clients.forEach((client) => client.clear())
  clients.length = 0
  useAuthStore.getState().auth.reset()
})
function renderUI(children: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  clients.push(client)
  return render(
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  )
}

it('requires payment reference and reason, then confirms the saved amount and full payee before recording payment', async () => {
  renderUI(
    <WithdrawalActionDialog
      withdrawal={withdrawal}
      action='pay'
      onClose={() => {}}
    />
  )
  fireEvent.change(screen.getByLabelText('Reason'), {
    target: { value: 'Paid after checking saved details' },
  })
  fireEvent.click(
    screen.getByRole('button', { name: 'Review withdrawal action' })
  )
  expect(await screen.findByText('Payment reference is required')).toBeVisible()
  fireEvent.change(screen.getByLabelText('Payment reference'), {
    target: { value: 'ALIPAY-123' },
  })
  fireEvent.click(
    screen.getByRole('button', { name: 'Review withdrawal action' })
  )
  const confirmation = await screen.findByRole('alertdialog')
  expect(within(confirmation).getByText('7.12 CNY')).toBeVisible()
  expect(within(confirmation).getByText('person@example.com')).toBeVisible()
  expect(within(confirmation).getByText(/ALIPAY-123/)).toBeVisible()
})

it('requires an explicit unpaid confirmation before an assigned root can review rejection', async () => {
  renderUI(
    <WithdrawalActionDialog
      withdrawal={withdrawal}
      action='reject'
      onClose={() => {}}
    />
  )
  fireEvent.change(screen.getByLabelText('Reason'), {
    target: { value: 'Account cannot receive payment' },
  })
  fireEvent.click(
    screen.getByRole('button', { name: 'Review withdrawal action' })
  )
  expect(
    await screen.findByText('Confirm that no payment has been made')
  ).toBeVisible()
  fireEvent.click(
    screen.getByRole('checkbox', { name: 'I confirm no payment has been made' })
  )
  fireEvent.click(
    screen.getByRole('button', { name: 'Review withdrawal action' })
  )
  expect(await screen.findByRole('alertdialog')).toBeVisible()
})

const purchase: UserReferralReward = {
  id: 11,
  user_id: 12,
  related_user_id: 23,
  source_key: 'legacy',
  purchase_quota: 1_000_000,
  reversed_purchase_quota: 100_000,
  quota: 100_000,
  reversed_quota: 10_000,
  percentage: 10,
  level_id: 'silver',
  policy_version: 2,
  status: 'pending',
  due_at: 1760000000,
  created_at: 1759999990,
  version: 1,
}
const consumption: UserReferralReward = {
  ...purchase,
  id: 22,
  basis: 'consumption',
  source_key: 'usage',
  wallet_lot_id: 42,
  purchase_quota: 0,
  reversed_purchase_quota: 0,
  eligible_consumption_quota: 250_000,
  reversed_consumption_quota: 100_000,
}

it('loads the root-only lot by exact ID and retains the original consumption reversal principal', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    const params = config?.params as
      | { basis?: string; lot_id?: number }
      | undefined
    let data: unknown = { items: [], total: 0 }
    if (url.endsWith('/config')) data = { commission_basis: 'consumption' }
    if (url.endsWith('/rewards') && params?.basis === 'consumption') {
      data = {
        items: [
          { ...consumption, cutover_id: 9 },
          { ...consumption, id: 24, wallet_lot_id: null },
        ],
        total: 2,
      }
    }
    if (url.endsWith('/purchases') && params?.lot_id === 42) {
      data = {
        items: [
          {
            id: 42,
            user_id: 23,
            username: 'invitee',
            credited_at: 1760000000,
            commission_cutover_id: 9,
            credited_quota: 500_000,
            refunded_quota: 0,
            available_quota: 250_000,
            percentage: 7.125,
            level_id: 'basic',
            earned_quota: 17_812,
            estimated_quota: 17_812,
          },
        ],
        total: 1,
      }
    }
    return { data: { success: true, data } }
  })
  const user = userEvent.setup()
  renderUI(<ReferralRecords admin />)
  const table = await screen.findByRole('table', {
    name: 'Consumption commission records',
  })
  expect(
    within(table).queryByRole('columnheader', {
      name: 'Credited purchase quota',
    })
  ).not.toBeInTheDocument()
  const consumptionRow = within(table).getByRole('row', { name: /^22 / })
  expect(
    within(consumptionRow).getByRole('cell', { name: 'Mode switch settlement' })
  ).toBeVisible()
  const trigger = within(consumptionRow).getByRole('button', {
    name: 'Open top-up lot 42',
  })
  const oldRow = within(table).getByRole('row', { name: /^24 / })
  expect(
    within(oldRow).queryByRole('button', { name: /Open top-up lot/ })
  ).not.toBeInTheDocument()
  expect(within(oldRow).getByRole('cell', { name: '—' })).toBeVisible()
  expect(get.mock.calls.some(([url]) => url.endsWith('/purchases'))).toBe(false)
  trigger.focus()
  await user.keyboard('{Enter}')
  const lotDialog = within(
    await screen.findByRole('dialog', { name: 'Top-up lot 42' })
  )
  expect(await lotDialog.findByRole('cell', { name: '7.125%' })).toBeVisible()
  expect(lotDialog.getByText('Mode switch settlement #9')).toBeVisible()
  expect(
    lotDialog.queryByRole('columnheader', { name: 'Estimated commission' })
  ).not.toBeInTheDocument()
  expect(get).toHaveBeenCalledWith(
    '/api/user/operations/referral/purchases',
    expect.objectContaining({
      params: { p: 1, page_size: 10, lot_id: 42 },
    })
  )
  await user.keyboard('{Escape}')
  await waitFor(() => expect(trigger).toHaveFocus())
  await user.click(
    within(consumptionRow).getByRole('button', {
      name: 'Reverse consumption commission',
    })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Reverse consumption commission',
  })
  expect(
    within(dialog).getByLabelText('Reversed consumption quota (raw units)')
  ).toHaveValue(150_000)
})

it.each([10, 100])(
  'does not expose a lot lookup to role %s without a root session',
  async (role) => {
    useAuthStore.getState().auth.reset()
    useAuthStore.getState().auth.setUser({ id: 2, username: 'reader', role })
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: {
        success: true,
        data: url.endsWith('/config')
          ? { commission_basis: 'consumption' }
          : { items: [consumption], total: 1 },
      },
    }))
    renderUI(<ReferralRecords admin />)
    const table = await screen.findByRole('table', {
      name: 'Consumption commission records',
    })
    expect(within(table).getByRole('cell', { name: '42' })).toBeVisible()
    expect(
      within(table).queryByRole('button', { name: 'Open top-up lot 42' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('tab', { name: 'Verified top-ups' })
    ).not.toBeInTheDocument()
    expect(get.mock.calls.some(([url]) => url.endsWith('/purchases'))).toBe(
      false
    )
  }
)

it('keeps the current view neutral on a policy load failure and retries the effective mode', async () => {
  let fail = true
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url.endsWith('/config') && fail) {
      throw new Error('Referral policy unavailable')
    }
    return {
      data: {
        success: true,
        data: url.endsWith('/config')
          ? { commission_basis: 'purchase' }
          : { items: [purchase], total: 1 },
      },
    }
  })
  const user = userEvent.setup()
  renderUI(<ReferralRecords admin />)
  expect(await screen.findByText('Referral policy unavailable')).toBeVisible()
  expect(
    screen.getByRole('tab', { name: 'Current referral earnings' })
  ).toHaveAttribute('aria-selected', 'true')
  expect(get.mock.calls.some(([url]) => url.endsWith('/rewards'))).toBe(false)
  fail = false
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  expect(
    await screen.findByRole('table', { name: 'Top-up commission records' })
  ).toBeVisible()
  expect(get).toHaveBeenCalledWith(
    '/api/user/operations/referral/rewards',
    expect.objectContaining({
      params: { basis: 'purchase', p: 1, page_size: 20 },
    })
  )
})

it('prepares the reviewed verified top-up refund for the exact order and quota', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('/config')
        ? { commission_basis: 'consumption' }
        : {
            items: url.endsWith('/purchases')
              ? [
                  {
                    id: 42,
                    user_id: 17,
                    credited_quota: 5_000_000,
                    remaining_quota: 400_000,
                    verified_at: 1760000000,
                  },
                ]
              : [],
            total: url.endsWith('/purchases') ? 1 : 0,
          },
    },
  }))
  const post = vi
    .spyOn(api, 'post')
    .mockRejectedValue(new Error('Verification unavailable'))
  const user = userEvent.setup()
  renderUI(<ReferralRecords admin />)
  await user.click(await screen.findByRole('tab', { name: 'Verified top-ups' }))
  const table = await screen.findByRole('table', { name: 'Verified top-ups' })
  await user.click(
    within(table).getByRole('button', { name: 'Record verified top-up refund' })
  )
  const dialog = await screen.findByRole('dialog', {
    name: 'Record verified top-up refund',
  })
  const quota = within(dialog).getByLabelText(
    'Refunded purchase quota (raw units)'
  )
  expect(quota).toHaveValue(400_000)
  fireEvent.change(quota, { target: { value: '125000' } })
  fireEvent.change(within(dialog).getByLabelText('Reason'), {
    target: { value: 'Verified provider refund' },
  })
  await user.click(
    within(dialog).getByRole('button', { name: 'Review reversal' })
  )
  const review = await screen.findByRole('alertdialog')
  expect(within(review).getByText('Top-up #42 for user #17')).toBeVisible()
  expect(post).not.toHaveBeenCalled()
  await user.click(
    within(review).getByRole('button', { name: 'Verify and apply' })
  )
  await waitFor(() =>
    expect(post).toHaveBeenCalledExactlyOnceWith(
      '/api/user/referral/verification',
      {
        kind: 'purchase_refund',
        id: 42,
        quota: 125_000,
        request_id: expect.any(String),
        reason: 'Verified provider refund',
      },
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
  )
})

it('shows only server-masked list data to a regular administrator and never loads full details', async () => {
  useAuthStore.getState().auth.setUser({ id: 2, username: 'admin', role: 10 })
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('/config')
        ? { commission_basis: 'consumption' }
        : {
            items: url.endsWith('/withdrawals')
              ? [
                  {
                    ...withdrawal,
                    payee_name: '张*',
                    payee_account: 'p***@example.com',
                  },
                ]
              : [],
            total: url.endsWith('/withdrawals') ? 1 : 0,
          },
    },
  }))
  renderUI(<ReferralRecords admin />)
  fireEvent.click(screen.getByRole('tab', { name: 'Withdrawal applications' }))
  expect(await screen.findByText('p***@example.com')).toBeVisible()
  expect(screen.queryByText('person@example.com')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Details' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Claim withdrawal' })
  ).not.toBeInTheDocument()
  expect(get.mock.calls.some(([url]) => /\/withdrawals\/\d+/.test(url))).toBe(
    false
  )
  expect(
    screen.queryByRole('tab', { name: 'Verified top-ups' })
  ).not.toBeInTheDocument()
  expect(get.mock.calls.some(([url]) => url.endsWith('/purchases'))).toBe(false)
})

it('requests the administrator’s selected page size from page one', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('/withdrawals')
        ? { items: [withdrawal], total: 41 }
        : { items: [], total: 0 },
    },
  }))
  const user = userEvent.setup()
  renderUI(<ReferralRecords admin />)
  await user.click(screen.getByRole('tab', { name: 'Withdrawal applications' }))
  const panel = within(screen.getByRole('tabpanel'))
  expect(await panel.findByText('1 / 3')).toBeVisible()
  await user.click(panel.getByRole('button', { name: 'Go to next page' }))
  expect(await panel.findByText('2 / 3')).toBeVisible()
  await user.click(panel.getByRole('combobox', { name: 'Rows per page' }))
  await user.click(screen.getByRole('option', { name: '50' }))
  expect(await panel.findByText('1 / 1')).toBeVisible()
  expect(
    get.mock.calls
      .filter(([url]) => url === '/api/user/operations/referral/withdrawals')
      .map(([, config]) => config?.params)
  ).toEqual([
    { p: 1, page_size: 20 },
    { p: 2, page_size: 20 },
    { p: 1, page_size: 50 },
  ])
})

it('loads full payee and the immutable status history only after root opens the details', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    let data: unknown = { items: [], total: 0 }
    if (url.endsWith('/withdrawals')) {
      data = {
        items: [
          {
            ...withdrawal,
            payee_name: '张*',
            payee_account: 'p***@example.com',
          },
        ],
        total: 1,
      }
    }
    if (url.endsWith('/withdrawals/5')) data = withdrawal
    if (url.endsWith('/withdrawals/5/events')) {
      data = {
        items: [
          {
            id: 1,
            user_id: 12,
            kind: 'claim',
            related_id: 5,
            actor_id: 1,
            quota: 500000,
            version: 2,
            reason: 'Verified claim history',
            created_at: 1760001000,
          },
        ],
        total: 1,
      }
    }
    return { data: { success: true, data } }
  })
  renderUI(<ReferralRecords admin />)
  fireEvent.click(screen.getByRole('tab', { name: 'Withdrawal applications' }))
  expect(await screen.findByText('p***@example.com')).toBeVisible()
  expect(get.mock.calls.some(([url]) => /\/withdrawals\/5/.test(url))).toBe(
    false
  )
  fireEvent.click(screen.getByRole('button', { name: 'Details' }))
  expect(await screen.findByText('person@example.com')).toBeVisible()
  expect(await screen.findByText('Verified claim history')).toBeVisible()
  expect(
    screen.getByRole('table', { name: 'Withdrawal history' })
  ).toBeVisible()
})

it('blocks a claimed request for a different root administrator', () => {
  useAuthStore.getState().auth.setUser({ id: 2, username: 'root2', role: 100 })
  renderUI(
    <WithdrawalActionDialog
      withdrawal={withdrawal}
      action='pay'
      onClose={() => {}}
    />
  )
  expect(
    screen.getByRole('button', { name: 'Review withdrawal action' })
  ).toBeDisabled()
  expect(screen.getByLabelText('Payment reference')).toBeDisabled()
})

it.each([true, false])(
  'blocks earnings spending only while earnings_paused=%s and keeps records accessible',
  async (paused) => {
    const snapshot = creditSelf()
    snapshot.snapshot.earnings_paused = paused
    vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: {
        success: true,
        data:
          url === '/api/user/credit'
            ? snapshot
            : {
                account: {
                  user_id: 12,
                  available_quota: 500000,
                  frozen_quota: 0,
                  earned_quota: 500000,
                  transferred_quota: 0,
                  paid_quota: 0,
                  recovery_quota: 0,
                },
                policy: {
                  enabled: true,
                  min_quota: 1,
                  max_quota: 0,
                  amount_options: [500000],
                  allow_custom_amount: true,
                },
                exchange_rate: '7.12',
                quota_per_unit: 500000,
                pending_quota: 0,
              },
      },
    }))
    renderUI(
      <AffiliateRewardsCard
        user={null}
        affiliateLink='https://example.test/signup?aff=code'
        onTransfer={() => {}}
        earningsActions={<PurchaseEarningsActions />}
      />
    )
    const transfer = await screen.findByRole('button', {
      name: 'Transfer to wallet',
    })
    const request = screen.getByRole('button', { name: 'Request withdrawal' })
    if (paused) {
      expect(await screen.findByRole('status')).toHaveTextContent(
        'Earnings paused'
      )
      expect(transfer).toBeDisabled()
      expect(request).toBeDisabled()
    } else {
      await waitFor(() => expect(transfer).toBeEnabled())
      expect(request).toBeEnabled()
    }
    expect(
      screen.getByRole('button', { name: 'Commission records' })
    ).toBeEnabled()
    expect(
      screen.queryByRole('button', { name: 'My earnings records' })
    ).not.toBeInTheDocument()
  }
)
