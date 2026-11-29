import { useQuery } from '@tanstack/react-query'
import { getCoreRowModel, useReactTable } from '@tanstack/react-table'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTableToolbar } from '@/components/data-table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { getCreditConfig, getCreditProfiles } from '../api'
import { useOperationsPagination } from '../hooks/use-operations-pagination'
import type { UserCreditProfile, UserCreditProfileFilters } from '../types'
import { OperationsTable } from './operations-table'
import { ProfileChangeDialog } from './profile-change-dialog'

const defaultFilters: UserCreditProfileFilters = {
  keyword: '',
  status: 'all',
  earnings_status: 'all',
}

export function ProfilesPanel() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const canWrite = useAuthStore((state) => (state.auth.user?.role ?? 0) >= 100)
  const { page, pageSize, setPage } = useOperationsPagination(20)
  const [filters, setFilters] = useState(defaultFilters)
  const [editing, setEditing] = useState<UserCreditProfile | null>(null)
  const config = useQuery({
    queryKey: ['user-operations', 'config'],
    queryFn: ({ signal }) => getCreditConfig(signal),
  })
  const query = useQuery({
    queryKey: ['user-operations', 'profiles', page, pageSize, filters],
    queryFn: ({ signal }) =>
      getCreditProfiles({ p: page, page_size: pageSize, ...filters }, signal),
  })
  const toolbar = useReactTable({
    data: query.data?.items ?? [],
    columns: [],
    getCoreRowModel: getCoreRowModel(),
    manualFiltering: true,
    state: { globalFilter: filters.keyword },
    onGlobalFilterChange: (updater) => {
      const keyword =
        typeof updater === 'function' ? updater(filters.keyword) : updater
      setFilters((previous) => ({ ...previous, keyword }))
      setPage(1)
    },
  })
  const quota = (value: number) =>
    formatQuotaWithCurrency(value, { locale, fullPrecision: true })
  return (
    <>
      <p className='text-muted-foreground mb-4'>
        {t(
          'Levels follow direct invitation purchase contributions — Earnings pauses affect payouts and spending; manage account access in user management'
        )}
      </p>
      <DataTableToolbar
        table={toolbar}
        hideViewOptions
        searchPlaceholder={t('Search users')}
        searchDebounceMs={300}
        className='mb-4 grid max-w-3xl min-w-0 grid-cols-1 @xl/operations:grid-cols-3 [&_button]:h-auto [&_button]:max-w-full [&_button]:py-2 [&_button]:[overflow-wrap:anywhere] [&_button]:whitespace-normal [&>div]:min-w-0 [&>div:last-child]:col-span-full [&>div:last-child]:ms-0 [&>div:last-child]:flex-wrap [&>input]:w-full'
        hasAdditionalFilters={
          filters.status !== 'all' || filters.earnings_status !== 'all'
        }
        onReset={() => {
          setFilters(defaultFilters)
          setPage(1)
        }}
        additionalSearch={
          <>
            <NativeSelect
              aria-label={t('Account status')}
              className='flex w-full min-w-0'
              value={filters.status}
              onChange={(event) => {
                setFilters((previous) => ({
                  ...previous,
                  status: event.target
                    .value as UserCreditProfileFilters['status'],
                }))
                setPage(1)
              }}
            >
              <NativeSelectOption value='all'>
                {t('All account statuses')}
              </NativeSelectOption>
              <NativeSelectOption value='enabled'>
                {t('Enabled')}
              </NativeSelectOption>
              <NativeSelectOption value='disabled'>
                {t('Disabled')}
              </NativeSelectOption>
            </NativeSelect>
            <NativeSelect
              aria-label={t('Earnings status')}
              className='flex w-full min-w-0'
              value={filters.earnings_status}
              onChange={(event) => {
                setFilters((previous) => ({
                  ...previous,
                  earnings_status: event.target
                    .value as UserCreditProfileFilters['earnings_status'],
                }))
                setPage(1)
              }}
            >
              <NativeSelectOption value='all'>
                {t('All earnings statuses')}
              </NativeSelectOption>
              <NativeSelectOption value='active'>
                {t('Earnings active')}
              </NativeSelectOption>
              <NativeSelectOption value='paused'>
                {t('Earnings paused')}
              </NativeSelectOption>
            </NativeSelect>
          </>
        }
      />
      <OperationsTable
        data={query.data}
        pending={query.isPending}
        error={query.error}
        retry={() => void query.refetch()}
        page={page}
        pageSize={pageSize}
        onPageChange={setPage}
        label={t('User levels and earnings')}
        tableClassName='min-w-[72rem] [&_td]:align-middle'
        bodyClassName='[&>tr]:h-auto [&_td]:py-1'
        getRowKey={(row) => row.user_id}
        columns={[
          {
            id: 'user',
            header: t('User'),
            className: 'w-40',
            cell: (row) => (
              <span className='[overflow-wrap:anywhere] whitespace-normal'>
                {row.username} #{row.user_id}
              </span>
            ),
          },
          {
            id: 'status',
            header: t('Account status'),
            cell: (row) => (
              <Badge
                variant='outline'
                className='max-w-full [overflow-wrap:anywhere] whitespace-normal'
              >
                {row.status === 1 ? t('Enabled') : t('Disabled')}
              </Badge>
            ),
          },
          {
            id: 'level',
            header: t('User level'),
            cell: (row) => row.level_name || row.level_id,
          },
          {
            id: 'override',
            header: t('Level override'),
            cell: (row) =>
              config.data?.levels.find(
                (level) => level.id === row.level_override
              )?.name ??
              (row.level_override || t('Automatic level')),
          },
          {
            id: 'invited-purchasers',
            header: t('Invited purchasers'),
            cell: (row) => formatNumber(row.invited_purchasers, locale),
          },
          {
            id: 'invited-purchase',
            header: t('Invited purchase quota'),
            cell: (row) => quota(row.referral_purchase_quota),
          },
          {
            id: 'available',
            header: t('Available earnings'),
            cell: (row) => quota(row.available_quota),
          },
          {
            id: 'frozen',
            header: t('Frozen for withdrawal'),
            cell: (row) => quota(row.frozen_quota),
          },
          {
            id: 'recovery',
            header: t('Commission recovery pending'),
            cell: (row) => quota(row.recovery_quota),
          },
          {
            id: 'earnings',
            header: t('Earnings status'),
            cell: (row) => (
              <Badge
                variant={row.earnings_paused ? 'destructive' : 'outline'}
                className='max-w-full [overflow-wrap:anywhere] whitespace-normal'
              >
                {row.earnings_paused
                  ? t('Earnings paused')
                  : t('Earnings active')}
              </Badge>
            ),
          },
          ...(canWrite
            ? [
                {
                  id: 'actions',
                  header: t('Actions'),
                  className: 'w-40',
                  cell: (row: UserCreditProfile) => (
                    <Button
                      size='sm'
                      className='h-auto min-h-7 max-w-full py-0.5 [overflow-wrap:anywhere] whitespace-normal'
                      disabled={!config.data || config.isError}
                      onClick={() => setEditing(row)}
                    >
                      {t('Adjust level and earnings')}
                    </Button>
                  ),
                },
              ]
            : []),
        ]}
      />
      {editing && (
        <ProfileChangeDialog
          key={editing.user_id}
          profile={editing}
          levels={config.data?.levels ?? []}
          onClose={() => setEditing(null)}
        />
      )}
    </>
  )
}
