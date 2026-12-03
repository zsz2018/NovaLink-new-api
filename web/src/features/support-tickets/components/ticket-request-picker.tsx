import { useInfiniteQuery } from '@tanstack/react-query'
import type { ColumnDef } from '@tanstack/react-table'
import { useMemo, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTableView,
  MobileCardList,
  useDataTable,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { LOG_TYPE_ENUM } from '@/features/usage-logs/constants'
import { useMediaQuery } from '@/hooks/use-media-query'
import { formatTimestampToDate } from '@/lib/format'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { listTicketRequests, ticketKeys } from '../api'
import type { TicketRequest } from '../types'

export function TicketRequestSummary(props: { request: TicketRequest }) {
  const { t } = useTranslation()

  return (
    <div className='bg-muted/50 grid min-w-0 gap-1 rounded-md border p-3 text-sm'>
      <div className='flex flex-wrap items-center gap-x-3 gap-y-1'>
        <span className='min-w-0 font-medium wrap-anywhere'>
          {props.request.model_name || t('Unknown')}
        </span>
        <RequestOutcome type={props.request.type} />
        <span className='text-muted-foreground tabular-nums'>
          {formatTimestampToDate(props.request.created_at)}
        </span>
      </div>
      <RequestIdentifier id={props.request.request_id} />
    </div>
  )
}

function RequestOutcome(props: { type: TicketRequest['type'] }) {
  const { t } = useTranslation()
  const failed = props.type === LOG_TYPE_ENUM.ERROR
  return (
    <StatusBadge
      variant={failed ? 'danger' : 'success'}
      label={failed ? t('Error') : t('Success')}
      copyable={false}
      className='h-auto whitespace-normal'
    />
  )
}

function RequestIdentifier(props: { id: string }) {
  return (
    <code
      className='font-mono! text-xs! wrap-anywhere whitespace-normal'
      dir='ltr'
    >
      {props.id}
    </code>
  )
}

export function TicketRequestPicker(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  selectedId: string
  onSelect: (request: TicketRequest) => void
  trigger: ReactElement
}) {
  const { t } = useTranslation()
  const isMobile = useMediaQuery('(max-width: 767px)')
  const userId = useAuthStore((state) => state.auth.user?.id)
  const query = useInfiniteQuery({
    queryKey: ticketKeys('personal', userId).requests,
    enabled: props.open && userId !== undefined,
    queryFn: ({ pageParam, signal }) => listTicketRequests(pageParam, signal),
    initialPageParam: 1,
    getNextPageParam: (lastPage, _pages, page) =>
      lastPage.has_more ? page + 1 : undefined,
    retry: false,
    meta: { errorToast: false, errorPage: false },
  })
  const pages = query.data?.pages
  const requests = useMemo(() => {
    const requestsById = new Map<string, TicketRequest>()
    for (const page of pages ?? []) {
      for (const request of page.items) {
        if (request.request_id && !requestsById.has(request.request_id)) {
          requestsById.set(request.request_id, request)
        }
      }
    }
    return [...requestsById.values()]
  }, [pages])
  const { onSelect, selectedId } = props
  const columns = useMemo<ColumnDef<TicketRequest>[]>(
    () => [
      {
        id: 'time',
        header: t('Time'),
        cell: ({ row }) => formatTimestampToDate(row.original.created_at),
      },
      {
        id: 'model',
        header: t('Model'),
        meta: { mobileTitle: true },
        cell: ({ row }) => (
          <span className='wrap-anywhere whitespace-normal'>
            {row.original.model_name || t('Unknown')}
          </span>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        meta: { mobileBadge: true },
        cell: ({ row }) => <RequestOutcome type={row.original.type} />,
      },
      {
        id: 'request_id',
        header: t('Request ID'),
        cell: ({ row }) => <RequestIdentifier id={row.original.request_id} />,
      },
      {
        id: 'actions',
        header: () => <span className='sr-only'>{t('Actions')}</span>,
        cell: ({ row }) => {
          if (row.original.request_id === selectedId) {
            return (
              <span className='text-muted-foreground'>{t('Selected')}</span>
            )
          }
          return (
            <Button
              type='button'
              variant='outline'
              size='sm'
              aria-label={t('Select {{name}}', {
                name: row.original.request_id,
                interpolation: { escapeValue: false },
              })}
              onClick={() => onSelect(row.original)}
            >
              {t('Select')}
            </Button>
          )
        },
      },
    ],
    [onSelect, selectedId, t]
  )
  const { table } = useDataTable({
    data: requests,
    columns,
    getRowId: (row) => row.request_id,
    withPaginationRowModel: false,
  })
  const canLoadOlder = query.hasNextPage && !query.isFetching && !query.isError

  let results = null
  if (requests.length > 0) {
    results = isMobile ? (
      <MobileCardList table={table} />
    ) : (
      <DataTableView
        table={table}
        tableClassName='table-fixed'
        getColumnClassName={(id) => {
          if (id === 'time') return 'w-39'
          if (id === 'status') return 'w-23'
          if (id === 'actions') return 'w-26 text-end'
        }}
      />
    )
  } else if (query.isSuccess) {
    results = <EmptyState title={t('No requests found in your usage logs')} />
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      trigger={props.trigger}
      title={t('Select a request')}
      contentClassName='sm:max-w-4xl'
      footer={
        (query.hasNextPage || (pages?.length ?? 0) > 1) && (
          <Button
            type='button'
            variant='outline'
            disabled={!canLoadOlder}
            focusableWhenDisabled
            onClick={() => void query.fetchNextPage()}
          >
            {t('Load older requests')}
          </Button>
        )
      }
    >
      <div className='grid gap-3'>
        {query.isError && (
          <Alert variant='destructive'>
            <AlertDescription>
              {getServerErrorMessage(query.error, t('Failed to query logs'))}
            </AlertDescription>
            <Button
              type='button'
              variant='outline'
              size='sm'
              className='justify-self-start'
              disabled={query.isFetching}
              onClick={() => {
                if (query.isFetchNextPageError) void query.fetchNextPage()
                else void query.refetch()
              }}
            >
              {t('Retry')}
            </Button>
          </Alert>
        )}
        {results}
        {(query.isLoading || query.isFetchingNextPage) && (
          <div role='status'>
            <LoadingState inline size='sm' message={t('Loading...')} />
          </div>
        )}
      </div>
    </Dialog>
  )
}
