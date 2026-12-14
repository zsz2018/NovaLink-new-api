import { zodResolver } from '@hookform/resolvers/zod'
import { ChevronDown } from 'lucide-react'
import { useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { StaticDataTable } from '@/components/data-table'
import {
  sideDrawerContentClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Form } from '@/components/ui/form'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from '@/components/ui/sheet'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { repricingSchema } from '../lib/config'
import { formatProfitPercent, formatUpstreamProfitTier } from '../lib/profit'
import { formatMonitorMessage } from '../lib/task-messages'
import type { MonitorConfig, MonitorState, SaveMonitorConfig } from '../types'
import { MonitorField } from './form-fields'

type RepricingDraft = z.infer<typeof repricingSchema>

export function GroupRepricing(props: {
  group: string
  state: MonitorState
  onSave: SaveMonitorConfig
  onSnapshot: (id: string) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [open, setOpen] = useState(false)
  const [formBusy, setFormBusy] = useState(false)
  const repricing = props.state.config.repricing ?? {}
  const threshold = Object.hasOwn(repricing, props.group)
    ? repricing[props.group]
    : undefined
  const title = t('Automatic group repricing')
  const warning = t('Model prices need verification')
  const pricingIssues = new Map<string, { route: string; reason: string }>()
  if (open || threshold !== undefined) {
    for (const row of props.state.profit_rows ?? []) {
      if (row.local_group !== props.group) continue
      const samples = row.tier_samples?.length ? row.tier_samples : [row]
      for (const sample of samples) {
        if (!row.estimated && sample.status === 'ready') continue
        const reason = row.estimated
          ? 'At least one model in this group has no verifiable procurement price'
          : sample.reason || 'A displayed model price tier cannot be verified'
        const tier = [
          sample.local_tier,
          formatUpstreamProfitTier(sample.upstream_tier, t, locale),
        ]
          .filter(Boolean)
          .join(' / ')
        const route = [row.local_model, tier, row.channel_name]
          .filter(Boolean)
          .join(' · ')
        pricingIssues.set(JSON.stringify([row.channel_id, route, reason]), {
          route,
          reason,
        })
      }
    }
  }

  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (next || !formBusy) setOpen(next)
      }}
    >
      <SheetTrigger
        render={
          <Button
            type='button'
            variant='outline'
            size='sm'
            className='ml-auto h-auto min-h-7 max-w-full whitespace-normal'
          />
        }
      >
        {title} ·{' '}
        {threshold === undefined
          ? t('Disabled')
          : formatProfitPercent(threshold, locale)}
        {threshold !== undefined && pricingIssues.size > 0 && (
          <span className='text-destructive'>· {warning}</span>
        )}
      </SheetTrigger>
      <SheetContent className={sideDrawerContentClassName('sm:max-w-4xl')}>
        <SheetHeader
          className={sideDrawerHeaderClassName('shrink-0 pr-12 sm:pr-12')}
        >
          <SheetTitle>{title}</SheetTitle>
          <SheetDescription className='wrap-anywhere'>
            {props.group}
          </SheetDescription>
        </SheetHeader>
        {open && (
          <div className={sideDrawerFormClassName()}>
            <div className='min-w-0 space-y-5'>
              {pricingIssues.size > 0 && (
                <Alert variant='destructive'>
                  <Collapsible defaultOpen>
                    <AlertTitle>
                      <CollapsibleTrigger
                        render={
                          <Button type='button' variant='ghost' size='sm' />
                        }
                        className='group/verification h-auto min-h-7 w-full justify-between gap-2 px-0 text-start whitespace-normal hover:text-current'
                      >
                        {warning}
                        <ChevronDown
                          aria-hidden='true'
                          className='shrink-0 group-aria-expanded/verification:rotate-180'
                        />
                      </CollapsibleTrigger>
                    </AlertTitle>
                    <AlertDescription className='text-destructive/90'>
                      <div>
                        {t(
                          'The group ratio stays unchanged until the required prices can be verified.'
                        )}
                      </div>
                      <CollapsibleContent>
                        <ul className='mt-2 max-h-40 space-y-1 overflow-y-auto overscroll-contain'>
                          {Array.from(pricingIssues, ([key, issue]) => (
                            <li key={key} className='wrap-anywhere'>
                              <strong className='block'>{issue.route}</strong>
                              {formatMonitorMessage(issue.reason, t)}
                            </li>
                          ))}
                        </ul>
                      </CollapsibleContent>
                    </AlertDescription>
                  </Collapsible>
                </Alert>
              )}
              <RepricingForm
                group={props.group}
                config={props.state.config}
                threshold={threshold}
                onBusy={setFormBusy}
                onSave={props.onSave}
                onSaved={() => setOpen(false)}
              />
              <RepricingHistory
                state={props.state}
                group={props.group}
                disabled={formBusy}
                onSnapshot={(id) => {
                  setOpen(false)
                  props.onSnapshot(id)
                }}
              />
            </div>
          </div>
        )}
      </SheetContent>
    </Sheet>
  )
}

function RepricingForm(props: {
  group: string
  config: MonitorConfig
  threshold?: number
  onBusy: (busy: boolean) => void
  onSave: SaveMonitorConfig
  onSaved: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [version] = useState(props.config.version)
  const [confirmedDraft, setConfirmedDraft] = useState<RepricingDraft | null>(
    null
  )
  const [pending, setPending] = useState(false)
  const stale = version !== props.config.version
  const form = useForm<RepricingDraft>({
    resolver: zodResolver(repricingSchema),
    defaultValues: {
      enabled: props.threshold !== undefined,
      threshold: props.threshold ?? '',
    },
  })
  const enabled = useWatch({ control: form.control, name: 'enabled' })

  const save = async (draft: RepricingDraft): Promise<void> => {
    if (pending || stale) return
    const repricing = { ...props.config.repricing }
    let next = repricing
    if (draft.enabled && typeof draft.threshold === 'number') {
      next = { ...repricing, [props.group]: draft.threshold }
    } else {
      delete repricing[props.group]
    }
    setPending(true)
    props.onBusy(true)
    try {
      await props.onSave({ ...props.config, repricing: next })
      props.onSaved()
    } catch (error) {
      handleServerError(error)
    } finally {
      setConfirmedDraft(null)
      setPending(false)
      props.onBusy(false)
    }
  }

  return (
    <Form {...form}>
      <form
        noValidate
        className='space-y-3'
        onSubmit={form.handleSubmit(async (draft) => {
          if (stale) return
          if (draft.enabled) setConfirmedDraft(draft)
          else if (props.threshold !== undefined) await save(draft)
        })}
      >
        {stale && (
          <p role='status' className='text-destructive text-sm'>
            {t(
              'The monitor configuration changed. Reopen this dialog to continue.'
            )}
          </p>
        )}
        <div className='flex flex-wrap items-center gap-x-5 gap-y-3'>
          <MonitorField
            control={form.control}
            name='enabled'
            kind='switch'
            label={t('Automatically adjust this group ratio')}
            disabled={pending || stale}
            className='flex min-h-8 max-w-full min-w-0 flex-wrap content-center items-center [&_[data-slot=form-label]]:wrap-anywhere'
          />
          <MonitorField
            control={form.control}
            name='threshold'
            kind='number'
            min={0}
            label={t('Minimum model margin (use a fraction: 0.08 means 8%)')}
            disabled={pending || stale || !enabled}
            className='max-w-full min-w-0 grid-cols-[minmax(0,auto)_7rem] items-center gap-y-1 [&_[data-slot=form-label]]:wrap-anywhere [&_[data-slot=form-message]]:col-span-full'
          />
          <Button
            type='submit'
            disabled={pending || stale || !form.formState.isDirty}
          >
            {t('Save changes')}
          </Button>
        </div>
      </form>
      <ConfirmDialog
        open={confirmedDraft !== null}
        onOpenChange={(next) => {
          if (!next && !pending) setConfirmedDraft(null)
        }}
        title={t('Save automatic repricing?')}
        desc={t(
          'Verified upstream price changes can raise or lower the selling ratio for this group. Minimum model margin: {{margin}}.',
          {
            margin: formatProfitPercent(
              typeof confirmedDraft?.threshold === 'number'
                ? confirmedDraft.threshold
                : undefined,
              locale
            ),
          }
        )}
        confirmText={t('Save changes')}
        isLoading={pending}
        disabled={stale}
        handleConfirm={() => {
          if (confirmedDraft) void save(confirmedDraft)
        }}
      />
    </Form>
  )
}

function RepricingHistory(props: {
  state: MonitorState
  group: string
  disabled: boolean
  onSnapshot: (id: string) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const events = (props.state.repricing_history ?? [])
    .filter(
      (event) =>
        event.group === props.group &&
        (event.action === 'raised' || event.action === 'lowered') &&
        event.old_ratio !== event.new_ratio
    )
    .sort((left, right) => right.created_at - left.created_at)
  const title = t('Group repricing history')
  const actions = {
    raised: t('Raised'),
    lowered: t('Lowered'),
    unchanged: t('Unchanged'),
    blocked: t('Blocked'),
  }
  const ratio = (value?: number) =>
    value == null
      ? '—'
      : formatNumber(value, locale, { maximumFractionDigits: 6 })
  const percent = (value?: number) => formatProfitPercent(value, locale)

  return (
    <section className='space-y-2' aria-label={title}>
      <h3 className='text-sm font-medium'>{title}</h3>
      <StaticDataTable
        data={events}
        getRowKey={(event, index) =>
          event.id ?? `${event.snapshot_id}:${index}`
        }
        emptyContent={t('No repricing decisions for this group yet.')}
        tableProps={{ 'aria-label': title }}
        columns={[
          {
            id: 'decision',
            header: t('Action'),
            cellClassName: 'min-w-40 align-top whitespace-normal',
            cell: (event) => (
              <div className='space-y-1'>
                <Badge
                  variant={
                    event.action === 'blocked' ? 'destructive' : 'outline'
                  }
                >
                  {actions[event.action]}
                </Badge>
                <p className='text-muted-foreground text-xs'>
                  {formatTimestamp(event.created_at)}
                </p>
                <p className='wrap-anywhere'>
                  {formatMonitorMessage(event.reason, t)}
                </p>
              </div>
            ),
          },
          {
            id: 'before-after',
            header: (
              <>
                {t('Before')} → {t('After')}
              </>
            ),
            cellClassName: 'align-top tabular-nums',
            cell: (event) => (
              <dl className='space-y-1'>
                <div>
                  <dt className='text-muted-foreground text-xs'>
                    {t('Group Ratio')}
                  </dt>
                  <dd>
                    {ratio(event.old_ratio)} → {ratio(event.new_ratio)}
                  </dd>
                </div>
                {(event.old_floor != null || event.new_floor != null) && (
                  <div>
                    <dt className='text-muted-foreground text-xs'>
                      {t('Required group ratio')}
                    </dt>
                    <dd>
                      {ratio(event.old_floor)} → {ratio(event.new_floor)}
                    </dd>
                  </div>
                )}
                <div>
                  <dt className='text-muted-foreground text-xs'>
                    {event.include_operating_costs
                      ? t('Operating margin')
                      : t('Estimated gross margin')}
                  </dt>
                  <dd>
                    {percent(event.before_margin)} →{' '}
                    {percent(event.after_margin)}
                  </dd>
                </div>
                <div>
                  <dt className='text-muted-foreground text-xs'>
                    {t('Minimum model margin')}
                  </dt>
                  <dd>{percent(event.threshold)}</dd>
                </div>
              </dl>
            ),
          },
          {
            id: 'evidence',
            header: t('Evidence'),
            cellClassName: 'min-w-36 align-top whitespace-normal',
            cell: (event) => (
              <div className='space-y-1'>
                <dl>
                  <dt className='text-muted-foreground text-xs'>
                    {t('Limiting route')}
                  </dt>
                  <dd className='wrap-anywhere'>
                    {[
                      event.limiting_model,
                      event.limiting_tier === 'base'
                        ? t('Base tier')
                        : event.limiting_tier,
                      event.limiting_channel_id &&
                        `#${formatNumber(event.limiting_channel_id, locale, { fullPrecision: true })}`,
                    ]
                      .filter(Boolean)
                      .join(' · ') || '—'}
                  </dd>
                </dl>
                {!!event.quote_changes?.length && (
                  <Collapsible>
                    <CollapsibleTrigger
                      render={
                        <Button type='button' variant='outline' size='sm' />
                      }
                    >
                      {t('Model prices')}
                    </CollapsibleTrigger>
                    <CollapsibleContent className='mt-2 space-y-2'>
                      {event.quote_changes.map((change) => {
                        const value = JSON.stringify(
                          { before: change.before, after: change.after },
                          null,
                          2
                        )
                        return (
                          <div
                            key={JSON.stringify([
                              change.model,
                              change.upstream_group,
                              change.snapshot_id,
                              change.previous_snapshot_id,
                            ])}
                          >
                            <div className='flex items-center justify-between gap-2'>
                              <span className='wrap-anywhere'>
                                {change.model} · {change.upstream_group}
                              </span>
                              <CopyButton
                                value={value}
                                aria-label={t('Copy structured data')}
                              />
                            </div>
                            <pre className='max-h-40 overflow-auto rounded border p-2 text-xs'>
                              {value}
                            </pre>
                          </div>
                        )
                      })}
                    </CollapsibleContent>
                  </Collapsible>
                )}
                {[
                  {
                    id: event.previous_snapshot_id,
                    label: t('Previous snapshot'),
                  },
                  { id: event.snapshot_id, label: t('View snapshot') },
                ].map(
                  ({ id, label }) =>
                    id && (
                      <Button
                        key={label}
                        type='button'
                        variant='outline'
                        size='sm'
                        className='block h-auto whitespace-normal'
                        disabled={props.disabled}
                        onClick={() => props.onSnapshot(id)}
                      >
                        {label}
                      </Button>
                    )
                )}
              </div>
            ),
          },
        ]}
      />
    </section>
  )
}
