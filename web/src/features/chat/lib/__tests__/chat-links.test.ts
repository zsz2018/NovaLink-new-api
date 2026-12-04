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
import { describe, expect, it } from 'vitest'

import { resolveChatUrl } from '../chat-links'

function decodeProvider(template: string, serverAddress: string): unknown {
  const link = new URL(
    resolveChatUrl({ template, serverAddress, apiKey: 'sk-test-only' })
  )
  return JSON.parse(atob(link.searchParams.get('data') ?? ''))
}

describe('desktop chat provider import', () => {
  it('prefills AionUI v2 with the platform, address and API key', () => {
    const payload = decodeProvider(
      'aionui://provider/add?v=1&data={aionuiConfig}',
      'https://api.example.test'
    )
    expect(payload).toEqual({
      platform: 'new-api',
      base_url: 'https://api.example.test',
      api_key: 'sk-test-only',
    })
  })

  it.each([
    'https://api.example.test/gateway/',
    'https://api.example.test/gateway/v1/',
  ])(
    'imports a DeepChat base URL with a single version suffix from %s',
    (serverAddress) => {
      const payload = decodeProvider(
        'deepchat://provider/install?v=1&data={deepchatConfig}',
        serverAddress
      )
      expect(payload).toEqual({
        id: 'new-api',
        baseUrl: 'https://api.example.test/gateway/v1',
        apiKey: 'sk-test-only',
      })
    }
  )
})
