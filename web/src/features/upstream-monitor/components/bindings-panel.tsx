import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { StaticDataTable } from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  monitorBindingConflicts,
  monitorBindingKey,
  monitorBindingRelationships,
  monitorDetectionStatus,
  retainBindingModelSync,
} from '../lib/bindings'
import { monitorGroupLabel } from '../lib/groups'
import { latestMonitorSnapshots } from '../lib/jobs'
import { formatMonitorModelSyncReason } from '../lib/task-messages'
import type {
  MonitorBinding,
  MonitorModelSyncEvent,
  MonitorState,
  SaveMonitorConfig,
} from '../types'
import { BindingDialog } from './binding-dialog'
import { ModelSyncDialog } from './model-sync-dialog'
import { ModelSyncAction, MonitorChannelStatus } from './model-sync-history'

function ModelSyncHint(props: {
  label: string
  description: string
  muted?: boolean
}) {
  const id = useId()
  return (
    <Tooltip>
      <TooltipTrigger
        aria-describedby={id}
        render={
          props.muted ? (
            <span
              tabIndex={0}
              className='text-muted-foreground cursor-help text-xs'
            />
          ) : (
            <Badge variant='outline' tabIndex={0} className='cursor-help' />
          )
        }
      >
        {props.label}
      </TooltipTrigger>
      <TooltipContent id={id} role='tooltip'>
        {props.description}
      </TooltipContent>
    </Tooltip>
  )
}

export function BindingsPanel(props: {
  state: MonitorState
  onSave: SaveMonitorConfig
}) {
  const { t } = useTranslation()
  const latestByAccount = latestMonitorSnapshots(props.state.snapshots)
  const [edit, setEdit] = useState<MonitorBinding | 'new' | null>(null)
  const [editPolicy, setEditPolicy] = useState<MonitorBinding | null>(null)
  const [remove, setRemove] = useState<{
    binding: MonitorBinding
    version: number
  } | null>(null)
  const [pending, setPending] = useState(false)
  const config = props.state.config
  const relationships = monitorBindingRelationships(config.bindings)
  const conflicts = monitorBindingConflicts(config.bindings)
  const latestChecks = new Map<string, MonitorModelSyncEvent>()
  for (const event of props.state.model_sync_latest ?? []) {
    const last = latestChecks.get(event.policy_id)
    if (
      !last ||
      event.created_at > last.created_at ||
      (event.created_at === last.created_at && event.id > last.id)
    ) {
      latestChecks.set(event.policy_id, event)
    }
  }
  const channel = (item: MonitorBinding) =>
    props.state.channels.find((channel) => channel.id === item.channel_id)
  const account = (item: MonitorBinding) =>
    config.accounts.find((account) => account.id === item.account_id)
  const groupLabel = (item: MonitorBinding) =>
    monitorGroupLabel(
      item.upstream_group,
      latestByAccount
        .get(item.account_id)
        ?.data.groups.find((group) => group.name === item.upstream_group)
        ?.display_name
    )
  const policyFor = (item: MonitorBinding) =>
    relationships.get(monitorBindingKey(item))?.model_sync
  const staleRemoval = remove !== null && remove.version !== config.version
  let deleteDescription = t(
    'This removes the cost association. The channel remains available.'
  )
  if (staleRemoval) {
    deleteDescription = t(
      'The monitor configuration changed. Reopen this dialog to continue.'
    )
  } else if (
    remove?.binding.model_sync &&
    !config.bindings.some(
      (item) =>
        item.id !== remove.binding.id &&
        monitorBindingKey(item) === monitorBindingKey(remove.binding)
    )
  ) {
    deleteDescription = t(
      'Deleting this binding also stops model sync. History is retained.'
    )
  }
  const deleteBinding = async () => {
    if (!remove || staleRemoval) return
    setPending(true)
    try {
      await props.onSave({
        ...config,
        bindings: retainBindingModelSync(
          config.bindings.filter((item) => item.id !== remove.binding.id),
          remove.binding
        ),
      })
      setRemove(null)
    } catch (error) {
      handleServerError(error)
    } finally {
      setPending(false)
    }
  }
  return (
    <section className='space-y-3'>
      <div className='flex justify-end'>
        <Button
          disabled={
            !props.state.channels.length || !props.state.config.accounts.length
          }
          onClick={() => setEdit('new')}
        >
          {t('Add binding')}
        </Button>
      </div>
      {conflicts.size > 0 && (
        <Alert variant='destructive'>
          <AlertTitle>
            {t('A channel can only be bound to one upstream account and group')}
          </AlertTitle>
          <AlertDescription>
            {t(
              'Delete or reassign conflicting bindings to restore model sync.'
            )}
          </AlertDescription>
        </Alert>
      )}
      <StaticDataTable
        data={props.state.config.bindings}
        getRowKey={(item) => item.id}
        emptyContent={t(
          'Bind a channel to an upstream account and group to compare its cost.'
        )}
        columns={[
          {
            id: 'channel',
            header: t('Channel'),
            cell: (item) => {
              const local = channel(item)
              return (
                <div className='space-y-1'>
                  <p>{local?.name ?? String(item.channel_id)}</p>
                  <MonitorChannelStatus
                    status={local?.status}
                    syncPaused={local?.model_sync_paused}
                  />
                </div>
              )
            },
          },
          {
            id: 'account',
            header: t('Upstream account'),
            cell: (item) => account(item)?.name ?? item.account_id,
          },
          {
            id: 'group',
            header: t('Upstream group'),
            cell: groupLabel,
          },
          {
            id: 'models',
            header: t('Model mapping'),
            cell: (item) =>
              `${item.local_model || t('All channel models')} → ${item.upstream_model || t('Channel mapping')}`,
          },
          {
            id: 'token',
            header: t('Upstream token ID'),
            cell: (item) => policyFor(item)?.token_id ?? '—',
          },
          {
            id: 'sync',
            header: t('Model sync'),
            cell: (item) => {
              if (conflicts.has(item.channel_id)) {
                return (
                  <StatusBadge
                    label={t('Binding conflict')}
                    variant='warning'
                    copyable={false}
                  />
                )
              }
              const policy = policyFor(item)
              const detection = monitorDetectionStatus(
                props.state,
                item,
                policy,
                t
              )
              const latest = policy && latestChecks.get(policy.id)
              const reason = latest
                ? formatMonitorModelSyncReason(latest.reason, t)
                : ''
              const showPolicy = detection.ready && policy
              const rebind = showPolicy && policy.enabled && policy.auto_rebind
              return (
                <div className='space-y-1'>
                  <div className='flex flex-wrap gap-1'>
                    <ModelSyncHint
                      label={
                        detection.ready
                          ? t('Ready to detect')
                          : t('Detection unavailable')
                      }
                      description={detection.message}
                    />
                    {rebind && (
                      <ModelSyncHint
                        label={t('Apply channel changes')}
                        description={t(
                          'Automatic upstream group rebinding is enabled. A verified group change can update this cost binding.'
                        )}
                      />
                    )}
                    {showPolicy && !rebind && (
                      <Badge variant='outline'>
                        {policy.enabled
                          ? t('Apply channel changes')
                          : t('Detection mode')}
                      </Badge>
                    )}
                  </div>
                  {latest && (
                    <div className='space-y-1'>
                      {latest.action !== 'unchanged' && (
                        <>
                          <ModelSyncAction action={latest.action} />
                          {reason && (
                            <p className='text-muted-foreground max-w-56 text-xs whitespace-normal'>
                              {reason}
                            </p>
                          )}
                        </>
                      )}
                      <p className='text-muted-foreground text-xs'>
                        {t('Check time: {{time}}', {
                          time: formatTimestamp(latest.created_at),
                        })}
                      </p>
                    </div>
                  )}
                  {!latest && policy && (
                    <ModelSyncHint
                      muted
                      label={t('No check result yet')}
                      description={t(
                        'A result appears when the server records a model sync check for this binding after a run of the account’s default collection flow.'
                      )}
                    />
                  )}
                </div>
              )
            },
          },
          {
            id: 'actions',
            header: t('Actions'),
            cell: (item) => (
              <div className='flex max-w-64 flex-wrap gap-2'>
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => setEdit(item)}
                >
                  {t('Edit')}
                </Button>
                {item.model_sync && !conflicts.has(item.channel_id) && (
                  <Button
                    variant='outline'
                    size='sm'
                    onClick={() => setEditPolicy(item)}
                  >
                    {t('Model sync policy')}
                  </Button>
                )}
                <Button
                  variant='ghost'
                  size='sm'
                  onClick={() =>
                    setRemove({ binding: item, version: config.version })
                  }
                >
                  {t('Delete')}
                </Button>
              </div>
            ),
          },
        ]}
      />
      {edit && (
        <BindingDialog
          binding={edit === 'new' ? undefined : edit}
          state={props.state}
          onSave={props.onSave}
          onClose={() => setEdit(null)}
        />
      )}
      {editPolicy?.model_sync && (
        <ModelSyncDialog
          config={config}
          binding={editPolicy}
          policy={editPolicy.model_sync}
          description={`${channel(editPolicy)?.name ?? editPolicy.channel_id} · ${account(editPolicy)?.name ?? editPolicy.account_id} · ${groupLabel(editPolicy)}`}
          onSave={props.onSave}
          onClose={() => setEditPolicy(null)}
        />
      )}
      <ConfirmDialog
        open={Boolean(remove)}
        onOpenChange={(open) => {
          if (!open && !pending) setRemove(null)
        }}
        title={t('Delete channel cost binding?')}
        desc={deleteDescription}
        destructive
        isLoading={pending}
        disabled={staleRemoval}
        handleConfirm={() => void deleteBinding()}
      />
    </section>
  )
}
