import { api } from '@/lib/api'
import {
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'

import type {
  CollectionRun,
  OperationsChange,
  OperationsConfigPreview,
  OperationsHealth,
  OperationsRange,
  OperationsVerification,
  Page,
  ReferralModeHistoryPage,
  SelfRewardPage,
  SelfRewardStatus,
  UserCreditConfig,
  UserCreditConfigResponse,
  UserCreditProfile,
  UserCreditProfileFilters,
  UserCreditSelf,
  UserLevelHistoryPage,
  UserOperationsOverview,
  UserReward,
  UserRewardEvent,
  UserRewardFilters,
} from './types'

interface Envelope<T> {
  success: boolean
  message?: string
  data: T
}
const base = '/api/user/operations'

async function getData<T>(
  url: string,
  params?: object,
  signal?: AbortSignal,
  fallback?: string
): Promise<T> {
  // React Query owns sharing and cancellation for signal-bound reads.
  const { data: response } = await api.get<Envelope<T>>(url, {
    params,
    signal,
    disableDuplicate: Boolean(signal),
  })
  if (response.success === false || response.data == null) {
    throw createServerError(response, fallback ?? 'No data returned')
  }
  return response.data
}

export const getCreditConfig = (signal?: AbortSignal) =>
  getData<UserCreditConfigResponse>(`${base}/config`, undefined, signal)
export const getReferralModeHistory = (
  beforeVersion?: number,
  signal?: AbortSignal
) =>
  getData<ReferralModeHistoryPage>(
    `${base}/config/referral-mode-history`,
    beforeVersion === undefined ? undefined : { before_version: beforeVersion },
    signal,
    'Unable to load referral mode history'
  )
export const getCreditSelf = (signal?: AbortSignal) =>
  getData<UserCreditSelf>('/api/user/credit', undefined, signal)
export const getLevelHistory = (
  params: { p: number; page_size: number },
  signal?: AbortSignal
) => getData<UserLevelHistoryPage>('/api/user/credit/history', params, signal)
export const getSelfRewards = (
  params: { p: number; page_size?: number; status: SelfRewardStatus },
  signal?: AbortSignal
) =>
  getData<SelfRewardPage>(
    '/api/user/credit/rewards',
    { page_size: 10, ...params },
    signal
  )
export const getOperationsOverview = (
  range: OperationsRange,
  signal?: AbortSignal
) => getData<UserOperationsOverview>(`${base}/overview`, range, signal)
export const getCreditProfiles = (
  params: { p: number; page_size?: number } & Partial<UserCreditProfileFilters>,
  signal?: AbortSignal
) =>
  getData<Page<UserCreditProfile>>(
    `${base}/profiles`,
    {
      keyword: '',
      status: 'all',
      earnings_status: 'all',
      page_size: 20,
      ...params,
    },
    signal
  )
export const getRewards = (
  params: { p: number; page_size?: number } & Partial<UserRewardFilters>,
  signal?: AbortSignal
) =>
  getData<Page<UserReward>>(
    `${base}/rewards`,
    { status: 'all', kind: 'all', page_size: 20, ...params },
    signal
  )

export const getRewardEvents = (
  id: number,
  p: number,
  pageSize: number,
  signal?: AbortSignal
) =>
  getData<Page<UserRewardEvent>>(
    `${base}/rewards/${id}/events`,
    { p, page_size: pageSize },
    signal
  )

export const getOperationsHealth = (signal?: AbortSignal) =>
  getData<OperationsHealth>(`${base}/health`, undefined, signal)

export async function previewCreditConfig(
  config: UserCreditConfig,
  params: { p: number; page_size: number },
  signal?: AbortSignal
): Promise<OperationsConfigPreview> {
  const response = requireServerSuccess(
    (
      await api.post<Envelope<OperationsConfigPreview>>(
        `${base}/config/preview`,
        config,
        { params, signal }
      )
    ).data
  )
  if (!response.data) throw createServerError(response, 'No data returned')
  return response.data
}
export const getCollectionRuns = (
  p: number,
  pageSize: number,
  signal?: AbortSignal
) =>
  getData<Page<CollectionRun>>(
    `${base}/collection-runs`,
    { p, page_size: pageSize },
    signal
  )

export async function prepareOperationsVerification(
  change: OperationsChange,
  signal?: AbortSignal
): Promise<OperationsVerification> {
  const response = requireServerSuccess(
    (
      await api.post<Envelope<OperationsVerification>>(
        `${base}/verification`,
        change,
        { signal }
      )
    ).data
  )
  if (!response.data) throw createServerError(response, 'No data returned')
  return response.data
}

export async function submitOperationsChange(
  change: OperationsChange,
  proofToken: string,
  signal?: AbortSignal
): Promise<UserCreditConfigResponse | undefined> {
  const options = {
    headers: { 'X-Security-Proof': proofToken },
    singleUseAuthorization: true,
    signal,
  }
  switch (change.kind) {
    case 'config': {
      const response = requireServerSuccess(
        (
          await api.put<Envelope<UserCreditConfigResponse>>(
            `${base}/config`,
            change.config,
            {
              ...options,
              headers: {
                ...options.headers,
                ...(change.cutover_preview && {
                  'X-Referral-Cutover-Preview': change.cutover_preview,
                }),
              },
            }
          )
        ).data
      )
      return response.data
    }
    case 'profile':
      requireServerSuccess(
        (
          await api.post(
            `${base}/profiles/${change.user_id}`,
            change.change,
            options
          )
        ).data
      )
      return
    case 'reward':
      requireServerSuccess(
        (
          await api.post(
            `${base}/rewards/${change.reward_id}/actions`,
            change.change,
            options
          )
        ).data
      )
      return
    case 'collection_run':
      requireServerSuccess(
        (
          await api.post(
            `${base}/collection-runs/${encodeURIComponent(change.run_id)}/close`,
            change.change,
            options
          )
        ).data
      )
      return
  }
}
