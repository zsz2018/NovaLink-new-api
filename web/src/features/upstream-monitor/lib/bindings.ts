import type { TFunction } from 'i18next'

import type {
  MonitorBinding,
  MonitorModelSyncPolicy,
  MonitorState,
} from '../types'
import { newMonitorID } from './config'
import { monitorFlowReady } from './jobs'

export type MonitorBindingScope = Pick<
  MonitorBinding,
  'channel_id' | 'account_id' | 'upstream_group'
>

export const monitorChannelStatuses = {
  enabled: { labelKey: 'Enabled', variant: 'success' },
  manualDisabled: { labelKey: 'Manual Disabled', variant: 'warning' },
  autoDisabled: { labelKey: 'Auto Disabled', variant: 'danger' },
  syncPaused: { labelKey: 'Paused by model sync', variant: 'warning' },
  unknown: { labelKey: 'Unknown', variant: 'neutral' },
} as const

export function monitorChannelStatus(
  status?: number,
  syncPaused?: boolean
): keyof typeof monitorChannelStatuses {
  if (status === 1) return 'enabled'
  if (status === 2) return 'manualDisabled'
  if (status === 3) return syncPaused ? 'syncPaused' : 'autoDisabled'
  return 'unknown'
}

export function monitorDetectionStatus(
  state: MonitorState,
  binding: MonitorBinding,
  policy: MonitorModelSyncPolicy | undefined,
  t: TFunction
): { ready: boolean; message: string } {
  if (!policy) {
    return { ready: false, message: t('Set and confirm an upstream token ID.') }
  }
  if (!state.key_ready) {
    return {
      ready: false,
      message: t('Monitor encryption key is not configured'),
    }
  }
  if (!state.model_sync_confirmations?.[policy.id]) {
    return {
      ready: false,
      message: t('Reconfirm the channel and upstream token binding.'),
    }
  }
  const channel = state.channels.find((item) => item.id === binding.channel_id)
  if (
    channel?.status !== undefined &&
    channel.status !== 1 &&
    !channel.model_sync_paused
  ) {
    return {
      ready: false,
      message: t('The channel is disabled outside model synchronization'),
    }
  }
  const account = state.config.accounts.find(
    (item) => item.id === binding.account_id
  )
  const flow =
    account &&
    state.config.flows.find(
      (item) => item.id === account.flow_id && item.site_id === account.site_id
    )
  if (!account?.external_id || !flow?.extraction || !monitorFlowReady(flow)) {
    return {
      ready: false,
      message: t(
        'Set a saved default collection flow with a verified account.'
      ),
    }
  }
  const extraction = flow.extraction
  const tokenRequest = extraction.requests.find((rule) => {
    if (rule.method !== 'GET' || !rule.page_urls?.length) return false
    if (!extraction.adapter) {
      return rule.id === extraction.token_list?.request_id
    }
    if (!URL.canParse(rule.url)) return false
    const path = new URL(rule.url).pathname
    return extraction.adapter === 'newapi'
      ? path === '/api/token/'
      : path === '/api/v1/keys'
  })
  if (!tokenRequest) {
    return {
      ready: false,
      message: t('Add the upstream token list to the default collection flow.'),
    }
  }
  const device = state.devices.find((item) => item.id === account.device_id)
  const scheduled =
    account.enabled &&
    account.interval_minutes > 0 &&
    device &&
    !device.revoked_at &&
    (!device.expires_at || device.expires_at * 1000 > Date.now())
  return {
    ready: true,
    message: !scheduled
      ? t(
          'Use the default flow for manual detection. Enable scheduled collection to run checks automatically.'
        )
      : t(
          'Manual and scheduled runs of the default flow check for group changes.'
        ),
  }
}

export function monitorBindingKey(scope: MonitorBindingScope): string {
  return JSON.stringify([
    scope.channel_id,
    scope.account_id,
    scope.upstream_group,
  ])
}

export function monitorBindingRelationships(
  bindings: MonitorBinding[]
): Map<string, MonitorBinding> {
  const relationships = new Map<string, MonitorBinding>()
  for (const binding of bindings) {
    const key = monitorBindingKey(binding)
    if (binding.model_sync || !relationships.has(key)) {
      relationships.set(key, binding)
    }
  }
  return relationships
}

export function monitorBindingConflicts(
  bindings: MonitorBinding[]
): Set<number> {
  const firstScopes = new Map<number, string>()
  const conflicts = new Set<number>()
  for (const binding of bindings) {
    const key = monitorBindingKey(binding)
    const firstScope = firstScopes.get(binding.channel_id)
    if (firstScope === undefined) {
      firstScopes.set(binding.channel_id, key)
    } else if (firstScope !== key) {
      conflicts.add(binding.channel_id)
    }
  }
  return conflicts
}

export function wouldIntroduceBindingConflict(
  bindings: MonitorBinding[],
  target: MonitorBindingScope,
  editedID?: string
): boolean {
  const key = monitorBindingKey(target)
  let otherScopeRemains = false
  for (const binding of bindings) {
    if (binding.channel_id !== target.channel_id) continue
    // Existing scopes can be kept or consolidated without creating a conflict.
    if (monitorBindingKey(binding) === key) return false
    if (binding.id !== editedID) otherScopeRemains = true
  }
  return otherScopeRemains
}

export function setBindingModelSync(
  bindings: MonitorBinding[],
  scope: MonitorBindingScope,
  policy: MonitorModelSyncPolicy | undefined
): MonitorBinding[] {
  const key = monitorBindingKey(scope)
  const siblings = bindings.filter(
    (binding) => monitorBindingKey(binding) === key
  )
  const representative =
    siblings.find((binding) => binding.model_sync) ?? siblings[0]
  if (!representative) return bindings

  return bindings.map((binding) => {
    if (policy && binding === representative) {
      return { ...binding, model_sync: policy }
    }
    if (!binding.model_sync || monitorBindingKey(binding) !== key) {
      return binding
    }
    const { model_sync: _modelSync, ...cost } = binding
    return cost
  })
}

// A cost row can disappear without deleting the channel/account/group relationship.
export function retainBindingModelSync(
  bindings: MonitorBinding[],
  previous: MonitorBinding | undefined
): MonitorBinding[] {
  if (!previous?.model_sync) return bindings
  return setBindingModelSync(bindings, previous, previous.model_sync)
}

export function updateMonitorBindingRows(
  bindings: MonitorBinding[],
  scope: MonitorBindingScope,
  localModels: string[],
  upstreamModel: string,
  previous: MonitorBinding | undefined
): MonitorBinding[] {
  const existing = bindings.filter((binding) => binding.id !== previous?.id)
  const key = monitorBindingKey(scope)
  const sameGroup = (binding: MonitorBinding) =>
    monitorBindingKey(binding) === key
  const selected = localModels.includes('') ? [''] : [...new Set(localModels)]
  const mappings = new Set(
    existing
      .filter(sameGroup)
      .map((binding) =>
        JSON.stringify([binding.local_model, binding.upstream_model])
      )
  )
  const next: MonitorBinding[] = []
  for (const model of selected) {
    const retained = previous?.local_model === model ? previous : undefined
    const mapped =
      selected.length > 1 && retained && sameGroup(retained)
        ? retained.upstream_model
        : upstreamModel
    if (mappings.has(JSON.stringify([model, mapped]))) continue
    const original = selected.length === 1 ? previous : retained
    next.push({
      ...scope,
      local_model: model,
      upstream_model: mapped,
      id: original?.id ?? newMonitorID(),
      ...(original && sameGroup(original) && original.model_sync
        ? { model_sync: original.model_sync }
        : {}),
    })
  }
  if (!previous && !next.length) return bindings
  return retainBindingModelSync([...existing, ...next], previous)
}
