import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type { CreateTicket, TicketListSearch } from './lib/tickets'
import type {
  Ticket,
  TicketConversation,
  TicketMessage,
  TicketPage,
  TicketRequest,
  TicketRequestPage,
  TicketStatusAction,
  TicketView,
} from './types'

type TicketResponse<T> = { success: boolean; message: string; data: T }
type MessageCursor = { before: number } | { after: number }

function ticketEndpoint(view: TicketView): string {
  return view === 'admin'
    ? '/api/admin/support-tickets'
    : '/api/support-tickets'
}

export function ticketKeys(view: TicketView, userId: number | undefined) {
  return {
    lists: ['support-tickets', view, userId, 'list'] as const,
    counts: ['support-tickets', view, userId, 'counts'] as const,
    requests: ['support-tickets', 'personal', userId, 'requests'] as const,
    detail: (id: number) =>
      ['support-tickets', view, userId, 'detail', id] as const,
  }
}

export async function listTickets(
  view: TicketView,
  params: TicketListSearch,
  signal: AbortSignal
): Promise<TicketPage> {
  const response = await api.get<TicketResponse<TicketPage>>(
    ticketEndpoint(view),
    {
      params,
      signal,
      disableDuplicate: true,
    }
  )
  return requireServerSuccess(response.data).data
}

export async function getTicket(
  view: TicketView,
  id: number,
  signal: AbortSignal,
  cursor?: MessageCursor,
  quiet = false
): Promise<TicketConversation> {
  const response = await api.get<TicketResponse<TicketConversation>>(
    `${ticketEndpoint(view)}/${id}`,
    {
      params: cursor,
      signal,
      disableDuplicate: true,
      skipErrorHandler: quiet,
    }
  )
  return requireServerSuccess(response.data).data
}

export async function getTicketCount(
  view: TicketView,
  signal: AbortSignal
): Promise<number> {
  const response = await api.get<TicketResponse<{ awaiting_reply: number }>>(
    `${ticketEndpoint(view)}/counts`,
    { signal, disableDuplicate: true, skipErrorHandler: true }
  )
  return requireServerSuccess(response.data).data.awaiting_reply
}

export async function getTicketRequest(
  view: TicketView,
  id: number,
  signal: AbortSignal
): Promise<TicketRequest | null> {
  const response = await api.get<TicketResponse<TicketRequest | null>>(
    `${ticketEndpoint(view)}/${id}/request`,
    { signal, disableDuplicate: true }
  )
  return requireServerSuccess(response.data).data
}

export async function listTicketRequests(
  page: number,
  signal: AbortSignal,
  requestId?: string
): Promise<TicketRequestPage> {
  const response = await api.get<TicketResponse<TicketRequestPage>>(
    `${ticketEndpoint('personal')}/requests`,
    {
      params: requestId ? { p: page, request_id: requestId } : { p: page },
      signal,
      disableDuplicate: true,
    }
  )
  return requireServerSuccess(response.data).data
}

export async function createTicket(values: CreateTicket): Promise<Ticket> {
  const response = await api.post<TicketResponse<Ticket>>(
    ticketEndpoint('personal'),
    values
  )
  return requireServerSuccess(response.data).data
}

export async function replyToTicket(
  view: TicketView,
  id: number,
  body: string
): Promise<TicketMessage> {
  const response = await api.post<TicketResponse<TicketMessage>>(
    `${ticketEndpoint(view)}/${id}/messages`,
    { body }
  )
  return requireServerSuccess(response.data).data
}

export async function markTicketCompletionRead(
  id: number,
  version: number
): Promise<void> {
  const response = await api.patch<TicketResponse<null>>(
    `${ticketEndpoint('personal')}/${id}/completion-read`,
    { version },
    { skipErrorHandler: true }
  )
  requireServerSuccess(response.data)
}

export async function updateTicketStatus(
  view: TicketView,
  id: number,
  action: TicketStatusAction
): Promise<Ticket> {
  const response = await api.patch<TicketResponse<Ticket>>(
    `${ticketEndpoint(view)}/${id}/status`,
    { action }
  )
  return requireServerSuccess(response.data).data
}
