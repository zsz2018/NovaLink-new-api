import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { useReferralChange } from '../hooks/use-referral-change'
import type { ReferralChange } from '../types'

const clients: QueryClient[] = []
afterEach(() => {
  for (const client of clients) client.clear()
  clients.length = 0
})

function hook() {
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  })
  clients.push(client)
  return renderHook(() => useReferralChange(), {
    wrapper: (props) => (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    ),
  })
}

function verification() {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        scope: 'user.referral.change',
        methods: [{ method: 'session', available: true }],
        oauth_providers: [],
        password_encryption_enabled: false,
      },
    },
  })
  return vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === '/api/user/referral/verification') {
      return {
        data: {
          success: true,
          data: {
            scope: 'user.referral.change',
            context: { change_hash: 'server-hash' },
          },
        },
      }
    }
    if (url === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            proof_token: 'fresh-proof',
            scope: 'user.referral.change',
            method: 'session',
            expires_at: 9999999999,
          },
        },
      }
    }
    return { data: { success: true } }
  })
}

it('freezes the exact transfer before preparation and blocks double clicks until completion', async () => {
  const post = verification()
  const change: ReferralChange = {
    kind: 'transfer',
    request_id: 'stable-key',
    quota: 500000,
  }
  const expected = structuredClone(change)
  const result = hook()
  act(() => {
    result.result.current.submit(change)
    result.result.current.submit(change)
    change.quota = 1000000
  })
  await waitFor(() =>
    expect(result.result.current.mutation.isSuccess).toBe(true)
  )
  expect(
    post.mock.calls.filter(([url]) => url === '/api/user/referral/changes')
  ).toHaveLength(1)
  expect(post).toHaveBeenCalledWith(
    '/api/user/referral/verification',
    expected,
    expect.anything()
  )
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    {
      method: 'session',
      scope: 'user.referral.change',
      context: { change_hash: 'server-hash' },
    },
    expect.anything()
  )
  expect(post).toHaveBeenCalledWith(
    '/api/user/referral/changes',
    expected,
    expect.objectContaining({
      singleUseAuthorization: true,
      headers: { 'X-Security-Proof': 'fresh-proof' },
    })
  )
})

it('keeps a failed operation replayable only through an explicit retry with the same request id', async () => {
  const post = verification()
  let lost = true
  const implementation = post.getMockImplementation()
  if (!implementation) throw new Error('Verification fixture is missing')
  post.mockImplementation(async (...args) => {
    if (args[0] === '/api/user/referral/changes' && lost) {
      lost = false
      throw new Error('Response lost')
    }
    return implementation(...args)
  })
  const change: ReferralChange = {
    kind: 'transfer',
    request_id: 'stable-key',
    quota: 500000,
  }
  const result = hook()
  act(() => result.result.current.submit(change))
  await waitFor(() => expect(result.result.current.mutation.isError).toBe(true))
  expect(
    post.mock.calls.filter(([url]) => url === '/api/user/referral/changes')
  ).toHaveLength(1)
  act(() => result.result.current.submit(change))
  await waitFor(() =>
    expect(result.result.current.mutation.isSuccess).toBe(true)
  )
  const writes = post.mock.calls.filter(
    ([url]) => url === '/api/user/referral/changes'
  )
  expect(writes.map(([, payload]) => payload)).toEqual([change, change])
})

it('aborts preparation on unmount and never starts verification or a protected write', async () => {
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  const post = vi.spyOn(api, 'post').mockImplementation(async () => {
    await pending
    return {
      data: {
        success: true,
        data: {
          scope: 'user.referral.change',
          context: { change_hash: 'hash' },
        },
      },
    }
  })
  const result = hook()
  act(() =>
    result.result.current.submit({
      kind: 'transfer',
      request_id: 'stable',
      quota: 1,
    })
  )
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
  const signal = post.mock.calls[0][2]?.signal
  result.unmount()
  expect(signal?.aborted).toBe(true)
  await act(async () => release())
  expect(post).toHaveBeenCalledTimes(1)
})
