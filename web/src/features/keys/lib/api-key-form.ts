/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { TFunction } from 'i18next'
import { z } from 'zod'

import { getCurrencyDisplay, getCurrencyLabel } from '@/lib/currency'
import { parseQuotaAmount, quotaAmountInput } from '@/lib/quota-amount'

import { DEFAULT_GROUP } from '../constants'
import {
  quotaResetUnitSchema,
  type ApiKey,
  type ApiKeyFormData,
} from '../types'

export const MAX_QUOTA_RESET_INTERVAL = 366

export function getApiKeyQuotaCurrency() {
  const { config, meta } = getCurrencyDisplay()
  return {
    label: meta.kind === 'tokens' ? 'USD' : getCurrencyLabel(),
    symbol: meta.kind === 'tokens' ? '$' : meta.symbol,
    quotaPerUnit: config.quotaPerUnit,
    exchangeRate: meta.kind === 'tokens' ? 1 : meta.exchangeRate,
  }
}

// ============================================================================
// Form Schema
// ============================================================================

export function getApiKeyFormSchema(t: TFunction, maxAutoGroups = 5) {
  const autoGroupLimit =
    Number.isInteger(maxAutoGroups) && maxAutoGroups > 0 ? maxAutoGroups : 5

  return z
    .object({
      name: z.string().min(1, t('Please enter a name')),
      remain_quota_money: z.string(),
      expired_time: z.date().nullable(),
      unlimited_quota: z.boolean(),
      quota_reset_enabled: z.boolean(),
      quota_reset_money: z.string(),
      quota_reset_interval: z.number().nullable(),
      quota_reset_unit: quotaResetUnitSchema,
      model_limits: z.array(z.string()),
      allow_ips: z.string().optional(),
      allow_user_quota_query: z.boolean(),
      group: z.string().optional(),
      auto_groups_mode: z.enum(['inherit', 'custom']),
      auto_groups: z.array(z.string()),
      cross_group_retry: z.boolean().optional(),
      tokenCount: z.number().min(1).optional(),
    })
    .superRefine((data, ctx) => {
      if (data.group === 'auto') {
        if (
          data.auto_groups_mode === 'custom' &&
          data.auto_groups.length === 0
        ) {
          ctx.addIssue({
            code: 'custom',
            path: ['auto_groups'],
            message: t(
              'Select at least one Auto group or restore global Auto.'
            ),
          })
        }

        if (data.auto_groups.length > autoGroupLimit) {
          ctx.addIssue({
            code: 'custom',
            path: ['auto_groups'],
            message: t('Select at most {{max}} Auto groups', {
              max: autoGroupLimit,
            }),
          })
        }

        if (new Set(data.auto_groups).size !== data.auto_groups.length) {
          ctx.addIssue({
            code: 'custom',
            path: ['auto_groups'],
            message: t('Auto groups must not contain duplicates'),
          })
        }
      }

      const { quotaPerUnit, exchangeRate } = getApiKeyQuotaCurrency()
      if (data.unlimited_quota) {
        if (data.quota_reset_enabled) {
          const interval = data.quota_reset_interval
          const quota = parseQuotaAmount(
            data.quota_reset_money,
            quotaPerUnit,
            exchangeRate
          )
          if (
            interval === null ||
            !Number.isInteger(interval) ||
            interval < 1 ||
            interval > MAX_QUOTA_RESET_INTERVAL
          ) {
            ctx.addIssue({
              code: 'custom',
              path: ['quota_reset_interval'],
              message: t('Enter a whole number from 1 to {{max}}', {
                max: MAX_QUOTA_RESET_INTERVAL,
              }),
            })
          }
          if (!Number.isSafeInteger(quota) || quota <= 0) {
            ctx.addIssue({
              code: 'custom',
              path: ['quota_reset_money'],
              message: t('Enter a valid positive amount'),
            })
          }
        }
        return
      }

      if (
        !Number.isSafeInteger(
          parseQuotaAmount(data.remain_quota_money, quotaPerUnit, exchangeRate)
        )
      ) {
        ctx.addIssue({
          code: 'custom',
          path: ['remain_quota_money'],
          message: t('Enter a valid amount within the supported range'),
        })
      }
    })
}

export type ApiKeyFormValues = z.infer<ReturnType<typeof getApiKeyFormSchema>>

// ============================================================================
// Form Defaults
// ============================================================================

export const API_KEY_FORM_DEFAULT_VALUES: ApiKeyFormValues = {
  name: '',
  remain_quota_money: '10',
  expired_time: null,
  unlimited_quota: true,
  quota_reset_enabled: false,
  quota_reset_money: '',
  quota_reset_interval: 1,
  quota_reset_unit: 'day',
  model_limits: [],
  allow_ips: '',
  allow_user_quota_query: true,
  group: DEFAULT_GROUP,
  auto_groups_mode: 'inherit',
  auto_groups: [],
  cross_group_retry: true,
  tokenCount: 1,
}

export function getApiKeyFormDefaultValues(
  defaultUseAutoGroup: boolean
): ApiKeyFormValues {
  return {
    ...API_KEY_FORM_DEFAULT_VALUES,
    group: defaultUseAutoGroup ? 'auto' : DEFAULT_GROUP,
    auto_groups_mode: 'inherit',
    auto_groups: [],
    cross_group_retry: defaultUseAutoGroup,
  }
}

// ============================================================================
// Form Data Transformation
// ============================================================================

/**
 * Transform form data to API payload
 */
export function transformFormDataToPayload(
  data: ApiKeyFormValues
): ApiKeyFormData {
  const resetEnabled = data.unlimited_quota && data.quota_reset_enabled
  const { quotaPerUnit, exchangeRate } = getApiKeyQuotaCurrency()
  return {
    name: data.name,
    quota_reset_amount: resetEnabled
      ? parseQuotaAmount(data.quota_reset_money, quotaPerUnit, exchangeRate)
      : 0,
    quota_reset_interval: resetEnabled ? (data.quota_reset_interval ?? 0) : 0,
    quota_reset_unit: resetEnabled ? data.quota_reset_unit : '',
    remain_quota: data.unlimited_quota
      ? 0
      : parseQuotaAmount(data.remain_quota_money, quotaPerUnit, exchangeRate),
    expired_time: data.expired_time
      ? Math.floor(data.expired_time.getTime() / 1000)
      : -1,
    unlimited_quota: data.unlimited_quota,
    model_limits_enabled: data.model_limits.length > 0,
    model_limits: data.model_limits.join(','),
    allow_ips: data.allow_ips || '',
    allow_user_quota_query: data.allow_user_quota_query,
    group: data.group || '',
    auto_groups:
      data.group === 'auto' && data.auto_groups_mode === 'custom'
        ? data.auto_groups
        : [],
    cross_group_retry: data.group === 'auto' ? !!data.cross_group_retry : false,
  }
}

/**
 * Transform API key data to form defaults
 */
export function transformApiKeyToFormDefaults(
  apiKey: ApiKey,
  availableAutoGroups: string[] = [],
  maxAutoGroups = 5
): ApiKeyFormValues {
  const availableSet = new Set(availableAutoGroups)
  const storedAutoGroups = apiKey.auto_groups ?? []
  const autoGroups = storedAutoGroups
    .filter((group) => availableSet.has(group))
    .slice(0, Math.max(0, maxAutoGroups))
  const autoGroupsMode = storedAutoGroups.length > 0 ? 'custom' : 'inherit'
  const { quotaPerUnit, exchangeRate } = getApiKeyQuotaCurrency()

  return {
    name: apiKey.name,
    remain_quota_money: apiKey.unlimited_quota
      ? '0'
      : quotaAmountInput(apiKey.remain_quota, quotaPerUnit, exchangeRate),
    expired_time:
      apiKey.expired_time > 0 ? new Date(apiKey.expired_time * 1000) : null,
    unlimited_quota: apiKey.unlimited_quota,
    quota_reset_enabled:
      apiKey.unlimited_quota && (apiKey.quota_reset_amount ?? 0) > 0,
    quota_reset_money: apiKey.quota_reset_amount
      ? quotaAmountInput(apiKey.quota_reset_amount, quotaPerUnit, exchangeRate)
      : '',
    quota_reset_interval: apiKey.quota_reset_interval || 1,
    quota_reset_unit: apiKey.quota_reset_unit || 'day',
    model_limits: apiKey.model_limits
      ? apiKey.model_limits.split(',').filter(Boolean)
      : [],
    allow_ips: apiKey.allow_ips || '',
    allow_user_quota_query: !!apiKey.allow_user_quota_query,
    group: apiKey.group ?? '',
    auto_groups_mode: autoGroupsMode,
    auto_groups: autoGroups,
    cross_group_retry: !!apiKey.cross_group_retry,
    tokenCount: 1,
  }
}
