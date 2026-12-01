import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { OperationsConfigPreview } from '../types'

export function ConfigImpactPreview(props: {
  preview: OperationsConfigPreview
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const number = (value: number) => formatNumber(value, locale)
  return (
    <section
      aria-label={t('Policy impact preview')}
      className='@container/policy-preview flex min-w-0 flex-col gap-4'
    >
      <p className='text-muted-foreground text-sm [overflow-wrap:anywhere]'>
        {t(
          'Estimated from persisted facts as of {{time}} — This preview does not change accounts, release rewards or guarantee final outcomes',
          {
            time: new Intl.DateTimeFormat(locale, {
              dateStyle: 'medium',
              timeStyle: 'short',
            }).format(props.preview.generated_at * 1000),
          }
        )}
      </p>
      <div className='grid min-w-0 grid-cols-1 items-start gap-4 @3xl/policy-preview:grid-cols-2'>
        <StaticDataTable
          className='min-w-0'
          tableClassName='table-fixed'
          data={[
            {
              label: t('Users evaluated'),
              value: props.preview.users_evaluated,
            },
            {
              label: t('User level changes'),
              value: props.preview.level_changes,
            },
            {
              label: t(
                'Users retaining their level until the next annual review'
              ),
              value: props.preview.retained_until_review_users,
            },
            {
              label: t('Commission benefit changes'),
              value: props.preview.referral_benefit_changes,
            },
          ]}
          getRowKey={(row) => row.label}
          tableProps={{ 'aria-label': t('Estimated policy changes') }}
          columns={[
            {
              id: 'label',
              header: t('Metric'),
              className: 'w-2/3 whitespace-normal [overflow-wrap:anywhere]',
              cell: (row) => (
                <span className='block [overflow-wrap:anywhere] whitespace-normal'>
                  {row.label}
                </span>
              ),
            },
            {
              id: 'count',
              header: t('Users'),
              className: 'w-1/3 whitespace-normal [overflow-wrap:anywhere]',
              cell: (row) => (
                <span className='block [overflow-wrap:anywhere] whitespace-normal'>
                  {number(row.value)}
                </span>
              ),
            },
          ]}
        />
        <StaticDataTable
          className='min-w-0'
          tableClassName='table-fixed'
          data={props.preview.levels}
          getRowKey={(row) => row.id}
          tableProps={{ 'aria-label': t('Estimated level distribution') }}
          columns={[
            {
              id: 'name',
              header: t('User level'),
              className: 'w-1/2 whitespace-normal [overflow-wrap:anywhere]',
              cell: (row) => (
                <span className='block [overflow-wrap:anywhere] whitespace-normal'>
                  {row.name}
                </span>
              ),
            },
            {
              id: 'before',
              header: t('Current users'),
              className: 'w-1/4 whitespace-normal [overflow-wrap:anywhere]',
              cell: (row) => (
                <span className='block [overflow-wrap:anywhere] whitespace-normal'>
                  {number(row.before_count)}
                </span>
              ),
            },
            {
              id: 'after',
              header: t('Estimated users'),
              className: 'w-1/4 whitespace-normal [overflow-wrap:anywhere]',
              cell: (row) => (
                <span className='block [overflow-wrap:anywhere] whitespace-normal'>
                  {number(row.after_count)}
                </span>
              ),
            },
          ]}
          emptyContent={t('No Data')}
        />
      </div>
      {[...new Set(props.preview.notes)].map((note) => (
        <p
          key={note}
          className='text-muted-foreground text-sm [overflow-wrap:anywhere]'
        >
          {note ===
          'Preview uses current facts and does not change accounts or pending rewards.'
            ? t(
                'Preview uses current facts and does not change accounts or pending rewards.'
              )
            : note}
        </p>
      ))}
    </section>
  )
}
