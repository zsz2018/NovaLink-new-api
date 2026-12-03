import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { functionalUpdate, type ColumnDef } from '@tanstack/react-table'
import { Plus } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { listTickets, ticketKeys } from './api'
import { NewTicketDialog } from './components/new-ticket-dialog'
import { TicketSelect, TicketStatusBadge } from './components/ticket-fields'
import {
  ticketCategoryOptions,
  ticketDateTime,
  ticketStatusLabels,
  type TicketListSearch,
} from './lib/tickets'
import { ticketStatuses, type Ticket, type TicketView } from './types'

const NO_TICKETS: Ticket[] = []

export function TicketList(props: {
  view: TicketView
  search: TicketListSearch
  onSearchChange: (search: TicketListSearch) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const [createOpen, setCreateOpen] = useState(false)
  const admin = props.view === 'admin'
  const { search } = props
  const keys = ticketKeys(props.view, userId)
  const page = search.p ?? 1
  const pageSize = search.page_size ?? 20
  const query = useQuery({
    queryKey: [...keys.lists, search],
    enabled: userId !== undefined,
    queryFn: ({ signal }) =>
      listTickets(
        props.view,
        { ...search, p: page, page_size: pageSize },
        signal
      ),
    meta: { errorToast: false, errorPage: false },
  })

  const columns = useMemo<ColumnDef<Ticket, unknown>[]>(() => {
    const categories = ticketCategoryOptions(t)
    return [
      {
        accessorKey: 'subject',
        header: t('Summary'),
        meta: { mobileTitle: true },
        cell: ({ row }) => (
          <Link
            to={admin ? '/admin/support-tickets/$id' : '/support-tickets/$id'}
            params={{ id: String(row.original.id) }}
            search={search}
            resetScroll={false}
            className='text-primary block max-w-full font-medium [overflow-wrap:anywhere] whitespace-normal hover:underline sm:max-w-md'
          >
            {row.original.subject}
          </Link>
        ),
      },
      {
        accessorKey: 'status',
        header: t('Status'),
        meta: { mobileBadge: true },
        cell: ({ row }) => <TicketStatusBadge status={row.original.status} />,
      },
      {
        accessorKey: 'category',
        header: t('Category'),
        cell: ({ row }) =>
          categories.find(
            (category) => category.value === row.original.category
          )?.label,
      },
      ...(admin
        ? [
            {
              accessorKey: 'user_id',
              header: t('User ID'),
              cell: ({ row }) => formatNumber(row.original.user_id, locale),
            } satisfies ColumnDef<Ticket, unknown>,
          ]
        : []),
      {
        accessorKey: 'updated_at',
        header: t('Updated'),
        cell: ({ row }) => ticketDateTime(row.original.updated_at, locale),
      },
    ]
  }, [admin, locale, search, t])

  const pagination = { pageIndex: page - 1, pageSize }
  const { table } = useDataTable({
    data: query.data?.items ?? NO_TICKETS,
    columns,
    enableSorting: false,
    manualPagination: true,
    manualFiltering: true,
    getRowId: (ticket) => String(ticket.id),
    totalCount: query.data?.total ?? 0,
    pagination,
    onPaginationChange: (updater) => {
      const next = functionalUpdate(updater, pagination)
      props.onSearchChange({
        ...search,
        p: next.pageIndex + 1,
        page_size: next.pageSize,
      })
    },
  })

  const statusLabels = ticketStatusLabels(t)

  return (
    <>
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>
          {admin ? t('Ticket Management') : t('My Tickets')}
        </SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          {!admin && (
            <Button onClick={() => setCreateOpen(true)}>
              <Plus aria-hidden='true' />
              {t('New ticket')}
            </Button>
          )}
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          {query.isError && !query.data ? (
            <ErrorState
              description={getServerErrorMessage(
                query.error,
                'Unable to process the support ticket'
              )}
              onRetry={() => void query.refetch()}
            />
          ) : (
            <DataTablePage
              table={table}
              columns={columns}
              isLoading={query.isPending}
              isFetching={query.isFetching}
              emptyTitle={t('No tickets found')}
              compactPagination
              toolbar={
                <div className='grid grid-cols-2 gap-2 sm:flex'>
                  <TicketSelect
                    aria-label={t('Filter by status')}
                    className='w-full min-w-0 sm:w-44'
                    items={[
                      { value: 'all', label: t('All statuses') },
                      ...ticketStatuses.map((value) => ({
                        value,
                        label: statusLabels[value],
                      })),
                    ]}
                    value={search.status ?? 'all'}
                    onChange={(value) =>
                      props.onSearchChange({
                        ...search,
                        p: undefined,
                        status: value === 'all' ? undefined : value,
                      })
                    }
                  />
                  <TicketSelect
                    aria-label={t('Filter by category')}
                    className='w-full min-w-0 sm:w-44'
                    items={[
                      { value: 'all', label: t('All categories') },
                      ...ticketCategoryOptions(t),
                    ]}
                    value={search.category ?? 'all'}
                    onChange={(value) =>
                      props.onSearchChange({
                        ...search,
                        p: undefined,
                        category: value === 'all' ? undefined : value,
                      })
                    }
                  />
                </div>
              }
            />
          )}
        </SectionPageLayout.Content>
      </SectionPageLayout>
      {!admin && (
        <NewTicketDialog
          open={createOpen}
          onOpenChange={setCreateOpen}
          onCreated={(ticket) => {
            setCreateOpen(false)
            for (const view of ['personal', 'admin'] as const) {
              const viewKeys = ticketKeys(view, userId)
              void queryClient.invalidateQueries({ queryKey: viewKeys.lists })
              void queryClient.invalidateQueries({ queryKey: viewKeys.counts })
            }
            void navigate({
              to: '/support-tickets/$id',
              params: { id: String(ticket.id) },
              search,
            })
          }}
        />
      )}
    </>
  )
}
