import { useTranslation } from 'react-i18next'

import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

import { ConfigField } from './config-field'
import { ReferralPolicyEditor } from './referral-policy-editor'
import { WithdrawalPolicyEditor } from './withdrawal-policy-editor'

export function CreditRulesEditor(props: {
  disabled: boolean
  historyEnabled: boolean
  consumptionCommissionLocked: boolean
}) {
  const { t } = useTranslation()
  return (
    <div className='flex min-w-0 flex-col gap-4'>
      <Card size='sm' className='min-w-0 gap-2'>
        <CardHeader className='min-w-0 [overflow-wrap:anywhere]'>
          <CardTitle>{t('Level benefits')}</CardTitle>
        </CardHeader>
        <CardContent className='grid min-w-0 grid-cols-[repeat(auto-fit,minmax(min(100%,15rem),1fr))] items-stretch gap-x-4 gap-y-2'>
          <ConfigField
            disabled={props.disabled}
            name='enabled'
            label='Enable level benefits'
            kind='switch'
          />
        </CardContent>
      </Card>
      <div className='@container/reward-rules min-w-0'>
        <div className='grid min-w-0 grid-cols-1 items-start gap-4 @min-[44rem]/reward-rules:grid-cols-2 @min-[80rem]/reward-rules:grid-cols-4'>
          <ReferralPolicyEditor
            historyEnabled={props.historyEnabled}
            disabled={props.disabled}
            consumptionCommissionLocked={props.consumptionCommissionLocked}
          />
          <WithdrawalPolicyEditor disabled={props.disabled} />
          {(['first_purchase', 'subscription'] as const).map((kind) => {
            const title =
              kind === 'first_purchase'
                ? t('First purchase reward')
                : t('Subscription reward')
            return (
              <Card
                key={kind}
                size='sm'
                role='region'
                aria-label={title}
                className='min-w-0 gap-2'
              >
                <CardHeader className='min-w-0 [overflow-wrap:anywhere]'>
                  <CardTitle>{title}</CardTitle>
                  {kind === 'first_purchase' && (
                    <p className='text-muted-foreground text-sm'>
                      {t(
                        'Online wallet purchases and recharge code redemptions share one lifetime first-purchase reward. Gift codes do not qualify.'
                      )}
                    </p>
                  )}
                </CardHeader>
                <CardContent className='grid min-w-0 grid-cols-[repeat(auto-fit,minmax(min(100%,15rem),1fr))] items-stretch gap-x-4 gap-y-2'>
                  <ConfigField
                    disabled={props.disabled}
                    name={`${kind}.enabled`}
                    label={
                      kind === 'first_purchase'
                        ? 'Enable first purchase reward'
                        : 'Enable subscription reward'
                    }
                    kind='switch'
                  />
                  <ConfigField
                    disabled={props.disabled}
                    name={`${kind}.mode`}
                    label='Reward calculation'
                    options={[
                      { value: 'fixed', label: 'Fixed quota' },
                      {
                        value: 'percentage',
                        label: 'Percentage of credited quota',
                      },
                    ]}
                  />
                  <ConfigField
                    disabled={props.disabled}
                    name={`${kind}.fixed_quota`}
                    label='Fixed reward ({{unit}})'
                    kind='currency'
                  />
                  <ConfigField
                    disabled={props.disabled}
                    name={`${kind}.percentage`}
                    label='Reward percentage (0–100)'
                  />
                  <ConfigField
                    disabled={props.disabled}
                    name={`${kind}.max_reward_quota`}
                    label='Reward cap ({{unit}})'
                    kind='currency'
                    description='Zero means no additional cap'
                  />
                  <ConfigField
                    disabled={props.disabled}
                    name={`${kind}.min_purchase_quota`}
                    label='Minimum purchase amount ({{unit}})'
                    kind='currency'
                  />
                  <ConfigField
                    disabled={props.disabled}
                    name={`${kind}.delay_seconds`}
                    label='Payout delay (minutes)'
                    kind='minutes'
                    description='Zero means no extra delay'
                  />
                </CardContent>
              </Card>
            )
          })}
        </div>
      </div>
    </div>
  )
}
