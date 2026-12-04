import { api } from '@/lib/api'
import {
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'

import type { ApiResponse } from './types'

export type AlipayTarget =
  | { amount: number; plan_id?: never }
  | { plan_id: number; amount?: never }
export type AlipayMode = 'qr' | 'embedded' | 'page'
export type AlipayStatus = 'pending' | 'paid' | 'complete' | 'closed' | 'review'
export type AlipayQuote = { amount_fen: number; currency: 'CNY' }
export type AlipayOrder = {
  trade_no: string
  status: AlipayStatus
  amount_fen: number
  expires_at: number
  mode: AlipayMode
  qr_code?: string
  checkout_url?: string
  page_url?: string
  checkout_error?: boolean
}
export type AlipayRequest = AlipayTarget & {
  request_id: string
  prefer_page: boolean
  amount_fen: number
}

export const ALIPAY_USER_PATH = '/api/user/alipay-direct'
export const ALIPAY_ADMIN_PATH = '/api/option/alipay-direct'

export function requireAlipayData<T>(response: ApiResponse<T>): T {
  const data = requireServerSuccess(response).data
  if (!data) throw createServerError(response)
  return data
}

export async function quoteAlipay(target: AlipayTarget): Promise<AlipayQuote> {
  const response = await api.get<ApiResponse<AlipayQuote>>(
    `${ALIPAY_USER_PATH}/quote`,
    { params: target }
  )
  return requireAlipayData(response.data)
}

export async function getAlipayOrder(
  path: string,
  tradeNo: string,
  refresh = false
): Promise<AlipayOrder> {
  const url = `${path}/orders/${encodeURIComponent(tradeNo)}`
  const response = refresh
    ? await api.post<ApiResponse<AlipayOrder>>(`${url}/refresh`)
    : await api.get<ApiResponse<AlipayOrder>>(url)
  return requireAlipayData(response.data)
}

export function alipayCheckoutUrl(value?: string): string | undefined {
  if (!value) return
  try {
    const url = new URL(value)
    if (
      url.origin !== 'https://openapi.alipay.com' &&
      url.origin !== 'https://openapi-sandbox.dl.alipaydev.com'
    ) {
      return
    }
    if (
      url.pathname !== '/gateway.do' ||
      url.username ||
      url.password ||
      url.hash ||
      !url.searchParams.get('sign')
    ) {
      return
    }
    return url.href
  } catch {
    return undefined
  }
}

export function isLiveAlipayOrder(status?: AlipayStatus): boolean {
  return status !== 'closed' && status !== 'complete'
}
