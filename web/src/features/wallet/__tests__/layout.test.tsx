import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import { afterEach, expect, it } from 'vitest'

import { creditSelf } from '@/features/user-operations/__tests__/fixtures'
import { api } from '@/lib/api'

import { Wallet } from '../index'

const originalAdapter = api.defaults.adapter
const clients: QueryClient[] = []

afterEach(() => {
  api.defaults.adapter = originalAdapter
  clients.forEach((client) => client.clear())
  clients.length = 0
})

it('shows referral earnings above the link and keeps campaign rewards separate', async () => {
  api.defaults.adapter = async (config) => {
    let data: unknown
    switch (config.url) {
      case '/api/status':
        data = { price: 1, quota_per_unit: 500000, quota_display_type: 'USD' }
        break
      case '/api/user/self':
        data = {
          id: 12,
          quota: 500000,
          used_quota: 0,
          request_count: 0,
          aff_quota: 3500000,
          aff_history_quota: 10000000,
          aff_count: 3,
        }
        break
      case '/api/user/aff':
        data = 'wallet-layout-inviter'
        break
      case '/api/user/topup/info':
        data = {
          enable_online_topup: false,
          pay_methods: [],
          amount_options: [],
          discount: {},
          min_topup: 1,
        }
        break
      case '/api/subscription/plans':
        data = []
        break
      case '/api/subscription/self':
        data = {
          subscriptions: [],
          all_subscriptions: [],
          billing_preference: 'wallet_first',
        }
        break
      case '/api/user/credit':
        data = creditSelf()
        break
      case '/api/user/credit/rewards':
        data = { items: [], total: 0, counts: { pending: 0, paid: 0, all: 0 } }
        break
      case '/api/user/referral':
        data = {
          commission_basis: 'off',
          account: {
            user_id: 12,
            available_quota: 0,
            frozen_quota: 1500000,
            earned_quota: 11000000,
            transferred_quota: 0,
            paid_quota: 0,
            recovery_quota: 0,
          },
          policy: {
            enabled: false,
            min_quota: 500000,
            max_quota: 0,
            amount_options: [500000],
            allow_custom_amount: true,
          },
          exchange_rate: '7.3',
          quota_per_unit: 500000,
          pending_quota: 2000000,
        }
        break
      default:
        throw new Error(`Unexpected wallet request: ${config.url}`)
    }
    return {
      data: { success: true, data },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }
  }
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  render(
    <QueryClientProvider client={client}>
      <Wallet />
    </QueryClientProvider>
  )

  const funding = await screen.findByText('Add Funds')
  const referral = await screen.findByText('Referral Program')
  const program = await screen.findByRole('region', {
    name: 'Referral Program',
  })
  const earnings = await within(program).findByRole('region', {
    name: 'Referral earnings',
  })
  const link = within(program).getByRole('textbox', {
    name: 'Your Referral Link',
  })
  expect(
    earnings.compareDocumentPosition(link) & Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  const linkControls = link.parentElement
  expect(linkControls).toHaveClass('ms-auto', 'w-96', 'max-w-full')
  expect(linkControls).toContainElement(
    within(program).getByRole('button', { name: 'Copy referral link' })
  )
  expect(link).toHaveClass('min-w-0', 'text-ellipsis')
  expect(
    within(program).getByText('New referral earnings are currently disabled')
  ).toBeVisible()
  expect(
    within(program).queryByRole('button', { name: 'Invitee top-ups' })
  ).not.toBeInTheDocument()
  expect(await within(earnings).findByText('$22')).toBeVisible()
  for (const amount of ['$0', '$3', '$4']) {
    expect(within(earnings).getByText(amount)).toBeVisible()
  }
  expect(within(earnings).getByText('3')).toBeVisible()
  expect(
    within(program).getByText('Campaign rewards to transfer').parentElement
  ).toHaveTextContent('$7')
  expect(
    within(program).getByText('Lifetime campaign rewards').parentElement
  ).toHaveTextContent('$20')
  expect(
    within(program).getByRole('button', { name: 'Transfer campaign rewards' })
  ).toBeEnabled()
  expect(await screen.findByRole('button', { name: 'Basic' })).toBeVisible()
  expect(
    screen.queryByText('Level benefits and rewards')
  ).not.toBeInTheDocument()
  expect(
    screen.queryByText('Commission settlement delay')
  ).not.toBeInTheDocument()
  expect(
    funding.compareDocumentPosition(referral) & Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  expect(
    referral.compareDocumentPosition(earnings) &
      Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  expect(
    screen.queryByRole('table', { name: 'Reward records' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('tab', { name: 'Upgrade requirements' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'My earnings records' })
  ).not.toBeInTheDocument()
  const actions = screen.getByRole('group', { name: 'Referral Program' })
  expect(actions).toHaveClass('flex-wrap')
  for (const name of ['Transfer to wallet', 'Request withdrawal']) {
    expect(await within(actions).findByRole('button', { name })).toBeDisabled()
    expect(screen.getAllByRole('button', { name })).toHaveLength(1)
  }
  expect(
    actions.compareDocumentPosition(earnings) & Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
  for (const name of [
    'Commission records',
    'Invited user list',
    'Withdrawal records',
  ]) {
    const button = within(actions).getByRole('button', { name })
    expect(button).toBeVisible()
    expect(button).toHaveClass(
      'h-8',
      'rounded-lg',
      'border-border',
      'bg-background'
    )
    expect(button).not.toHaveClass('rounded-full', 'h-7')
    expect(button.querySelector('svg')).not.toBeInTheDocument()
  }
})
