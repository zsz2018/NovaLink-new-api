import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { formatTimestamp } from '@/lib/format'

import { formatMonitorModelSyncReason } from '../lib/task-messages'
import type { MonitorState } from '../types'

export function ModelSyncAction(props: { action: string }) {
  const { t } = useTranslation()
  let label = props.action
  let variant: 'neutral' | 'success' | 'warning' | 'danger' = 'neutral'
  switch (props.action) {
    case 'synced':
      label = t('Synced')
      variant = 'success'
      break
    case 'paused':
      label = t('Paused')
      variant = 'warning'
      break
    case 'resumed':
      label = t('Resumed')
      variant = 'success'
      break
    case 'rebound':
      label = t('Rebound')
      variant = 'success'
      break
    case 'unchanged':
      label = t('Unchanged')
      break
    case 'attention':
      label = t('Needs attention')
      variant = 'warning'
      break
    case 'failed':
      label = t('Failed')
      variant = 'danger'
      break
    case 'skipped':
      label = t('Skipped')
      break
    case 'detected':
      label = t('Detected')
      break
  }
  return <StatusBadge label={label} variant={variant} copyable={false} />
}

export function MonitorChannelStatus(props: {
  status?: number
  syncPaused?: boolean
}) {
  const { t } = useTranslation()
  if (props.status === 3 && props.syncPaused) {
    return (
      <StatusBadge
        label={t('Paused by model sync')}
        variant='warning'
        copyable={false}
      />
    )
  }
  if (props.status === 1) {
    return (
      <StatusBadge label={t('Enabled')} variant='success' copyable={false} />
    )
  }
  if (props.status === 2) {
    return (
      <StatusBadge
        label={t('Manual Disabled')}
        variant='warning'
        copyable={false}
      />
    )
  }
  if (props.status === 3) {
    return (
      <StatusBadge
        label={t('Auto Disabled')}
        variant='danger'
        copyable={false}
      />
    )
  }
  return <StatusBadge label={t('Unknown')} copyable={false} />
}

export function ModelSyncHistory(props: {
  state: MonitorState
  onJob: (id: string) => void
  onSnapshot: (id: string) => void
}) {
  const { t } = useTranslation()
  const events = [...(props.state.model_sync_events ?? [])].sort(
    (a, b) => b.created_at - a.created_at || b.id - a.id
  )
  return (
    <section className='space-y-3'>
      <h3 className='font-medium'>{t('Model sync history')}</h3>
      <StaticDataTable
        data={events}
        getRowKey={(event) => event.id}
        emptyContent={t('No model sync records yet.')}
        columns={[
          {
            id: 'scope',
            header: t('Channel / upstream account'),
            cell: (event) => {
              const channel = props.state.channels.find(
                (item) => item.id === event.channel_id
              )
              const account = props.state.config.accounts.find(
                (item) => item.id === event.account_id
              )
              return (
                <div className='w-max space-y-1 whitespace-nowrap'>
                  <p>
                    {channel
                      ? `${channel.name} (#${event.channel_id})`
                      : `#${event.channel_id}`}
                  </p>
                  <p>
                    {account
                      ? `${account.name} (${event.account_id})`
                      : event.account_id}
                  </p>
                  <p className='text-muted-foreground text-xs'>
                    {t('Upstream token ID')}: {event.token_id}
                  </p>
                  <p className='text-muted-foreground text-xs'>
                    {t('Policy ID')}: {event.policy_id}
                  </p>
                </div>
              )
            },
          },
          {
            id: 'action',
            header: t('Action'),
            cell: (event) => {
              const reason = formatMonitorModelSyncReason(event.reason, t)
              return (
                <div className='max-w-72 space-y-1 break-words whitespace-normal'>
                  <ModelSyncAction action={event.action} />
                  {reason && (
                    <p className='text-muted-foreground text-xs'>{reason}</p>
                  )}
                  <p className='text-muted-foreground text-xs'>
                    {formatTimestamp(event.created_at)}
                  </p>
                </div>
              )
            },
          },
          {
            id: 'group',
            header: t('Upstream group'),
            cell: (event) => {
              if (!event.observed_group) return '-'
              if (event.previous_group === event.observed_group) {
                return t('No changes')
              }
              const applied =
                event.action === 'rebound' || event.action === 'resumed'
              return (
                <div className='max-w-52 space-y-1 break-all whitespace-normal'>
                  <p>
                    {t('Before')}: {event.previous_group || '-'}
                  </p>
                  <p>
                    {applied ? t('After') : t('Observed group')}:{' '}
                    {event.observed_group}
                  </p>
                </div>
              )
            },
          },
          {
            id: 'status',
            header: t('Status change'),
            cell: (event) => {
              if (!event.status_before && !event.status_after) return '-'
              if (event.status_before === event.status_after) {
                return t('No changes')
              }
              return (
                <div className='space-y-1'>
                  <p>
                    {t('Before')}:{' '}
                    <MonitorChannelStatus status={event.status_before} />
                  </p>
                  <p>
                    {t('After')}:{' '}
                    <MonitorChannelStatus status={event.status_after} />
                  </p>
                </div>
              )
            },
          },
          {
            id: 'models',
            header: t('Model changes'),
            cell: (event) => {
              const hasChanges = event.added?.length || event.removed?.length
              const difference = event.inventory_difference
              if (!hasChanges && !difference) return t('No changes')
              return (
                <div className='max-w-80 min-w-36 space-y-2 break-all whitespace-normal'>
                  {!hasChanges && <p>{t('No changes')}</p>}
                  {Boolean(event.added?.length) && (
                    <div>
                      <p className='font-medium'>
                        {event.action === 'detected'
                          ? t('Would add')
                          : t('Added')}
                      </p>
                      <ul>
                        {event.added.map((name) => (
                          <li key={name}>{name}</li>
                        ))}
                      </ul>
                    </div>
                  )}
                  {Boolean(event.removed?.length) && (
                    <div>
                      <p className='font-medium'>
                        {event.action === 'detected'
                          ? t('Would remove')
                          : t('Removed')}
                      </p>
                      <ul>
                        {event.removed.map((name) => (
                          <li key={name}>{name}</li>
                        ))}
                      </ul>
                    </div>
                  )}
                  {difference && (
                    <Collapsible>
                      <CollapsibleTrigger
                        render={<Button variant='outline' size='sm' />}
                        className='h-auto whitespace-normal'
                      >
                        {t('Model list differences')}
                      </CollapsibleTrigger>
                      <CollapsibleContent
                        role='region'
                        aria-label={t('Model list differences')}
                        tabIndex={0}
                        className='mt-2 max-h-40 space-y-2 overflow-y-auto overscroll-contain'
                      >
                        {!!difference.captured_only?.length && (
                          <div>
                            <p className='font-medium'>
                              {t('Only in the captured group')}
                            </p>
                            <ul>
                              {difference.captured_only.map((name) => (
                                <li key={name}>{name}</li>
                              ))}
                            </ul>
                          </div>
                        )}
                        {!!difference.api_only?.length && (
                          <div>
                            <p className='font-medium'>
                              {t('Only in the channel API')}
                            </p>
                            <ul>
                              {difference.api_only.map((name) => (
                                <li key={name}>{name}</li>
                              ))}
                            </ul>
                          </div>
                        )}
                      </CollapsibleContent>
                    </Collapsible>
                  )}
                </div>
              )
            },
          },
          {
            id: 'source',
            header: t('Actions'),
            cell: (event) => (
              <div className='flex flex-col items-start gap-1'>
                <Button
                  variant='outline'
                  size='sm'
                  disabled={
                    !props.state.snapshots.some(
                      (snapshot) => snapshot.id === event.snapshot_id
                    )
                  }
                  onClick={() => props.onSnapshot(event.snapshot_id)}
                >
                  {t('View collection result')}
                </Button>
                <Button
                  variant='ghost'
                  size='sm'
                  disabled={!event.job_id}
                  onClick={() => props.onJob(event.job_id)}
                >
                  {t('Source task')}
                </Button>
              </div>
            ),
          },
        ]}
      />
    </section>
  )
}
