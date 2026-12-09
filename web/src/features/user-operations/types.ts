import type { ReferralMode } from '@/features/referrals/types'

export interface UserCreditLevel {
  id: string
  name: string
  min_invited_purchasers: number
  min_referral_purchase_quota: number
  referral_percentage: number
  referral_delay_seconds: number
}

export interface UserPurchaseRewardConfig {
  enabled: boolean
  mode: 'fixed' | 'percentage'
  fixed_quota: number
  percentage: number
  max_reward_quota: number
  min_purchase_quota: number
  delay_seconds: number
}

export interface UserReferralConfig {
  enabled?: boolean
  mode?: ReferralMode
  effective_from: number
  readonly mode_effective_from?: number
}

export interface ReferralModeChange {
  config_version: number
  from_mode: ReferralMode
  to_mode: ReferralMode
  effective_at: number
  actor_id?: number
  actor_name?: string
}

export interface ReferralModeHistoryPage {
  items: ReferralModeChange[]
  next_before_version?: number
}

export interface UserWithdrawalConfig {
  enabled: boolean
  min_quota: number
  max_quota: number
  amount_options: number[]
  allow_custom_amount: boolean
}

export interface UserCreditConfig {
  version: number
  enabled: boolean
  levels: UserCreditLevel[]
  referral: UserReferralConfig
  withdrawal: UserWithdrawalConfig
  first_purchase: UserPurchaseRewardConfig
  subscription: UserPurchaseRewardConfig
}

export type UserCreditConfigResponse = UserCreditConfig & {
  readonly commission_basis: ReferralMode
  readonly annual_levels_enabled?: boolean
  readonly contribution_rule_version?: number
  readonly commission_cutover?: CommissionCutoverStatus
}

export interface CommissionCutoverStatus {
  id: number
  from_mode: ReferralMode
  to_mode: ReferralMode
  effective_at: number
  scheduled_quota: number
  pending_count: number
  pending_quota: number
  next_due_at: number
  overdue_count: number
  blocked_account_count: number
  held_account_count: number
  retry_count?: number
  overdue_items?: Array<{
    lot_id: number
    due_at: number
    quota: number
    reason:
      | 'account_unavailable'
      | 'earnings_hold'
      | 'awaiting_release'
      | 'retry'
  }>
}

export interface UserCreditSnapshot {
  user_id: number
  effective_level: UserCreditLevel
  purchase_quota: number
  normal_consumption_quota: number
  invited_purchasers: number
  referral_purchase_quota: number
  successful_requests: number
  earnings_paused: boolean
  benefits: UserCreditLevel
  annual_level?: UserAnnualLevelProgress
}

interface AnnualLevelProgress {
  effective_purchase_quota: number
  next_level_remaining_quota: number | null
  next_review_at: number
  history_since: number
}

export interface WeightedContributionProgress extends AnnualLevelProgress {
  contribution_rule_version: 1
  levels_enabled: boolean
  own_purchase_quota: number
  own_online_purchase_quota: number
  own_redemption_purchase_quota: number
  direct_invitee_purchase_quota: number
  direct_invitee_contribution_quota: number
  next_level_quota: number | null
  next_level_name?: string
  retained_until_review: boolean
}

export type UserAnnualLevelProgress =
  | WeightedContributionProgress
  | (AnnualLevelProgress & { contribution_rule_version?: 0 })

export interface UserLevelChange {
  id: number
  effective_at: number
  reason:
    | 'initial'
    | 'annual_review'
    | 'purchase'
    | 'redemption_backfill'
    | 'redemption_purchase'
    | 'admin_override'
    | 'policy_change'
  previous_level_name: string
  level_name: string
  previous_percentage: number
  percentage: number
  wallet_lot_id?: number
}

export interface UserLevelHistoryPage extends Page<UserLevelChange> {
  history_since?: number
}

export type UserRewardAction = 'pause' | 'resume' | 'cancel' | 'retry'

export interface UserRewardActionChange {
  action: UserRewardAction
  version: number
  reason: string
}

export interface UserReward {
  id: number
  reward_key: string
  user_id: number
  related_user_id: number
  kind: string
  quota: number
  destination: string
  status: string
  version: number
  pause_reason: string
  wait_reason: string
  can_actions?: UserRewardAction[]
  due_at: number
  attempts: number
  last_error: string
  created_at: number
  paid_at: number
}

export interface UserCreditSelf {
  referral_enabled: boolean
  snapshot: UserCreditSnapshot
  levels: UserCreditLevel[]
}

export type SelfRewardStatus = 'pending' | 'paid' | 'all'

export interface SelfRewardPage extends Page<UserReward> {
  counts: Record<SelfRewardStatus, number>
}

export interface UserCreditProfile {
  user_id: number
  username: string
  status: number
  level_id: string
  level_name: string
  level_override: string
  invited_purchasers: number
  referral_purchase_quota: number
  available_quota: number
  frozen_quota: number
  recovery_quota: number
  earnings_paused: boolean
}

export interface UserCreditProfileFilters {
  keyword: string
  status: 'all' | 'enabled' | 'disabled'
  earnings_status: 'all' | 'active' | 'paused'
}

export interface UserRewardFilters {
  status: 'all' | 'pending' | 'paused' | 'paid' | 'cancelled'
  kind: 'all' | 'inviter' | 'invitee' | 'first_purchase' | 'first_subscription'
  start?: number
  end?: number
  user_id?: number
}

export interface UserRewardEvent {
  id: number
  reward_id: number
  actor_id: number
  action: string
  reason: string
  before_status: string
  after_status: string
  created_at: number
}

export interface OperationsHealthAlert {
  code: string
  count: number
}

export interface OperationsHealth {
  generated_at: number
  paused_rewards: number
  cache_sync_pending: number
  pending_reward_quota: number
  alerts: OperationsHealthAlert[]
}

export interface OperationsConfigPreviewLevel {
  id: string
  name: string
  before_count: number
  after_count: number
}

export interface OperationsConfigPreview {
  generated_at: number
  users_evaluated: number
  level_changes: number
  retained_until_review_users: number
  referral_benefit_changes: number
  levels: OperationsConfigPreviewLevel[]
  notes: string[]
  commission_cutover?: CommissionCutoverPreview
}

export interface CommissionCutoverPreview {
  from_mode: ReferralMode
  to_mode: ReferralMode
  eligible_lot_count: number
  inviter_count: number
  scheduled_quota: number
  first_due_at: number
  last_due_at: number
  blocking_hold_count: number
  excluded_cashback_count: number
  items: CommissionCutoverLot[]
  token?: string
}

export interface CommissionCutoverLot {
  lot_id: number
  principal: number
  percentage: number
  quota: number
  delay_seconds: number
  due_at: number
}

export interface UserCreditAdminChange {
  level_override: string
  earnings_paused?: boolean
  reason: string
}

export interface Page<T> {
  items: T[]
  total: number
}

export interface OperationsRange {
  start: number
  end: number
  timezone_offset: number
}

export interface OperationsRank {
  user_id: number
  username: string
  quota: number
  count: number
}

export interface OperationsPayment {
  provider: string
  payment_method: string
  currency: string | null
  recorded_amount: number | null
  verified_amount: number | null
  count: number
  evidence: 'unknown' | 'verified_callback' | 'verified_query'
}

export interface OperationsDailyRevenue {
  verified_cny: number | null
  redemption_cny: number | null
  total_cny: number | null
  included_count: number
  excluded_count: number
}

export interface OperationsDay {
  date: string
  registrations: number
  requests: number
  consumed_quota: number
  redeemed_quota: number
  redemption_count?: number
  revenue?: OperationsDailyRevenue | null
  online_topup_quota: number
  purchased_quota: number
  payments: OperationsPayment[]
}

export interface OperationsPurchaseSummary {
  purchase_count: number
  first_purchase_users: number
  first_purchase_count: number
  repeat_purchase_users: number
  repeat_purchase_count: number
  repeat_purchase_rate: number | null
}

export interface OperationsRegistrationCohort {
  date: string
  registered_users: number
  purchasing_users: number
  purchase_conversion_rate: number | null
}

export interface OperationsUsageRetention {
  day: 1 | 7 | 30
  mature_users: number
  eligible_users: number
  unknown_users: number
  retained_users: number
  rate: number | null
  status: 'available' | 'partial' | 'unavailable' | 'immature'
  reason: string
}

export interface UserOperationsOverview {
  range: OperationsRange
  generated_at: number
  total_users: number
  enabled_users: number
  disabled_users: number
  new_users: number
  active_users: number
  inactive_users: number
  never_used_users: number
  recent_login_users: number
  positive_quota: number
  debt_quota: number
  net_quota: number
  affiliate_quota: number
  debt_users: number
  consumed_quota: number
  requests: number
  successful_topups: number
  online_topup_quota: number
  purchased_quota: number
  purchasing_users: number
  redeemed_quota: number
  redemption_count: number
  revenue_usd_exchange_rate?: number | null
  usage_data_available: boolean
  usage_granularity: string
  payments: OperationsPayment[]
  purchase_summary: OperationsPurchaseSummary
  registration_cohorts: OperationsRegistrationCohort[]
  usage_retention: OperationsUsageRetention[]
  consumption_ranking: OperationsRank[]
  topup_ranking: OperationsRank[]
  invitation_ranking: OperationsRank[]
  effective_invitation_ranking: OperationsRank[]
  effective_invitation_rule: string
  days: OperationsDay[]
}

export interface CollectionRun {
  id: string
  started_at: number
  closed_at: number
  last_coverage_at: number
  status: 'running' | 'stale' | 'closed'
  can_close: boolean
}

export interface CollectionRunCloseChange {
  last_coverage_at: number
  confirmed_stopped: true
  reason: string
}

export type OperationsVerification =
  | {
      scope: 'admin.user.credit_config'
      context: { version: number; policy_hash: string }
    }
  | {
      scope: 'admin.user.reward'
      context: { reward_id: number; change_hash: string }
    }
  | {
      scope: 'admin.user.credit'
      context: { user_id: number; change_hash: string }
    }
  | {
      scope: 'admin.user.collection_run'
      context: { run_id: string; change_hash: string }
    }

export type OperationsChange =
  | { kind: 'config'; config: UserCreditConfig; cutover_preview?: string }
  | { kind: 'profile'; user_id: number; change: UserCreditAdminChange }
  | { kind: 'reward'; reward_id: number; change: UserRewardActionChange }
  | { kind: 'collection_run'; run_id: string; change: CollectionRunCloseChange }
