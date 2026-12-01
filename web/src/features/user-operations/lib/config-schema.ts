import { z } from 'zod'

import type { ReferralMode } from '@/features/referrals/types'
import { getCurrencyDisplay } from '@/lib/currency'
import { INVALID_QUOTA_AMOUNT } from '@/lib/quota-amount'

import type { UserCreditConfig } from '../types'
import { SECONDS_PER_MINUTE, WHOLE_MINUTES_ERROR } from './delay'

/** Old saved policies must never silently enable cash benefits. */
export function withReferralDefaults(
  config: UserCreditConfig,
  commissionBasis?: ReferralMode
): UserCreditConfig {
  const unit = Math.ceil(getCurrencyDisplay().config.quotaPerUnit)
  const legacyBasis = config.referral?.enabled
    ? (commissionBasis ?? 'purchase')
    : 'off'
  const mode = config.referral?.mode ?? legacyBasis
  const withdrawal = {
    enabled: false,
    min_quota: unit,
    max_quota: 0,
    amount_options: [unit],
    allow_custom_amount: true,
  }
  const benefits = {
    referral_percentage: 0,
    referral_delay_seconds: 0,
    min_invited_purchasers: 0,
    min_referral_purchase_quota: 0,
  }
  return {
    ...config,
    referral: { effective_from: config.referral?.effective_from ?? 0, mode },
    withdrawal: { ...withdrawal, ...config.withdrawal },
    levels: config.levels.map((level) => ({ ...benefits, ...level })),
  }
}

function isPolicyObject(value: unknown): value is Record<string, unknown> {
  return value != null && typeof value === 'object' && !Array.isArray(value)
}

function samePolicyValue(left: unknown, right: unknown): boolean {
  if (Object.is(left, right)) return true
  if (Array.isArray(left) && Array.isArray(right)) {
    return (
      left.length === right.length &&
      left.every((item, index) => samePolicyValue(item, right[index]))
    )
  }
  if (isPolicyObject(left) && isPolicyObject(right)) {
    return (
      Object.keys(left).length === Object.keys(right).length &&
      Object.entries(left).every(
        ([key, value]) =>
          Object.hasOwn(right, key) && samePolicyValue(value, right[key])
      )
    )
  }
  return false
}

export function rebaseCreditPolicyDraft(
  baseline: UserCreditConfig,
  draft: UserCreditConfig,
  latest: UserCreditConfig
): UserCreditConfig | null {
  let collectionsConflict = false
  const rebase = (
    before: unknown,
    edited: unknown,
    saved: unknown
  ): unknown => {
    if (samePolicyValue(before, edited)) return saved
    if (samePolicyValue(before, saved) || samePolicyValue(edited, saved)) {
      return edited
    }
    if (
      isPolicyObject(before) &&
      isPolicyObject(edited) &&
      isPolicyObject(saved)
    ) {
      return Object.fromEntries(
        Object.entries(saved).map(([key, value]) => [
          key,
          rebase(before[key], edited[key], value),
        ])
      )
    }
    if (
      Array.isArray(before) &&
      Array.isArray(edited) &&
      Array.isArray(saved)
    ) {
      // Level IDs identify rows. Primitive lists and structural edits cannot be merged by position.
      const stableRows =
        before.length === edited.length &&
        before.length === saved.length &&
        before.every(
          (row, index) =>
            isPolicyObject(row) &&
            typeof row.id === 'string' &&
            row.id === edited[index]?.id &&
            row.id === saved[index]?.id
        )
      if (stableRows) {
        return saved.map((row, index) =>
          rebase(before[index], edited[index], row)
        )
      }
      collectionsConflict = true
    }
    return edited
  }
  const merged = rebase(baseline, draft, latest) as UserCreditConfig
  return collectionsConflict ? null : { ...merged, version: latest.version }
}

const integer = z.number().int().min(0).max(Number.MAX_SAFE_INTEGER)
const delaySeconds = z
  .number({
    error: (issue) =>
      Number.isNaN(issue.input) ? WHOLE_MINUTES_ERROR : undefined,
  })
  .int()
  .min(0)
  .max(Number.MAX_SAFE_INTEGER)
const duration = delaySeconds.max(365 * 86400)
export const MAX_WITHDRAWAL_PRESETS = 32
const quota = z
  .number({
    error: (issue) =>
      Number.isNaN(issue.input) ? INVALID_QUOTA_AMOUNT : undefined,
  })
  .int()
  .min(0)
  .max(Number.MAX_SAFE_INTEGER)
const shortText = z.string().trim().min(1, 'Required').max(128)

export const creditLevelSchema = z.object({
  id: shortText.max(64),
  name: shortText,
  referral_percentage: z.number().min(0).max(100),
  min_invited_purchasers: integer,
  min_referral_purchase_quota: quota,
  referral_delay_seconds: duration,
})

const purchaseReward = z.object({
  enabled: z.boolean(),
  mode: z.enum(['fixed', 'percentage']),
  fixed_quota: quota,
  percentage: z.number().min(0).max(100),
  max_reward_quota: quota,
  min_purchase_quota: quota,
  delay_seconds: duration,
})

const creditConfigFields = z.object({
  version: integer,
  enabled: z.boolean(),
  levels: z.array(creditLevelSchema).min(1).max(32),
  referral: z.object({
    enabled: z.boolean().optional(),
    mode: z.enum(['off', 'purchase', 'consumption']).optional(),
    effective_from: integer,
  }),
  withdrawal: z.object({
    enabled: z.boolean(),
    min_quota: quota,
    max_quota: quota,
    amount_options: z.array(quota.min(1)).max(MAX_WITHDRAWAL_PRESETS),
    allow_custom_amount: z.boolean(),
  }),
  first_purchase: purchaseReward,
  subscription: purchaseReward,
})

export function usesWeightedContribution(
  annualLevelsEnabled: boolean | undefined,
  enabled: boolean,
  levelCount: number
): boolean {
  return annualLevelsEnabled === true || (enabled && levelCount > 1)
}

export function creditConfigValidator(
  annualLevelsEnabled: boolean | undefined,
  savedPolicy?: () => UserCreditConfig
) {
  return creditConfigFields.superRefine((config, ctx) => {
    const weighted = usesWeightedContribution(
      annualLevelsEnabled,
      config.enabled,
      config.levels.length
    )
    const saved = savedPolicy?.()
    if (saved) {
      const savedLevels = new Map(
        saved.levels.map((level) => [level.id, level])
      )
      const delays = [
        {
          path: ['first_purchase', 'delay_seconds'],
          value: config.first_purchase.delay_seconds,
          previous: saved.first_purchase.delay_seconds,
        },
        {
          path: ['subscription', 'delay_seconds'],
          value: config.subscription.delay_seconds,
          previous: saved.subscription.delay_seconds,
        },
        ...config.levels.map((level, index) => ({
          path: ['levels', index, 'referral_delay_seconds'],
          value: level.referral_delay_seconds,
          previous: savedLevels.get(level.id)?.referral_delay_seconds,
        })),
      ]
      for (const { path, value, previous } of delays) {
        if (value !== previous && value % SECONDS_PER_MINUTE !== 0) {
          ctx.addIssue({ code: 'custom', path, message: WHOLE_MINUTES_ERROR })
        }
      }
    }
    const withdrawal = config.withdrawal
    if (withdrawal.enabled && withdrawal.min_quota < 1) {
      ctx.addIssue({
        code: 'custom',
        path: ['withdrawal', 'min_quota'],
        message: 'Enabled withdrawals require a positive minimum quota',
      })
    }
    if (
      withdrawal.max_quota > 0 &&
      withdrawal.max_quota < withdrawal.min_quota
    ) {
      ctx.addIssue({
        code: 'custom',
        path: ['withdrawal', 'max_quota'],
        message: 'Maximum withdrawal must be zero or at least the minimum',
      })
    }
    if (
      withdrawal.enabled &&
      !withdrawal.allow_custom_amount &&
      withdrawal.amount_options.length === 0
    ) {
      ctx.addIssue({
        code: 'custom',
        path: ['withdrawal', 'amount_options'],
        message: 'Add a withdrawal preset or allow custom amounts',
      })
    }
    if (
      new Set(withdrawal.amount_options).size !==
        withdrawal.amount_options.length ||
      withdrawal.amount_options.some(
        (value) =>
          value < withdrawal.min_quota ||
          (withdrawal.max_quota > 0 && value > withdrawal.max_quota)
      )
    ) {
      ctx.addIssue({
        code: 'custom',
        path: ['withdrawal', 'amount_options'],
        message:
          'Withdrawal presets must be unique and within the configured limits',
      })
    }
    const ids = new Set<string>()
    const requirementKeys = weighted
      ? (['min_referral_purchase_quota'] as const)
      : (['min_invited_purchasers', 'min_referral_purchase_quota'] as const)
    config.levels.forEach((level, index) => {
      if (ids.has(level.id)) {
        ctx.addIssue({
          code: 'custom',
          path: ['levels', index, 'id'],
          message: 'Level IDs must be unique',
        })
      }
      ids.add(level.id)
      if (index === 0) {
        for (const key of requirementKeys) {
          if (level[key] !== 0) {
            ctx.addIssue({
              code: 'custom',
              path: ['levels', index, key],
              message: 'Base level invitation requirements must be zero',
            })
          }
        }
        return
      }
      const previous = config.levels[index - 1]
      if (level.referral_percentage < previous.referral_percentage) {
        ctx.addIssue({
          code: 'custom',
          path: ['levels', index, 'referral_percentage'],
          message: 'Commission rate cannot be lower than the previous level',
        })
      }
      if (
        !weighted &&
        level.min_invited_purchasers < previous.min_invited_purchasers
      ) {
        ctx.addIssue({
          code: 'custom',
          path: ['levels', index, 'min_invited_purchasers'],
          message:
            'Referral percentages and requirements must be nondecreasing',
        })
      }
      const amount = level.min_referral_purchase_quota
      const previousAmount = previous.min_referral_purchase_quota
      const requiresIncrease =
        weighted ||
        level.min_invited_purchasers === previous.min_invited_purchasers
      if (
        amount < previousAmount ||
        (requiresIncrease && amount === previousAmount)
      ) {
        let message =
          'Qualifying top-up amount cannot be lower than the previous level'
        if (weighted) {
          message =
            'Contribution required for upgrade must be higher than for the previous level'
        } else if (requiresIncrease) {
          message =
            'Qualifying top-up amount must be higher than the previous level'
        }
        ctx.addIssue({
          code: 'custom',
          path: ['levels', index, 'min_referral_purchase_quota'],
          message,
        })
      }
      if (level.referral_delay_seconds > previous.referral_delay_seconds) {
        ctx.addIssue({
          code: 'custom',
          path: ['levels', index, 'referral_delay_seconds'],
          message: 'Commission settlement delays must be nonincreasing',
        })
      }
    })
  })
}

export const creditConfigSchema = creditConfigValidator(false)
export const annualCreditConfigSchema = creditConfigValidator(true)

export const adminChangeSchema = z.object({
  level_override: z.string().max(64),
  earnings_paused: z.boolean().optional(),
  reason: z.string().trim().min(1, 'Reason is required').max(200),
})
