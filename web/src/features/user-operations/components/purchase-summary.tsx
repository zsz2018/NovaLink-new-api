import { Info } from 'lucide-react'
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { InfoTooltip } from '@/components/info-tooltip'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type {
  OperationsPurchaseSummary,
  OperationsRegistrationCohort,
} from '../types'

export function PurchaseSummary(props: {
  summary: OperationsPurchaseSummary
  purchasingUsers: number
  cohorts: OperationsRegistrationCohort[]
}) {
  const { t, i18n } = useTranslation()
  const repeatDetailsId = useId()
  const conversionDetailsId = useId()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const number = (value: number) => formatNumber(value, locale)
  const percent = (value: number | null) =>
    value === null
      ? t('Unavailable')
      : formatNumber(value / 100, locale, { style: 'percent' })
  const registeredUsers = props.cohorts.reduce(
    (sum, cohort) => sum + cohort.registered_users,
    0
  )
  const purchasingUsers = props.cohorts.reduce(
    (sum, cohort) => sum + cohort.purchasing_users,
    0
  )
  const conversion =
    registeredUsers > 0 ? (purchasingUsers / registeredUsers) * 100 : null
  return (
    <div className='grid min-w-0 gap-4 @min-[72rem]/overview:grid-cols-2'>
      <Card className='@container/purchases min-w-0'>
        <CardHeader>
          <CardTitle className='flex items-center gap-1'>
            {t('First and repeat purchases')}
            <InfoTooltip label={t('First and repeat purchases')}>
              {t(
                'First and repeat purchases use lifetime wallet purchase and recharge code redemption history. Gift codes and subscriptions are excluded. A user can make both a first and repeat purchase during the period.'
              )}
            </InfoTooltip>
          </CardTitle>
        </CardHeader>
        <CardContent className='space-y-4'>
          <dl className='grid min-w-0 grid-cols-1 gap-4 @min-[20rem]/purchases:grid-cols-2 @min-[40rem]/purchases:grid-cols-3'>
            {[
              [
                t('First-purchase users'),
                number(props.summary.first_purchase_users),
              ],
              [
                t('First purchases'),
                number(props.summary.first_purchase_count),
              ],
              [
                t('Repeat-purchase users'),
                number(props.summary.repeat_purchase_users),
              ],
              [
                t('Repeat purchases'),
                number(props.summary.repeat_purchase_count),
              ],
              [
                t('Total wallet purchases'),
                number(props.summary.purchase_count),
              ],
            ].map(([label, value]) => (
              <div key={label} className='min-w-0'>
                <dt className='text-muted-foreground flex min-h-6 items-center text-sm'>
                  {label}
                </dt>
                <dd className='mt-1 text-2xl font-semibold [overflow-wrap:anywhere]'>
                  {value}
                </dd>
              </div>
            ))}
            <div className='min-w-0'>
              <dt className='text-muted-foreground flex min-h-6 items-center gap-1 text-sm'>
                {t('Repeat-purchase rate')}
                <Tooltip>
                  <TooltipTrigger
                    aria-describedby={repeatDetailsId}
                    render={
                      <Button
                        type='button'
                        variant='ghost'
                        size='icon-xs'
                        aria-label={t('Repeat-purchase rate details')}
                      />
                    }
                  >
                    <Info className='size-3.5' aria-hidden='true' />
                  </TooltipTrigger>
                  <TooltipContent
                    id={repeatDetailsId}
                    role='tooltip'
                    className='block space-y-1'
                  >
                    <p>
                      {t(
                        'Repeat-purchase rate: {{repeat}} of {{total}} purchasing users in the selected period',
                        {
                          repeat: number(props.summary.repeat_purchase_users),
                          total: number(props.purchasingUsers),
                        }
                      )}
                    </p>
                    {props.purchasingUsers === 0 && (
                      <p>
                        {t(
                          'No users made a wallet purchase during the selected period, so the repeat-purchase rate cannot be calculated'
                        )}
                      </p>
                    )}
                  </TooltipContent>
                </Tooltip>
              </dt>
              <dd className='mt-1 text-2xl font-semibold [overflow-wrap:anywhere]'>
                {props.purchasingUsers === 0
                  ? t('No purchase data')
                  : percent(props.summary.repeat_purchase_rate)}
              </dd>
            </div>
          </dl>
        </CardContent>
      </Card>
      <Card className='min-w-0'>
        <CardHeader>
          <CardTitle>{t('Registration purchase conversion')}</CardTitle>
        </CardHeader>
        <CardContent className='space-y-4'>
          <dl>
            <dt className='text-muted-foreground flex min-h-6 items-center gap-1 text-sm'>
              {t('Purchase conversion rate')}
              <Tooltip>
                <TooltipTrigger
                  aria-describedby={conversionDetailsId}
                  render={
                    <Button
                      type='button'
                      variant='ghost'
                      size='icon-xs'
                      aria-label={t('Purchase conversion rate details')}
                    />
                  }
                >
                  <Info className='size-3.5' aria-hidden='true' />
                </TooltipTrigger>
                <TooltipContent
                  id={conversionDetailsId}
                  role='tooltip'
                  className='block space-y-1'
                >
                  <p>
                    {t(
                      '{{purchasing}} of {{registered}} users registered during the period purchased wallet credit by the observation cutoff',
                      {
                        purchasing: number(purchasingUsers),
                        registered: number(registeredUsers),
                      }
                    )}
                  </p>
                  {registeredUsers === 0 && (
                    <p>
                      {t(
                        'No users registered during the selected period, so the purchase conversion rate cannot be calculated'
                      )}
                    </p>
                  )}
                </TooltipContent>
              </Tooltip>
            </dt>
            <dd className='mt-1 text-2xl font-semibold [overflow-wrap:anywhere]'>
              {registeredUsers === 0
                ? t('No registrations')
                : percent(conversion)}
            </dd>
          </dl>
          <StaticDataTable
            data={props.cohorts}
            getRowKey={(row) => row.date}
            className='max-w-full min-w-0'
            tableClassName='min-w-[32rem] tabular-nums'
            tableProps={{ 'aria-label': t('Registration purchase conversion') }}
            columns={[
              {
                id: 'date',
                header: t('Registration date'),
                cell: (row) => row.date,
              },
              {
                id: 'registered',
                header: t('Registered users'),
                cell: (row) => number(row.registered_users),
              },
              {
                id: 'purchasing',
                header: t('Purchasing users'),
                cell: (row) => number(row.purchasing_users),
              },
              {
                id: 'conversion',
                header: t('Purchase conversion rate'),
                cell: (row) => percent(row.purchase_conversion_rate),
              },
            ]}
            emptyContent={
              <EmptyState className='min-h-32' title={t('No Data')} />
            }
          />
        </CardContent>
      </Card>
    </div>
  )
}
