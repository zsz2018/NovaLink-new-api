import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Form } from '@/components/ui/form'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import type { ReferralMode } from '@/features/referrals/types'
import { getServerErrorStatus } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getCreditConfig } from '../api'
import { useVerifiedChange } from '../hooks/use-verified-change'
import {
  creditConfigValidator,
  rebaseCreditPolicyDraft,
  usesWeightedContribution,
  withReferralDefaults,
} from '../lib/config-schema'
import type { CommissionCutoverStatus, UserCreditConfig } from '../types'
import { CommissionCutoverProgress } from './commission-cutover'
import { CreditLevelsEditor } from './credit-levels-editor'
import { CreditRulesEditor } from './credit-rules-editor'
import { PolicyPreviewDialog } from './policy-preview-dialog'

export function ConfigPanel() {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: ['user-operations', 'config'],
    queryFn: ({ signal }) => getCreditConfig(signal),
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
  if (query.isPending) return <LoadingState />
  if (!query.data) {
    return (
      <ErrorState
        title={
          getServerErrorStatus(query.error) === 403
            ? t('Access denied')
            : undefined
        }
        description={query.error.message}
        onRetry={() => void query.refetch()}
      />
    )
  }
  const {
    commission_basis,
    annual_levels_enabled,
    contribution_rule_version,
    commission_cutover,
    ...config
  } = query.data
  return (
    <CreditConfigForm
      config={config}
      commissionBasis={commission_basis}
      annualLevelsEnabled={annual_levels_enabled}
      contributionRuleVersion={contribution_rule_version}
      commissionCutover={commission_cutover}
      statusRefreshing={query.isFetching}
      onRefreshStatus={() => void query.refetch()}
    />
  )
}

export function CreditConfigForm(props: {
  config: UserCreditConfig
  commissionBasis?: ReferralMode
  annualLevelsEnabled?: boolean
  contributionRuleVersion?: number
  commissionCutover?: CommissionCutoverStatus
  statusRefreshing?: boolean
  onRefreshStatus?: () => void
}) {
  const { t } = useTranslation()
  const canWrite = useAuthStore((state) => (state.auth.user?.role ?? 0) >= 100)
  const [reviewed, setReviewed] = useState<{
    config: UserCreditConfig
    save: boolean
  } | null>(null)
  const [section, setSection] = useState('levels')
  const client = useQueryClient()
  const baseline = useRef(
    withReferralDefaults(props.config, props.commissionBasis)
  )
  const form = useForm<UserCreditConfig, typeof baseline>({
    context: baseline,
    resolver: (values, context, options) => {
      const saved = context?.current
      const schema = creditConfigValidator(props.annualLevelsEnabled, saved)
      return zodResolver(schema)(values, context, options)
    },
    defaultValues: withReferralDefaults(props.config, props.commissionBasis),
  })
  const [enabled, levelCount] = useWatch({
    control: form.control,
    name: ['enabled', 'levels'],
    exact: true,
    compute: ([enabled, levels]) => [enabled, levels.length] as const,
  })
  const weightedContribution = usesWeightedContribution(
    props.annualLevelsEnabled,
    enabled,
    levelCount
  )
  const publishesWeightedContribution =
    weightedContribution && !props.contributionRuleVersion
  const reviewedUsesWeightedContribution =
    reviewed !== null &&
    usesWeightedContribution(
      props.annualLevelsEnabled,
      reviewed.config.enabled,
      reviewed.config.levels.length
    )
  const {
    reset,
    trigger,
    formState: { isDirty, isSubmitted },
  } = form
  const previousWeightedContribution = useRef(weightedContribution)
  useEffect(() => {
    if (previousWeightedContribution.current === weightedContribution) return
    previousWeightedContribution.current = weightedContribution
    if (isSubmitted) void trigger('levels')
  }, [isSubmitted, trigger, weightedContribution])
  const { mutation, verification } = useVerifiedChange(() => {
    setReviewed(null)
    reset()
  }, false)
  useEffect(() => {
    if (
      reviewed ||
      isDirty ||
      baseline.current.version === props.config.version
    ) {
      return
    }
    baseline.current = withReferralDefaults(props.config, props.commissionBasis)
    reset(baseline.current)
  }, [isDirty, reviewed, props.config, props.commissionBasis, reset])
  const consumptionCommissionLocked =
    (props.commissionCutover?.pending_count ?? 0) > 0
  const invalid = (errors: typeof form.formState.errors) =>
    setSection(errors.levels ? 'levels' : 'rules')
  return (
    <>
      <Form {...form}>
        <form
          noValidate
          onSubmit={form.handleSubmit((config) => {
            if (canWrite) {
              setReviewed({ config: structuredClone(config), save: true })
            }
          }, invalid)}
          className='flex min-w-0 flex-col gap-4'
        >
          <Tabs
            className='min-w-0 gap-4'
            value={section}
            onValueChange={(value) => setSection(String(value))}
          >
            <div className='bg-background border-border/70 sticky top-0 z-10 -mx-4 flex min-w-0 flex-wrap items-center justify-between gap-2 border-b px-4 py-2 sm:-mx-6 sm:px-6'>
              <TabsList
                aria-label={t('Level configuration sections')}
                className='grid w-full min-w-0 grid-cols-2 group-data-horizontal/tabs:h-auto @xl/operations:w-fit'
              >
                <TabsTrigger
                  value='levels'
                  className='h-auto min-h-8 min-w-0 px-3 py-2 [overflow-wrap:anywhere] whitespace-normal'
                >
                  {t('User levels')}
                </TabsTrigger>
                <TabsTrigger
                  value='rules'
                  className='h-auto min-h-8 min-w-0 px-3 py-2 [overflow-wrap:anywhere] whitespace-normal'
                >
                  {t('Reward rules')}
                </TabsTrigger>
              </TabsList>
              <div className='ms-auto flex min-w-0 flex-wrap justify-end gap-2 [&_button]:h-auto [&_button]:min-h-8 [&_button]:max-w-full [&_button]:min-w-0 [&_button]:py-1.5 [&_button]:[overflow-wrap:anywhere] [&_button]:whitespace-normal'>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  disabled={mutation.isPending}
                  onClick={() =>
                    void form.handleSubmit(
                      (config) =>
                        setReviewed({
                          config: structuredClone(config),
                          save: false,
                        }),
                      invalid
                    )()
                  }
                >
                  {t('Preview impact')}
                </Button>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  disabled={
                    !canWrite || mutation.isPending || !form.formState.isDirty
                  }
                  onClick={() => {
                    baseline.current = withReferralDefaults(
                      props.config,
                      props.commissionBasis
                    )
                    form.reset(baseline.current)
                  }}
                >
                  {t('Reset changes')}
                </Button>
                <Button
                  type='submit'
                  size='sm'
                  disabled={
                    !canWrite ||
                    mutation.isPending ||
                    (!form.formState.isDirty && !publishesWeightedContribution)
                  }
                >
                  {t('Review and save policy')}
                </Button>
              </div>
            </div>
            {!canWrite && (
              <p
                role='status'
                className='text-muted-foreground min-w-0 [overflow-wrap:anywhere]'
              >
                {t(
                  'Only root administrators can edit level and reward policies'
                )}
              </p>
            )}
            {publishesWeightedContribution && (
              <p
                role='status'
                className='text-muted-foreground min-w-0 text-sm [overflow-wrap:anywhere]'
              >
                {t(
                  'Preview uses the weighted contribution rule. Saving the policy activates it.'
                )}
              </p>
            )}
            {props.commissionCutover && (
              <CommissionCutoverProgress
                status={props.commissionCutover}
                refreshing={props.statusRefreshing === true}
                onRefresh={props.onRefreshStatus}
              />
            )}
            {Object.keys(form.formState.errors).length > 0 && (
              <p
                role='alert'
                className='text-destructive min-w-0 [overflow-wrap:anywhere]'
              >
                {t(
                  'Review the highlighted fields in both configuration sections'
                )}
              </p>
            )}
            {/* Keep fields mounted so invalid controls remain discoverable after submission. */}
            <TabsContent value='levels' keepMounted className='min-w-0'>
              <fieldset
                disabled={!canWrite || mutation.isPending}
                className='min-w-0 p-1'
              >
                <CreditLevelsEditor
                  disabled={!canWrite || mutation.isPending}
                  weightedContribution={weightedContribution}
                />
              </fieldset>
            </TabsContent>
            <TabsContent value='rules' keepMounted className='min-w-0'>
              <fieldset
                disabled={!canWrite || mutation.isPending}
                className='min-w-0 p-1'
              >
                <CreditRulesEditor
                  historyEnabled={canWrite && section === 'rules'}
                  consumptionCommissionLocked={consumptionCommissionLocked}
                  disabled={!canWrite || mutation.isPending}
                />
              </fieldset>
            </TabsContent>
          </Tabs>
        </form>
      </Form>
      {reviewed && (
        <PolicyPreviewDialog
          key={reviewed.config.version}
          reviewed={reviewed}
          pending={mutation.isPending}
          error={mutation.error}
          canWrite={canWrite}
          weightedContribution={reviewedUsesWeightedContribution}
          publishesWeightedContribution={
            reviewedUsesWeightedContribution && !props.contributionRuleVersion
          }
          onClose={() => {
            mutation.reset()
            setReviewed(null)
          }}
          onRepreview={mutation.reset}
          onRefreshConfig={async () => {
            const {
              commission_basis,
              annual_levels_enabled: _annual,
              contribution_rule_version: _contributionRule,
              commission_cutover: _cutover,
              ...policy
            } = await client.fetchQuery({
              queryKey: ['user-operations', 'config'],
              queryFn: ({ signal }) => getCreditConfig(signal),
              staleTime: 0,
            })
            const latest = withReferralDefaults(policy, commission_basis)
            const merged = rebaseCreditPolicyDraft(
              baseline.current,
              reviewed.config,
              latest
            )
            if (!merged) {
              throw new Error(
                t(
                  'A policy list changed while you were editing it — Review your draft before applying those changes to the latest policy'
                )
              )
            }
            baseline.current = latest
            reset(latest)
            reset(merged, { keepDefaultValues: true })
            mutation.reset()
            await form.handleSubmit(
              (config) =>
                setReviewed({
                  config: structuredClone(config),
                  save: reviewed.save,
                }),
              (errors) => {
                setReviewed(null)
                invalid(errors)
              }
            )()
          }}
          onSave={(cutoverToken) =>
            mutation.mutate({
              kind: 'config',
              config: reviewed.config,
              cutover_preview: cutoverToken,
            })
          }
        />
      )}
      <SecureVerificationDialog {...verification.dialogProps} />
    </>
  )
}
