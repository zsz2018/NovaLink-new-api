import { Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { InfoTooltip } from '@/components/info-tooltip'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { OperationsUsageRetention } from '../types'

export function UsageRetention(props: { rows: OperationsUsageRetention[] }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const number = (value: number) => formatNumber(value, locale)
  const statuses = {
    available: t('Complete observations'),
    partial: t('Partial observations'),
    unavailable: t('Unavailable'),
    immature: t('Not yet mature'),
  }
  const reasons: Record<string, string> = {
    cohort_not_mature: t(
      'The target day has not ended for any user in this cohort'
    ),
    usage_history_coverage_unknown: t(
      'Reliable usage history is unavailable for the target day'
    ),
    usage_collection_gap: t('Usage history is incomplete for some target days'),
    usage_collection_unavailable: t(
      'Usage history is unavailable for the target day'
    ),
  }
  return (
    <Card className='@container/retention min-w-0'>
      <CardHeader>
        <CardTitle className='flex items-center gap-1'>
          {t('Registration cohort usage retention')}
          <InfoTooltip label={t('Registration cohort usage retention')}>
            {t(
              'Retention means settled paid usage on day 1, 7 or 30 after registration — Only users whose target day has ended and has complete usage history enter the rate'
            )}
          </InfoTooltip>
        </CardTitle>
      </CardHeader>
      <CardContent className='space-y-4'>
        <div className='grid min-w-0 grid-cols-1 gap-4 @min-[48rem]/retention:grid-cols-3'>
          {props.rows.map((row) => (
            <section
              key={row.day}
              className='min-w-0 rounded-lg border p-4'
              aria-label={t('Day {{day}} usage retention', { day: row.day })}
            >
              <h4 className='text-sm font-medium'>
                {t('Day {{day}} usage retention', { day: row.day })}
              </h4>
              <p className='mt-2 text-2xl font-semibold'>
                {row.rate === null
                  ? t('Unavailable')
                  : formatNumber(row.rate / 100, locale, { style: 'percent' })}
              </p>
              <p className='text-muted-foreground mt-2 text-sm'>
                {t(
                  '{{retained}} retained / {{eligible}} users with complete observations',
                  {
                    retained: number(row.retained_users),
                    eligible: number(row.eligible_users),
                  }
                )}
              </p>
              <p className='text-muted-foreground mt-1 text-sm'>
                {t(
                  '{{mature}} mature users; {{unknown}} without complete observations',
                  {
                    mature: number(row.mature_users),
                    unknown: number(row.unknown_users),
                  }
                )}
              </p>
              <p className='mt-3 flex items-start gap-2 text-sm'>
                <Info aria-hidden='true' className='mt-0.5 size-4 shrink-0' />
                <span>{statuses[row.status]}</span>
              </p>
              {row.reason && (
                <p className='text-muted-foreground mt-1 text-sm'>
                  {reasons[row.reason] ??
                    t(
                      'Reliable usage history is unavailable for the target day'
                    )}
                </p>
              )}
            </section>
          ))}
        </div>
        <StaticDataTable
          data={props.rows}
          getRowKey={(row) => row.day}
          className='max-w-full min-w-0'
          tableClassName='min-w-[56rem] tabular-nums'
          tableProps={{ 'aria-label': t('Usage retention denominators') }}
          columns={[
            {
              id: 'day',
              header: t('Retention day'),
              cell: (row) => number(row.day),
            },
            {
              id: 'mature',
              header: t('Mature users'),
              cell: (row) => number(row.mature_users),
            },
            {
              id: 'eligible',
              header: t('Users with complete observations'),
              cell: (row) => number(row.eligible_users),
            },
            {
              id: 'unknown',
              header: t('Users without complete observations'),
              cell: (row) => number(row.unknown_users),
            },
            {
              id: 'retained',
              header: t('Retained users'),
              cell: (row) => number(row.retained_users),
            },
            {
              id: 'rate',
              header: t('Retention rate'),
              cell: (row) =>
                row.rate === null
                  ? t('Unavailable')
                  : formatNumber(row.rate / 100, locale, { style: 'percent' }),
            },
            {
              id: 'status',
              header: t('Observation status'),
              cell: (row) => statuses[row.status],
            },
            {
              id: 'reason',
              header: t('Reason'),
              cell: (row) =>
                row.reason
                  ? (reasons[row.reason] ??
                    t(
                      'Reliable usage history is unavailable for the target day'
                    ))
                  : '—',
            },
          ]}
          emptyContent={
            <EmptyState className='min-h-32' title={t('No Data')} />
          }
        />
      </CardContent>
    </Card>
  )
}
