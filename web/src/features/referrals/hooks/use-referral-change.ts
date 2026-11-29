import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useSecureVerification } from '@/features/auth/secure-verification'

import { prepareReferralVerification, submitReferralChange } from '../api'
import type { ReferralChange } from '../types'

/** Call submit with the reviewed snapshot; explicit retries reuse its request ID and contents. */
export function useReferralChange(onSaved?: () => void) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const verification = useSecureVerification()
  const cancel = verification.cancel
  const operation = useRef<AbortController | null>(null)
  const busy = useRef(false)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      operation.current?.abort()
      cancel()
    }
  }, [cancel])
  const mutation = useMutation({
    retry: false,
    mutationFn: async (payload: ReferralChange) => {
      const controller = new AbortController()
      operation.current = controller
      try {
        if (!mounted.current) return false
        const request = await prepareReferralVerification(
          payload,
          controller.signal
        )
        if (controller.signal.aborted || !mounted.current) return false
        const proof = await verification.requestVerification({
          ...request,
          title: t('Verify referral earnings change'),
        })
        if (!proof || controller.signal.aborted || !mounted.current) {
          return false
        }
        await submitReferralChange(
          payload,
          proof.proof_token,
          controller.signal
        )
        return !controller.signal.aborted && mounted.current
      } finally {
        if (operation.current === controller) operation.current = null
      }
    },
    onSuccess: async (saved) => {
      if (!saved || !mounted.current) return
      toast.success(t('Saved successfully'))
      await Promise.all([
        client.invalidateQueries({ queryKey: ['user', 'referral'] }),
        client.invalidateQueries({ queryKey: ['wallet'] }),
        client.invalidateQueries({ queryKey: ['user-credit'] }),
        client.invalidateQueries({ queryKey: ['user-operations'] }),
      ])
      if (mounted.current) onSaved?.()
    },
    onSettled: () => {
      busy.current = false
    },
  })
  const mutate = mutation.mutate
  const submit = useCallback(
    (input: ReferralChange) => {
      if (busy.current || !mounted.current) return
      busy.current = true
      // Clone synchronously, before React Query can defer running the mutation function.
      mutate(structuredClone(input))
    },
    [mutate]
  )
  return { mutation, verification, submit }
}
