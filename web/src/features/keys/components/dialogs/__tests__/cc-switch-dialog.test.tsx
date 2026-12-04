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
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { CCSwitchDialog } from '../cc-switch-dialog'

let queryClient: QueryClient

beforeEach(() => {
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: Infinity } },
  })
})

afterEach(() => {
  queryClient.clear()
  vi.restoreAllMocks()
})

function renderDialog(
  models = ['gpt-5.4', 'claude-sonnet-4-6'],
  serverAddress = 'https://gateway.example.test/proxy/v1/',
  tokenKey = 'test-only'
) {
  queryClient.setQueryData(['user-models-ccswitch'], {
    success: true,
    data: models,
  })
  render(
    <QueryClientProvider client={queryClient}>
      <CCSwitchDialog
        open
        onOpenChange={vi.fn()}
        tokenKey={tokenKey}
        serverAddress={serverAddress}
      />
    </QueryClientProvider>
  )
}

describe('CC Switch provider import', () => {
  it.each([
    ['Claude Code', 'claude', 'anthropic', '', false],
    ['Claude Desktop', 'claude-desktop', 'anthropic', '', false],
    ['Codex', 'codex', 'openai_responses', '/v1', false],
    ['Gemini CLI', 'gemini', 'gemini_native', '', false],
    ['Antigravity CLI', 'agy', 'gemini_native', '', false],
    ['Grok Build', 'grokbuild', 'openai_responses', '/v1', false],
    ['OpenCode', 'opencode', 'openai_chat', '/v1', true],
    ['OpenClaw', 'openclaw', 'openai_chat', '/v1', true],
    ['Hermes', 'hermes', 'openai_chat', '/v1', true],
    ['Pi', 'pi', 'openai_chat', '/v1', true],
    ['MiniMax Code', 'mcode', 'openai_chat', '/v1', true],
    ['Kimi Code', 'kimi', 'openai_chat', '/v1', true],
    ['DeepSeek Harness', 'dsh', 'openai_chat', '/v1', true],
    ['Oh My Pi', 'omp', 'openai_chat', '/v1', true],
    ['GitHub Copilot CLI', 'copilot', 'openai_chat', '/v1', true],
    ['WorkBuddy', 'workbuddy', 'openai_chat', '/v1/chat/completions', true],
    ['ZCode', 'zcode', 'openai_chat', '/v1', true],
  ])(
    'opens a v1 import with the native configuration for %s',
    async (label, app, format, suffix, requiresModel) => {
      const open = vi.spyOn(window, 'open').mockReturnValue(null)
      renderDialog()
      const user = userEvent.setup()
      await user.click(screen.getByRole('radio', { name: label }))
      if (requiresModel) {
        await user.click(
          screen.getByRole('combobox', { name: 'Primary Model' })
        )
        await user.click(screen.getByRole('option', { name: 'gpt-5.4' }))
      }
      const name = screen.getByRole('textbox', { name: 'Name' })
      await user.clear(name)
      await user.type(name, '站点 + AI & Co')
      await user.click(screen.getByRole('button', { name: 'Open CC Switch' }))

      expect(open).toHaveBeenCalledOnce()
      const [href, target, features] = open.mock.calls[0]
      const url = new URL(String(href))
      expect([url.protocol, url.host, url.pathname]).toEqual([
        'ccswitch:',
        'v1',
        '/import',
      ])
      expect(Object.fromEntries(url.searchParams)).toEqual({
        resource: 'provider',
        app,
        apiFormat: format,
        name: '站点 + AI & Co',
        endpoint: `https://gateway.example.test/proxy${suffix}`,
        apiKey: 'sk-test-only',
        homepage: 'https://gateway.example.test/proxy',
        ...(requiresModel && {
          model: 'gpt-5.4',
        }),
      })
      expect([target, features]).toEqual(['_blank', 'noopener,noreferrer'])
      expect(screen.getByRole('dialog')).toBeVisible()
    }
  )

  it('lets Claude Code clear model overrides and import using its own defaults', async () => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    renderDialog(undefined, 'http://127.0.0.1:3001/', 'sk-test-only')
    const user = userEvent.setup()
    const input = screen.getByRole('combobox', { name: 'Sonnet Model' })
    await user.click(input)
    await user.click(screen.getByRole('option', { name: 'claude-sonnet-4-6' }))
    await user.click(screen.getByRole('button', { name: 'Open CC Switch' }))
    const first = new URL(String(open.mock.calls[0][0])).searchParams
    expect(first.get('sonnetModel')).toBe('claude-sonnet-4-6')
    expect(first.get('apiKey')).toBe('sk-test-only')
    expect(first.get('endpoint')).toBe('http://127.0.0.1:3001')

    await user.click(input)
    await user.click(screen.getByRole('option', { name: 'Use default' }))
    await user.click(screen.getByRole('button', { name: 'Open CC Switch' }))
    expect(
      new URL(String(open.mock.calls[1][0])).searchParams.has('sonnetModel')
    ).toBe(false)
  })

  it('requires a model to import into Pi', async () => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    renderDialog()
    const user = userEvent.setup()
    await user.click(screen.getByRole('radio', { name: 'Pi' }))

    expect(
      screen.getByRole('combobox', { name: 'Primary Model' })
    ).toHaveAttribute('aria-required', 'true')
    expect(
      screen.getByRole('button', { name: 'Open CC Switch' })
    ).toBeDisabled()
    expect(open).not.toHaveBeenCalled()
  })

  it.each([
    ['https://example.test', ''],
    ['http://example.test', 'test-only'],
    ['https://user:password@example.test', 'test-only'],
    ['https://example.test/?token=test', 'test-only'],
    ['https://example.test/,https://other.example.test', 'test-only'],
  ])('blocks import with unsafe or missing input (%s)', (address, key) => {
    renderDialog([], address, key)
    expect(
      screen.getByRole('button', { name: 'Open CC Switch' })
    ).toBeDisabled()
  })
})

describe('CC Switch model selection', () => {
  it.each(['Claude Code', 'Codex', 'Gemini CLI'])(
    'opens %s models outside the clipping dialog and keeps the dialog open after selection',
    async (app) => {
      renderDialog()
      const user = userEvent.setup()
      await user.click(screen.getByRole('radio', { name: app }))
      const input = screen.getByRole('combobox', { name: 'Primary Model' })

      await user.click(input)

      expect(input).toHaveAttribute('aria-expanded', 'true')
      const list = await screen.findByRole('listbox')
      const dialog = screen.getByRole('dialog', { name: 'Import to CC Switch' })
      // The dialog is translated and clips overflow. Its popup must escape
      // that containing block to remain aligned and fully visible.
      expect(dialog).not.toContainElement(list)
      await user.click(screen.getByRole('option', { name: 'gpt-5.4' }))
      await waitFor(() => expect(input).toHaveValue('gpt-5.4'))
      expect(input).toHaveAttribute('aria-expanded', 'false')
      expect(dialog).toBeVisible()
    }
  )

  it('filters model names and supports keyboard selection and Escape without closing the dialog', async () => {
    renderDialog()
    const user = userEvent.setup()
    await user.click(screen.getByRole('radio', { name: 'Codex' }))
    const input = screen.getByRole('combobox', { name: 'Primary Model' })
    await user.click(input)
    await user.type(input, 'sonnet')

    expect(
      screen.queryByRole('option', { name: 'gpt-5.4' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('option', { name: 'claude-sonnet-4-6' })
    ).toBeVisible()
    await user.keyboard('{ArrowDown}{Enter}')
    await waitFor(() => expect(input).toHaveValue('claude-sonnet-4-6'))
    await user.click(input)
    await user.keyboard('{Escape}')

    expect(input).toHaveValue('claude-sonnet-4-6')
    expect(input).toHaveAttribute('aria-expanded', 'false')
    expect(screen.getByRole('dialog')).toBeVisible()
  })

  it('shows an empty result when no models are available and updates an open dropdown when models arrive', async () => {
    renderDialog([])
    const user = userEvent.setup()
    await user.click(screen.getByRole('radio', { name: 'Codex' }))
    const input = screen.getByRole('combobox', { name: 'Primary Model' })
    await user.click(screen.getByRole('button', { name: 'Primary Model' }))

    expect(await screen.findByText('No models found')).toBeVisible()
    await act(async () => {
      queryClient.setQueryData(['user-models-ccswitch'], {
        success: true,
        data: ['gpt-5.4'],
      })
    })
    await user.click(await screen.findByRole('option', { name: 'gpt-5.4' }))
    await waitFor(() => expect(input).toHaveValue('gpt-5.4'))
  })

  it('lets users edit the provider name without opening a model dropdown', async () => {
    renderDialog()
    const user = userEvent.setup()
    const input = screen.getByRole('textbox', { name: 'Name' })

    await user.clear(input)
    await user.type(input, 'Development')

    expect(input).toHaveValue('Development')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
  })
})
