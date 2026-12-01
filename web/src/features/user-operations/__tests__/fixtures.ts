import type {
  OperationsConfigPreview,
  OperationsHealth,
  UserCreditConfig,
  UserCreditSelf,
  UserReward,
} from '../types'

export function creditConfig(): UserCreditConfig {
  return {
    version: 7,
    enabled: true,
    levels: [
      {
        id: 'basic',
        name: 'Basic',
        referral_percentage: 0,
        referral_delay_seconds: 0,
        min_invited_purchasers: 0,
        min_referral_purchase_quota: 0,
      },
    ],
    referral: {
      enabled: false,
      effective_from: 0,
    },
    withdrawal: {
      enabled: false,
      min_quota: 500000,
      max_quota: 0,
      amount_options: [500000],
      allow_custom_amount: true,
    },
    first_purchase: {
      enabled: false,
      mode: 'fixed',
      fixed_quota: 0,
      percentage: 0,
      max_reward_quota: 0,
      min_purchase_quota: 1,
      delay_seconds: 300,
    },
    subscription: {
      enabled: true,
      mode: 'percentage',
      fixed_quota: 0,
      percentage: 5,
      max_reward_quota: 1000,
      min_purchase_quota: 1,
      delay_seconds: 300,
    },
  }
}

export function configPreview(): OperationsConfigPreview {
  return {
    generated_at: 1760000600,
    users_evaluated: 12,
    level_changes: 3,
    retained_until_review_users: 2,
    referral_benefit_changes: 4,
    levels: [
      {
        id: 'basic',
        name: 'Operator level name',
        before_count: 12,
        after_count: 9,
      },
    ],
    notes: [
      'Preview uses current facts and does not change accounts or pending rewards.',
    ],
  }
}

export function operationsHealth(): OperationsHealth {
  return {
    generated_at: 1760000600,
    paused_rewards: 2,
    cache_sync_pending: 3,
    pending_reward_quota: 250000,
    alerts: [{ code: 'cache_sync_pending', count: 3 }],
  }
}

export function creditSelf(): UserCreditSelf & { rewards: UserReward[] } {
  const level = creditConfig().levels[0]
  return {
    referral_enabled: true,
    levels: [
      level,
      {
        ...level,
        id: 'trusted',
        name: 'Trusted',
        min_invited_purchasers: 2,
        min_referral_purchase_quota: 500000,
        referral_percentage: 5,
      },
    ],
    snapshot: {
      user_id: 12,
      effective_level: level,
      benefits: level,
      purchase_quota: 250000,
      normal_consumption_quota: 50000,
      invited_purchasers: 0,
      referral_purchase_quota: 0,
      successful_requests: 3,
      earnings_paused: false,
    },
    rewards: [
      {
        id: 1,
        reward_key: 'reward-1',
        user_id: 12,
        related_user_id: 13,
        kind: 'inviter',
        quota: 500000,
        destination: 'affiliate',
        status: 'pending',
        version: 1,
        pause_reason: '',
        wait_reason: 'waiting_due',
        due_at: 1800000000,
        attempts: 0,
        last_error: '',
        created_at: 1799980000,
        paid_at: 0,
      },
      {
        id: 2,
        reward_key: 'reward-2',
        user_id: 12,
        related_user_id: 0,
        kind: 'first_purchase',
        quota: 1000000,
        destination: 'wallet',
        status: 'paid',
        version: 2,
        pause_reason: '',
        wait_reason: '',
        due_at: 1700000000,
        attempts: 1,
        last_error: '',
        created_at: 1699999000,
        paid_at: 1700000100,
      },
    ],
  }
}
