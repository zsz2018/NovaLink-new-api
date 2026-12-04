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

type ProviderConfig = {
  label: string
  apiFormat: 'anthropic' | 'openai_responses' | 'gemini_native' | 'openai_chat'
  modelRequired?: boolean
}

// These are the native/default formats of the supported provider-import targets.
export const CC_SWITCH_APPS = {
  claude: { label: 'Claude Code', apiFormat: 'anthropic' },
  'claude-desktop': { label: 'Claude Desktop', apiFormat: 'anthropic' },
  codex: { label: 'Codex', apiFormat: 'openai_responses' },
  gemini: { label: 'Gemini CLI', apiFormat: 'gemini_native' },
  agy: { label: 'Antigravity CLI', apiFormat: 'gemini_native' },
  grokbuild: { label: 'Grok Build', apiFormat: 'openai_responses' },
  opencode: {
    label: 'OpenCode',
    apiFormat: 'openai_chat',
    modelRequired: true,
  },
  openclaw: {
    label: 'OpenClaw',
    apiFormat: 'openai_chat',
    modelRequired: true,
  },
  hermes: { label: 'Hermes', apiFormat: 'openai_chat', modelRequired: true },
  pi: { label: 'Pi', apiFormat: 'openai_chat', modelRequired: true },
  mcode: {
    label: 'MiniMax Code',
    apiFormat: 'openai_chat',
    modelRequired: true,
  },
  kimi: { label: 'Kimi Code', apiFormat: 'openai_chat', modelRequired: true },
  dsh: {
    label: 'DeepSeek Harness',
    apiFormat: 'openai_chat',
    modelRequired: true,
  },
  omp: { label: 'Oh My Pi', apiFormat: 'openai_chat', modelRequired: true },
  copilot: {
    label: 'GitHub Copilot CLI',
    apiFormat: 'openai_chat',
    modelRequired: true,
  },
  workbuddy: {
    label: 'WorkBuddy',
    apiFormat: 'openai_chat',
    modelRequired: true,
  },
  zcode: { label: 'ZCode', apiFormat: 'openai_chat', modelRequired: true },
} as const satisfies Record<string, ProviderConfig>

export type CCSwitchApp = keyof typeof CC_SWITCH_APPS
export type CCSwitchModelField =
  | 'model'
  | 'haikuModel'
  | 'sonnetModel'
  | 'opusModel'

export function getCCSwitchAddress(address: string): string | null {
  let url: URL
  try {
    url = new URL(address.trim())
  } catch {
    return null
  }
  // CC Switch interprets commas as separators between alternative endpoints.
  if (
    url.username ||
    url.password ||
    url.search ||
    url.hash ||
    url.href.includes(',')
  ) {
    return null
  }
  const loopback = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)
  if (url.protocol !== 'https:' && !(loopback && url.protocol === 'http:')) {
    return null
  }
  const path = url.pathname.replace(/\/+$/, '').replace(/\/v1(?:beta)?$/, '')
  return `${url.origin}${path}`
}

export function buildCCSwitchLink(
  app: CCSwitchApp,
  name: string,
  address: string,
  apiKey: string,
  models: Partial<Record<CCSwitchModelField, string>>
): string {
  const { apiFormat } = CC_SWITCH_APPS[app]
  let endpoint = apiFormat.startsWith('openai_') ? `${address}/v1` : address
  if (app === 'workbuddy') endpoint += '/chat/completions'
  const params = new URLSearchParams({
    resource: 'provider',
    app,
    name: name.trim(),
    apiFormat,
    endpoint,
    apiKey: apiKey.startsWith('sk-') ? apiKey : `sk-${apiKey}`,
    homepage: address,
  })
  const supportedFields: CCSwitchModelField[] =
    app === 'claude' || app === 'claude-desktop'
      ? ['model', 'haikuModel', 'sonnetModel', 'opusModel']
      : ['model']
  for (const field of supportedFields) {
    const model = models[field]?.trim()
    if (model) params.set(field, model)
  }
  return `ccswitch://v1/import?${params}`
}
