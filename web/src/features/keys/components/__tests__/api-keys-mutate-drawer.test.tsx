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
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, test, vi } from 'vitest'

import type { StatusData } from '@/lib/status-query'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import type { ApiKey } from '../../types'

const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const { api } = await import('@/lib/api')
const { ApiKeysProvider } = await import('../api-keys-provider')
const { ApiKeysMutateDrawer } = await import('../api-keys-mutate-drawer')
const { ApiKeysPrimaryButtons } = await import('../api-keys-primary-buttons')
const { ApiKeysDialogs } = await import('../api-keys-dialogs')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

type ApiMethod = (url: string, data?: unknown) => Promise<{ data: unknown }>
type MockableApi = {
  get: ApiMethod
  post: ApiMethod
}
type RenderedDrawer = {
  queryClient: InstanceType<typeof QueryClient>
}

const apiClient = api as unknown as MockableApi
const originalGet = apiClient.get
const originalPost = apiClient.post
let renderedDrawer: RenderedDrawer | null = null

function installApiFixtures(createdPayloads: Array<Record<string, unknown>>) {
  apiClient.get = async (url) => {
    switch (url) {
      case '/api/status':
        return { data: { data: { default_use_auto_group: true } } }
      case '/api/user/models':
        return { data: { success: true, data: [] } }
      case '/api/user/self/groups':
        return {
          data: {
            success: true,
            data: {
              auto: {
                desc: 'Automatic routing',
                ratio: 'auto',
                has_available_models: true,
              },
              default: {
                desc: 'Standard access',
                ratio: 1,
                has_available_models: true,
              },
              vip: {
                desc: 'Priority access',
                ratio: 2,
                has_available_models: true,
              },
            },
          },
        }
      case '/api/token/auto-groups':
        return {
          data: {
            success: true,
            data: { groups: ['vip', 'default'], max_count: 3 },
          },
        }
      default:
        throw new Error(`Unexpected GET ${url}`)
    }
  }
  apiClient.post = async (url, data) => {
    if (url === '/api/token/batch/keys') {
      const { ids } = data as { ids: number[] }
      return {
        data: {
          success: true,
          data: {
            keys: Object.fromEntries(
              ids.map((id) => [id, `test-only-key-${id}`])
            ),
          },
        },
      }
    }
    expect(url).toBe('/api/token/')
    expect(data && typeof data === 'object').toBeTruthy()
    createdPayloads.push(data as Record<string, unknown>)
    return { data: { success: true, data: { id: createdPayloads.length } } }
  }
}

async function renderCreateDrawer(
  status: StatusData = {},
  available = true
): Promise<void> {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const freshAt = Date.now() + 60_000
  queryClient.setQueryData(
    ['status'],
    { default_use_auto_group: true, ...status },
    { updatedAt: freshAt }
  )
  queryClient.setQueryData(
    ['user-models'],
    { success: true, data: [] },
    { updatedAt: freshAt }
  )
  queryClient.setQueryData(
    ['api-key-group-options'],
    {
      success: true,
      data: {
        auto: {
          desc: 'Automatic routing',
          ratio: 'auto',
          has_available_models: available,
        },
        default: {
          desc: 'Standard access',
          ratio: 1,
          has_available_models: available,
        },
        vip: {
          desc: 'Priority access',
          ratio: 2,
          has_available_models: available,
        },
      },
    },
    { updatedAt: freshAt }
  )
  queryClient.setQueryData(
    ['token-auto-groups'],
    {
      success: true,
      data: { groups: ['vip', 'default'], max_count: 3 },
    },
    { updatedAt: freshAt }
  )
  renderedDrawer = { queryClient }

  render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ApiKeysProvider>
          <ApiKeysPrimaryButtons />
          <ApiKeysDialogs />
        </ApiKeysProvider>
      </I18nextProvider>
    </QueryClientProvider>
  )
  fireEvent.click(screen.getByRole('button', { name: 'Create API Key' }))
  await waitFor(
    () => {
      const saveButton = findButton('Save changes', false)
      expect(saveButton).toBeEnabled()
    },
    { timeout: 1500 }
  )
}

function findButton(text: string, required: true): HTMLButtonElement
function findButton(text: string, required: false): HTMLButtonElement | null
function findButton(text: string, required = true): HTMLButtonElement | null {
  const button = screen
    .queryAllByRole<HTMLButtonElement>('button')
    .find((candidate) => candidate.textContent?.includes(text))
  if (required && !button) {
    throw new Error(`Expected button containing "${text}"`)
  }
  return button ?? null
}

function getControlByLabel(labelText: 'Name' | 'Quantity'): HTMLInputElement
function getControlByLabel(labelText: 'Group'): HTMLButtonElement
function getControlByLabel(labelText: 'Auto group order'): HTMLElement
function getControlByLabel(labelText: string): HTMLElement {
  const label = [...document.querySelectorAll<HTMLLabelElement>('label')].find(
    (candidate) => candidate.textContent?.trim() === labelText
  )
  if (!label) {
    throw new Error(`Expected label "${labelText}"`)
  }

  const control =
    label.control ??
    label
      .closest('[data-slot="form-item"]')
      ?.querySelector<HTMLElement>(
        '[data-slot="form-control"], input, textarea, button[role="combobox"], [role="group"]'
      )
  if (!control) {
    throw new Error(`Expected control for label "${labelText}"`)
  }
  return control
}

function changeInput(input: HTMLInputElement, value: string): void {
  fireEvent.input(input, { target: { value } })
}

function selectComboboxOption(
  trigger: HTMLButtonElement,
  optionDescription: string
): void {
  fireEvent.click(trigger)
  const option = [
    ...document.querySelectorAll<HTMLElement>('[data-slot="command-item"]'),
  ].find((candidate) => candidate.textContent?.includes(optionDescription))
  if (!option) {
    throw new Error(`Expected option containing "${optionDescription}"`)
  }
  fireEvent.click(option)
}

afterEach(() => {
  apiClient.get = originalGet
  apiClient.post = originalPost
  useSystemConfigStore
    .getState()
    .setConfig({ currency: DEFAULT_CURRENCY_CONFIG })
  localStorage.clear()
  if (renderedDrawer) {
    renderedDrawer.queryClient.clear()
    renderedDrawer = null
  }
})

describe('API keys mutate drawer Auto group integration', () => {
  test('reopening without available groups discards the previous unsaved key name', async () => {
    installApiFixtures([])
    await renderCreateDrawer({ default_use_auto_group: false }, false)
    const user = userEvent.setup()
    expect(getControlByLabel('Group')).toHaveTextContent('Follow user group')
    await user.type(getControlByLabel('Name'), 'discard me')
    await user.click(screen.getAllByRole('button', { name: 'Close' })[0])
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    )
    await user.click(screen.getByRole('button', { name: 'Create API Key' }))
    await waitFor(() => expect(findButton('Save changes', true)).toBeEnabled())
    expect(getControlByLabel('Name')).toHaveValue('')
  })

  test('inherits the root Auto order and sends an empty override for every batch-created key', async () => {
    const createdPayloads: Array<Record<string, unknown>> = []
    installApiFixtures(createdPayloads)
    await renderCreateDrawer()

    const groupTrigger = getControlByLabel('Group')
    expect(groupTrigger.textContent?.includes('auto')).toBe(true)
    expect(
      document.body.textContent?.includes(
        'Using the complete global Auto order (2 groups)'
      )
    ).toBe(true)
    expect(
      [
        ...document.querySelectorAll('[data-slot="global-auto-order-name"]'),
      ].map((item) => item.textContent)
    ).toEqual(['vip', 'default'])
    expect(findButton('Restore global Auto', true).disabled).toBe(true)

    changeInput(getControlByLabel('Name'), 'batch')
    changeInput(getControlByLabel('Quantity'), '2')
    fireEvent.click(findButton('Save changes', true))
    await waitFor(() => expect(createdPayloads).toHaveLength(2))

    expect(createdPayloads.length).toBe(2)
    expect(createdPayloads[0]?.name).toBe('batch')
    for (const payload of createdPayloads) {
      expect(payload.group).toBe('auto')
      expect(payload.auto_groups).toEqual([])
      expect(payload.cross_group_retry).toBe(true)
    }
  })

  test('reverts a concrete group back to Follow user group and sends an empty group', async () => {
    const createdPayloads: Array<Record<string, unknown>> = []
    installApiFixtures(createdPayloads)
    await renderCreateDrawer()

    const groupTrigger = getControlByLabel('Group')
    selectComboboxOption(groupTrigger, 'Priority access')
    selectComboboxOption(groupTrigger, 'Follow user group')
    expect(groupTrigger.textContent?.includes('Follow user group')).toBe(true)

    changeInput(getControlByLabel('Name'), 'inherit')
    fireEvent.click(findButton('Save changes', true))
    await waitFor(() => expect(createdPayloads).toHaveLength(1))
    expect(createdPayloads[0]?.group).toBe('')
  })

  test('preserves an unsaved custom order and mode after Auto to ordinary to Auto changes', async () => {
    const createdPayloads: Array<Record<string, unknown>> = []
    installApiFixtures(createdPayloads)
    await renderCreateDrawer()

    const autoOrderControl = getControlByLabel('Auto group order')
    const addGroupTrigger = autoOrderControl.querySelector<HTMLButtonElement>(
      'button[role="combobox"]'
    )
    if (!addGroupTrigger) {
      throw new Error('Expected Auto group order combobox')
    }
    selectComboboxOption(addGroupTrigger, 'Priority access')

    expect(
      document.querySelector('button[aria-label="Remove vip"]')
    ).toBeTruthy()
    expect(document.body.textContent?.includes('1 / 3 groups selected')).toBe(
      true
    )
    expect(findButton('Restore global Auto', true).disabled).toBe(false)

    const groupTrigger = getControlByLabel('Group')
    selectComboboxOption(groupTrigger, 'Standard access')
    expect(document.querySelector('button[aria-label="Remove vip"]')).toBe(null)
    selectComboboxOption(groupTrigger, 'Automatic routing')

    expect(
      document.querySelector('button[aria-label="Remove vip"]')
    ).toBeTruthy()
    expect(document.body.textContent?.includes('1 / 3 groups selected')).toBe(
      true
    )
    expect(findButton('Restore global Auto', true).disabled).toBe(false)

    changeInput(getControlByLabel('Name'), 'custom')
    fireEvent.click(findButton('Save changes', true))
    await waitFor(() => expect(createdPayloads).toHaveLength(1))
    expect(createdPayloads[0]?.auto_groups).toEqual(['vip'])
  })
})

test.each(['paused', '', 'auto'])(
  'editing a key with saved group "%s" preserves it without offering unavailable options',
  async (savedGroup) => {
    installApiFixtures([])
    const get = apiClient.get
    const updatedPayloads: unknown[] = []
    const row: ApiKey = {
      id: 42,
      name: 'saved key',
      status: 1,
      key: '',
      group: savedGroup,
      created_time: 0,
      accessed_time: 0,
      expired_time: -1,
      remain_quota: 0,
      used_quota: 0,
      unlimited_quota: true,
      model_limits_enabled: false,
      model_limits: '',
      allow_ips: '',
      allow_user_quota_query: true,
      auto_groups: savedGroup === 'auto' ? ['paused'] : [],
      cross_group_retry: savedGroup === 'auto',
    }
    apiClient.get = async (url, config) => {
      if (url === '/api/token/42') {
        return { data: { success: true, data: row } }
      }
      if (url.startsWith('/api/user/self/groups')) {
        return {
          data: {
            success: true,
            data: {
              default: {
                desc: 'Standard access',
                ratio: 1,
                has_available_models: true,
              },
              paused: {
                desc: 'Paused access',
                ratio: 2,
                has_available_models: false,
              },
              auto: {
                desc: 'Automatic routing',
                ratio: 'auto',
                has_available_models: false,
              },
            },
          },
        }
      }
      return get(url, config)
    }
    const put = vi.spyOn(api, 'put').mockImplementation(async (_url, data) => {
      updatedPayloads.push(data)
      return { data: { success: true, data: row } }
    })
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    renderedDrawer = { queryClient }

    try {
      render(
        <QueryClientProvider client={queryClient}>
          <I18nextProvider i18n={i18n}>
            <ApiKeysProvider>
              <ApiKeysMutateDrawer
                open
                onOpenChange={vi.fn()}
                currentRow={row}
              />
            </ApiKeysProvider>
          </I18nextProvider>
        </QueryClientProvider>
      )
      await waitFor(() =>
        expect(findButton('Save changes', true)).toBeEnabled()
      )
      const trigger = getControlByLabel('Group')
      expect(trigger).toHaveTextContent(savedGroup || 'Follow user group')
      fireEvent.click(trigger)
      expect(
        screen.getByRole('option', { name: /Standard access/ })
      ).toBeInTheDocument()
      expect(
        screen.queryByRole('option', {
          name: /Paused access|Automatic routing/,
        })
      ).not.toBeInTheDocument()
      fireEvent.keyDown(screen.getByPlaceholderText('Search...'), {
        key: 'Escape',
      })

      if (savedGroup === 'auto') {
        const order = screen.getByRole('group', { name: 'Auto group order' })
        const [paused] = within(order).getAllByRole('listitem')
        expect(within(paused).getByText('2x')).toBeVisible()
      }

      changeInput(getControlByLabel('Name'), 'renamed key')
      fireEvent.click(findButton('Save changes', true))
      await waitFor(() => expect(updatedPayloads).toHaveLength(1))
      expect(updatedPayloads[0]).toMatchObject({
        name: 'renamed key',
        group: savedGroup,
        auto_groups: row.auto_groups,
        cross_group_retry: row.cross_group_retry,
      })
    } finally {
      put.mockRestore()
    }
  }
)

describe('API key creation results', () => {
  test('keeps other routes in the dropdown and copies only the selected URL', async () => {
    const user = userEvent.setup()
    installApiFixtures([])
    const post = vi.spyOn(apiClient, 'post')
    const regionalUrl = 'https://asia.example.com/gateway/openai/v1/'
    await renderCreateDrawer({
      api_info_enabled: true,
      api_info: [
        {
          route: 'Global',
          url: 'https://api.example.com/v1',
          description: 'Worldwide access',
        },
        {
          route: 'Asia',
          url: regionalUrl,
          description: 'Regional access',
        },
      ],
    })

    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'test')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    const dialog = await screen.findByRole('dialog', {
      name: 'API Key created successfully',
    })
    const content = within(dialog)
    const keyList = content.getByRole('list')
    const key = 'sk-test-only-key-1'
    expect(within(keyList).getByText('test')).toBeVisible()
    expect(within(keyList).getByText(key)).toBeVisible()
    const picker = content.getByRole('combobox', { name: 'API Addresses' })
    expect(picker).toHaveTextContent('https://api.example.com/v1')
    expect(picker).toHaveAttribute('aria-expanded', 'false')
    expect(content.queryByText(regionalUrl)).toBeNull()
    expect(post).toHaveBeenCalledWith('/api/token/batch/keys', { ids: [1] })
    expect(await navigator.clipboard.readText()).toBe('')

    await user.click(content.getByRole('button', { name: 'Copy API key' }))
    expect(await navigator.clipboard.readText()).toBe(key)
    picker.focus()
    await user.keyboard('{Enter}')
    const listbox = await screen.findByRole('listbox')
    expect(picker).toHaveAttribute('aria-expanded', 'true')
    expect(
      within(listbox).getByRole('option', { selected: true })
    ).toHaveTextContent('Worldwide access')
    expect(
      within(listbox).getByRole('option', { name: /Regional access/ })
    ).toHaveTextContent(regionalUrl)
    await user.keyboard('{ArrowDown}{Enter}')
    await waitFor(() =>
      expect(picker).toHaveAttribute('aria-expanded', 'false')
    )
    expect(picker).toHaveTextContent(regionalUrl)
    expect(content.getByText(/Regional access/)).toBeVisible()
    expect(content.queryByText(/Worldwide access/)).toBeNull()
    expect(await navigator.clipboard.readText()).toBe(key)
    await user.click(content.getByRole('button', { name: 'Copy API URL' }))
    expect(await navigator.clipboard.readText()).toBe(regionalUrl)
    expect(Object.values(localStorage).join('')).not.toContain(key)
    expect(Object.values(sessionStorage).join('')).not.toContain(key)
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByText(key)).not.toBeInTheDocument())
    post.mockRestore()
  })

  test('shows each successful key when a later create fails during a batch', async () => {
    const created: Array<Record<string, unknown>> = []
    installApiFixtures(created)
    const postFixture = apiClient.post
    apiClient.post = async (url, data) => {
      if (url === '/api/token/' && created.length === 2) {
        throw new Error('Network error')
      }
      return postFixture(url, data)
    }
    await renderCreateDrawer()

    changeInput(getControlByLabel('Name'), 'batch')
    changeInput(getControlByLabel('Quantity'), '3')
    fireEvent.click(findButton('Save changes', true))

    const dialog = await screen.findByRole('dialog', {
      name: 'Successfully created 2 API Key(s)',
    })
    const [keys] = within(dialog).getAllByRole('list')
    expect(within(keys).getAllByRole('listitem')).toHaveLength(2)
    expect(within(keys).getByText('sk-test-only-key-1')).toBeVisible()
    expect(within(keys).getByText('sk-test-only-key-2')).toBeVisible()
  })

  test('offers the API address and list recovery when the key lookup fails', async () => {
    const created: Array<Record<string, unknown>> = []
    installApiFixtures(created)
    const postFixture = apiClient.post
    apiClient.post = async (url, data) => {
      if (url === '/api/token/batch/keys') {
        return { data: { success: false, message: 'Lookup failed' } }
      }
      return postFixture(url, data)
    }
    await renderCreateDrawer({ server_address: 'https://gateway.example.com' })

    changeInput(getControlByLabel('Name'), 'created-without-reveal')
    fireEvent.click(findButton('Save changes', true))

    const dialog = await screen.findByRole('dialog', {
      name: 'API Key created successfully',
    })
    const content = within(dialog)
    expect(content.getByText('created-without-reveal')).toBeVisible()
    expect(dialog).toHaveAccessibleDescription(
      'If a key is missing here, copy it from the API key list.'
    )
    expect(content.queryByRole('button', { name: 'Copy API key' })).toBeNull()
    expect(content.getByText('https://gateway.example.com')).toBeVisible()
    expect(created).toHaveLength(1)
  })
})

describe('API key expiry across editing sessions', () => {
  test.each(['close', 'save'] as const)(
    'keeps an uncached key non-expiring after %s of a key with an expiry',
    async (finish) => {
      installApiFixtures([])
      const first: ApiKey = {
        id: 1,
        name: 'expiring',
        key: '',
        status: 1,
        remain_quota: 0,
        used_quota: 0,
        unlimited_quota: true,
        expired_time: 2000000000,
        created_time: 1,
        accessed_time: 0,
        group: 'default',
        auto_groups: [],
        cross_group_retry: false,
        model_limits_enabled: false,
        model_limits: '',
        allow_ips: '',
        allow_user_quota_query: true,
      }
      const second = { ...first, id: 2, name: 'non-expiring', expired_time: -1 }
      let resolveDetail!: (value: { data: unknown }) => void
      const detail = new Promise<{ data: unknown }>((resolve) => {
        resolveDetail = resolve
      })
      const getFixture = apiClient.get
      const get = vi.spyOn(apiClient, 'get').mockImplementation((url) => {
        if (url === '/api/token/1') {
          return Promise.resolve({ data: { success: true, data: first } })
        }
        if (url === '/api/token/2') return detail
        return getFixture(url)
      })
      const put = vi
        .spyOn(api, 'put')
        .mockResolvedValue({ data: { success: true } })
      const queryClient = new QueryClient({
        defaultOptions: { queries: { retry: false } },
      })
      renderedDrawer = { queryClient }
      const close = vi.fn()
      const tree = (currentRow: ApiKey, open: boolean) => (
        <QueryClientProvider client={queryClient}>
          <I18nextProvider i18n={i18n}>
            <ApiKeysProvider>
              <ApiKeysMutateDrawer
                open={open}
                currentRow={currentRow}
                onOpenChange={close}
              />
            </ApiKeysProvider>
          </I18nextProvider>
        </QueryClientProvider>
      )
      const view = render(tree(first, true))
      await waitFor(() =>
        expect(findButton('Save changes', true)).toBeEnabled()
      )
      await waitFor(() => expect(screen.getByLabelText('Time')).toBeEnabled())

      if (finish === 'save') {
        fireEvent.click(findButton('Save changes', true))
        await waitFor(() => expect(put).toHaveBeenCalled())
        expect(put.mock.calls[0][1]).toMatchObject({
          id: 1,
          expired_time: 2000000000,
        })
      } else {
        fireEvent.click(screen.getAllByRole('button', { name: 'Close' })[0])
      }
      await waitFor(() => expect(close.mock.calls[0]?.[0]).toBe(false))
      view.rerender(tree(first, false))
      await waitFor(() =>
        expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
      )
      view.rerender(tree(second, true))
      await waitFor(() => expect(get).toHaveBeenCalledWith('/api/token/2'))
      expect(findButton('Save changes', true)).toBeDisabled()
      await act(async () =>
        resolveDetail({ data: { success: true, data: second } })
      )
      await waitFor(() =>
        expect(findButton('Save changes', true)).toBeEnabled()
      )
      expect(
        screen.getByRole('button', { name: 'Never expires' })
      ).toBeVisible()
      expect(screen.getByLabelText('Time')).toBeDisabled()
      fireEvent.click(findButton('Save changes', true))
      await waitFor(() =>
        expect(put).toHaveBeenLastCalledWith(
          '/api/token/',
          expect.objectContaining({ id: 2, expired_time: -1 })
        )
      )
    }
  )

  test.each(['Never', 'Clear'])(
    'submits a non-expiring key when its date is cleared with %s',
    async (action) => {
      const payloads: Array<Record<string, unknown>> = []
      installApiFixtures(payloads)
      await renderCreateDrawer()
      changeInput(getControlByLabel('Name'), 'no-expiry')
      fireEvent.click(screen.getByRole('button', { name: '1 Month' }))
      expect(screen.getByLabelText('Time')).toBeEnabled()
      fireEvent.click(screen.getByRole('button', { name: action }))
      expect(
        screen.getByRole('button', { name: 'Never expires' })
      ).toBeVisible()
      expect(screen.getByLabelText('Time')).toBeDisabled()
      fireEvent.click(findButton('Save changes', true))
      await waitFor(() => expect(payloads).toHaveLength(1))
      expect(payloads[0]?.expired_time).toBe(-1)
    }
  )
})

describe('API keys mutate drawer user quota query switch', () => {
  test('sends false for a new key after the switch, which starts on, is turned off', async () => {
    const createdPayloads: Array<Record<string, unknown>> = []
    installApiFixtures(createdPayloads)
    await renderCreateDrawer()

    fireEvent.click(findButton('Advanced Settings', true))
    const quotaQuerySwitch = await screen.findByRole('switch', {
      name: 'Allow querying user quota',
    })
    expect(quotaQuerySwitch).toBeChecked()
    fireEvent.click(quotaQuerySwitch)
    expect(quotaQuerySwitch).not.toBeChecked()

    changeInput(getControlByLabel('Name'), 'no-user-quota')
    fireEvent.click(findButton('Save changes', true))
    await waitFor(() => expect(createdPayloads).toHaveLength(1))
    expect(createdPayloads[0]?.allow_user_quota_query).toBe(false)
  })
})

describe('API key periodic quota reset', () => {
  test('explains per-employee quotas before periodic reset is enabled', async () => {
    installApiFixtures([])
    await renderCreateDrawer()

    const resetSwitch = screen.getByRole('switch', {
      name: 'Periodic quota reset',
    })
    const hint =
      'Enterprise feature: Give each employee an API key with its own per-period quota.'
    expect(resetSwitch).not.toBeChecked()
    expect(screen.getByText(hint)).toBeVisible()
    expect(resetSwitch).toHaveAccessibleDescription(hint)
  })

  test('only shows reset controls with Unlimited selected and sends an explicit disabled configuration', async () => {
    const payloads: Array<Record<string, unknown>> = []
    installApiFixtures(payloads)
    await renderCreateDrawer()
    const user = userEvent.setup()
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'capped key')
    await user.click(
      screen.getByRole('switch', { name: 'Periodic quota reset' })
    )
    expect(
      screen.getByRole('spinbutton', { name: 'Period count' })
    ).toBeVisible()
    await user.click(screen.getByRole('switch', { name: 'Unlimited Quota' }))
    expect(
      screen.queryByRole('switch', { name: 'Periodic quota reset' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('spinbutton', { name: 'Period count' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() =>
      expect(payloads[0]).toMatchObject({
        unlimited_quota: false,
        quota_reset_amount: 0,
        quota_reset_interval: 0,
        quota_reset_unit: '',
      })
    )
  })

  test('saves a decimal CNY amount and the selected period as internal quota', async () => {
    useSystemConfigStore.getState().setConfig({
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 7,
      },
    })
    const payloads: Array<Record<string, unknown>> = []
    installApiFixtures(payloads)
    await renderCreateDrawer()
    const user = userEvent.setup()
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'period key')
    await user.click(
      screen.getByRole('switch', { name: 'Periodic quota reset' })
    )
    const fields = screen.getByRole('group', { name: 'Periodic quota reset' })
    expect(fields).toHaveClass('grid-cols-3')
    expect(
      within(fields).getByRole('combobox', { name: 'Period unit' })
    ).toBeVisible()
    expect(
      within(fields).getByRole('spinbutton', {
        name: 'Quota within period (CNY)',
      })
    ).toBeVisible()
    expect(
      screen.queryByText('Set the amount available each period.')
    ).not.toBeInTheDocument()
    const count = within(fields).getByRole('spinbutton', {
      name: 'Period count',
    })
    await user.clear(count)
    await user.type(count, '2')
    const unit = screen.getByRole('combobox', { name: 'Period unit' })
    expect(
      within(unit)
        .getAllByRole('option')
        .map((option) => option.textContent)
    ).toEqual(['Day', 'Week', 'Month', 'Quarter', 'Year'])
    await user.selectOptions(unit, 'quarter')
    await user.type(
      screen.getByRole('spinbutton', { name: 'Quota within period (CNY)' }),
      '12.34'
    )
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() =>
      expect(payloads[0]).toMatchObject({
        unlimited_quota: true,
        quota_reset_amount: 881429,
        quota_reset_interval: 2,
        quota_reset_unit: 'quarter',
      })
    )
    expect(payloads[0]).not.toHaveProperty('quota_reset_at')
  })

  test('marks invalid period counts and nonpositive amounts without submitting', async () => {
    const payloads: Array<Record<string, unknown>> = []
    installApiFixtures(payloads)
    await renderCreateDrawer()
    const user = userEvent.setup()
    await user.type(
      screen.getByRole('textbox', { name: 'Name' }),
      'invalid reset'
    )
    await user.click(
      screen.getByRole('switch', { name: 'Periodic quota reset' })
    )
    const count = screen.getByRole('spinbutton', { name: 'Period count' })
    const amount = screen.getByRole('spinbutton', {
      name: 'Quota within period (USD)',
    })
    await user.clear(count)
    await user.type(count, '367')
    await user.type(amount, '0')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(count).toHaveAttribute('aria-invalid', 'true'))
    expect(amount).toHaveAttribute('aria-invalid', 'true')
    expect(payloads).toHaveLength(0)
  })
})
