import { ChevronDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { annualLevelDateFormatter } from '../lib/annual-level'
import type { WeightedContributionProgress } from '../types'

export function WalletContributionProgress(props: {
  progress: WeightedContributionProgress
  currentLevel: string
  formatQuota: (value: number) => string
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const progress = props.progress
  const quota = props.formatQuota
  const contribution = quota(progress.effective_purchase_quota)
  const threshold = progress.levels_enabled ? progress.next_level_quota : null
  const gap = progress.levels_enabled
    ? progress.next_level_remaining_quota
    : null
  const heading = t('Contribution progress')
  const review = annualLevelDateFormatter(locale).format(
    progress.next_review_at * 1000
  )
  let nextLevelProgress
  if (!progress.levels_enabled) {
    nextLevelProgress = (
      <p className='font-medium'>{t('Contribution levels are disabled')}</p>
    )
  } else if (threshold !== null && gap !== null) {
    // Keep at least one display step below 100% while the server reports a gap.
    const ratio =
      gap > 0
        ? Math.min(progress.effective_purchase_quota / threshold, 0.9999)
        : 1
    const percent = formatNumber(ratio, locale, { style: 'percent' })
    nextLevelProgress = (
      <div className='min-w-0 space-y-2'>
        <p className='font-medium [overflow-wrap:anywhere]'>
          {progress.next_level_name
            ? t('Next level: {{level}}', { level: progress.next_level_name })
            : t('Next level')}
        </p>
        <div className='flex min-w-0 flex-wrap items-baseline justify-between gap-x-3 gap-y-1 text-sm tabular-nums'>
          <p className='min-w-0 [overflow-wrap:anywhere]'>
            {contribution} / {quota(threshold)}
          </p>
          <p>{percent}</p>
        </div>
        <Progress
          value={ratio * 100}
          aria-label={heading}
          aria-valuetext={percent}
        />
      </div>
    )
  } else {
    nextLevelProgress = (
      <p className='font-medium'>{t('Highest level reached')}</p>
    )
  }

  return (
    <section
      aria-label={heading}
      className='min-w-0 space-y-3 rounded-lg border p-3'
    >
      <h4 className='text-sm font-medium'>{heading}</h4>
      <div className='flex min-w-0 flex-wrap items-center gap-2 text-sm'>
        {t('Current level')}
        <Badge
          variant='secondary'
          className='h-auto max-w-full justify-start [overflow-wrap:anywhere] whitespace-normal'
        >
          {props.currentLevel}
        </Badge>
      </div>
      {nextLevelProgress}
      <dl className='grid min-w-0 gap-x-4 gap-y-3 text-sm sm:grid-cols-2'>
        {[
          gap === null
            ? [t('Weighted contribution'), contribution]
            : [t('Contribution still needed'), quota(gap)],
          [t('Next annual review'), review],
          [
            t('Direct invitees’ eligible top-ups'),
            quota(progress.direct_invitee_purchase_quota),
          ],
          [
            t('Direct invitee contribution (50%)'),
            quota(progress.direct_invitee_contribution_quota),
          ],
        ].map(([label, value]) => (
          <div key={label} className='min-w-0 [overflow-wrap:anywhere]'>
            <dt className='text-muted-foreground text-xs'>{label}</dt>
            <dd className='mt-1 font-medium tabular-nums'>{value}</dd>
          </div>
        ))}
      </dl>
      <Collapsible className='min-w-0 border-t pt-3'>
        <CollapsibleTrigger
          render={<Button variant='ghost' />}
          className='group h-auto w-full min-w-0 justify-between gap-2 px-0 py-1 text-start whitespace-normal'
        >
          <span className='min-w-0 [overflow-wrap:anywhere]'>
            <span className='text-muted-foreground block text-xs'>
              {t('Own eligible top-ups (100%)')}
            </span>
            <span className='mt-1 block tabular-nums'>
              {quota(progress.own_purchase_quota)}
            </span>
          </span>
          <ChevronDown
            aria-hidden='true'
            className='text-muted-foreground size-4 shrink-0 group-data-[panel-open]:rotate-180'
          />
        </CollapsibleTrigger>
        <CollapsibleContent>
          <dl className='grid min-w-0 gap-x-4 gap-y-3 pt-2 text-sm sm:grid-cols-2'>
            {[
              [
                t('Verified online top-ups'),
                quota(progress.own_online_purchase_quota),
              ],
              [
                t('Recharge code redemptions'),
                quota(progress.own_redemption_purchase_quota),
              ],
            ].map(([label, value]) => (
              <div key={label} className='min-w-0 [overflow-wrap:anywhere]'>
                <dt className='text-muted-foreground text-xs'>{label}</dt>
                <dd className='mt-1 font-medium tabular-nums'>{value}</dd>
              </div>
            ))}
          </dl>
        </CollapsibleContent>
      </Collapsible>
      {progress.retained_until_review && (
        <p className='text-muted-foreground text-sm'>
          {t('Your current level is retained until the next annual review.')}
        </p>
      )}
    </section>
  )
}
