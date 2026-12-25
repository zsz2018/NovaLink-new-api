import type { TFunction } from 'i18next'
import { z } from 'zod'

import { ticketCategories, ticketStatuses, type TicketStatus } from '../types'

export const ticketListSearchSchema = z.object({
  p: z
    .number()
    .int()
    .positive()
    .max(Number.MAX_SAFE_INTEGER)
    .optional()
    .catch(undefined),
  page_size: z.number().int().min(1).max(100).optional().catch(undefined),
  category: z.enum(ticketCategories).optional().catch(undefined),
  status: z.enum(ticketStatuses).optional().catch(undefined),
})

export type TicketListSearch = z.infer<typeof ticketListSearchSchema>

export function ticketCategoryOptions(t: TFunction) {
  return [
    { value: 'api_error', label: t('API error') },
    { value: 'general', label: t('General') },
    { value: 'technical_support', label: t('Technical support') },
    { value: 'account', label: t('Account') },
    { value: 'payment', label: t('Billing') },
    { value: 'feature_request', label: t('Feature request') },
    { value: 'issue_report', label: t('Issue report') },
    { value: 'report', label: t('Content report') },
    { value: 'other', label: t('Other') },
  ] as const
}

export function ticketStatusLabels(t: TFunction): Record<TicketStatus, string> {
  return {
    pending: t('Awaiting processing'),
    in_progress: t('In progress'),
    completed: t('Completed'),
    closed: t('Closed'),
  }
}

export function ticketDateTime(
  timestamp: number,
  locale: string | undefined
): string {
  return new Date(timestamp * 1000).toLocaleString(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
}

function ticketBodySchema(requiredMessage: string) {
  return z
    .string()
    .trim()
    .min(1, requiredMessage)
    .refine(
      (value) => [...value].length <= 4000,
      'Messages can contain up to 4,000 characters'
    )
    .refine(
      (value) => !value.includes('\u0000'),
      'Invalid support ticket message'
    )
}

export const ticketReplySchema = z.object({
  body: ticketBodySchema('Enter a message'),
})

export const ticketRequestIdSchema = z
  .string()
  .trim()
  .refine(
    (value) => [...value].length <= 128 && !value.includes('\u0000'),
    'Invalid support ticket filter'
  )

export const createTicketSchema = z
  .object({
    category: z.enum(ticketCategories),
    body: ticketBodySchema('Enter a description'),
    request_id: ticketRequestIdSchema,
  })
  .transform((values) =>
    values.category === 'api_error' ? values : { ...values, request_id: '' }
  )

export type TicketReply = z.infer<typeof ticketReplySchema>
export type CreateTicket = z.infer<typeof createTicketSchema>
