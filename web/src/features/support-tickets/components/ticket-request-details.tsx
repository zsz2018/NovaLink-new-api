import { ArrowRight02Icon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button, buttonVariants } from '@/components/ui/button'
import { LOG_TYPE_ENUM } from '@/features/usage-logs/constants'
import { USAGE_LOGS_DEFAULT_SECTION } from '@/features/usage-logs/section-registry'
import { toIntlLocale } from '@/i18n/languages'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getTicketRequest, ticketKeys } from '../api'
import { ticketDateTime } from '../lib/tickets'
import type { TicketView } from '../types'

export function TicketRequestDetails(props: {
  view: TicketView
  ticketId: number
  requestId: string
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const [open, setOpen] = useState(false)
  const request = useQuery({
    queryKey: [
      ...ticketKeys(props.view, userId).detail(props.ticketId),
      'request',
    ],
    queryFn: ({ signal }) =>
      getTicketRequest(props.view, props.ticketId, signal),
    enabled: open && userId !== undefined,
    gcTime: 0,
    staleTime: 0,
    meta: { errorToast: false, errorPage: false },
  })
  const details = request.data

  return (
    <div className='flex min-w-0 items-center gap-1'>
      <dt className='shrink-0'>{t('Request ID')}</dt>
      <dd className='flex min-w-0 items-center gap-1'>
        <Dialog
          open={open}
          onOpenChange={setOpen}
          title={t('Request details')}
          contentClassName='sm:max-w-md'
          trigger={
            <Button variant='link' className='h-auto min-w-0 p-0 font-mono'>
              <span className='truncate'>{props.requestId}</span>
            </Button>
          }
        >
          <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm'>
            <dt className='text-muted-foreground self-center'>
              {t('Request ID')}
            </dt>
            <dd className='flex min-w-0 items-center gap-1'>
              <span className='min-w-0 font-mono [overflow-wrap:anywhere]'>
                {props.requestId}
              </span>
              <CopyButton
                value={props.requestId}
                aria-label={t('Copy request ID')}
                className='size-7'
              />
            </dd>
            {details && (
              <>
                <dt className='text-muted-foreground'>{t('Model')}</dt>
                <dd className='[overflow-wrap:anywhere]'>
                  {details.model_name || t('Unknown')}
                </dd>
                <dt className='text-muted-foreground'>{t('Time')}</dt>
                <dd>
                  <time
                    dateTime={new Date(details.created_at * 1000).toISOString()}
                  >
                    {ticketDateTime(details.created_at, locale)}
                  </time>
                </dd>
                <dt className='text-muted-foreground'>{t('Status')}</dt>
                <dd>
                  {details.type === LOG_TYPE_ENUM.ERROR
                    ? t('Error')
                    : t('Success')}
                </dd>
              </>
            )}
          </dl>
          {request.isPending && (
            <LoadingState inline size='sm' className='mt-3' />
          )}
          {request.isError && (
            <ErrorState
              description={getServerErrorMessage(
                request.error,
                'Failed to query logs'
              )}
              onRetry={() => void request.refetch()}
            />
          )}
          {details === null && (
            <p role='status' className='text-muted-foreground mt-3 text-sm'>
              {t('Request details are no longer available')}
            </p>
          )}
        </Dialog>
        {props.view === 'admin' && (
          <>
            <CopyButton
              value={props.requestId}
              aria-label={t('Copy request ID')}
              className='size-7'
            />
            <Link
              to='/usage-logs/$section'
              params={{ section: USAGE_LOGS_DEFAULT_SECTION }}
              search={{ requestId: props.requestId }}
              aria-label={t('Open in Usage Logs')}
              title={t('Open in Usage Logs')}
              className={buttonVariants({ variant: 'ghost', size: 'icon-sm' })}
            >
              <HugeiconsIcon icon={ArrowRight02Icon} aria-hidden='true' />
            </Link>
          </>
        )}
      </dd>
    </div>
  )
}
