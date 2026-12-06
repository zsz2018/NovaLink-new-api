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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import type { UpdateOptionResponse } from '../types'

const GATEWAYS_PATH = '/api/option/payment-gateways'
export const paymentGatewayStatusKey = ['payment-gateways'] as const

export type Gateway = 'epay' | 'stripe' | 'creem' | 'waffo' | 'waffo_pancake'
type GatewayState = {
  enabled: boolean
  configured: boolean
  credential_unavailable?: boolean
}
type GatewayAction = { gateway: Gateway } & (
  | { kind: 'set-enabled'; enabled: boolean }
  | { kind: 'clear' }
)

export function usePaymentGatewayLifecycle(onCleared: () => void) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const status = useQuery({
    queryKey: paymentGatewayStatusKey,
    queryFn: async ({ signal }) => {
      const response = await api.get<
        UpdateOptionResponse & { data: Record<Gateway, GatewayState> }
      >(GATEWAYS_PATH, { signal, disableDuplicate: true })
      return requireServerSuccess(response.data).data
    },
    meta: { errorToast: false },
  })
  const change = useMutation({
    mutationFn: async (action: GatewayAction) => {
      const path = `${GATEWAYS_PATH}/${action.gateway}`
      const response =
        action.kind === 'clear'
          ? await api.delete<UpdateOptionResponse>(path)
          : await api.put<UpdateOptionResponse>(path, {
              enabled: action.enabled,
            })
      return requireServerSuccess(response.data)
    },
    onSuccess: async (_, action) => {
      if (action.kind === 'clear') {
        await queryClient.invalidateQueries({ queryKey: ['system-options'] })
        onCleared()
      }
    },
    onSettled: async () => {
      await queryClient.invalidateQueries({ queryKey: paymentGatewayStatusKey })
    },
    onError: (error) => handleServerError(error, t('Failed to update setting')),
  })

  return { status, change }
}
