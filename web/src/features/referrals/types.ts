import type { UserWithdrawalConfig } from '@/features/user-operations/types'

export type CommissionBasis = 'purchase' | 'consumption'
export type ReferralMode = 'off' | CommissionBasis

export interface ReferralInvitee {
  user_id: number
  username: string
  invited_at: number
  eligible_purchase_quota: number
  eligible_consumption_quota?: number
  pending_cashback_quota: number
  settled_cashback_quota: number
}

export interface ReferralPurchase {
  id: number
  user_id: number
  username: string
  credited_at: number
  contribution_expires_at?: number
  commission_cutover_id?: number
  credited_quota: number
  refunded_quota: number
  available_quota: number
  percentage: number | null
  earned_quota: number
  estimated_quota: number | null
  level_id?: string
}

export type ReferralDetailsSection =
  | 'commissions'
  | 'invitees'
  | 'purchases'
  | 'withdrawals'
  | 'benefits'

export interface ReferralAccount {
  user_id: number
  available_quota: number
  frozen_quota: number
  earned_quota: number
  transferred_quota: number
  paid_quota: number
  recovery_quota: number
}

export interface ReferralSelf {
  commission_basis: ReferralMode
  account: ReferralAccount
  policy: UserWithdrawalConfig
  exchange_rate: string
  quota_per_unit: number
  pending_quota: number
}

export interface WithdrawalQuote {
  quota: number
  amount_cny: string
  exchange_rate: string
  config_version: number
}

export interface UserReferralReward {
  id: number
  user_id: number
  related_user_id: number
  source_key: string
  basis?: CommissionBasis
  wallet_lot_id?: number | null
  cutover_id?: number
  purchase_quota: number
  eligible_consumption_quota?: number
  reversed_consumption_quota?: number
  quota: number
  percentage: number
  level_id: string
  policy_version: number
  status: 'pending' | 'available' | 'reversed'
  due_at: number
  created_at: number
  reversed_quota: number
  reversed_purchase_quota: number
  version: number
}

export interface VerifiedReferralPurchase {
  id: number
  user_id: number
  credited_quota: number
  remaining_quota: number
  verified_at: number
}

export type WithdrawalAction = 'claim' | 'pay' | 'reject'
export type WithdrawalStatus =
  | 'pending'
  | 'paying'
  | 'paid'
  | 'cancelled'
  | 'rejected'
export interface UserWithdrawal extends WithdrawalQuote {
  id: number
  user_id: number
  request_id: string
  method: 'alipay' | 'wechat'
  payee_name: string
  payee_account: string
  status: WithdrawalStatus
  version: number
  assigned_to: number
  created_at: number
  updated_at: number
  paid_at: number
  payment_reference: string
  reason: string
}

export interface WithdrawalRequest extends WithdrawalQuote {
  request_id: string
  method: 'alipay' | 'wechat'
  payee_name: string
  payee_account: string
}

export type ReferralChange =
  | { kind: 'create'; request: WithdrawalRequest }
  | { kind: 'transfer'; request_id: string; quota: number }
  | {
      kind: 'cancel'
      id: number
      change: {
        action: 'cancel'
        version: number
        reason: string
        payment_reference: ''
      }
    }
  | {
      kind: 'withdrawal'
      id: number
      change: {
        action: WithdrawalAction
        version: number
        reason: string
        payment_reference: string
      }
    }
  | {
      kind: 'purchase_refund'
      id: number
      quota: number
      request_id: string
      reason: string
    }
  | {
      kind: 'reversal'
      id: number
      version: number
      quota: number
      request_id: string
      reason: string
    }

export interface UserReferralEntry {
  id: number
  user_id: number
  kind: 'freeze' | 'claim' | 'pay' | 'reject' | 'cancel'
  related_id: number
  actor_id: number
  quota: number
  version: number
  reason: string
  created_at: number
}

export interface ReferralVerification {
  scope: 'user.referral.change' | 'admin.user.withdrawal'
  context: { change_hash: string }
}
