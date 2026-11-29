import { z } from 'zod'

import type { UserReward, UserRewardAction } from '../types'

export const rewardActionSchema = z.object({
  action: z.enum(['pause', 'resume', 'cancel', 'retry']),
  version: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
  reason: z
    .string()
    .trim()
    .min(1, 'Reason is required')
    .refine(
      (value) => new TextEncoder().encode(value).length <= 200,
      'Reason must not exceed 200 UTF-8 bytes'
    ),
})

/** Server capabilities can restrict, but never expand, the status action matrix. */
export function rewardActions(reward: UserReward): UserRewardAction[] {
  let actions: UserRewardAction[] = []
  if (reward.status === 'pending') actions = ['pause', 'cancel', 'retry']
  if (reward.status === 'paused') actions = ['resume', 'cancel']
  return actions.filter(
    (action) => reward.can_actions?.includes(action) ?? true
  )
}
