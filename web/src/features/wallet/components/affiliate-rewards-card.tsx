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
import { Share2 } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { Trans, useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { InfoTooltip } from '@/components/info-tooltip'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { IconBadge } from '@/components/ui/icon-badge'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { ReferralDetailsDrawer } from '@/features/referrals/components/referral-details-drawer'
import type {
  ReferralMode,
  ReferralDetailsSection,
} from '@/features/referrals/types'
import { getCreditSelf } from '@/features/user-operations/api'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatQuota } from '@/lib/format'

import type { UserWalletData } from '../types'

interface AffiliateRewardsCardProps {
  user: UserWalletData | null
  affiliateLink: string
  onTransfer: () => void
  complianceConfirmed?: boolean
  loading?: boolean
  commissionBasis?: ReferralMode
  referralLoading?: boolean
  referralError?: Error | null
  onRetryReferral?: () => void
  earningsActions?: ReactNode
  earningsSummary?: ReactNode
}

export function AffiliateRewardsCard({
  user,
  affiliateLink,
  onTransfer,
  complianceConfirmed = true,
  loading,
  commissionBasis,
  referralLoading,
  referralError,
  onRetryReferral,
  earningsActions,
  earningsSummary,
}: AffiliateRewardsCardProps) {
  const { t, i18n } = useTranslation()
  const [section, setSection] = useState<ReferralDetailsSection | null>(null)
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const credit = useQuery({
    queryKey: ['user-credit', 'self'],
    queryFn: ({ signal }) => getCreditSelf(signal),
    refetchOnWindowFocus: true,
  })
  const mode = referralLoading || referralError ? undefined : commissionBasis
  const usesConsumption = mode === 'consumption'
  const ruleActive = mode === 'purchase' || usesConsumption
  let benefitDescription: ReactNode = t('Loading...')
  if (credit.isError) {
    benefitDescription = t('Current referral benefits are unavailable')
  } else if (credit.data) {
    const level = credit.data.snapshot.effective_level
    benefitDescription = (
      <Trans
        t={t}
        i18nKey={
          ruleActive
            ? 'Current level: <level>{{level}}</level> · Commission rate: {{percentage}}%'
            : 'Current level: <level>{{level}}</level>'
        }
        values={{
          level: level.name,
          percentage: formatNumber(level.referral_percentage, locale, {
            fullPrecision: true,
          }),
        }}
        components={{
          level: (
            <Button
              variant='link'
              className='inline h-auto rounded-sm p-0 align-baseline text-xs font-semibold [overflow-wrap:anywhere] whitespace-normal underline'
              aria-haspopup='dialog'
              aria-expanded={section === 'benefits'}
              onClick={() => setSection('benefits')}
            />
          ),
        }}
      />
    )
  }
  if (loading) {
    return (
      <Card data-card-hover='false' className='bg-muted/20 py-0'>
        <CardContent className='grid gap-4 p-3 sm:p-4 lg:grid-cols-[minmax(220px,1fr)_minmax(220px,0.72fr)_minmax(320px,1.15fr)] lg:items-center'>
          <div>
            <Skeleton className='h-5 w-32' />
            <Skeleton className='mt-2 h-4 w-48' />
          </div>
          <Skeleton className='h-14 rounded-lg' />
          <Skeleton className='h-10 rounded-lg' />
        </CardContent>
      </Card>
    )
  }

  const hasRewards = (user?.aff_quota ?? 0) > 0

  return (
    <Card
      role='region'
      aria-label={t('Referral Program')}
      data-card-hover='false'
      className='bg-muted/20 py-0'
    >
      <CardContent className='grid min-w-0 gap-4 p-3 sm:p-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.6fr)] lg:items-start'>
        <div className='min-w-0 space-y-3'>
          <div className='flex min-w-0 items-center gap-2.5'>
            <IconBadge tone='chart-3'>
              <Share2 />
            </IconBadge>
            <div className='min-w-0'>
              <h3 className='flex min-w-0 items-center gap-1 text-sm font-semibold'>
                {t('Referral Program')}
                {ruleActive && (
                  <InfoTooltip label={t('Referral Program')}>
                    {usesConsumption ? (
                      <>
                        <p>
                          {t(
                            'Your current rate applies to future eligible top-ups. Only settled usage funded by verified top-ups from direct invitees earns commission, at the rate locked in when the top-up was credited.'
                          )}
                        </p>
                        <p>
                          {t(
                            'Gifts, redeemed quota and transferred quota do not earn commission'
                          )}
                        </p>
                        <p>
                          {t(
                            'Transferred earnings become wallet balance and can no longer be withdrawn'
                          )}
                        </p>
                      </>
                    ) : (
                      <>
                        <p>
                          {t(
                            'Top-up commission is calculated on the amount credited from eligible invitee top-ups'
                          )}
                        </p>
                        <p>
                          {t(
                            'Transferred earnings become wallet balance and can no longer be withdrawn'
                          )}
                        </p>
                      </>
                    )}
                  </InfoTooltip>
                )}
              </h3>
              <p
                className='mt-1 text-xs font-medium [overflow-wrap:anywhere]'
                aria-live='polite'
              >
                {benefitDescription}
              </p>
              {mode === 'off' && (
                <p className='text-muted-foreground mt-1 text-xs'>
                  {t('New referral earnings are currently disabled')}
                </p>
              )}
              {credit.data?.snapshot.earnings_paused && !credit.isError && (
                <p role='status' className='text-muted-foreground mt-1 text-xs'>
                  {t('Earnings paused')}
                </p>
              )}
            </div>
          </div>

          <div
            role='group'
            aria-label={t('Referral Program')}
            className='flex min-w-0 flex-wrap gap-2 [&_button]:h-auto [&_button]:min-h-8 [&_button]:whitespace-normal'
          >
            <Button variant='outline' onClick={() => setSection('commissions')}>
              {t('Commission records')}
            </Button>
            <Button variant='outline' onClick={() => setSection('invitees')}>
              {t('Invited user list')}
            </Button>
            {usesConsumption && (
              <Button
                variant='outline'
                aria-haspopup='dialog'
                aria-expanded={section === 'purchases'}
                onClick={() => setSection('purchases')}
              >
                {t('Invitee top-ups')}
              </Button>
            )}
            <Button variant='outline' onClick={() => setSection('withdrawals')}>
              {t('Withdrawal records')}
            </Button>
            {earningsActions}
          </div>
          {!complianceConfirmed && (
            <p className='text-muted-foreground text-xs'>
              {t(
                'Referral reward transfer is disabled until the administrator confirms compliance terms'
              )}
            </p>
          )}
        </div>
        <div className='min-w-0 space-y-3'>
          <div className='min-w-0 space-y-2'>
            {earningsSummary}
            <div className='flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2'>
              <dl className='text-muted-foreground flex min-w-0 flex-wrap gap-x-4 gap-y-1 text-xs'>
                {[
                  [t('Campaign rewards to transfer'), user?.aff_quota],
                  [t('Lifetime campaign rewards'), user?.aff_history_quota],
                ].map(([label, quota]) => (
                  <div
                    key={label}
                    className='flex min-w-0 flex-wrap items-baseline gap-x-1.5'
                  >
                    <dt>{label}</dt>
                    <dd className='text-foreground font-medium [overflow-wrap:anywhere]'>
                      {quota == null ? '—' : formatQuota(Number(quota))}
                    </dd>
                  </div>
                ))}
              </dl>
              {hasRewards && (
                <Button
                  variant='outline'
                  size='sm'
                  className='h-auto min-h-7 max-w-full whitespace-normal'
                  onClick={onTransfer}
                  disabled={!complianceConfirmed}
                >
                  {t('Transfer campaign rewards')}
                </Button>
              )}
            </div>
          </div>
          <div className='ms-auto flex w-96 max-w-full min-w-0 items-center gap-2'>
            <Input
              aria-label={t('Your Referral Link')}
              value={affiliateLink}
              readOnly
              className='border-muted bg-background/70 h-9 min-w-0 flex-1 font-mono text-xs text-ellipsis'
            />
            <CopyButton
              value={affiliateLink}
              variant='outline'
              className='bg-background size-9 shrink-0'
              iconClassName='size-4'
              tooltip={t('Copy referral link')}
              aria-label={t('Copy referral link')}
            />
          </div>
        </div>
      </CardContent>
      <ReferralDetailsDrawer
        section={section ?? 'commissions'}
        open={section !== null}
        commissionBasis={mode}
        referralLoading={referralLoading}
        referralError={referralError}
        onRetryReferral={onRetryReferral}
        onOpenChange={(open) => {
          if (!open) setSection(null)
        }}
      />
    </Card>
  )
}
