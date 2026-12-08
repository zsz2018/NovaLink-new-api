import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import type { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Form } from '@/components/ui/form'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import {
  cleanMonitorSyncHistory,
  getMonitorSyncRetention,
  monitorHistoryQueryKey,
  monitorSyncRetentionQueryKey,
  saveMonitorSyncRetention,
} from '../api'
import {
  modelSyncRetentionLimits,
  modelSyncRetentionSchema,
} from '../lib/sync-retention'
import type { MonitorSyncRetention } from '../types'
import { MonitorField } from './form-fields'

export function ModelSyncRetention() {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const query = useQuery({
    queryKey: monitorSyncRetentionQueryKey,
    queryFn: ({ signal }) => getMonitorSyncRetention(signal),
    enabled: open,
    meta: { errorToast: false },
  })
  return (
    <Dialog
      open={open}
      onOpenChange={setOpen}
      trigger={
        <Button variant='outline' size='sm'>
          {t('History cleanup')}
        </Button>
      }
      title={t('Model sync history cleanup')}
      description={t(
        'The latest record for each configured sync policy is always kept.'
      )}
      contentClassName='sm:max-w-lg'
    >
      {open && query.isPending && <LoadingState />}
      {open && query.isError && (
        <ErrorState
          title={t('Failed to load settings')}
          onRetry={() => void query.refetch()}
        />
      )}
      {open && !query.isError && query.data && (
        <RetentionForm initial={query.data} />
      )}
    </Dialog>
  )
}

function RetentionForm(props: { initial: MonitorSyncRetention }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const client = useQueryClient()
  const form = useForm<
    z.input<typeof modelSyncRetentionSchema>,
    unknown,
    MonitorSyncRetention
  >({
    resolver: zodResolver(modelSyncRetentionSchema),
    defaultValues: props.initial,
  })
  const mode = useWatch({ control: form.control, name: 'mode' })
  const limit = modelSyncRetentionLimits[mode]
  const [confirmation, setConfirmation] = useState<{
    action: 'save' | 'cleanup'
    settings: MonitorSyncRetention
  } | null>(null)
  const save = useMutation({
    mutationFn: saveMonitorSyncRetention,
    onSuccess: (settings) => {
      client.setQueryData(monitorSyncRetentionQueryKey, settings)
      form.reset(settings)
      setConfirmation(null)
      toast.success(t('Settings saved successfully'))
    },
  })
  const cleanup = useMutation({
    mutationFn: cleanMonitorSyncHistory,
    onSuccess: ({ deleted }) => {
      setConfirmation(null)
      toast.success(
        t('{{total}} model sync records deleted', {
          total: formatNumber(deleted, locale),
        })
      )
      void client.invalidateQueries({
        queryKey: [...monitorHistoryQueryKey, 'model_sync/history'],
      })
    },
  })
  const busy = save.isPending || cleanup.isPending
  const review = useRef<HTMLButtonElement>(null)
  const submit = form.handleSubmit((settings) => {
    if (settings.automatic) {
      setConfirmation({ action: 'save', settings })
    } else {
      save.mutate(settings)
    }
  })

  let ruleSummary = ''
  if (confirmation) {
    const total = formatNumber(confirmation.settings.value, locale)
    ruleSummary =
      confirmation.settings.mode === 'age'
        ? t('Delete model sync records older than {{total}} days.', {
            total,
          })
        : t('Keep the newest {{total}} model sync records.', {
            total,
          })
  }
  const saving = confirmation?.action === 'save'

  return (
    <>
      <Form {...form}>
        <form className='space-y-4' onSubmit={submit} noValidate>
          <MonitorField
            control={form.control}
            name='automatic'
            kind='switch'
            label={t('Automatic history cleanup')}
            disabled={busy}
          />
          <div className='grid gap-3 sm:grid-cols-2'>
            <MonitorField
              control={form.control}
              name='mode'
              label={t('Retention rule')}
              disabled={busy}
              options={[
                { value: 'age', label: t('By age') },
                { value: 'count', label: t('By record count') },
              ]}
            />
            <MonitorField
              control={form.control}
              name='value'
              label={
                mode === 'age' ? t('Retention days') : t('Records to keep')
              }
              kind='number'
              min={1}
              max={limit}
              step='1'
              disabled={busy}
              description={t('Allowed range: {{min}} to {{max}}', {
                min: formatNumber(1, locale),
                max: formatNumber(limit, locale),
              })}
            />
          </div>
          <div className='flex flex-wrap justify-end gap-2'>
            <Button
              variant='outline'
              type='button'
              ref={review}
              disabled={busy}
              onClick={form.handleSubmit((settings) =>
                setConfirmation({ action: 'cleanup', settings })
              )}
            >
              {t('Clean up now')}
            </Button>
            <Button type='submit' disabled={!form.formState.isDirty || busy}>
              {t('Save')}
            </Button>
          </div>
        </form>
      </Form>
      <ConfirmDialog
        open={confirmation != null}
        onOpenChange={(open) => {
          if (!open && !busy) setConfirmation(null)
        }}
        finalFocus={saving ? undefined : review}
        title={
          saving
            ? t('Save the automatic history cleanup rule?')
            : t('Clean up model sync history?')
        }
        desc={
          <div className='space-y-2'>
            <p>{ruleSummary}</p>
            <p>
              {t(
                'The latest record for each configured sync policy is always kept.'
              )}
            </p>
            <p>{t('This action cannot be undone.')}</p>
          </div>
        }
        destructive
        isLoading={busy}
        confirmText={saving ? t('Save') : t('Delete')}
        handleConfirm={() => {
          if (!confirmation) return
          if (confirmation.action === 'save') {
            save.mutate(confirmation.settings)
          } else {
            const { mode, value } = confirmation.settings
            cleanup.mutate({ mode, value })
          }
        }}
      />
    </>
  )
}
