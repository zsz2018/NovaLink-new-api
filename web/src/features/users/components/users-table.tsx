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
import { useQuery } from '@tanstack/react-query'
import { getRouteApi } from '@tanstack/react-router'
import type {
  OnChangeFn,
  RowSelectionState,
  SortingState,
} from '@tanstack/react-table'
import { RefreshCw } from 'lucide-react'
import { useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DISABLED_ROW_DESKTOP,
  DISABLED_ROW_MOBILE,
  DataTablePage,
  useDataTable,
} from '@/components/data-table'
import { Button } from '@/components/ui/button'
import { FieldError } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { useDebounce, useMediaQuery } from '@/hooks'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import {
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'

import { getGroups, getUsers, searchUsers } from '../api'
import {
  USER_STATUS,
  getUserStatusOptions,
  getUserRoleOptions,
  isUserDeleted,
} from '../constants'
import type { User, UserSortBy } from '../types'
import { DataTableBulkActions } from './data-table-bulk-actions'
import { useUsersColumns } from './users-columns'
import { useUsers } from './users-provider'

const route = getRouteApi('/_authenticated/users/')

const USER_SORTABLE_COLUMNS = new Set<UserSortBy>([
  'id',
  'username',
  'quota',
  'group',
  'created_at',
  'last_login_at',
])

function isDisabledUserRow(user: User) {
  return isUserDeleted(user) || user.status === USER_STATUS.DISABLED
}

export function UsersTable() {
  const { t } = useTranslation()
  const columns = useUsersColumns()
  const { refreshTrigger } = useUsers()
  const isMobile = useMediaQuery('(max-width: 640px)')
  const [sorting, setSorting] = useState<SortingState>([])
  const search = route.useSearch()
  const navigate = route.useNavigate()
  const userIdInput = search.user_id ?? ''
  const userId = userIdInput ? Number(userIdInput) : undefined
  const invalidUserId =
    userId !== undefined &&
    (!/^\d+$/.test(userIdInput) || !Number.isSafeInteger(userId) || userId <= 0)
  const debouncedUserIdInput = useDebounce(userIdInput)
  const waitingForUserId =
    !invalidUserId && debouncedUserIdInput !== userIdInput
  const userIdErrorId = useId()

  const globalFilter = search.filter ?? ''
  const {
    onGlobalFilterChange,
    columnFilters,
    onColumnFiltersChange,
    pagination,
    onPaginationChange,
    ensurePageInRange,
  } = useTableUrlState({
    search,
    navigate,
    pagination: { defaultPage: 1, defaultPageSize: isMobile ? 10 : 20 },
    globalFilter: { enabled: true, key: 'filter' },
    columnFilters: [
      { columnId: 'status', searchKey: 'status', type: 'array' },
      { columnId: 'role', searchKey: 'role', type: 'array' },
      { columnId: 'group', searchKey: 'group', type: 'array' },
    ],
  })
  const statusFilter =
    (columnFilters.find((filter) => filter.id === 'status')?.value as
      | string[]
      | undefined) ?? []
  const roleFilter =
    (columnFilters.find((filter) => filter.id === 'role')?.value as
      | string[]
      | undefined) ?? []
  const groupFilter =
    (columnFilters.find((filter) => filter.id === 'group')?.value as
      | string[]
      | undefined) ?? []

  const { data: groupsData } = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
    staleTime: 5 * 60 * 1000,
  })

  const sortParams = useMemo(() => {
    const activeSort = sorting[0]
    if (
      !activeSort ||
      !USER_SORTABLE_COLUMNS.has(activeSort.id as UserSortBy)
    ) {
      return {}
    }

    return {
      sort_by: activeSort.id as UserSortBy,
      sort_order: activeSort.desc ? 'desc' : 'asc',
    } as const
  }, [sorting])

  const handleSortingChange: OnChangeFn<SortingState> = (updater) => {
    setSorting(updater)
    if (pagination.pageIndex > 0) {
      onPaginationChange({ ...pagination, pageIndex: 0 })
    }
  }

  // Fetch data with React Query
  const { data, isLoading, isFetching, refetch } = useQuery({
    queryKey: [
      'users',
      userId,
      pagination.pageIndex + 1,
      pagination.pageSize,
      globalFilter,
      statusFilter,
      roleFilter,
      groupFilter,
      sortParams,
      refreshTrigger,
    ],
    enabled: !invalidUserId && !waitingForUserId,
    queryFn: async () => {
      const hasFilters =
        userId !== undefined ||
        !!globalFilter.trim() ||
        statusFilter.length > 0 ||
        roleFilter.length > 0 ||
        groupFilter.length > 0
      const params = {
        p: pagination.pageIndex + 1,
        page_size: pagination.pageSize,
        ...sortParams,
      }

      const result = hasFilters
        ? await searchUsers({
            ...params,
            user_id: userId,
            keyword: globalFilter,
            status: statusFilter[0] ?? '',
            role: roleFilter[0] ?? '',
            group: groupFilter[0] ?? '',
          })
        : await getUsers(params)

      if (!result.success) {
        throw createServerError(
          result,
          hasFilters ? t('Failed to search users') : t('Failed to load users')
        )
      }

      return {
        items: result.data?.items || [],
        total: result.data?.total || 0,
      }
    },
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[1] === userId ? previousData : undefined,
  })

  const visibleData = invalidUserId || waitingForUserId ? undefined : data
  const users = visibleData?.items || []
  // Selection belongs to one server-side view. Resolve it synchronously so
  // changing pages/filters cannot expose old selections during a fetch.
  const selectionKey = JSON.stringify([
    pagination,
    globalFilter,
    userIdInput,
    columnFilters,
    sorting,
  ])
  const [selection, setSelection] = useState<{
    key: string
    rows: RowSelectionState
  }>({ key: '', rows: {} })
  if (selection.key !== selectionKey) {
    setSelection({ key: selectionKey, rows: {} })
  }
  const rowSelection = selection.key === selectionKey ? selection.rows : {}
  const onRowSelectionChange: OnChangeFn<RowSelectionState> = (updater) => {
    setSelection((previous) => {
      const rows = previous.key === selectionKey ? previous.rows : {}
      return {
        key: selectionKey,
        rows: typeof updater === 'function' ? updater(rows) : updater,
      }
    })
  }

  const { table } = useDataTable({
    data: users,
    columns,
    getRowId: (user) => String(user.id),
    rowSelection,
    onRowSelectionChange,
    enableRowSelection: (row) => !isFetching && !isUserDeleted(row.original),
    columnFilters,
    globalFilter,
    pagination,
    sorting,
    globalFilterFn: (row, _columnId, filterValue) => {
      const searchValue = String(filterValue).toLowerCase()
      const fields = [
        row.getValue('username'),
        row.original.display_name,
        row.original.email,
      ]
      return fields.some((field) =>
        String(field || '')
          .toLowerCase()
          .includes(searchValue)
      )
    },
    onPaginationChange,
    onGlobalFilterChange,
    onColumnFiltersChange,
    onSortingChange: handleSortingChange,
    manualPagination: true,
    manualFiltering: true,
    manualSorting: true,
    totalCount: visibleData?.total || 0,
    ensurePageInRange,
  })

  return (
    <DataTablePage
      table={table}
      columns={columns}
      isLoading={waitingForUserId || isLoading}
      isFetching={isFetching}
      emptyTitle={t('No Users Found')}
      emptyDescription={t(
        'No users available. Try adjusting your search or filters.'
      )}
      skeletonKeyPrefix='users-skeleton'
      applyHeaderSize
      toolbarProps={{
        afterFilters: (
          <Button
            type='button'
            variant='outline'
            aria-busy={isFetching}
            disabled={isFetching || invalidUserId || waitingForUserId}
            onClick={() => void refetch()}
          >
            <RefreshCw
              aria-hidden='true'
              className={isFetching ? 'motion-safe:animate-spin' : undefined}
            />
            {t('Refresh')}
          </Button>
        ),
        searchPlaceholder: t('Filter by username, name or email...'),
        searchDebounceMs: 500,
        additionalSearch: (
          <div className='w-full sm:w-36'>
            <Input
              aria-label={t('User ID')}
              placeholder={t('User ID')}
              inputMode='numeric'
              value={userIdInput}
              aria-invalid={invalidUserId}
              aria-describedby={invalidUserId ? userIdErrorId : undefined}
              onChange={(event) => {
                const value = event.currentTarget.value
                void navigate({
                  replace: true,
                  search: (prev) => ({
                    ...prev,
                    page: undefined,
                    user_id: value || undefined,
                  }),
                })
              }}
            />
            {invalidUserId && (
              <FieldError id={userIdErrorId} className='mt-1 text-xs'>
                {t('Invalid user ID')}
              </FieldError>
            )}
          </div>
        ),
        hasAdditionalFilters: !!userIdInput,
        onReset: () => {
          if (!userIdInput) return
          // The toolbar also resets table filters. Clear the URL in one update.
          void navigate({
            search: (prev) => ({
              ...prev,
              page: undefined,
              filter: undefined,
              status: undefined,
              role: undefined,
              group: undefined,
              user_id: undefined,
            }),
          })
        },
        filters: [
          {
            columnId: 'status',
            title: t('Status'),
            options: getUserStatusOptions(t),
            singleSelect: true,
          },
          {
            columnId: 'role',
            title: t('Role'),
            options: getUserRoleOptions(t),
            singleSelect: true,
          },
          {
            columnId: 'group',
            title: t('User Group'),
            options: (groupsData?.data ?? []).map((group) => ({
              label: group,
              value: group,
            })),
            singleSelect: true,
            translateOptionLabels: false,
          },
        ],
      }}
      getRowClassName={(row, { isMobile }) => {
        if (!isDisabledUserRow(row.original)) return undefined
        return isMobile ? DISABLED_ROW_MOBILE : DISABLED_ROW_DESKTOP
      }}
      bulkActions={<DataTableBulkActions table={table} disabled={isFetching} />}
    />
  )
}
