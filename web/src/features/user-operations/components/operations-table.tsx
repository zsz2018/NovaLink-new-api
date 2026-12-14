import { getCoreRowModel } from '@tanstack/react-table'
import { useEffect, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTablePagination,
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { useTableInstance } from '@/components/data-table/hooks/use-table-instance'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { cn } from '@/lib/utils'

export function OperationsTable<T>(props: {
  data?: { items: T[]; total: number }
  columns: StaticDataTableColumn<T>[]
  page: number
  pageSize: number
  onPageChange: (page: number, pageSize?: number) => void
  pending: boolean
  error: Error | null
  retry: () => void
  label: string
  paginate?: boolean
  tableClassName?: string
  bodyClassName?: string
  getRowKey: (item: T) => string | number
  children?: ReactNode
  renderData?: (items: T[]) => ReactNode
}) {
  const { t } = useTranslation()
  const table = useTableInstance({
    data: props.data?.items ?? [],
    columns: [],
    getCoreRowModel: getCoreRowModel(),
    manualPagination: true,
    rowCount: props.data?.total ?? 0,
    state: {
      pagination: { pageIndex: props.page - 1, pageSize: props.pageSize },
    },
    onPaginationChange: (updater) => {
      const previous = {
        pageIndex: props.page - 1,
        pageSize: props.pageSize,
      }
      const next = typeof updater === 'function' ? updater(previous) : updater
      props.onPageChange(
        next.pageSize === previous.pageSize ? next.pageIndex + 1 : 1,
        next.pageSize
      )
    },
  })
  const { data, pending, error, page, pageSize, onPageChange } = props
  const lastPage = Math.max(1, Math.ceil((data?.total ?? 0) / pageSize))
  const beyondLastPage = !pending && !error && data != null && page > lastPage
  useEffect(() => {
    if (beyondLastPage) onPageChange(lastPage)
  }, [beyondLastPage, lastPage, onPageChange])
  if (pending || beyondLastPage) return <LoadingState />
  if (props.error) {
    return (
      <ErrorState
        className='max-w-full [overflow-wrap:anywhere] [&_[data-slot=empty-header]]:max-w-full [&_[data-slot=empty-header]]:min-w-0 [&_button]:h-auto [&_button]:max-w-full [&_button]:whitespace-normal'
        description={props.error.message}
        onRetry={props.retry}
      />
    )
  }
  return (
    <section
      className='flex w-full max-w-full min-w-0 flex-col gap-4'
      aria-label={props.label}
    >
      {props.children}
      {props.renderData ? (
        props.renderData(props.data?.items ?? [])
      ) : (
        <StaticDataTable
          data={props.data?.items ?? []}
          columns={props.columns}
          getRowKey={props.getRowKey}
          className='w-full max-w-full min-w-0'
          tableClassName={cn(
            'min-w-[40rem] table-fixed [&_td]:align-top [&_td]:[overflow-wrap:anywhere] [&_td]:whitespace-normal [&_th]:[overflow-wrap:anywhere] [&_th]:whitespace-normal [&_.truncate]:overflow-visible [&_.truncate]:whitespace-normal',
            props.tableClassName
          )}
          bodyClassName={props.bodyClassName}
          tableProps={{ 'aria-label': props.label }}
          emptyContent={
            <EmptyState className='min-h-32' title={t('No Data')} />
          }
        />
      )}
      {props.paginate !== false && (
        <DataTablePagination table={table} compact showPageSize />
      )}
    </section>
  )
}
