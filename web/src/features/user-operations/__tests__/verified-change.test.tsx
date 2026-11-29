import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { api } from '@/lib/api'

import { submitOperationsChange } from '../api'
import { useVerifiedChange } from '../hooks/use-verified-change'
import type { OperationsChange } from '../types'
import { creditConfig } from './fixtures'

function Harness() {
  const { mutation, verification } = useVerifiedChange()
  return (
    <>
      <button
        type='button'
        disabled={mutation.isPending}
        onClick={() =>
          mutation.mutate({ kind: 'config', config: creditConfig() })
        }
      >
        Save policy
      </button>
      {mutation.isSuccess && (
        <p>{mutation.data ? 'Policy saved' : 'Cancelled'}</p>
      )}
      {mutation.isError && <p role='alert'>{mutation.error.message}</p>}
      <SecureVerificationDialog {...verification.dialogProps} />
    </>
  )
}

function renderHarness() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <Harness />
    </QueryClientProvider>
  )
}

it('uses server-generated context and sends the identical policy with nonreplayable proof', async () => {
  const context = { version: 7, policy_hash: 'server-policy-hash' }
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        scope: 'admin.user.credit_config',
        methods: [{ method: 'session', available: true }],
        oauth_providers: [],
        password_encryption_enabled: false,
      },
    },
  })
  const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === '/api/user/operations/verification') {
      return {
        data: {
          success: true,
          data: { scope: 'admin.user.credit_config', context },
        },
      }
    }
    return {
      data: {
        success: true,
        data: {
          proof_token: 'one-use-proof',
          scope: 'admin.user.credit_config',
          expires_at: 9999999999,
          method: 'session',
        },
      },
    }
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  renderHarness()
  fireEvent.click(screen.getByRole('button', { name: 'Save policy' }))
  expect(await screen.findByText('Policy saved')).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/user/operations/verification',
    { kind: 'config', config: creditConfig() },
    expect.objectContaining({ signal: expect.any(AbortSignal) })
  )
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    { method: 'session', scope: 'admin.user.credit_config', context },
    expect.anything()
  )
  expect(put).toHaveBeenCalledWith(
    '/api/user/operations/config',
    creditConfig(),
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'one-use-proof' },
      singleUseAuthorization: true,
    })
  )
})

it('does not submit a policy when the user cancels verification', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        scope: 'admin.user.credit_config',
        methods: [{ method: 'password', available: true }],
        oauth_providers: [],
        password_encryption_enabled: false,
      },
    },
  })
  vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        scope: 'admin.user.credit_config',
        context: { version: 7, policy_hash: 'hash' },
      },
    },
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  renderHarness()
  fireEvent.click(screen.getByRole('button', { name: 'Save policy' }))
  fireEvent.click(await screen.findByRole('button', { name: 'Cancel' }))
  expect(await screen.findByText('Cancelled')).toBeVisible()
  expect(put).not.toHaveBeenCalled()
})

it('preserves preparation denial and never sends the protected write', async () => {
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: false, message: 'Only root can update this policy' },
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  renderHarness()
  fireEvent.click(screen.getByRole('button', { name: 'Save policy' }))
  await waitFor(() =>
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Only root can update this policy'
    )
  )
  expect(put).not.toHaveBeenCalled()
})

it('preserves the profile endpoint and exact change when submitting with a one-use proof', async () => {
  const change = {
    level_override: '',
    earnings_paused: true,
    reason: 'Pause earnings after review',
  }
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true } })
  const signal = new AbortController().signal
  await submitOperationsChange(
    { kind: 'profile', user_id: 12, change },
    'profile-proof',
    signal
  )
  expect(post).toHaveBeenCalledWith(
    '/api/user/operations/profiles/12',
    change,
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'profile-proof' },
      singleUseAuthorization: true,
      signal,
    })
  )
})

it('keeps the collection run and reviewed CAS change immutable until the one-use proof is submitted', async () => {
  const context = { run_id: 'old-run', change_hash: 'reviewed-change-hash' }
  const scope = 'admin.user.collection_run'
  const input: OperationsChange = {
    kind: 'collection_run',
    run_id: 'old-run',
    change: {
      last_coverage_at: 123,
      confirmed_stopped: true,
      reason: 'Stopped by operator',
    },
  }
  const expected = structuredClone(input)
  let release!: () => void
  const prepared = new Promise<void>((resolve) => {
    release = resolve
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        scope,
        methods: [{ method: 'session', available: true }],
        oauth_providers: [],
        password_encryption_enabled: false,
      },
    },
  })
  const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === '/api/user/operations/verification') {
      await prepared
      return { data: { success: true, data: { scope, context } } }
    }
    if (url === '/api/verify') {
      return {
        data: {
          success: true,
          data: {
            scope,
            method: 'session',
            proof_token: 'bound-proof',
            expires_at: 9999999999,
          },
        },
      }
    }
    return { data: { success: true } }
  })
  const client = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  })
  const hook = renderHook(() => useVerifiedChange(), {
    wrapper: (props) => (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    ),
  })
  act(() => hook.result.current.mutation.mutate(input))
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/user/operations/verification',
      expected,
      expect.anything()
    )
  )
  input.run_id = 'different-run'
  input.change.reason = 'Changed after review'
  input.change.last_coverage_at = 456
  await act(async () => {
    release()
  })
  await waitFor(() => expect(hook.result.current.mutation.isSuccess).toBe(true))
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    { method: 'session', scope, context },
    expect.anything()
  )
  expect(post).toHaveBeenCalledWith(
    '/api/user/operations/collection-runs/old-run/close',
    expected.change,
    expect.objectContaining({
      headers: { 'X-Security-Proof': 'bound-proof' },
      singleUseAuthorization: true,
      signal: expect.any(AbortSignal),
    })
  )
  hook.unmount()
  client.clear()
})
