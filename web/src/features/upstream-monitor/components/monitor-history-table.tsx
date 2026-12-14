import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { getCoreRowModel } from '@tanstack/react-table'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTablePagination,
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { useTableInstance } from '@/components/data-table/hooks/use-table-instance'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'

import {
  getMonitorHistory,
  monitorHistoryQueryKey,
  type MonitorHistoryRows,
} from '../api'

export function MonitorHistoryTable<K extends keyof MonitorHistoryRows>(props: {
  history: K
  title: string
  actions?: ReactNode
  emptyContent: string
  columns: StaticDataTableColumn<MonitorHistoryRows[K]>[]
  hasActiveJobs: boolean
}) {
  const { t } = useTranslation()
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 })
  const query = useQuery({
    queryKey: [...monitorHistoryQueryKey, props.history, pagination],
    queryFn: ({ signal }) =>
      getMonitorHistory(
        props.history,
        pagination.pageIndex + 1,
        pagination.pageSize,
        signal
      ),
    placeholderData: keepPreviousData,
    refetchInterval:
      pagination.pageIndex === 0 && (props.hasActiveJobs ? 4000 : 15000),
    refetchOnWindowFocus: pagination.pageIndex === 0,
    meta: { errorToast: false },
  })
  const displayedPagination = query.data
    ? { pageIndex: query.data.page - 1, pageSize: query.data.page_size }
    : pagination
  const table = useTableInstance({
    data: query.data?.items ?? [],
    columns: [],
    getCoreRowModel: getCoreRowModel(),
    manualPagination: true,
    rowCount: query.data?.total ?? 0,
    state: { pagination: displayedPagination },
    onPaginationChange: (updater) => {
      const next =
        typeof updater === 'function' ? updater(displayedPagination) : updater
      setPagination(
        next.pageSize === displayedPagination.pageSize
          ? next
          : { ...next, pageIndex: 0 }
      )
    },
  })

  return (
    <section className='space-y-3' aria-label={props.title}>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h3 className='font-medium'>{props.title}</h3>
        {props.actions}
      </div>
      {query.isPending && <LoadingState />}
      {query.isError && (
        <ErrorState
          title={t('Failed to load')}
          onRetry={() => void query.refetch()}
        />
      )}
      {query.data && (
        <>
          <StaticDataTable
            data={query.data.items}
            columns={props.columns}
            getRowKey={(row) => row.id}
            emptyContent={props.emptyContent}
            tableProps={{
              'aria-label': props.title,
              'aria-busy': query.isPlaceholderData,
            }}
          />
          <DataTablePagination table={table} compact showPageSize />
        </>
      )}
    </section>
  )
}
