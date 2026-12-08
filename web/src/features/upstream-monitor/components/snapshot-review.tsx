import { useQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Textarea } from '@/components/ui/textarea'
import { formatTimestamp } from '@/lib/format'

import { getMonitorSnapshot, monitorQueryKey } from '../api'
import { formatMonitorMessage } from '../lib/task-messages'
import type { MonitorSnapshot } from '../types'
import { SnapshotInventoryStatus } from './snapshot-inventory-status'
import { SnapshotPricingStatus } from './snapshot-pricing-status'

export function SnapshotReview(props: {
  snapshot: MonitorSnapshot
  onClose: () => void
}) {
  return (
    <SnapshotResultDialog onClose={props.onClose}>
      <SnapshotResultContent snapshot={props.snapshot} />
    </SnapshotResultDialog>
  )
}

export function SnapshotDetail(props: { id: string; onClose: () => void }) {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: [...monitorQueryKey, 'snapshot', props.id],
    queryFn: ({ signal }) => getMonitorSnapshot(props.id, signal),
    meta: { errorToast: false },
  })
  return (
    <SnapshotResultDialog onClose={props.onClose}>
      {query.isPending && <LoadingState />}
      {query.isError && (
        <ErrorState
          title={t('Failed to load')}
          onRetry={() => void query.refetch()}
        />
      )}
      {query.data && <SnapshotResultContent snapshot={query.data} />}
    </SnapshotResultDialog>
  )
}

function SnapshotResultDialog(props: {
  children: ReactNode
  onClose: () => void
}) {
  const { t } = useTranslation()
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Collection result')}
      contentClassName='sm:max-w-5xl'
    >
      {props.children}
    </Dialog>
  )
}

function SnapshotResultContent(props: { snapshot: MonitorSnapshot }) {
  const { t } = useTranslation()
  const value = JSON.stringify(props.snapshot.data, null, 2)
  const usable = props.snapshot.complete && props.snapshot.confirmed
  return (
    <div className='space-y-3'>
      <div className='flex items-center justify-between gap-3'>
        <p className='text-muted-foreground text-xs'>
          {formatTimestamp(props.snapshot.created_at)} ·{' '}
          {usable
            ? t('Used for cost comparisons')
            : t('Unavailable for cost comparisons')}
        </p>
        <CopyButton value={value} aria-label={t('Copy structured data')} />
      </div>
      {props.snapshot.data.execution_origin && (
        <p className='text-muted-foreground text-sm wrap-anywhere'>
          {t('Data collection origin')}: {props.snapshot.data.execution_origin}
        </p>
      )}
      <SnapshotPricingStatus data={props.snapshot.data} coreComplete={usable} />
      <SnapshotInventoryStatus
        inventory={props.snapshot.data.model_inventory}
        showGroups
      />
      {props.snapshot.data.groups.some((group) => group.cost_unsupported) && (
        <ul className='space-y-1 text-sm'>
          {props.snapshot.data.groups
            .filter((group) => group.cost_unsupported)
            .map((group) => (
              <li key={group.name} className='break-words'>
                {group.name}:{' '}
                {formatMonitorMessage(group.cost_unsupported ?? '', t)}
              </li>
            ))}
        </ul>
      )}
      {props.snapshot.data.warnings?.length > 0 && (
        <ul className='list-disc space-y-1 pl-5 text-sm'>
          {[...new Set(props.snapshot.data.warnings)].map((warning) => (
            <li key={warning}>{formatMonitorMessage(warning, t)}</li>
          ))}
        </ul>
      )}
      <Textarea
        value={value}
        readOnly
        aria-label={t('Structured upstream data')}
        className='h-[55vh] max-h-[65vh] min-h-64 resize-none font-mono text-xs'
      />
    </div>
  )
}
