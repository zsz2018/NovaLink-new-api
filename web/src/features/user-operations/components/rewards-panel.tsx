import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { useAuthStore } from '@/stores/auth-store'

import { getRewards } from '../api'
import { useOperationsPagination } from '../hooks/use-operations-pagination'
import { rewardActions } from '../lib/reward'
import type { UserReward, UserRewardAction, UserRewardFilters } from '../types'
import { OperationsTable } from './operations-table'
import { RewardActionDialog } from './reward-action-dialog'
import { RewardEventsDialog } from './reward-events-dialog'
import { RewardHealth } from './reward-health'
import { RewardTable } from './reward-table'

const defaultFilters: UserRewardFilters = { status: 'all', kind: 'all' }

export function RewardsPanel() {
  const { t } = useTranslation()
  const canWrite = useAuthStore((state) => (state.auth.user?.role ?? 0) >= 100)
  const [user, setUser] = useState('')
  const [start, setStart] = useState('')
  const [end, setEnd] = useState('')
  const [filters, setFilters] = useState(defaultFilters)
  const { page, pageSize, setPage } = useOperationsPagination(20)
  const [action, setAction] = useState<{
    reward: UserReward
    action: UserRewardAction
  } | null>(null)
  const [history, setHistory] = useState<UserReward | null>(null)
  const validUser =
    user === '' ||
    (/^[1-9]\d*$/.test(user) && Number.isSafeInteger(Number(user)))
  const startSeconds = start
    ? Math.floor(new Date(start).getTime() / 1000)
    : undefined
  const endSeconds = end
    ? Math.floor(new Date(end).getTime() / 1000)
    : undefined
  const validDates =
    (startSeconds === undefined ||
      (Number.isSafeInteger(startSeconds) && startSeconds >= 0)) &&
    (endSeconds === undefined ||
      (Number.isSafeInteger(endSeconds) && endSeconds >= 0)) &&
    (startSeconds === undefined ||
      endSeconds === undefined ||
      startSeconds < endSeconds)
  const query = useQuery({
    queryKey: ['user-operations', 'rewards', filters, page, pageSize],
    queryFn: ({ signal }) =>
      getRewards({ p: page, page_size: pageSize, ...filters }, signal),
  })
  const actions: Record<UserRewardAction, string> = {
    pause: t('Pause reward'),
    resume: t('Resume reward'),
    cancel: t('Cancel reward'),
    retry: t('Retry reward'),
  }
  return (
    <div className='min-w-0 space-y-4'>
      <RewardHealth />
      <form
        className='grid min-w-0 grid-cols-1 items-end gap-3 @xl/operations:grid-cols-2 @5xl/operations:grid-cols-3 @7xl/operations:grid-cols-5 [&_label]:[overflow-wrap:anywhere]'
        onSubmit={(event) => {
          event.preventDefault()
          if (!validUser || !validDates) return
          setPage(1)
          setFilters((previous) => ({
            ...previous,
            user_id: user ? Number(user) : undefined,
            start: startSeconds,
            end: endSeconds,
          }))
        }}
      >
        <div className='flex min-w-0 flex-col gap-2'>
          <Label htmlFor='reward-status-filter'>{t('Reward status')}</Label>
          <NativeSelect
            className='flex w-full min-w-0'
            id='reward-status-filter'
            value={filters.status}
            onChange={(event) => {
              setFilters((previous) => ({
                ...previous,
                status: event.target.value as UserRewardFilters['status'],
              }))
              setPage(1)
            }}
          >
            <NativeSelectOption value='all'>
              {t('All reward statuses')}
            </NativeSelectOption>
            <NativeSelectOption value='pending'>
              {t('Pending')}
            </NativeSelectOption>
            <NativeSelectOption value='paused'>
              {t('Paused')}
            </NativeSelectOption>
            <NativeSelectOption value='paid'>{t('Paid')}</NativeSelectOption>
            <NativeSelectOption value='cancelled'>
              {t('Cancelled')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
        <div className='flex min-w-0 flex-col gap-2'>
          <Label htmlFor='reward-kind-filter'>{t('Reward type')}</Label>
          <NativeSelect
            className='flex w-full min-w-0'
            id='reward-kind-filter'
            value={filters.kind}
            onChange={(event) => {
              setFilters((previous) => ({
                ...previous,
                kind: event.target.value as UserRewardFilters['kind'],
              }))
              setPage(1)
            }}
          >
            <NativeSelectOption value='all'>
              {t('All reward types')}
            </NativeSelectOption>
            <NativeSelectOption value='inviter'>
              {t('Inviter reward')}
            </NativeSelectOption>
            <NativeSelectOption value='invitee'>
              {t('Invitee reward')}
            </NativeSelectOption>
            <NativeSelectOption value='first_purchase'>
              {t('First purchase reward')}
            </NativeSelectOption>
            <NativeSelectOption value='first_subscription'>
              {t('Subscription reward')}
            </NativeSelectOption>
          </NativeSelect>
        </div>
        <div className='flex min-w-0 flex-col gap-2'>
          <Label htmlFor='reward-user-filter'>{t('User ID')}</Label>
          <Input
            className='max-w-full min-w-0'
            id='reward-user-filter'
            type='number'
            min='1'
            step='1'
            value={user}
            onChange={(event) => setUser(event.target.value)}
            aria-invalid={!validUser}
          />
        </div>
        <div className='flex min-w-0 flex-col gap-2'>
          <Label htmlFor='reward-start-filter'>{t('Reward start time')}</Label>
          <Input
            className='max-w-full min-w-0'
            id='reward-start-filter'
            type='datetime-local'
            value={start}
            onChange={(event) => setStart(event.target.value)}
            aria-invalid={!validDates}
          />
        </div>
        <div className='flex min-w-0 flex-col gap-2'>
          <Label htmlFor='reward-end-filter'>{t('Reward end time')}</Label>
          <Input
            className='max-w-full min-w-0'
            id='reward-end-filter'
            type='datetime-local'
            value={end}
            onChange={(event) => setEnd(event.target.value)}
            aria-invalid={!validDates}
          />
        </div>
        <div className='col-span-full flex min-w-0 flex-wrap gap-2 [&>button]:h-auto [&>button]:min-h-8 [&>button]:w-full [&>button]:max-w-full [&>button]:py-2 [&>button]:[overflow-wrap:anywhere] [&>button]:whitespace-normal @sm/operations:[&>button]:w-auto'>
          <Button
            variant='outline'
            type='submit'
            disabled={!validUser || !validDates}
          >
            {t('Filter')}
          </Button>
          <Button
            variant='ghost'
            type='button'
            onClick={() => {
              setUser('')
              setStart('')
              setEnd('')
              setFilters(defaultFilters)
              setPage(1)
            }}
          >
            {t('Clear filter')}
          </Button>
          <Button
            variant='outline'
            type='button'
            disabled={query.isFetching}
            onClick={() => void query.refetch()}
          >
            {t('Refresh reward records')}
          </Button>
        </div>
      </form>
      {!validDates && (
        <p role='alert' className='text-destructive'>
          {t('Choose a valid reward time range with the end after the start')}
        </p>
      )}
      <OperationsTable
        data={query.data}
        pending={query.isPending}
        error={query.error}
        retry={() => void query.refetch()}
        page={page}
        pageSize={pageSize}
        onPageChange={setPage}
        label={t('Reward records')}
        columns={[]}
        getRowKey={(row) => row.id}
        renderData={(items) => (
          <RewardTable
            rewards={items}
            showUser
            renderActions={(reward) => (
              <div className='flex min-w-0 flex-wrap gap-2 [&>button]:h-auto [&>button]:min-h-7 [&>button]:max-w-full [&>button]:py-1.5 [&>button]:[overflow-wrap:anywhere] [&>button]:whitespace-normal'>
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() => setHistory(reward)}
                >
                  {t('Reward history')}
                </Button>
                {canWrite &&
                  rewardActions(reward).map((kind) => (
                    <Button
                      key={kind}
                      size='sm'
                      variant='outline'
                      onClick={() => setAction({ reward, action: kind })}
                    >
                      {actions[kind]}
                    </Button>
                  ))}
              </div>
            )}
          />
        )}
      />
      {action && (
        <RewardActionDialog
          key={`${action.reward.id}-${action.action}`}
          {...action}
          onClose={() => setAction(null)}
        />
      )}
      {history && (
        <RewardEventsDialog
          key={history.id}
          reward={history}
          onClose={() => setHistory(null)}
        />
      )}
    </div>
  )
}
