import { describe, expect, it } from 'vitest'

import {
  adminChangeSchema,
  annualCreditConfigSchema,
  creditConfigSchema,
  withReferralDefaults,
} from '../lib/config-schema'
import { rewardActionSchema, rewardActions } from '../lib/reward'
import type { UserCreditConfig } from '../types'
import { creditConfig, creditSelf } from './fixtures'

describe('level and reward policy validation', () => {
  it('defaults missing cash policies to disabled and a missing level delay to zero', () => {
    const legacy = creditConfig() as unknown as Record<string, unknown>
    delete legacy.referral
    delete legacy.withdrawal
    const levels = legacy.levels as Record<string, unknown>[]
    delete levels[0].referral_delay_seconds
    const parsed = creditConfigSchema.parse(
      withReferralDefaults(legacy as unknown as UserCreditConfig)
    )
    expect(parsed.referral).toEqual({ mode: 'off', effective_from: 0 })
    expect(parsed.withdrawal).toMatchObject({
      enabled: false,
      min_quota: 500000,
      amount_options: [500000],
      allow_custom_amount: true,
    })
    expect(parsed.levels[0].referral_delay_seconds).toBe(0)
  })

  it('accepts legacy enabled and explicit modes but rejects an unknown mode', () => {
    const config = creditConfig()
    config.referral.enabled = true
    expect(withReferralDefaults(config, 'consumption').referral.mode).toBe(
      'consumption'
    )
    expect(withReferralDefaults(config).referral.mode).toBe('purchase')
    expect(
      creditConfigSchema.safeParse({
        ...config,
        referral: { mode: 'mixed', effective_from: 0 },
      }).success
    ).toBe(false)
  })

  it('preserves the complete simplified policy and its CAS version', () => {
    expect(creditConfigSchema.parse(creditConfig())).toEqual(creditConfig())
  })

  it('drops obsolete controls and restrictions from submitted policies', () => {
    const config = creditConfig()
    const parsed = creditConfigSchema.parse({
      ...config,
      risk: { enabled: true },
      purchase_score_per_usd: 10,
      consumption_score_per_usd: 10,
      levels: [
        {
          ...config.levels[0],
          score_threshold: 100,
          min_purchase_quota: 10,
          min_normal_consumption_quota: 10,
          input_pre_consume_multiplier: 2,
          trust_quota_usd: 10,
          invite_qualification: 'C',
          invite_hour_limit: 1,
          invite_day_limit: 1,
          invite_lifetime_limit: 1,
          inviter_reward_multiplier: 2,
          invitee_reward_multiplier: 2,
        },
      ],
      invitation: {
        enabled: true,
        delay_seconds: 7200,
        early_enabled: true,
        verified_min_age_seconds: 10,
      },
      referral: {
        ...config.referral,
        delay_seconds: 20,
        invited_purchaser_score: 5,
      },
      reward_control: {
        daily_invitation_quota: 100,
        pending_alert_seconds: 3600,
      },
    })
    expect(parsed).toEqual(config)
  })

  it.each([0, 31536000])(
    'accepts the inclusive level settlement delay boundary %s',
    (delay) => {
      const config = creditConfig()
      config.levels[0].referral_delay_seconds = delay
      expect(
        creditConfigSchema.parse(config).levels[0].referral_delay_seconds
      ).toBe(delay)
    }
  )

  it.each([-1, 0.5, 31536001, Infinity])(
    'rejects invalid level settlement delay %s',
    (delay) => {
      const config = creditConfig()
      config.levels[0].referral_delay_seconds = delay
      expect(creditConfigSchema.safeParse(config).success).toBe(false)
    }
  )

  it('accepts an increase in either requirement while multi-level benefits are disabled', () => {
    const config = creditConfig()
    config.enabled = false
    config.levels[0].referral_delay_seconds = 86400
    config.levels.push({
      ...config.levels[0],
      id: 'paying',
      min_invited_purchasers: 2,
      referral_percentage: 5,
      referral_delay_seconds: 3600,
    })
    config.levels.push({
      ...config.levels[1],
      id: 'volume',
      min_referral_purchase_quota: 500000,
    })
    expect(creditConfigSchema.parse(config).levels).toEqual(config.levels)
  })

  it('preserves historical purchaser counts while validating annual levels by quota', () => {
    const config = creditConfig()
    config.levels.push(
      {
        ...config.levels[0],
        id: 'silver',
        min_invited_purchasers: 5,
        min_referral_purchase_quota: 100,
      },
      { ...config.levels[0], id: 'gold', min_referral_purchase_quota: 200 }
    )
    expect(annualCreditConfigSchema.parse(config).levels).toEqual(config.levels)
  })

  it.each([100, 99])(
    'rejects annual threshold %s when the previous quota is 100',
    (quota) => {
      const config = creditConfig()
      config.levels.push(
        { ...config.levels[0], id: 'silver', min_referral_purchase_quota: 100 },
        {
          ...config.levels[0],
          id: 'gold',
          min_invited_purchasers: 2,
          min_referral_purchase_quota: quota,
        }
      )
      const result = annualCreditConfigSchema.safeParse(config)
      expect(result.error?.issues).toMatchObject([
        { path: ['levels', 2, 'min_referral_purchase_quota'] },
      ])
    }
  )

  it('rejects identical consecutive contribution requirements and duplicate IDs', () => {
    const config = creditConfig()
    config.levels.push({ ...config.levels[0] })
    const result = creditConfigSchema.safeParse(config)
    expect(result.success).toBe(false)
    if (!result.success) {
      expect(result.error.issues.map((issue) => issue.path.join('.'))).toEqual(
        expect.arrayContaining([
          'levels.1.id',
          'levels.1.min_referral_purchase_quota',
        ])
      )
    }
  })

  it.each([
    'min_invited_purchasers',
    'min_referral_purchase_quota',
    'referral_percentage',
  ] as const)('rejects a decreasing %s in a higher legacy level', (field) => {
    const config = creditConfig()
    config.enabled = false
    const middle = {
      ...config.levels[0],
      id: 'middle',
      min_invited_purchasers: 2,
      min_referral_purchase_quota: 500000,
      referral_percentage: 10,
    }
    config.levels.push(middle, {
      ...middle,
      id: 'higher',
      min_invited_purchasers: 3,
      min_referral_purchase_quota: 600000,
      [field]: middle[field] - 1,
    })
    expect(creditConfigSchema.safeParse(config).success).toBe(false)
  })

  it('rejects an increasing settlement delay in a higher level', () => {
    const config = creditConfig()
    config.levels.push({
      ...config.levels[0],
      id: 'higher',
      min_referral_purchase_quota: 500000,
      referral_delay_seconds: 1,
    })
    const result = creditConfigSchema.safeParse(config)
    expect(result.success).toBe(false)
    if (!result.success) {
      expect(result.error.issues[0].path).toEqual([
        'levels',
        1,
        'referral_delay_seconds',
      ])
    }
  })

  it.each(['min_invited_purchasers', 'min_referral_purchase_quota'] as const)(
    'rejects nonzero base contribution requirement %s',
    (field) => {
      const config = creditConfig()
      config.levels[0][field] = 1
      expect(creditConfigSchema.safeParse(config).success).toBe(false)
    }
  )

  it('rejects invalid withdrawal ranges and presets', () => {
    const config = creditConfig()
    config.withdrawal = {
      enabled: true,
      min_quota: 500000,
      max_quota: 100000,
      amount_options: [1.5],
      allow_custom_amount: false,
    }
    expect(creditConfigSchema.safeParse(config).success).toBe(false)
  })

  it('requires a positive withdrawal minimum when withdrawals are enabled', () => {
    const config = creditConfig()
    config.withdrawal.enabled = true
    config.withdrawal.min_quota = 0
    expect(creditConfigSchema.safeParse(config).success).toBe(false)
  })

  it('drops retired batch exclusions from both reward policy payloads', () => {
    const config = creditConfig()
    const oldPolicy = { excluded_redemption_batches: ['promotion'] }
    const parsed = creditConfigSchema.parse({
      ...config,
      first_purchase: { ...config.first_purchase, ...oldPolicy },
      subscription: { ...config.subscription, ...oldPolicy },
    })
    expect(parsed.first_purchase).toEqual(config.first_purchase)
    expect(parsed.subscription).toEqual(config.subscription)
  })

  it('rejects nonfinite reward amounts and empty audit reasons', () => {
    const config = creditConfig()
    config.first_purchase.fixed_quota = Number.NaN
    expect(creditConfigSchema.safeParse(config).success).toBe(false)
    expect(
      adminChangeSchema.safeParse({ level_override: '', reason: ' ' }).success
    ).toBe(false)
  })

  it('preserves explicit pause and resume choices while allowing a level-only change', () => {
    expect(
      adminChangeSchema.parse({ level_override: '', reason: 'Level review' })
    ).toEqual({ level_override: '', reason: 'Level review' })
    for (const earnings_paused of [true, false]) {
      expect(
        adminChangeSchema.parse({
          level_override: 'basic',
          earnings_paused,
          reason: 'Reviewed',
          score_adjustment: 10,
          clear_risk: true,
          enable_user: true,
        })
      ).toEqual({
        level_override: 'basic',
        earnings_paused,
        reason: 'Reviewed',
      })
    }
  })

  it('validates reward actions with their UTF-8 reason limit', () => {
    expect(
      rewardActionSchema.safeParse({
        action: 'pause',
        version: 2,
        reason: 'x'.repeat(200),
      }).success
    ).toBe(true)
    expect(
      rewardActionSchema.safeParse({
        action: 'pause',
        version: 2,
        reason: '😀'.repeat(51),
      }).success
    ).toBe(false)
  })

  it.each([
    ['pending', ['pause', 'cancel', 'retry']],
    ['paused', ['resume', 'cancel']],
    ['paid', []],
    ['cancelled', []],
    ['unknown', []],
  ] as const)(
    'limits %s rewards to allowed manual actions',
    (status, actions) => {
      const reward = creditSelf().rewards[0]
      expect(rewardActions({ ...reward, status })).toEqual(actions)
      expect(
        rewardActions({ ...reward, status, can_actions: ['pause', 'resume'] })
      ).toEqual(
        actions.filter((action) => action === 'pause' || action === 'resume')
      )
    }
  )
})
