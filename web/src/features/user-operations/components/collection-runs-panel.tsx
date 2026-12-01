import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { toIntlLocale } from '@/i18n/languages'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessage,
  translateServerText,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getCollectionRuns } from '../api'
import { useOperationsPagination } from '../hooks/use-operations-pagination'
import { useVerifiedChange } from '../hooks/use-verified-change'
import type { CollectionRun, CollectionRunCloseChange } from '../types'
import { OperationsTable } from './operations-table'

const closeSchema = z.object({
  confirmed_stopped: z.boolean().refine((value) => value, {
    message: 'Confirm that the collection process has stopped',
  }),
  reason: z
    .string()
    .trim()
    .min(1, 'Reason is required')
    .refine((value) => new TextEncoder().encode(value).length <= 200, {
      message: 'Reason must not exceed 200 bytes',
    }),
})

export function CollectionRunsPanel() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const canWrite = useAuthStore((state) => (state.auth.user?.role ?? 0) >= 100)
  const { page, pageSize, setPage } = useOperationsPagination(20)
  const [closing, setClosing] = useState<CollectionRun | null>(null)
  const query = useQuery({
    queryKey: ['user-operations', 'collection-runs', page, pageSize],
    queryFn: ({ signal }) => getCollectionRuns(page, pageSize, signal),
  })
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  const statusLabels = {
    running: t('Running'),
    stale: t('Heartbeat expired'),
    closed: t('Closed'),
  }
  return (
    <div className='min-w-0 space-y-4'>
      <div className='flex min-w-0 flex-col gap-3 @sm/operations:flex-row @sm/operations:flex-wrap @sm/operations:items-start'>
        <p className='text-muted-foreground min-w-0 flex-1 text-sm [overflow-wrap:anywhere]'>
          {t(
            'An expired heartbeat does not prove that a collection process has stopped — Confirm that the process has stopped before closing its record'
          )}
        </p>
        <Button
          className='h-auto min-h-8 w-full max-w-full py-2 [overflow-wrap:anywhere] whitespace-normal @sm/operations:w-auto'
          variant='outline'
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          {t('Refresh')}
        </Button>
      </div>
      <OperationsTable
        data={query.data}
        pending={query.isPending}
        error={query.error}
        retry={() => void query.refetch()}
        page={page}
        pageSize={pageSize}
        onPageChange={setPage}
        label={t('Collection status')}
        tableClassName='min-w-[56rem] [&_td]:align-middle'
        bodyClassName='[&>tr]:h-auto [&_td]:py-1.5'
        getRowKey={(row) => row.id}
        columns={[
          {
            id: 'id',
            header: t('Collection run'),
            cell: (row) => (
              <span className='[overflow-wrap:anywhere] whitespace-normal'>
                {row.id}
              </span>
            ),
          },
          {
            id: 'started',
            header: t('Started at'),
            cell: (row) => date.format(row.started_at * 1000),
          },
          {
            id: 'coverage',
            header: t('Last complete collection'),
            cell: (row) =>
              row.last_coverage_at > 0
                ? date.format(row.last_coverage_at * 1000)
                : t('Unknown'),
          },
          {
            id: 'closed',
            header: t('Closed at'),
            cell: (row) =>
              row.closed_at > 0 ? date.format(row.closed_at * 1000) : '—',
          },
          {
            id: 'status',
            header: t('Status'),
            cell: (row) => (
              <Badge
                className='max-w-full [overflow-wrap:anywhere] whitespace-normal'
                variant={row.status === 'stale' ? 'destructive' : 'outline'}
              >
                {statusLabels[row.status]}
              </Badge>
            ),
          },
          {
            id: 'actions',
            header: t('Actions'),
            cell: (row) =>
              canWrite &&
              row.can_close &&
              row.status === 'stale' &&
              row.closed_at === 0 ? (
                <Button
                  size='sm'
                  className='h-auto min-h-7 max-w-full py-1.5 [overflow-wrap:anywhere] whitespace-normal'
                  variant='outline'
                  onClick={() => setClosing({ ...row })}
                >
                  {t('Close collection run')}
                </Button>
              ) : null,
          },
        ]}
      />
      {closing && canWrite && (
        <CloseCollectionRunDialog
          key={closing.id}
          run={closing}
          onClose={() => setClosing(null)}
        />
      )}
    </div>
  )
}

function CloseCollectionRunDialog(props: {
  run: CollectionRun
  onClose: () => void
}) {
  const { t } = useTranslation()
  const canWrite = useAuthStore((state) => (state.auth.user?.role ?? 0) >= 100)
  const [reviewed, setReviewed] = useState<CollectionRunCloseChange | null>(
    null
  )
  const reviewButton = useRef<HTMLButtonElement>(null)
  const form = useForm<z.infer<typeof closeSchema>>({
    resolver: zodResolver(closeSchema),
    defaultValues: { confirmed_stopped: false, reason: '' },
  })
  const describeError = (error: Error) =>
    translateServerText(t, getServerErrorMessage(error))
  const { mutation, verification } = useVerifiedChange(props.onClose, (error) =>
    handleServerError(error, undefined, { title: describeError(error) })
  )
  const blocked = !canWrite || mutation.isPending || reviewed !== null
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open && !mutation.isPending) props.onClose()
        }}
        showCloseButton={!mutation.isPending}
        title={t('Close collection run')}
        contentClassName='min-w-0'
        titleClassName='pr-6 leading-snug [overflow-wrap:anywhere]'
        descriptionClassName='pr-6 [overflow-wrap:anywhere]'
        bodyClassName='min-w-0 [overflow-wrap:anywhere]'
        footerClassName='flex-wrap [&>button]:h-auto [&>button]:min-h-8 [&>button]:max-w-full [&>button]:py-2 [&>button]:[overflow-wrap:anywhere] [&>button]:whitespace-normal'
        description={t(
          'Closing this record allows new collections to resume normal statistics — Historical collection gaps remain unknown'
        )}
        footer={
          <>
            <Button
              variant='outline'
              disabled={mutation.isPending}
              onClick={props.onClose}
            >
              {t('Cancel')}
            </Button>
            <Button
              ref={reviewButton}
              type='submit'
              form='close-collection-run'
              disabled={blocked}
            >
              {mutation.isPending ? t('Saving...') : t('Review closure')}
            </Button>
          </>
        }
      >
        <p className='mb-4 text-sm [overflow-wrap:anywhere]'>
          {t('Collection run')}: {props.run.id}
        </p>
        <Form {...form}>
          <form
            id='close-collection-run'
            className='space-y-4'
            onSubmit={form.handleSubmit((values) => {
              if (blocked) return
              setReviewed({
                last_coverage_at: props.run.last_coverage_at,
                confirmed_stopped: true,
                reason: values.reason,
              })
            })}
          >
            <FormField
              control={form.control}
              name='confirmed_stopped'
              render={({ field }) => (
                <FormItem>
                  <div className='flex items-start gap-2'>
                    <FormControl>
                      <Checkbox
                        ref={field.ref}
                        name={field.name}
                        checked={field.value}
                        onBlur={field.onBlur}
                        onCheckedChange={field.onChange}
                        disabled={blocked}
                      />
                    </FormControl>
                    <FormLabel className='min-w-0 [overflow-wrap:anywhere]'>
                      {t(
                        'I have confirmed that this collection process has stopped'
                      )}
                    </FormLabel>
                  </div>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='reason'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Reason')}</FormLabel>
                  <FormControl>
                    <Input {...field} disabled={blocked} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            {mutation.isError && (
              <p role='alert' className='text-destructive'>
                {describeError(mutation.error)}
              </p>
            )}
          </form>
        </Form>
      </Dialog>
      <ConfirmDialog
        className='min-w-0 [overflow-wrap:anywhere] [&_[data-slot=alert-dialog-footer]]:flex-wrap [&_[data-slot=alert-dialog-footer]>button]:h-auto [&_[data-slot=alert-dialog-footer]>button]:min-h-8 [&_[data-slot=alert-dialog-footer]>button]:max-w-full [&_[data-slot=alert-dialog-footer]>button]:py-2 [&_[data-slot=alert-dialog-footer]>button]:whitespace-normal'
        open={reviewed !== null}
        onOpenChange={(open) => {
          if (!open) setReviewed(null)
        }}
        title={t('Close this collection run?')}
        desc={
          <div className='space-y-3'>
            <p className='[overflow-wrap:anywhere]'>{props.run.id}</p>
            <p>
              {t(
                'An expired heartbeat does not prove that a collection process has stopped — Confirm that the process has stopped before closing its record'
              )}
            </p>
            <p>
              {t(
                'Closing this record allows new collections to resume normal statistics — Historical collection gaps remain unknown'
              )}
            </p>
            <p className='[overflow-wrap:anywhere]'>{reviewed?.reason}</p>
          </div>
        }
        confirmText={t('Verify and close')}
        destructive
        disabled={!canWrite}
        finalFocus={reviewButton}
        handleConfirm={() => {
          if (!reviewed || !canWrite || mutation.isPending) return
          const change = reviewed
          setReviewed(null)
          mutation.mutate({
            kind: 'collection_run',
            run_id: props.run.id,
            change,
          })
        }}
      />
      <SecureVerificationDialog {...verification.dialogProps} />
    </>
  )
}
