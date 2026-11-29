import { z } from 'zod'

import type { UserWithdrawalConfig } from '@/features/user-operations/types'

import type {
  UserReferralReward,
  UserWithdrawal,
  WithdrawalAction,
} from '../types'

export const rawQuotaSchema = z
  .number()
  .int()
  .min(1)
  .max(Number.MAX_SAFE_INTEGER)

const reason = z
  .string()
  .trim()
  .min(1, 'Reason is required')
  .refine(
    (value) => new TextEncoder().encode(value).length <= 200,
    'Required, up to 200 UTF-8 bytes'
  )
export const withdrawalPayeeSchema = z.object({
  method: z.enum(['alipay', 'wechat']),
  payee_name: z
    .string()
    .trim()
    .min(1, 'Required')
    .refine(
      (value) =>
        new TextEncoder().encode(value).length <= 128 &&
        !['\r', '\n', '\0'].some((character) => value.includes(character)),
      'Payee name must be a single line of at most 128 UTF-8 bytes'
    ),
  payee_account: z
    .string()
    .trim()
    .min(1, 'Required')
    .refine(
      (value) =>
        new TextEncoder().encode(value).length <= 255 &&
        !['\r', '\n', '\0'].some((character) => value.includes(character)),
      'Payee account must be a single line of at most 255 UTF-8 bytes'
    ),
})
export const withdrawalActionSchema = z.object({
  reason,
  payment_reference: z
    .string()
    .trim()
    .refine(
      (value) =>
        new TextEncoder().encode(value).length <= 128 &&
        !['\r', '\n', '\0'].some((character) => value.includes(character)),
      'Payment reference must be a single line of at most 128 UTF-8 bytes'
    ),
  confirmed_unpaid: z.boolean(),
})
export const referralReversalSchema = z.object({
  quota: rawQuotaSchema,
  reason,
})

export function remainingReferralPrincipal(reward: UserReferralReward): number {
  if (reward.basis === 'consumption') {
    return Math.max(
      0,
      (reward.eligible_consumption_quota ?? 0) -
        (reward.reversed_consumption_quota ?? 0)
    )
  }
  return Math.max(0, reward.purchase_quota - reward.reversed_purchase_quota)
}

export function isWithdrawalQuotaAllowed(
  quota: number,
  policy: UserWithdrawalConfig,
  available = Number.MAX_SAFE_INTEGER
): boolean {
  return (
    rawQuotaSchema.safeParse(quota).success &&
    quota >= policy.min_quota &&
    (policy.max_quota === 0 || quota <= policy.max_quota) &&
    quota <= available &&
    (policy.allow_custom_amount || policy.amount_options.includes(quota))
  )
}

export function withdrawalActions(
  withdrawal: UserWithdrawal,
  actor: { id: number; role: number } | null
): WithdrawalAction[] {
  if (!actor || actor.role < 100) return []
  if (withdrawal.status === 'pending') return ['claim']
  if (withdrawal.status === 'paying' && withdrawal.assigned_to === actor.id) {
    return ['pay', 'reject']
  }
  return []
}
