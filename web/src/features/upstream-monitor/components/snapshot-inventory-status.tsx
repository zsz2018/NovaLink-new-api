import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Badge } from '@/components/ui/badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { MonitorModelInventory } from '../types'

export function SnapshotInventoryStatus(props: {
  inventory?: MonitorModelInventory
  showGroups?: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  if (!props.inventory) return null
  const labels = {
    verified: t('Verified model directory'),
    source_missing: t('The model directory source was not captured'),
    account_unverified: t(
      'The model directory could not be verified for the current account'
    ),
    pagination_incomplete: t('The model directory pagination is incomplete'),
    invalid_catalogue: t('The model directory data is invalid'),
  }
  return (
    <section className='space-y-2' aria-label={t('Model directory')}>
      <Badge variant='outline' className='h-auto max-w-full whitespace-normal'>
        {labels[props.inventory.status]}
      </Badge>
      {props.showGroups &&
        props.inventory.status === 'verified' &&
        props.inventory.groups && (
          <StaticDataTable
            data={props.inventory.groups}
            getRowKey={(group) => group.group}
            tableProps={{ 'aria-label': t('Model directory') }}
            columns={[
              {
                id: 'group',
                header: t('Upstream group'),
                cell: (group) => group.group,
              },
              {
                id: 'models',
                header: t('Verified model count'),
                cell: (group) => formatNumber(group.models.length, locale),
              },
            ]}
          />
        )}
    </section>
  )
}
