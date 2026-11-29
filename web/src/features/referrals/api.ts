import { queryOptions } from '@tanstack/react-query'

import type { Page, UserCreditConfig } from '@/features/user-operations/types'
import { api } from '@/lib/api'
import {
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'

import type {
  CommissionBasis,
  ReferralChange,
  ReferralInvitee,
  ReferralPurchase,
  ReferralSelf,
  ReferralVerification,
  UserReferralEntry,
  UserReferralReward,
  UserWithdrawal,
  VerifiedReferralPurchase,
  WithdrawalQuote,
} from './types'

interface Envelope<T> {
  success: boolean
  message?: string
  data: T
}
const base = '/api/user/referral'
const operations = '/api/user/operations/referral'

async function getData<T>(
  url: string,
  signal?: AbortSignal,
  params?: object
): Promise<T> {
  const response = requireServerSuccess(
    (
      await api.get<Envelope<T>>(url, {
        signal,
        params,
        disableDuplicate: Boolean(signal),
      })
    ).data
  )
  if (response.data == null) {
    throw createServerError(response, 'No data returned')
  }
  return response.data
}

async function postData<T>(
  url: string,
  payload: unknown,
  signal?: AbortSignal
): Promise<T> {
  const response = requireServerSuccess(
    (await api.post<Envelope<T>>(url, payload, { signal })).data
  )
  if (response.data == null) {
    throw createServerError(response, 'No data returned')
  }
  return response.data
}

export const referralAccountQuery = queryOptions({
  queryKey: ['user', 'referral', 'account'],
  queryFn: ({ signal }) => getData<ReferralSelf>(base, signal),
  refetchOnWindowFocus: true,
})
export const getReferralInvitees = (
  p: number,
  pageSize: number,
  signal?: AbortSignal
) =>
  getData<Page<ReferralInvitee>>(`${base}/invitees`, signal, {
    p,
    page_size: pageSize,
  })
export const getReferralPurchases = (
  p: number,
  pageSize: number,
  signal?: AbortSignal,
  lotId?: number
) =>
  getData<Page<ReferralPurchase>>(`${base}/purchases`, signal, {
    p,
    page_size: pageSize,
    ...(lotId === undefined ? {} : { lot_id: lotId }),
  })
export const getReferralRewards = (
  p: number,
  pageSize: number,
  basis: CommissionBasis,
  admin = false,
  signal?: AbortSignal
) =>
  getData<Page<UserReferralReward>>(
    `${admin ? operations : base}/rewards`,
    signal,
    { p, page_size: pageSize, basis }
  )
export const getVerifiedReferralLot = (lotId: number, signal?: AbortSignal) =>
  getData<Page<ReferralPurchase>>(`${operations}/purchases`, signal, {
    p: 1,
    page_size: 10,
    lot_id: lotId,
  })
export const getVerifiedReferralPurchases = (
  p: number,
  pageSize: number,
  signal?: AbortSignal
) =>
  getData<Page<VerifiedReferralPurchase>>(`${operations}/purchases`, signal, {
    p,
    page_size: pageSize,
  })
export const getWithdrawals = (
  p: number,
  pageSize: number,
  admin = false,
  signal?: AbortSignal
) =>
  getData<Page<UserWithdrawal>>(
    `${admin ? operations : base}/withdrawals`,
    signal,
    { p, page_size: pageSize }
  )
export const getWithdrawalDetail = (id: number, signal?: AbortSignal) =>
  getData<UserWithdrawal>(`${operations}/withdrawals/${id}`, signal)
export const getWithdrawalEvents = (
  id: number,
  p: number,
  pageSize: number,
  signal?: AbortSignal
) =>
  getData<Page<UserReferralEntry>>(
    `${operations}/withdrawals/${id}/events`,
    signal,
    { p, page_size: pageSize }
  )
export const getWithdrawalQuote = (quota: number, signal?: AbortSignal) =>
  postData<WithdrawalQuote>(`${base}/quote`, { quota }, signal)
export const previewWithdrawal = (
  config: UserCreditConfig,
  quota: number,
  signal?: AbortSignal
) =>
  postData<WithdrawalQuote>(
    '/api/user/operations/withdrawal-preview',
    { config, quota },
    signal
  )
export const prepareReferralVerification = (
  change: ReferralChange,
  signal?: AbortSignal
) => postData<ReferralVerification>(`${base}/verification`, change, signal)

export async function submitReferralChange(
  change: ReferralChange,
  proof: string,
  signal?: AbortSignal
): Promise<void> {
  requireServerSuccess(
    (
      await api.post(`${base}/changes`, change, {
        signal,
        headers: { 'X-Security-Proof': proof },
        singleUseAuthorization: true,
      })
    ).data
  )
}
