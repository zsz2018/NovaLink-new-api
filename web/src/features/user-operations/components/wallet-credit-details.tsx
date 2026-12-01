import {
  keepPreviousData,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { InfoTooltip } from '@/components/info-tooltip'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatQuotaWithCurrency,
  isCurrencyDisplayEnabled,
} from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import { getSelfRewards } from '../api'
import { useOperationsPagination } from '../hooks/use-operations-pagination'
import { annualLevelDateFormatter } from '../lib/annual-level'
import { formatPolicyDelay } from '../lib/delay'
import type { SelfRewardStatus, UserCreditSelf } from '../types'
import { OperationsTable } from './operations-table'
import { RewardTable } from './reward-table'
import { WalletContributionProgress } from './wallet-contribution-progress'

export function WalletCreditDetails(props: {
  data: UserCreditSelf
  referralActive?: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const snapshot = props.data.snapshot
  const annual = snapshot.annual_level
  const number = (value: number) => formatNumber(value, locale)
  const quota = (value: number) =>
    formatQuotaWithCurrency(value, { locale, fullPrecision: true })
  const date = annualLevelDateFormatter(locale)
  const weighted = annual?.contribution_rule_version === 1 ? annual : undefined
  const contributionQuota = (value: number) =>
    isCurrencyDisplayEnabled()
      ? quota(value)
      : formatNumber(value, locale, { fullPrecision: true })
  let purchaseStats: string[][] = []
  let upgradeExplanation = t(
    'Meet every requirement for a level to upgrade automatically — An administrator may apply a level override'
  )
  if (weighted) {
    upgradeExplanation = t(
      'Verified net wallet top-ups count for 365 days after crediting: your own at 100% and those of direct invitees at 50%. Reaching a higher threshold can upgrade your level immediately. Automatic downgrades happen at the annual review.'
    )
  } else if (annual) {
    purchaseStats = [
      [t('Effective invitee top-ups'), quota(annual.effective_purchase_quota)],
      [
        t('Quota to next level'),
        annual.next_level_remaining_quota === null
          ? t('Highest level reached')
          : quota(annual.next_level_remaining_quota),
      ],
      [t('Next annual review'), date.format(annual.next_review_at * 1000)],
    ]
    upgradeExplanation = t(
      'Verified top-ups from direct invitees count for 365 days after crediting, even across calendar years. You can upgrade as soon as you meet a higher threshold. Automatic downgrades happen at the annual review.'
    )
  } else {
    purchaseStats = [
      [t('Invited purchase quota'), quota(snapshot.referral_purchase_quota)],
    ]
  }
  return (
    <div className='min-w-0 space-y-4'>
      <div className='space-y-4'>
        {weighted && (
          <WalletContributionProgress
            progress={weighted}
            currentLevel={snapshot.effective_level.name}
            formatQuota={contributionQuota}
          />
        )}
        <div className='flex flex-wrap items-center gap-3 empty:hidden'>
          {!weighted && (
            <Badge variant='secondary'>{snapshot.effective_level.name}</Badge>
          )}
          {(snapshot.earnings_paused || props.referralActive !== false) && (
            <Badge
              variant={snapshot.earnings_paused ? 'destructive' : 'outline'}
            >
              {snapshot.earnings_paused
                ? t('Earnings paused')
                : t('Earnings active')}
            </Badge>
          )}
        </div>
        <dl className='grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4'>
          {[
            [
              t('Commission settlement delay'),
              formatPolicyDelay(
                snapshot.benefits.referral_delay_seconds,
                locale
              ),
            ],
            [
              t('Commission rate'),
              `${formatNumber(snapshot.benefits.referral_percentage, locale, { fullPrecision: true })}%`,
            ],
            [t('Invited purchasers'), number(snapshot.invited_purchasers)],
            ...purchaseStats,
          ].map(([label, value]) => (
            <div key={label} className='min-w-0 rounded-lg border p-3'>
              <dt className='text-muted-foreground text-xs'>{label}</dt>
              <dd className='mt-1 font-medium [overflow-wrap:anywhere]'>
                {value}
              </dd>
            </div>
          ))}
        </dl>
        {snapshot.earnings_paused && (
          <p className='text-muted-foreground text-xs'>
            {t(
              'Pausing earnings stops reward payouts and spending while preserving invitation relationships'
            )}
          </p>
        )}
      </div>
      <div className='min-w-0 space-y-3'>
        <h4 className='flex items-center gap-1 text-sm font-medium'>
          {t('Upgrade requirements')}
          <InfoTooltip label={t('Upgrade requirements')}>
            {upgradeExplanation}
          </InfoTooltip>
        </h4>
        <StaticDataTable
          data={props.data.levels}
          getRowKey={(level) => level.id}
          tableProps={{ 'aria-label': t('Upgrade requirements') }}
          columns={[
            {
              id: 'level',
              header: t('User level'),
              cell: (level) => (
                <div className='flex flex-wrap gap-2'>
                  {level.name}
                  {level.id === snapshot.effective_level.id && (
                    <Badge variant='outline'>{t('Current level')}</Badge>
                  )}
                </div>
              ),
            },
            ...(!annual
              ? [
                  {
                    id: 'invited-purchasers',
                    header: t('Minimum invited purchasers'),
                    cell: (level: UserCreditSelf['levels'][number]) =>
                      `${number(snapshot.invited_purchasers ?? 0)} / ${number(level.min_invited_purchasers ?? 0)}`,
                  },
                ]
              : []),
            {
              id: 'purchase-requirement',
              header: weighted
                ? t('Contribution required for upgrade')
                : t('Minimum invited purchase quota'),
              cell: (level) => {
                const threshold = level.min_referral_purchase_quota ?? 0
                if (weighted) return contributionQuota(threshold)
                const amount =
                  annual?.effective_purchase_quota ??
                  snapshot.referral_purchase_quota ??
                  0
                return `${quota(amount)} / ${quota(threshold)}`
              },
            },
            {
              id: 'cashback',
              header: t('Commission rate'),
              cell: (level) => `${number(level.referral_percentage ?? 0)}%`,
            },
            {
              id: 'delay',
              header: t('Commission settlement delay'),
              cell: (level) =>
                formatPolicyDelay(level.referral_delay_seconds, locale),
            },
          ]}
          emptyContent={t('No Data')}
        />
      </div>
    </div>
  )
}

export function WalletCreditRecords() {
  const { t, i18n } = useTranslation()
  const client = useQueryClient()
  const [status, setStatus] = useState<SelfRewardStatus>('pending')
  const { page, pageSize, setPage } = useOperationsPagination(10)
  const rewards = useQuery({
    queryKey: ['user-credit', 'self-rewards', status, page, pageSize],
    queryFn: ({ signal }) =>
      getSelfRewards({ p: page, page_size: pageSize, status }, signal),
    placeholderData: keepPreviousData,
  })
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const number = (value: number) => formatNumber(value, locale)
  const rewardRecords = (
    <OperationsTable
      data={rewards.data}
      pending={rewards.isPending || rewards.isPlaceholderData}
      error={rewards.error}
      retry={() => void rewards.refetch()}
      page={page}
      pageSize={pageSize}
      onPageChange={setPage}
      label={t('Reward records')}
      columns={[]}
      getRowKey={(reward) => reward.id}
      renderData={(items) => <RewardTable rewards={items} />}
    />
  )
  return (
    <div className='min-w-0 space-y-4'>
      <div className='flex items-center justify-between gap-3'>
        <InfoTooltip label={t('Reward records')}>
          {t(
            'Reward records are listed newest first, {{pageSize}} per page — Scheduled release is the reward availability time; the current policy does not provide an expiration time',
            { pageSize: number(pageSize) }
          )}
        </InfoTooltip>
        <Button
          variant='outline'
          size='sm'
          disabled={rewards.isFetching}
          onClick={() =>
            void client.invalidateQueries({
              queryKey: ['user-credit', 'self-rewards'],
            })
          }
        >
          {t('Refresh')}
        </Button>
      </div>
      <Tabs
        value={status}
        onValueChange={(value) => {
          setStatus(value as SelfRewardStatus)
          setPage(1)
        }}
        className='min-w-0'
      >
        <div className='overflow-x-auto overflow-y-hidden'>
          <TabsList aria-label={t('Reward records')}>
            <TabsTrigger value='pending'>
              {t('Pending rewards')}
              {rewards.data && ` (${number(rewards.data.counts.pending)})`}
            </TabsTrigger>
            <TabsTrigger value='paid'>
              {t('Paid rewards')}
              {rewards.data && ` (${number(rewards.data.counts.paid)})`}
            </TabsTrigger>
            <TabsTrigger value='all'>{t('All rewards')}</TabsTrigger>
          </TabsList>
        </div>
        <TabsContent value='pending'>{rewardRecords}</TabsContent>
        <TabsContent value='paid'>{rewardRecords}</TabsContent>
        <TabsContent value='all'>{rewardRecords}</TabsContent>
      </Tabs>
    </div>
  )
}
