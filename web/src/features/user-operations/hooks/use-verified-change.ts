import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useSecureVerification } from '@/features/auth/secure-verification'

import { prepareOperationsVerification, submitOperationsChange } from '../api'
import type { OperationsChange, UserCreditConfigResponse } from '../types'

/** Bind the proof to the exact immutable payload prepared by the server. */
export function useVerifiedChange(
  onSaved?: () => void,
  onError?: false | ((error: Error) => void)
) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const verification = useSecureVerification()
  const cancel = verification.cancel
  const operation = useRef<AbortController | null>(null)
  useEffect(
    () => () => {
      operation.current?.abort()
      cancel()
    },
    [cancel]
  )
  const mutation = useMutation({
    retry: false,
    meta: onError !== undefined ? { errorToast: false } : undefined,
    onError: onError || undefined,
    mutationFn: async (input: OperationsChange) => {
      const payload = structuredClone(input)
      const controller = new AbortController()
      operation.current = controller
      try {
        const request = await prepareOperationsVerification(
          payload,
          controller.signal
        )
        if (controller.signal.aborted) return false
        const proof = await verification.requestVerification({
          ...request,
          title: t('Verify user operations change'),
        })
        if (!proof || controller.signal.aborted) return false
        const config = await submitOperationsChange(
          payload,
          proof.proof_token,
          controller.signal
        )
        return { config }
      } finally {
        if (operation.current === controller) operation.current = null
      }
    },
    onSuccess: async (saved, input) => {
      if (!saved) return
      if (saved.config?.commission_cutover) {
        const config = saved.config
        client.setQueryData<UserCreditConfigResponse>(
          ['user-operations', 'config'],
          (previous) => ({ ...previous, ...config })
        )
      }
      toast.success(t('Saved successfully'))
      await Promise.all([
        client.invalidateQueries({ queryKey: ['user-operations'] }),
        client.invalidateQueries({ queryKey: ['user-credit'] }),
        client.invalidateQueries({ queryKey: ['users'] }),
        ...(input.kind === 'config'
          ? [client.invalidateQueries({ queryKey: ['user', 'referral'] })]
          : []),
      ])
      onSaved?.()
    },
  })
  return { mutation, verification }
}
