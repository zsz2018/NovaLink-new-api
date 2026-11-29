import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { InfoTooltip } from '@/components/info-tooltip'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

import type { UserCreditConfig } from '../types'
import { ConfigField } from './config-field'
import { ReferralModeHistory } from './referral-mode-history'

function ReferralModeTooltip(props: { label: string; triggerRule: string }) {
  const { t } = useTranslation()
  return (
    <InfoTooltip label={props.label}>
      <ol className='list-decimal space-y-1 ps-4'>
        <li>{props.triggerRule}</li>
        <li>
          {t(
            'The top-up that triggers a level upgrade keeps the pre-upgrade commission rate'
          )}
        </li>
        <li>
          {t(
            'Enable either top-up commission or consumption commission, or turn both off'
          )}
        </li>
      </ol>
    </InfoTooltip>
  )
}

export function ReferralPolicyEditor(props: {
  disabled: boolean
  historyEnabled: boolean
  consumptionCommissionLocked: boolean
  onOpenLevels: () => void
}) {
  const { t } = useTranslation()
  const form = useFormContext<UserCreditConfig>()
  const mode = useWatch({ control: form.control, name: 'referral.mode' })
  const usesConsumption = mode === 'consumption'
  return (
    <Card
      size='sm'
      role='region'
      aria-label={t('Referral earnings policy')}
      className='@container/referral-policy min-w-0 gap-2'
    >
      <CardHeader className='min-w-0 [overflow-wrap:anywhere]'>
        <CardTitle>{t('Referral earnings policy')}</CardTitle>
      </CardHeader>
      <CardContent className='grid min-w-0 grid-cols-1 items-start gap-4 @min-[36rem]/referral-policy:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]'>
        <div className='grid min-w-0 grid-cols-1 gap-2 [&>[data-slot=form-item]]:row-span-1'>
          <ConfigField
            disabled={props.disabled}
            name='referral.mode'
            label='Enable top-up commission'
            labelAdornment={
              <ReferralModeTooltip
                label={t('Top-up commission')}
                triggerRule={t(
                  'Top-up commission is earned when an invitee’s eligible top-up is credited, at the inviter’s commission rate at that time'
                )}
              />
            }
            kind='switch'
            switchValues={{ on: 'purchase', off: 'off' }}
          />
          <ConfigField
            disabled={
              props.disabled ||
              (!usesConsumption && props.consumptionCommissionLocked)
            }
            name='referral.mode'
            label='Enable consumption commission'
            labelAdornment={
              <ReferralModeTooltip
                label={t('Consumption commission')}
                triggerRule={t(
                  'Consumption commission is earned when an invitee spends eligible top-up funds, at the rate locked in by the inviter’s level when the top-up was credited'
                )}
              />
            }
            kind='switch'
            switchValues={{ on: 'consumption', off: 'off' }}
            description={
              props.consumptionCommissionLocked
                ? 'Consumption commission remains locked until mode switch settlements are complete'
                : undefined
            }
          />
          {(mode === 'purchase' || usesConsumption) && (
            <Button
              type='button'
              variant='outline'
              size='sm'
              className='col-span-full h-auto min-h-7 max-w-full justify-self-start [overflow-wrap:anywhere] whitespace-normal'
              onClick={props.onOpenLevels}
            >
              {t('View level rates and settlement delays')}
            </Button>
          )}
        </div>
        {props.historyEnabled && <ReferralModeHistory />}
      </CardContent>
    </Card>
  )
}
