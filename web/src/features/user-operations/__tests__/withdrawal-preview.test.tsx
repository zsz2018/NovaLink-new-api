import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { FormProvider, useForm } from 'react-hook-form'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { parseQuotaAmount, quotaAmountInput } from '@/lib/quota-amount'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { WithdrawalPolicyEditor } from '../components/withdrawal-policy-editor'
import { WithdrawalQuotePreview } from '../components/withdrawal-policy-preview'
import { creditConfig } from './fixtures'

const clients: QueryClient[] = []
const originalConfig = useSystemConfigStore.getState().config
afterEach(() => {
  clients.forEach((client) => client.clear())
  clients.length = 0
  useSystemConfigStore.getState().setConfig(originalConfig)
})

it('quotes a disabled draft without reading balances or preparing a write and drops the quote when the draft changes', async () => {
  const config = creditConfig()
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        quota: 500000,
        amount_cny: '7.12',
        exchange_rate: '7.12345678',
        config_version: 7,
      },
    },
  })
  const get = vi.spyOn(api, 'get')
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const view = render(
    <QueryClientProvider client={client}>
      <WithdrawalQuotePreview config={config} />
    </QueryClientProvider>
  )
  fireEvent.click(screen.getByRole('button', { name: 'Preview CNY quote' }))
  expect(await screen.findByText('7.12 CNY')).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/user/operations/withdrawal-preview',
    { config, quota: 500000 },
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )
  expect(post).toHaveBeenCalledTimes(1)
  expect(get).not.toHaveBeenCalled()
  const changed = {
    ...config,
    levels: [{ ...config.levels[0], referral_delay_seconds: 86400 }],
  }
  view.rerender(
    <QueryClientProvider client={client}>
      <WithdrawalQuotePreview config={changed} />
    </QueryClientProvider>
  )
  expect(screen.queryByText('7.12 CNY')).not.toBeInTheDocument()
  expect(post).toHaveBeenCalledTimes(1)
})

it.each([
  ['1.23', 100, 123],
  ['0.2', 0.5, Number.NaN],
  ['1.2e-4', 500_000, 60],
  ['0.0000001', 500_000, Number.NaN],
  ['9007199254740991', 1, Number.MAX_SAFE_INTEGER],
  ['9007199254740992', 1, Number.NaN],
])(
  'converts USD %s at %s quota per dollar without rounding',
  (amount, rate, quota) => {
    expect(parseQuotaAmount(amount, rate)).toBe(quota)
  }
)

it.each([
  ['0', 500_000, 8, 0],
  ['6.24', 1, 5, 1],
  ['7.5', 1, 5, 2],
  ['1.25', 1, 5, Number.NaN],
  ['-1', 500_000, 8, Number.NaN],
  ['1', 500_000, 0, Number.NaN],
  ['18014398509481983', 1, 2, Number.NaN],
])(
  'converts displayed %s with %s quota per USD and exchange rate %s within supported bounds',
  (amount, quotaPerUnit, exchangeRate, quota) => {
    expect(parseQuotaAmount(amount, quotaPerUnit, exchangeRate)).toBe(quota)
  }
)

it('keeps the exact editable USD decimal at the safe quota limit', () => {
  const text = quotaAmountInput(Number.MAX_SAFE_INTEGER, 500_000)
  expect(text).toBe('18014398509.481982')
  expect(parseQuotaAmount(text, 500_000)).toBe(Number.MAX_SAFE_INTEGER)
})

it('uses the exact quota of selected draft presets and requires a fresh quote after edits', async () => {
  const config = creditConfig()
  config.withdrawal.amount_options = [500_000, 625_001]
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        quota: 625_001,
        amount_cny: '8.91',
        exchange_rate: '7.12345678',
        config_version: 7,
      },
    },
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  render(
    <QueryClientProvider client={client}>
      <WithdrawalQuotePreview config={config} />
    </QueryClientProvider>
  )
  const preset = screen.getByRole('button', { name: '$1.250002' })
  fireEvent.click(preset)
  expect(preset).toHaveAttribute('aria-pressed', 'true')
  const input = screen.getByLabelText('Preview amount (USD)')
  expect(input).toHaveValue(1.250002)
  fireEvent.keyDown(input, { key: 'Enter' })
  expect(await screen.findByText('8.91 CNY')).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/user/operations/withdrawal-preview',
    { config, quota: 625_001 },
    expect.anything()
  )
  fireEvent.change(input, { target: { value: '1.0000001' } })
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(screen.queryByText('8.91 CNY')).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Preview CNY quote' })
  ).toBeDisabled()
})

it('redisplays the typed quota in the new currency and always fetches the preview again', async () => {
  const config = creditConfig()
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        quota: 625_000,
        amount_cny: '8.912345',
        exchange_rate: '7.129876',
        config_version: 7,
      },
    },
  })
  const client = new QueryClient()
  clients.push(client)
  const view = render(
    <QueryClientProvider client={client}>
      <WithdrawalQuotePreview config={config} />
    </QueryClientProvider>
  )
  fireEvent.change(screen.getByLabelText('Preview amount (USD)'), {
    target: { value: '1.250' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Preview CNY quote' }))
  expect(await screen.findByText('8.912345 CNY')).toBeVisible()
  act(() => {
    useSystemConfigStore.getState().setConfig({
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 8,
      },
    })
  })
  const input = screen.getByLabelText('Preview amount (CNY)')
  expect(input).toHaveValue(10)
  expect(screen.getByText('¥10')).toBeVisible()
  expect(screen.getByText('8.912345 CNY')).toBeVisible()
  fireEvent.change(input, { target: { value: '8' } })
  fireEvent.change(input, { target: { value: '10' } })
  fireEvent.click(screen.getByRole('button', { name: 'Preview CNY quote' }))
  expect(await screen.findByText('8.912345 CNY')).toBeVisible()
  view.rerender(
    <QueryClientProvider client={client}>{null}</QueryClientProvider>
  )
  view.rerender(
    <QueryClientProvider client={client}>
      <WithdrawalQuotePreview config={config} />
    </QueryClientProvider>
  )
  fireEvent.change(screen.getByLabelText('Preview amount (CNY)'), {
    target: { value: '10' },
  })
  fireEvent.click(screen.getByRole('button', { name: 'Preview CNY quote' }))
  expect(await screen.findByText('8.912345 CNY')).toBeVisible()
  expect(post).toHaveBeenCalledTimes(3)
  for (const [, body] of post.mock.calls) {
    expect(body).toEqual({ config, quota: 625_000 })
  }
})

it('keeps saved limits and presets while clearing an unfinished preset on a currency change', () => {
  function PolicyForm() {
    const form = useForm({ defaultValues: creditConfig() })
    return (
      <FormProvider {...form}>
        <WithdrawalPolicyEditor disabled={false} />
      </FormProvider>
    )
  }

  const client = new QueryClient()
  clients.push(client)
  render(
    <QueryClientProvider client={client}>
      <PolicyForm />
    </QueryClientProvider>
  )
  fireEvent.change(screen.getByLabelText('Add amount (USD)'), {
    target: { value: '2' },
  })
  act(() => {
    useSystemConfigStore.getState().setConfig({
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CUSTOM',
        customCurrencySymbol: 'PTS',
        customCurrencyExchangeRate: 4,
      },
    })
  })
  expect(screen.getByLabelText('Minimum withdrawal amount (PTS)')).toHaveValue(
    4
  )
  expect(screen.getByLabelText('Maximum withdrawal amount (PTS)')).toHaveValue(
    0
  )
  expect(screen.getByLabelText('Add amount (PTS)')).toHaveValue(null)
  expect(screen.getByRole('button', { name: 'Add' })).toBeDisabled()
  const input = screen.getByLabelText('Add amount (PTS)')
  fireEvent.change(input, { target: { value: '0.0000001' } })
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(
    screen.getByText('Enter a valid amount within the supported range')
  ).toBeVisible()
  fireEvent.change(input, { target: { value: '8' } })
  fireEvent.click(screen.getByRole('button', { name: 'Add' }))
  expect(
    screen.getByRole('button', { name: 'Remove amount PTS 8' })
  ).toBeVisible()
  fireEvent.click(screen.getByRole('button', { name: 'Remove amount PTS 8' }))
  expect(
    screen.queryByRole('button', { name: 'Remove amount PTS 8' })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Remove amount PTS 4' })
  ).toBeVisible()
})
