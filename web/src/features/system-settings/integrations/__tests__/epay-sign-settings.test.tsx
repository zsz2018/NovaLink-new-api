/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ALIPAY_ADMIN_PATH } from '@/features/wallet/alipay-direct-api'
import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { PaymentSettingsSection } from '../payment-settings-section'

type PaymentProps = ComponentProps<typeof PaymentSettingsSection>
type PaymentValues = PaymentProps['defaultValues']

const GATEWAYS_PATH = '/api/option/payment-gateways'
const gatewayTabs = [
  ['Epay', 'epay'],
  ['Stripe', 'stripe'],
  ['Creem', 'creem'],
  ['Waffo', 'waffo'],
  ['Waffo Pancake', 'waffo_pancake'],
] as const
const emptyGateways = Object.fromEntries(
  gatewayTabs.map(([, gateway]) => [
    gateway,
    { enabled: false, configured: false },
  ])
)

const defaults: PaymentValues = {
  PayAddress: 'https://pay.example.com',
  EpayId: '1001',
  EpayKey: '',
  EpaySignType: 'MD5',
  EpayMerchantPrivateKey: '',
  EpayPlatformPublicKey: '',
  Price: 7.3,
  MinTopUp: 1,
  CustomCallbackAddress: '',
  PayMethods: '[]',
  AmountOptions: '[]',
  AmountDiscount: '{}',
  StripeApiSecret: '',
  StripeWebhookSecret: '',
  StripePriceId: '',
  StripeUnitPrice: 8,
  StripeMinTopUp: 1,
  StripePromotionCodesEnabled: false,
  CreemApiKey: '',
  CreemWebhookSecret: '',
  CreemTestMode: false,
  CreemProducts: '[]',
}

function PaymentFixture(props: { values: PaymentValues }) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider actionsContainer={actions}>
      <div ref={setActions} />
      <PaymentSettingsSection
        defaultValues={props.values}
        waffoDefaultValues={{
          WaffoApiKey: '',
          WaffoPrivateKey: '',
          WaffoPublicCert: '',
          WaffoSandboxPublicCert: '',
          WaffoSandboxApiKey: '',
          WaffoSandboxPrivateKey: '',
          WaffoSandbox: false,
          WaffoMerchantId: '',
          WaffoCurrency: 'USD',
          WaffoUnitPrice: 1,
          WaffoMinTopUp: 1,
          WaffoNotifyUrl: '',
          WaffoReturnUrl: '',
          WaffoPayMethods: '[]',
        }}
        waffoPancakeDefaultValues={{
          WaffoPancakeMerchantID: '',
          WaffoPancakePrivateKey: '',
          WaffoPancakeReturnURL: '',
        }}
        complianceDefaults={{
          confirmed: true,
          termsVersion: 'v1',
          confirmedAt: 1,
          confirmedBy: 1,
        }}
      />
    </SettingsPageProvider>
  )
}

async function openEpayTab(values: Partial<PaymentValues> = {}) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <PaymentFixture values={{ ...defaults, ...values }} />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: 'Epay' }))
  return user
}

beforeEach(() => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: emptyGateways },
  })
})

afterEach(() => vi.restoreAllMocks())

describe('payment gateway lifecycle', () => {
  it.each(gatewayTabs)(
    'stops %s immediately and waits for the saved state',
    async (tab, gateway) => {
      let enabled = true
      let returnStatus!: (value: unknown) => void
      const nextStatus = new Promise((resolve) => {
        returnStatus = resolve
      })
      vi.mocked(api.get).mockImplementation(async () => {
        if (!enabled) await nextStatus
        return {
          data: {
            success: true,
            data: {
              ...emptyGateways,
              [gateway]: { enabled, configured: true },
            },
          },
        }
      })
      const request = vi.spyOn(api, 'put').mockImplementation(async () => {
        enabled = false
        return { data: { success: true } }
      })
      const remove = vi.spyOn(api, 'delete')
      const user = await openEpayTab()
      await user.click(screen.getByRole('tab', { name: tab }))
      const stop = await screen.findByRole('button', { name: 'Stop' })
      expect(screen.getByRole('status')).toHaveTextContent('Active')
      expect(
        screen.getByRole('button', { name: 'Clear configuration' })
      ).toBeDisabled()
      await user.click(stop)
      expect(request).toHaveBeenCalledExactlyOnceWith(
        `${GATEWAYS_PATH}/${gateway}`,
        { enabled: false }
      )
      expect(remove).not.toHaveBeenCalled()
      expect(stop).toBeDisabled()
      expect(screen.getByRole('status')).toHaveTextContent('Active')
      returnStatus(undefined)
      expect(
        await screen.findByRole('button', { name: 'Enable' })
      ).toBeEnabled()
      expect(screen.getByRole('status')).toHaveTextContent('Stopped')
    }
  )

  it('leaves Stop available when an enabled gateway has incomplete configuration', async () => {
    vi.mocked(api.get).mockResolvedValue({
      data: {
        success: true,
        data: { ...emptyGateways, epay: { enabled: true, configured: false } },
      },
    })
    await openEpayTab()
    expect(await screen.findByRole('button', { name: 'Stop' })).toBeEnabled()
    expect(screen.getByRole('status')).toHaveTextContent(
      'Payment gateway configuration is incomplete'
    )
    expect(
      screen.getByRole('button', { name: 'Clear configuration' })
    ).toBeDisabled()
  })

  it('enables a stopped gateway independently of unsaved form edits', async () => {
    let enabled = false
    vi.mocked(api.get).mockImplementation(async () => ({
      data: {
        success: true,
        data: {
          ...emptyGateways,
          epay: { enabled, configured: true },
        },
      },
    }))
    const request = vi.spyOn(api, 'put').mockImplementation(async () => {
      enabled = true
      return { data: { success: true } }
    })
    const user = await openEpayTab()
    const secret = screen.getByLabelText('Epay secret key')
    await user.type(secret, 'unsaved-secret')
    await user.click(await screen.findByRole('button', { name: 'Enable' }))
    expect(await screen.findByRole('button', { name: 'Stop' })).toBeEnabled()
    expect(request).toHaveBeenCalledExactlyOnceWith(`${GATEWAYS_PATH}/epay`, {
      enabled: true,
    })
    expect(secret).toHaveValue('unsaved-secret')
  })

  it('clears a stopped gateway only after confirmation and refreshes its availability', async () => {
    let configured = true
    vi.mocked(api.get).mockImplementation(async () => ({
      data: {
        success: true,
        data: {
          ...emptyGateways,
          epay: { enabled: false, configured },
        },
      },
    }))
    const request = vi.spyOn(api, 'delete').mockImplementation(async () => {
      configured = false
      return { data: { success: true } }
    })
    const user = await openEpayTab()
    const clear = await screen.findByRole('button', {
      name: 'Clear configuration',
    })
    await user.type(screen.getByLabelText('Epay secret key'), 'unsaved-secret')
    clear.focus()
    await user.keyboard('{Enter}')
    let dialog = screen.getByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(request).not.toHaveBeenCalled()
    await waitFor(() => expect(clear).toHaveFocus())
    await user.click(clear)
    dialog = screen.getByRole('alertdialog')
    await user.click(
      within(dialog).getByRole('button', { name: 'Clear configuration' })
    )
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
    expect(request).toHaveBeenCalledExactlyOnceWith(`${GATEWAYS_PATH}/epay`)
    expect(screen.getByRole('status')).toHaveTextContent('Not configured')
    expect(screen.getByRole('button', { name: 'Enable' })).toBeDisabled()
    expect(screen.getByLabelText('Epay secret key')).toHaveValue('')
  })

  it('allows clearing unreadable credentials with an order reconciliation warning', async () => {
    let credentialUnavailable = true
    vi.mocked(api.get).mockImplementation(async () => ({
      data: {
        success: true,
        data: {
          ...emptyGateways,
          epay: {
            enabled: false,
            configured: false,
            ...(credentialUnavailable && { credential_unavailable: true }),
          },
        },
      },
    }))
    const request = vi.spyOn(api, 'delete').mockImplementation(async () => {
      credentialUnavailable = false
      return { data: { success: true } }
    })
    const user = await openEpayTab()

    const clear = await screen.findByRole('button', {
      name: 'Clear configuration',
    })
    expect(
      screen.getByRole('alert', { name: 'Payment credentials unavailable' })
    ).toBeVisible()
    expect(screen.getByRole('button', { name: 'Enable' })).toBeDisabled()
    expect(clear).toBeEnabled()
    await user.click(clear)
    const dialog = screen.getByRole('alertdialog')
    expect(dialog).toHaveAccessibleDescription(
      /order history is retained.*may require manual reconciliation/i
    )
    expect(request).not.toHaveBeenCalled()
    await user.click(
      within(dialog).getByRole('button', { name: 'Clear configuration' })
    )

    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(request).toHaveBeenCalledExactlyOnceWith(`${GATEWAYS_PATH}/epay`)
    expect(
      screen.queryByRole('alert', { name: 'Payment credentials unavailable' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('Not configured')
  })

  it('keeps the clear dialog and stopped status when the server rejects the deletion', async () => {
    vi.mocked(api.get).mockResolvedValue({
      data: {
        success: true,
        data: {
          ...emptyGateways,
          epay: { enabled: false, configured: true },
        },
      },
    })
    const request = vi.spyOn(api, 'delete').mockResolvedValue({
      data: {
        success: false,
        message_key:
          'Stop the payment gateway before clearing its configuration',
      },
    })
    const user = await openEpayTab()
    await user.click(
      await screen.findByRole('button', { name: 'Clear configuration' })
    )
    const clear = within(screen.getByRole('alertdialog')).getByRole('button', {
      name: 'Clear configuration',
    })
    await user.click(clear)
    expect(request).toHaveBeenCalledExactlyOnceWith(`${GATEWAYS_PATH}/epay`)
    await waitFor(() => expect(clear).toBeEnabled())
    await user.click(
      within(screen.getByRole('alertdialog')).getByRole('button', {
        name: 'Cancel',
      })
    )
    expect(screen.getByRole('status')).toHaveTextContent('Stopped')
  })
})

describe('Epay signature type', () => {
  it('shows only the MD5 secret by default and only the RSA keys after choosing RSA', async () => {
    const user = await openEpayTab()
    expect(
      screen.getByRole('combobox', { name: 'Signature type' })
    ).toHaveTextContent('MD5')
    expect(screen.getByLabelText('Epay secret key')).toHaveAttribute(
      'type',
      'password'
    )
    expect(
      screen.queryByRole('textbox', { name: 'Merchant private key' })
    ).not.toBeInTheDocument()

    await user.click(screen.getByRole('combobox', { name: 'Signature type' }))
    await user.click(screen.getByRole('option', { name: 'RSA' }))

    expect(screen.queryByLabelText('Epay secret key')).not.toBeInTheDocument()
    expect(
      screen.getByRole('textbox', { name: 'Merchant private key' })
    ).toBeVisible()
    expect(
      screen.getByRole('textbox', { name: 'Platform public key' })
    ).toBeVisible()
  })

  it('saves both RSA keys before switching the signature type', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openEpayTab()
    await user.click(screen.getByRole('combobox', { name: 'Signature type' }))
    await user.click(screen.getByRole('option', { name: 'RSA' }))
    await user.type(
      screen.getByRole('textbox', { name: 'Merchant private key' }),
      ' merchant-private-key\n'
    )
    await user.type(
      screen.getByRole('textbox', { name: 'Platform public key' }),
      'platform-public-key'
    )

    await user.click(screen.getByRole('button', { name: 'Save all settings' }))

    await waitFor(() => expect(request).toHaveBeenCalledTimes(3))
    expect(request.mock.calls.map((call) => call[1])).toEqual([
      {
        key: 'payment_setting.epay_merchant_private_key',
        value: 'merchant-private-key',
      },
      {
        key: 'payment_setting.epay_platform_public_key',
        value: 'platform-public-key',
      },
      { key: 'payment_setting.epay_sign_type', value: 'RSA' },
    ])
  })

  it('keeps saved RSA keys when switching back to MD5 with blank key fields', async () => {
    const request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openEpayTab({
      EpaySignType: 'RSA',
      EpayPlatformPublicKey: 'saved-platform-public-key',
    })
    expect(
      screen.getByRole('textbox', { name: 'Merchant private key' })
    ).toHaveValue('')
    const publicKey = screen.getByRole('textbox', {
      name: 'Platform public key',
    })
    expect(publicKey).toHaveValue('saved-platform-public-key')
    await user.clear(publicKey)

    await user.click(screen.getByRole('combobox', { name: 'Signature type' }))
    await user.click(screen.getByRole('option', { name: 'MD5' }))
    await user.click(screen.getByRole('button', { name: 'Save all settings' }))

    await waitFor(() =>
      expect(request).toHaveBeenCalledWith('/api/option/', {
        key: 'payment_setting.epay_sign_type',
        value: 'MD5',
      })
    )
    expect(request).toHaveBeenCalledTimes(1)
  })
})

it('only edits Epay channels and preserves hidden independent provider settings when saving', async () => {
  const stripe = {
    name: 'Historical card',
    type: 'stripe',
    min_topup: '12',
    color: 'blue',
  }
  const channel = { name: 'Original channel', type: 'wxpay' }
  const request = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = await openEpayTab({
    PayMethods: JSON.stringify([stripe, channel]),
  })
  expect(
    screen.getByRole('spinbutton', { name: 'Price (local currency / USD)' })
  ).toHaveValue(7.3)
  expect(screen.queryByText('Historical card')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'JSON Editor' }))
  const panel = screen.getByRole('tabpanel', { name: 'Epay' })
  const editor = within(panel).getByRole('textbox', { name: 'Epay channels' })
  expect((editor as HTMLTextAreaElement).value).toContain('Original channel')
  expect(String((editor as HTMLTextAreaElement).value)).not.toContain('stripe')
  await user.clear(editor)
  await user.paste(JSON.stringify([{ ...channel, name: 'Updated channel' }]))
  await user.click(screen.getByRole('button', { name: 'Save all settings' }))
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith('/api/option/', {
      key: 'PayMethods',
      value: JSON.stringify([{ ...channel, name: 'Updated channel' }, stripe]),
    })
  )
  await user.click(screen.getByRole('tab', { name: 'General' }))
  expect(
    screen.queryByRole('spinbutton', { name: 'Price (local currency / USD)' })
  ).not.toBeInTheDocument()
})

it('saves the custom recharge toggle and range together from General', async () => {
  const request = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = await openEpayTab()
  await user.click(screen.getByRole('tab', { name: 'General' }))
  const minimum = screen.getByRole('spinbutton', {
    name: 'Minimum custom amount',
  })
  const maximum = screen.getByRole('spinbutton', {
    name: 'Maximum custom amount',
  })
  await user.clear(minimum)
  await user.type(minimum, '20')
  await user.clear(maximum)
  await user.type(maximum, '100')
  await user.click(
    screen.getByRole('switch', { name: 'Allow custom top-up amounts' })
  )
  expect(maximum).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Save all settings' }))
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith('/api/option/', {
      key: 'payment_setting.custom_amount',
      value: JSON.stringify({ enabled: false, min: 20, max: 100 }),
    })
  )
})

async function openAlipayTab(
  listOrders: (
    tradeNo?: string,
    merchantId?: number
  ) => unknown[] | Promise<unknown[]> = () => [],
  getTestSellerStatus: () =>
    | 'active'
    | 'disabled'
    | 'archived'
    | 'deleted' = () => 'active'
) {
  vi.mocked(api.get).mockImplementation(async (url, config) => {
    if (url === GATEWAYS_PATH) {
      return { data: { success: true, data: emptyGateways } }
    }
    if (url === `${ALIPAY_ADMIN_PATH}/orders`) {
      const params = config?.params as
        | { trade_no?: string; merchant_id?: number }
        | undefined
      return {
        data: {
          success: true,
          data: await listOrders(params?.trade_no, params?.merchant_id),
        },
      }
    }
    if (url !== ALIPAY_ADMIN_PATH) {
      throw new Error(`Unexpected request: ${url}`)
    }
    return {
      data: {
        success: true,
        data: {
          enabled: false,
          price: '7.3',
          min_topup: 1,
          query_delay_minutes: 5,
          key_configured: true,
          merchants: [
            ...(getTestSellerStatus() === 'deleted'
              ? []
              : [
                  {
                    id: 1,
                    alias: 'Test seller',
                    sandbox: true,
                    enabled: getTestSellerStatus() === 'active',
                    archived: getTestSellerStatus() === 'archived',
                    key_configured: true,
                    daily_limit_fen: 0,
                  },
                ]),
            {
              id: 2,
              alias: 'Other seller',
              sandbox: false,
              enabled: false,
              key_configured: true,
              daily_limit_fen: 0,
            },
          ],
        },
      },
    }
  })
  const user = await openEpayTab()
  await user.click(screen.getByRole('tab', { name: 'Alipay (AIpay)' }))
  return user
}

describe('Alipay credential recovery', () => {
  const affectedMerchant = {
    id: 1,
    alias: 'Test seller',
    app_id: '1001',
    seller_id: '2001',
    sandbox: false,
    enabled: false,
    archived: false,
    priority: 0,
    mode: 'page',
    embedded_verified: false,
    max_order_fen: 0,
    daily_limit_fen: 0,
    key_configured: false,
    credential_unavailable: true,
  }
  const gateway = {
    enabled: false,
    price: '7.3',
    min_topup: 1,
    query_delay_minutes: 5,
    credential_unavailable: true,
  }

  it('shows both recovery guidance and the server key alert when the server key is missing', async () => {
    vi.mocked(api.get).mockImplementation(async (url) => ({
      data: {
        success: true,
        data:
          url === ALIPAY_ADMIN_PATH
            ? {
                ...gateway,
                key_configured: false,
                merchants: [affectedMerchant],
              }
            : emptyGateways,
      },
    }))
    const user = await openEpayTab()
    await user.click(screen.getByRole('tab', { name: 'Alipay (AIpay)' }))

    const enable = await screen.findByRole('switch', {
      name: 'Enable Official Alipay',
    })
    expect(enable).not.toBeChecked()
    expect(enable).toHaveAttribute('aria-disabled', 'true')
    expect(
      screen.getByText(
        /Configure PAYMENT_CREDENTIAL_KEY on the server before enabling Alipay/
      )
    ).toBeVisible()
    expect(screen.getByText(/set a new PAYMENT_CREDENTIAL_KEY/i)).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Add Alipay merchant' })
    ).toBeDisabled()
    expect(
      within(screen.getByRole('article', { name: 'Test seller' })).getByRole(
        'button',
        { name: 'Order list' }
      )
    ).toBeEnabled()
  })

  it('requires both merchant keys before saving and lets the operator explicitly enable Alipay after recovery', async () => {
    let merchantRecovered = false
    let merchantEnabled = false
    let enabled = false
    vi.mocked(api.get).mockImplementation(async (url) => ({
      data: {
        success: true,
        data:
          url === ALIPAY_ADMIN_PATH
            ? {
                ...gateway,
                enabled,
                key_configured: true,
                credential_unavailable: !merchantRecovered,
                merchants: [
                  {
                    ...affectedMerchant,
                    enabled: merchantEnabled,
                    key_configured: merchantRecovered,
                    credential_unavailable: !merchantRecovered,
                  },
                ],
              }
            : emptyGateways,
      },
    }))
    const put = vi.spyOn(api, 'put').mockImplementation(async (url, input) => {
      if (url === ALIPAY_ADMIN_PATH) enabled = true
      if (url === `${ALIPAY_ADMIN_PATH}/merchants/1`) {
        if (merchantRecovered) {
          merchantEnabled = Boolean((input as { enabled: boolean }).enabled)
        }
        merchantRecovered = true
      }
      return { data: { success: true } }
    })
    const user = await openEpayTab()
    await user.click(screen.getByRole('tab', { name: 'Alipay (AIpay)' }))

    const merchant = within(
      await screen.findByRole('article', { name: 'Test seller' })
    )
    expect(merchant.getByText('Payment credentials unavailable')).toBeVisible()
    expect(screen.getByText(/re-enter both keys/i)).toBeVisible()
    await user.click(merchant.getByRole('button', { name: 'Edit' }))
    const dialog = within(
      screen.getByRole('dialog', { name: 'Edit Alipay merchant' })
    )
    const save = dialog.getByRole('button', { name: 'Save' })
    const privateKey = dialog.getByRole('textbox', {
      name: 'Alipay app private key',
    })
    const publicKey = dialog.getByRole('textbox', {
      name: 'Alipay platform public key',
    })
    expect(privateKey).toHaveValue('')
    expect(publicKey).toHaveValue('')
    await user.type(privateKey, 'replacement-private-key')
    await user.click(save)
    expect(
      await dialog.findByText('Enter both Alipay keys to save credentials.')
    ).toBeVisible()
    expect(put).not.toHaveBeenCalled()
    await user.type(publicKey, 'replacement-public-key')
    const enableMerchant = dialog.getByRole('switch', { name: 'Enabled' })
    expect(enableMerchant).not.toBeChecked()
    expect(enableMerchant).toHaveAttribute('aria-disabled', 'true')
    await user.click(save)
    await waitFor(() =>
      expect(
        merchant.queryByText('Payment credentials unavailable')
      ).not.toBeInTheDocument()
    )
    expect(put).toHaveBeenCalledExactlyOnceWith(
      `${ALIPAY_ADMIN_PATH}/merchants/1`,
      expect.objectContaining({
        enabled: false,
        private_key: 'replacement-private-key',
        public_key: 'replacement-public-key',
      })
    )

    await user.click(merchant.getByRole('button', { name: 'Edit' }))
    const recoveredDialog = within(
      screen.getByRole('dialog', { name: 'Edit Alipay merchant' })
    )
    await user.click(recoveredDialog.getByRole('switch', { name: 'Enabled' }))
    await user.click(recoveredDialog.getByRole('button', { name: 'Save' }))
    expect(await merchant.findByText('Enabled')).toBeVisible()
    expect(put).toHaveBeenLastCalledWith(
      `${ALIPAY_ADMIN_PATH}/merchants/1`,
      expect.objectContaining({
        enabled: true,
        private_key: '',
        public_key: '',
      })
    )

    const enable = screen.getByRole('switch', {
      name: 'Enable Official Alipay',
    })
    expect(enable).not.toBeChecked()
    await user.click(enable)
    await user.click(
      screen.getByRole('button', { name: 'Save gateway settings' })
    )
    await waitFor(() =>
      expect(put).toHaveBeenLastCalledWith(
        ALIPAY_ADMIN_PATH,
        expect.objectContaining({ enabled: true })
      )
    )
  })
})

it('shows the official AIpay setup links and callback address in the admin tab', async () => {
  await openAlipayTab()
  expect(
    await screen.findByRole('heading', { name: 'Alipay AIpay gateway' })
  ).toBeVisible()
  expect(screen.getByRole('link', { name: 'AIpay console' })).toHaveAttribute(
    'href',
    'https://aipay.alipay.com/open-flow/tech?product=AI_WEB_APP_PAY'
  )
  expect(
    screen.getByRole('link', { name: 'AI web payment integration guide' })
  ).toHaveAttribute(
    'href',
    'https://aipay.alipay.com/docs/vibe-pay/ai-web-app-payment-qianyi/ai-web-app-payment-integration-guide.html'
  )
  expect(
    screen.getByText('<ServerAddress>/api/alipay-direct/notify')
  ).toBeVisible()
  expect(
    screen.queryByText(/The site sends this address to Alipay/)
  ).not.toBeInTheDocument()
})

it('shows the official Alipay setup and field descriptions without trailing periods', async () => {
  await openAlipayTab()
  expect(
    await screen.findByText(
      'Configure Alipay’s AI web application payment product'
    )
  ).toBeVisible()
  expect(
    screen.getByLabelText('Alipay top-up price (CNY / USD)')
  ).toHaveAccessibleDescription('CNY per USD of wallet credit')
  expect(
    screen.getByLabelText('Automatic query delay (minutes)')
  ).toHaveAccessibleDescription(
    'Queries Alipay if payment is still unconfirmed'
  )
})

it('stacks AIpay guidance before the form on narrow screens and gives the form three fifths of the wide layout', async () => {
  await openAlipayTab()
  const save = await screen.findByRole('button', {
    name: 'Save gateway settings',
  })
  const form = save.closest('form')
  const grid = form?.parentElement
  const guidance = form?.previousElementSibling

  expect(grid).toHaveClass(
    'grid-cols-1',
    '@3xl/alipay-settings:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]'
  )
  expect(grid?.parentElement).toHaveClass('@container/alipay-settings')
  expect(guidance).toContainElement(
    screen.getByRole('heading', { name: 'Alipay AIpay gateway' })
  )
  expect(guidance).toContainElement(screen.getByRole('note'))
  expect(grid?.nextElementSibling).toBe(
    screen.getByRole('region', { name: 'Alipay merchants' })
  )
})

it('stacks the three Alipay fields in a narrow form and aligns their inputs in a wide form', async () => {
  await openAlipayTab()
  const price = await screen.findByLabelText('Alipay top-up price (CNY / USD)')
  const minimum = screen.getByLabelText('Minimum top-up (USD)')
  const delay = screen.getByLabelText('Automatic query delay (minutes)')
  const row = price.closest('[data-slot="form-item"]')?.parentElement

  expect(row).toHaveClass('grid-cols-1', '@md/alipay-form:grid-cols-3')
  for (const input of [price, minimum, delay]) {
    const field = input.closest('[data-slot="form-item"]')
    expect(field?.parentElement).toBe(row)
    expect(field).toHaveClass('@md/alipay-form:grid-rows-subgrid')
  }
})

it('edits the default five-minute Alipay automatic query delay', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = await openAlipayTab()
  const delay = await screen.findByRole('spinbutton', {
    name: 'Automatic query delay (minutes)',
  })
  expect(delay).toHaveValue(5)
  await user.clear(delay)
  await user.type(delay, '8')
  await user.click(
    screen.getByRole('button', { name: 'Save gateway settings' })
  )
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      ALIPAY_ADMIN_PATH,
      expect.objectContaining({ query_delay_minutes: 8 })
    )
  )
})

it('groups the merchant name, environment and status in the column before payment amounts', async () => {
  await openAlipayTab()
  const merchant = within(
    await screen.findByRole('article', { name: 'Test seller' })
  )
  const identity = merchant.getByText('Test seller').parentElement
  const amounts = merchant.getByText('Pending amount').closest('dl')

  expect(identity).toContainElement(merchant.getByText('Sandbox'))
  expect(identity).toContainElement(merchant.getByText('Enabled'))
  expect(identity?.nextElementSibling).toBe(amounts)
  expect(amounts?.parentElement).toHaveClass(
    'grid-cols-1',
    '@md/alipay-merchant:grid-cols-[minmax(0,1fr)_minmax(0,3fr)]'
  )
})

it('distinguishes add, view, disable and delete merchant actions visually', async () => {
  await openAlipayTab()
  const merchant = within(
    await screen.findByRole('article', { name: 'Test seller' })
  )

  expect(
    screen.getByRole('button', { name: 'Add Alipay merchant' })
  ).toHaveClass('bg-blue-700')
  expect(merchant.getByRole('button', { name: 'Edit' })).toHaveClass(
    'border-border'
  )
  expect(merchant.getByRole('button', { name: 'Order list' })).toHaveClass(
    'bg-secondary'
  )
  expect(merchant.getByRole('button', { name: 'Disable' })).toHaveClass(
    'bg-warning/10'
  )
  expect(merchant.getByRole('button', { name: 'Delete' })).toHaveClass(
    'bg-destructive/10',
    'text-red-700'
  )
})

it('opens a right-side order drawer for the selected merchant and returns focus on close', async () => {
  const listOrders = vi.fn((_: string | undefined, merchantId?: number) =>
    merchantId
      ? [
          {
            trade_no: `TEST_ORDER_${merchantId}`,
            merchant_id: merchantId,
            sandbox: merchantId === 1,
            kind: 'wallet',
            status: 'pending',
            amount_fen: 100,
            refund_fen: 0,
          },
        ]
      : []
  )
  const user = await openAlipayTab(listOrders)
  const [first, second] = await screen.findAllByRole('button', {
    name: 'Order list',
  })
  expect(
    screen.queryByRole('dialog', { name: 'Alipay orders' })
  ).not.toBeInTheDocument()
  expect(listOrders).not.toHaveBeenCalled()
  expect(first).toHaveAttribute('aria-haspopup', 'dialog')
  await user.click(first)
  const drawer = await screen.findByRole('dialog', { name: 'Alipay orders' })
  expect(drawer).toHaveAttribute('data-side', 'right')
  const orders = within(drawer)
  expect(
    await orders.findByRole('cell', { name: 'Test seller · Sandbox' })
  ).toBeVisible()
  expect(listOrders).toHaveBeenLastCalledWith(undefined, 1)
  await user.keyboard('{Escape}')
  await waitFor(() => expect(first).toHaveFocus())
  expect(drawer).not.toBeInTheDocument()

  await user.click(second)
  expect(
    await screen.findByRole('cell', { name: 'Other seller · Production' })
  ).toBeVisible()
  expect(
    screen.queryByRole('cell', { name: 'Test seller · Sandbox' })
  ).not.toBeInTheDocument()
  expect(listOrders).toHaveBeenLastCalledWith(undefined, 2)
  await user.click(
    within(screen.getByRole('dialog', { name: 'Alipay orders' })).getByRole(
      'button',
      { name: 'Close' }
    )
  )
  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: 'Alipay orders' })
    ).not.toBeInTheDocument()
  )
})

it.each([
  { orderNo: 'ALI_TEST_ORDER', chooseMerchant: false },
  { orderNo: '202612040000000001', chooseMerchant: true },
])(
  'queries Alipay for $orderNo and shows the returned status',
  async ({ orderNo, chooseMerchant }) => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: true,
        data: { trade_no: 'ALI_TEST_ORDER', status: 'complete' },
      },
    })
    const user = await openAlipayTab()
    await user.click(
      (await screen.findAllByRole('button', { name: 'Order list' }))[0]
    )
    await user.type(
      await screen.findByRole('textbox', { name: 'Order number' }),
      orderNo
    )
    if (!chooseMerchant) {
      await user.click(
        screen.getByRole('combobox', { name: 'Alipay merchant' })
      )
      await user.click(screen.getByRole('option', { name: 'All merchants' }))
    }
    await user.click(screen.getByRole('button', { name: 'Query Alipay' }))
    expect(await screen.findByText('Payment complete')).toBeVisible()
    expect(post).toHaveBeenCalledWith(`${ALIPAY_ADMIN_PATH}/orders/query`, {
      order_no: orderNo,
      ...(chooseMerchant ? { merchant_id: 1 } : {}),
    })
  }
)

it.each([false, true])(
  'removes the selected Alipay merchant when the server reports archived = %s',
  async (archived) => {
    let status: 'active' | 'disabled' | 'archived' | 'deleted' = 'active'
    const remove = vi.spyOn(api, 'delete').mockImplementation(async () => {
      status = archived ? 'archived' : 'deleted'
      return { data: { success: true, data: { archived } } }
    })
    const restore = vi.spyOn(api, 'post').mockImplementation(async () => {
      status = 'disabled'
      return { data: { success: true } }
    })
    const user = await openAlipayTab(undefined, () => status)
    await user.click(
      (await screen.findAllByRole('button', { name: 'Delete' }))[0]
    )
    const dialog = within(
      screen.getByRole('alertdialog', { name: 'Delete Alipay merchant' })
    )
    expect(dialog.getByText(/Test seller/)).toBeVisible()
    expect(remove).not.toHaveBeenCalled()
    await user.click(dialog.getByRole('button', { name: 'Delete' }))
    await waitFor(() =>
      expect(screen.queryByText('Test seller')).not.toBeInTheDocument()
    )
    expect(remove).toHaveBeenCalledWith(`${ALIPAY_ADMIN_PATH}/merchants/1`)

    if (archived) {
      await user.click(
        screen.getByRole('button', { name: 'Archived Alipay merchants' })
      )
      expect(await screen.findByText('Test seller')).toBeVisible()
      await user.click(screen.getByRole('button', { name: 'Restore merchant' }))
      await waitFor(() =>
        expect(restore).toHaveBeenCalledWith(
          `${ALIPAY_ADMIN_PATH}/merchants/1/restore`
        )
      )
      await waitFor(() =>
        expect(
          screen.queryByRole('button', { name: 'Restore merchant' })
        ).not.toBeInTheDocument()
      )
      expect(screen.getByText('Test seller')).toBeVisible()
      expect(
        screen.queryByRole('button', { name: 'Test sandbox checkout' })
      ).not.toBeInTheDocument()
    } else {
      expect(
        screen.queryByRole('button', { name: 'Archived Alipay merchants' })
      ).not.toBeInTheDocument()
    }
  }
)

it('shows sandbox completion from local order status without sending an upstream query from the dialog', async () => {
  const order = {
    trade_no: 'ALI_TEST_ORDER',
    status: 'pending',
    amount_fen: 100,
    mode: 'page',
    expires_at: Math.floor(Date.now() / 1000) + 60,
  }
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: order },
  })
  const user = await openAlipayTab((tradeNo) =>
    tradeNo === order.trade_no
      ? [
          {
            ...order,
            status: 'complete',
            sandbox: true,
            payment_source: 'verified_query',
          },
        ]
      : []
  )
  await user.click(
    await screen.findByRole('button', { name: 'Test sandbox checkout' })
  )
  const dialog = within(screen.getByRole('dialog'))
  await user.click(dialog.getByRole('button', { name: 'Confirm Payment' }))
  expect(await dialog.findByText('Payment complete')).toBeVisible()
  expect(dialog.getByText('Verified Alipay query')).toBeVisible()
  expect(
    dialog.queryByRole('button', { name: 'Refresh payment status' })
  ).not.toBeInTheDocument()
  expect(post).toHaveBeenCalledTimes(1)
  expect(post).toHaveBeenCalledWith(
    `${ALIPAY_ADMIN_PATH}/test-pay`,
    expect.objectContaining({ merchant_id: 1 })
  )
})
