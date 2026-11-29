import { z } from 'zod'

import { parseQuotaFromDollars } from '@/lib/format'

import type { BulkUserAction } from '../types'

export const BULK_USER_TITLES: Record<BulkUserAction, string> = {
  disable: 'Bulk disable',
  enable: 'Bulk enable',
  add_quota: 'Bulk add quota',
}

export const userBulkQuotaSchema = z.object({
  amount: z.string().refine((value) => {
    const amount = Number(value)
    const quota = parseQuotaFromDollars(amount)
    return (
      value.trim() !== '' &&
      Number.isFinite(amount) &&
      amount > 0 &&
      Number.isSafeInteger(quota) &&
      quota > 0
    )
  }, 'Enter a positive amount within the wallet limit'),
})

export type UserBulkQuotaForm = z.infer<typeof userBulkQuotaSchema>
