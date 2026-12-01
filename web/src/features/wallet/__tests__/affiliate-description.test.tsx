import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, expect, it } from 'vitest'

import type { ReferralMode } from '@/features/referrals/types'
import { creditSelf } from '@/features/user-operations/__tests__/fixtures'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { AffiliateRewardsCard } from '../components/affiliate-rewards-card'

const clients: QueryClient[] = []
const originalAdapter = api.defaults.adapter

afterEach(() => {
  clients.forEach((client) => client.clear())
  clients.length = 0
  api.defaults.adapter = originalAdapter
})

function renderReferral(
  data?: ReturnType<typeof creditSelf>,
  mode: ReferralMode = 'purchase'
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  clients.push(client)
  if (data) client.setQueryData(['user-credit', 'self'], data)
  render(
    <QueryClientProvider client={client}>
      <AffiliateRewardsCard
        user={null}
        affiliateLink='https://example.test/sign-up?aff=inviter'
        onTransfer={() => {}}
        commissionBasis={mode}
      />
    </QueryClientProvider>
  )
  return client
}

it('explains eligible purchases and updates the current level cashback when shared data changes', async () => {
  const data = { ...creditSelf(), referral_enabled: true }
  data.snapshot.effective_level = {
    ...data.snapshot.effective_level,
    name: 'Silver',
    referral_percentage: 7.125,
  }
  const client = renderReferral(data)
  const explanation =
    'Top-up commission is calculated on the amount credited from eligible invitee top-ups'
  expect(screen.queryByText(explanation)).not.toBeInTheDocument()
  const user = userEvent.setup()
  await user.hover(
    screen.getByRole('button', { name: 'Details for Referral Program' })
  )
  expect(await screen.findByRole('tooltip')).toHaveTextContent(explanation)
  expect(screen.getByRole('button', { name: 'Silver' })).toBeVisible()
  expect(screen.getByText(/Commission rate: 7\.125%/)).toHaveTextContent(
    'Current level: Silver · Commission rate: 7.125%'
  )
  expect(
    screen.queryByText(
      'Earn rewards when users join through your referral link. Transfer accumulated rewards to your balance anytime.'
    )
  ).not.toBeInTheDocument()
  await act(async () => {
    client.setQueryData(['user-credit', 'self'], {
      ...data,
      snapshot: {
        ...data.snapshot,
        effective_level: {
          ...data.snapshot.effective_level,
          name: 'Gold',
          referral_percentage: 12,
        },
      },
    })
  })
  expect(await screen.findByRole('button', { name: 'Gold' })).toBeVisible()
  expect(screen.getByText(/Commission rate: 12%/)).toHaveTextContent(
    'Current level: Gold · Commission rate: 12%'
  )
  expect(
    screen.queryByRole('button', { name: 'Silver' })
  ).not.toBeInTheDocument()
})

it('updates the referral explanation and level rate when the interface language changes', async () => {
  const i18n = createInstance()
  await i18n.use(initReactI18next).init({
    lng: 'zh',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { staleTime: Infinity } },
  })
  clients.push(client)
  const data = creditSelf()
  data.snapshot.effective_level.referral_percentage = 7.125
  client.setQueryData(['user-credit', 'self'], data)
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <AffiliateRewardsCard
          user={null}
          affiliateLink='https://example.test/sign-up?aff=inviter'
          onTransfer={() => {}}
          commissionBasis='consumption'
        />
      </QueryClientProvider>
    </I18nextProvider>
  )
  const user = userEvent.setup()
  await user.hover(screen.getByRole('button', { name: '推荐计划说明' }))
  expect(await screen.findByRole('tooltip')).toHaveTextContent(
    '当前佣金比例适用于今后符合条件的充值。只有直接受邀用户使用已验真充值额度且已结算的消费才会产生佣金，并按充值到账时锁定的比例计算。'
  )
  expect(screen.getByRole('tooltip')).toHaveTextContent(
    '赠送、兑换和转入的额度不计佣'
  )
  expect(screen.getByRole('tooltip')).toHaveTextContent(
    '收益转入钱包后成为消费余额，不可再提现'
  )
  expect(screen.getByRole('button', { name: 'Basic' })).toBeVisible()
  expect(screen.getByText(/佣金比例：7\.125%/)).toHaveTextContent(
    '当前等级：Basic · 佣金比例：7.125%'
  )
  await act(() => i18n.changeLanguage('en'))
  expect(screen.getByRole('tooltip')).toHaveTextContent(
    'Your current rate applies to future eligible top-ups.'
  )
  expect(screen.getByRole('tooltip')).toHaveTextContent(
    'the rate locked in when the top-up was credited'
  )
  expect(screen.getByRole('button', { name: 'Basic' })).toBeVisible()
  expect(screen.getByText(/Commission rate: 7\.125%/)).toHaveTextContent(
    'Current level: Basic · Commission rate: 7.125%'
  )
})

it('shows the invitee top-up commission rule in the interface language', async () => {
  const i18n = createInstance()
  await i18n.init({
    lng: 'zh',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { staleTime: Infinity } },
  })
  clients.push(client)
  client.setQueryData(['user-credit', 'self'], creditSelf())
  api.defaults.adapter = async (config) => ({
    data: { success: true, data: { items: [], total: 0 } },
    status: 200,
    statusText: 'OK',
    headers: {},
    config,
  })
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <AffiliateRewardsCard
          user={null}
          affiliateLink='https://example.test/sign-up?aff=inviter'
          onTransfer={() => {}}
          commissionBasis='consumption'
        />
      </QueryClientProvider>
    </I18nextProvider>
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: '受邀用户充值' }))
  expect(
    await screen.findByText(/触发升级的这笔充值仍按升级前的比例计佣/)
  ).toBeVisible()
})

it('shows an actual zero rate without treating it as unavailable', () => {
  renderReferral({ ...creditSelf(), referral_enabled: true })
  expect(screen.getByRole('button', { name: 'Basic' })).toBeVisible()
  expect(screen.getByText(/Commission rate: 0%/)).toHaveTextContent(
    'Current level: Basic · Commission rate: 0%'
  )
})

it('shows a neutral off state and retains access to level details during an earnings hold', () => {
  const data = { ...creditSelf(), referral_enabled: false }
  data.snapshot.earnings_paused = true
  renderReferral(data, 'off')
  expect(screen.getByRole('button', { name: 'Basic' })).toBeVisible()
  expect(screen.queryByText(/Commission rate:/)).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Details for Referral Program' })
  ).not.toBeInTheDocument()
  expect(
    screen.getByText('New referral earnings are currently disabled')
  ).toBeVisible()
  expect(screen.getByText('Earnings paused')).toBeVisible()
})

it('keeps unknown level benefits distinct from a zero rate while loading', () => {
  api.defaults.adapter = () => new Promise(() => {})
  renderReferral()
  expect(screen.getByText('Loading...')).toBeVisible()
  expect(screen.queryByText(/Current level:/)).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Basic' })
  ).not.toBeInTheDocument()
})

it('shows unavailable benefits when the current level request fails', async () => {
  api.defaults.adapter = async () => {
    throw new Error('network unavailable')
  }
  renderReferral()
  expect(
    await screen.findByText('Current referral benefits are unavailable')
  ).toBeVisible()
  expect(screen.queryByText(/Current level:/)).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Basic' })
  ).not.toBeInTheDocument()
})
