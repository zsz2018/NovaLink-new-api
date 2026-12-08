import { z } from 'zod'

export const modelSyncRetentionLimits = { age: 3650, count: 100000 }

export const modelSyncRetentionSchema = z
  .object({
    automatic: z.boolean(),
    mode: z.enum(['age', 'count']),
    value: z.coerce
      .number<number | string>({ error: 'Enter a whole number' })
      .int('Enter a whole number')
      .min(1, 'Value is outside the allowed range'),
  })
  .refine((rule) => rule.value <= modelSyncRetentionLimits[rule.mode], {
    path: ['value'],
    message: 'Value is outside the allowed range',
  })
