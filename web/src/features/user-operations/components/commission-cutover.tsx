import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'

import { formatPolicyDelay } from '../lib/delay'
import type {
  CommissionCutoverPreview,
  CommissionCutoverStatus,
} from '../types'
import { OperationsTable } from './operations-table'

function useCutoverFormatting() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const date = new Intl.DateTimeFormat(locale, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
    second: '2-digit',
    timeZoneName: 'short',
  })
  const modes = {
    off: t('Off'),
    purchase: t('Top-up commission'),
    consumption: t('Consumption commission'),
  }
  return {
    locale,
    number: (value: number) =>
      formatNumber(value, locale, { fullPrecision: true }),
    quota: (value: number) =>
      formatQuotaWithCurrency(value, { locale, fullPrecision: true }),
    time: (value: number) => (value > 0 ? date.format(value * 1000) : '—'),
    direction: (
      cutover: Pick<CommissionCutoverStatus, 'from_mode' | 'to_mode'>
    ) =>
      t('{{from}} → {{to}}', {
        from: modes[cutover.from_mode],
        to: modes[cutover.to_mode],
      }),
  }
}

function CutoverFacts(props: { facts: [string, string][] }) {
  return (
    <dl className='grid min-w-0 grid-cols-[repeat(auto-fit,minmax(min(100%,13rem),1fr))] gap-x-4 gap-y-2 text-sm [overflow-wrap:anywhere]'>
      {props.facts.map(([label, value]) => (
        <div key={label} className='min-w-0'>
          <dt className='text-muted-foreground'>{label}</dt>
          <dd className='tabular-nums'>{value}</dd>
        </div>
      ))}
    </dl>
  )
}

export function CommissionCutoverDetails(props: {
  preview: CommissionCutoverPreview
  page: number
  pageSize: number
  onPageChange: (page: number, pageSize?: number) => void
  loadingPage: boolean
  error: Error | null
  retry: () => void
}) {
  const { t } = useTranslation()
  const { number, quota, time, direction, locale } = useCutoverFormatting()
  const preview = props.preview
  return (
    <section
      aria-label={t('Mode switch settlement preview')}
      className='min-w-0 space-y-3 rounded-lg border p-3'
    >
      <h3 className='font-medium'>{t('Mode switch settlement preview')}</h3>
      <p className='text-sm'>{direction(preview)}</p>
      <p className='text-muted-foreground text-sm'>
        {t(
          'This switch permanently closes consumption commission eligibility for these top-up lots and schedules settlement using their original rates and delays'
        )}
      </p>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Only verified top-up lots eligible for consumption commission are included — Opening balances, gifts and unverified credits are excluded'
        )}
      </p>
      <CutoverFacts
        facts={[
          [t('Affected inviters'), number(preview.inviter_count)],
          [t('Eligible top-up lots'), number(preview.eligible_lot_count)],
          [t('Estimated settlement quota'), quota(preview.scheduled_quota)],
          [t('Earliest estimated release'), time(preview.first_due_at)],
          [t('Latest estimated release'), time(preview.last_due_at)],
          [
            t('Excluded lots with top-up commission'),
            number(preview.excluded_cashback_count),
          ],
          [
            t('Blocking wallet reservations'),
            number(preview.blocking_hold_count),
          ],
        ]}
      />
      {preview.blocking_hold_count > 0 && (
        <p role='status' className='text-destructive text-sm'>
          {t(
            'Wallet reservations must finish before switching commission mode'
          )}
        </p>
      )}
      <OperationsTable
        data={{ items: preview.items ?? [], total: preview.eligible_lot_count }}
        pending={props.loadingPage}
        error={props.error}
        retry={props.retry}
        page={props.page}
        pageSize={props.pageSize}
        onPageChange={props.onPageChange}
        label={t('Top-up lots to settle')}
        getRowKey={(row) => row.lot_id}
        columns={[
          {
            id: 'lot',
            header: t('Top-up lot ID'),
            cell: (row) => number(row.lot_id),
          },
          {
            id: 'principal',
            header: t('Remaining eligible principal'),
            cell: (row) => quota(row.principal),
          },
          {
            id: 'rate',
            header: t('Frozen commission rate'),
            cell: (row) => `${number(row.percentage)}%`,
          },
          {
            id: 'quota',
            header: t('Estimated commission'),
            cell: (row) => quota(row.quota),
          },
          {
            id: 'delay',
            header: t('Commission settlement delay'),
            cell: (row) => formatPolicyDelay(row.delay_seconds, locale),
          },
          {
            id: 'due',
            header: t('Estimated release'),
            cell: (row) => time(row.due_at),
          },
        ]}
      />
    </section>
  )
}

export function CommissionCutoverProgress(props: {
  status: CommissionCutoverStatus
  refreshing: boolean
  onRefresh?: () => void
}) {
  const { t } = useTranslation()
  const { number, quota, time, direction } = useCutoverFormatting()
  const status = props.status
  const retryCount = status.retry_count ?? 0
  const overdueReasons = {
    account_unavailable: t('Account unavailable'),
    earnings_hold: t('Earnings paused'),
    awaiting_release: t('Awaiting release or retry'),
    retry: t('Awaiting release or retry'),
  }
  return (
    <section
      aria-label={t('Latest mode switch settlement')}
      className='min-w-0 space-y-3 rounded-lg border p-3'
    >
      <div className='flex flex-wrap items-start justify-between gap-2'>
        <h3 className='min-w-0 font-medium [overflow-wrap:anywhere]'>
          {t('Latest mode switch settlement')}
        </h3>
        {props.onRefresh && (
          <Button
            type='button'
            variant='outline'
            size='sm'
            disabled={props.refreshing}
            onClick={props.onRefresh}
            className='h-auto min-h-8 max-w-full whitespace-normal'
          >
            {t('Refresh')}
          </Button>
        )}
      </div>
      <p className='text-sm'>{direction(status)}</p>
      <CutoverFacts
        facts={[
          [t('Effective at'), time(status.effective_at)],
          [t('Scheduled settlement quota'), quota(status.scheduled_quota)],
          [t('Pending settlements'), number(status.pending_count)],
          [t('Pending settlement quota'), quota(status.pending_quota)],
          [t('Next scheduled release'), time(status.next_due_at)],
          [t('Overdue settlements'), number(status.overdue_count)],
        ]}
      />
      {status.overdue_count > 0 && (
        <CutoverFacts
          facts={[
            [
              t('Unavailable earnings accounts'),
              number(status.blocked_account_count),
            ],
            [
              t('Accounts with earnings on hold'),
              number(status.held_account_count),
            ],
            [t('Awaiting release or retry'), number(retryCount)],
          ]}
        />
      )}
      {Boolean(status.overdue_items?.length) && (
        <StaticDataTable
          data={status.overdue_items ?? []}
          getRowKey={(row) => row.lot_id}
          tableProps={{ 'aria-label': t('Overdue settlements') }}
          tableClassName='min-w-[32rem] [&_td]:whitespace-normal [&_th]:whitespace-normal'
          columns={[
            {
              id: 'lot',
              header: t('Top-up lot ID'),
              cell: (row) => number(row.lot_id),
            },
            {
              id: 'due',
              header: t('Scheduled release'),
              cell: (row) => time(row.due_at),
            },
            {
              id: 'quota',
              header: t('Pending settlement quota'),
              cell: (row) => quota(row.quota),
            },
            {
              id: 'reason',
              header: t('Waiting reason'),
              cell: (row) => overdueReasons[row.reason],
            },
          ]}
        />
      )}
    </section>
  )
}
