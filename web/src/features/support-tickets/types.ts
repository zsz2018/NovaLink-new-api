export const ticketCategories = [
  'api_error',
  'general',
  'technical_support',
  'account',
  'payment',
  'feature_request',
  'issue_report',
  'report',
  'other',
] as const

export const ticketStatuses = [
  'pending',
  'in_progress',
  'completed',
  'closed',
] as const

export type TicketCategory = (typeof ticketCategories)[number]
export type TicketStatus = (typeof ticketStatuses)[number]
export type TicketView = 'personal' | 'admin'
export type TicketStatusAction = 'start' | 'complete' | 'close' | 'reopen'

export type Ticket = {
  id: number
  user_id: number
  category: TicketCategory
  subject: string
  request_id?: string
  status: TicketStatus
  created_at: number
  updated_at: number
}

export type TicketMessage = {
  sequence: number
  sender_role: 'user' | 'support'
  sender_name?: string
  body: string
  created_at: number
}

export type TicketPage = {
  items: Ticket[]
  total: number
  page: number
  page_size: number
}

export type TicketRequest = {
  request_id: string
  model_name: string
  created_at: number
  type: 2 | 5
}

export type TicketRequestPage = {
  items: TicketRequest[]
  has_more: boolean
}

export type TicketConversation = {
  ticket: Ticket
  messages: TicketMessage[]
  has_more: boolean
  unread_completion_version?: number
}
