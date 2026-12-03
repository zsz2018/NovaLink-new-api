import { Cancel01Icon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessage,
  getServerErrorStatus,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { ticketKeys, updateTicketStatus } from './api'
import { ReplyForm } from './components/reply-form'
import { TicketStatusBadge } from './components/ticket-fields'
import { TicketMessages } from './components/ticket-messages'
import { TicketRequestDetails } from './components/ticket-request-details'
import { useTicketConversation } from './hooks/use-ticket-conversation'
import { ticketCategoryOptions } from './lib/tickets'
import type {
  TicketConversation,
  TicketStatusAction,
  TicketView,
} from './types'

type ConfirmedAction = Exclude<TicketStatusAction, 'start'>

export function TicketDetail(props: {
  view: TicketView
  id: number
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const { current, history, queryKey } = useTicketConversation(
    props.view,
    props.id
  )
  const [action, setAction] = useState<ConfirmedAction | null>(null)
  const statusButton = useRef<HTMLButtonElement>(null)

  const syncAfterChange = () => {
    void queryClient.invalidateQueries({ queryKey, exact: true })
    for (const view of ['personal', 'admin'] as const) {
      const keys = ticketKeys(view, userId)
      void queryClient.invalidateQueries({ queryKey: keys.lists })
      void queryClient.invalidateQueries({ queryKey: keys.counts })
      if (view !== props.view) {
        void queryClient.invalidateQueries({
          queryKey: keys.detail(props.id),
          exact: true,
        })
      }
    }
  }
  const statusMutation = useMutation({
    mutationFn: (nextAction: TicketStatusAction) =>
      updateTicketStatus(props.view, props.id, nextAction),
    onSuccess: async (ticket) => {
      await queryClient.cancelQueries({ queryKey, exact: true })
      queryClient.setQueryData<TicketConversation>(
        queryKey,
        (previous) => previous && { ...previous, ticket }
      )
      setAction(null)
      syncAfterChange()
    },
    onError: (error) => {
      if (getServerErrorStatus(error) === 409) {
        setAction(null)
        syncAfterChange()
      }
      handleServerError(error, 'Unable to process the support ticket')
    },
  })

  const messages = useMemo(
    () => [
      ...[...(history.data?.pages ?? [])]
        .reverse()
        .flatMap((page) => page.messages),
      ...(current.data?.messages ?? []),
    ],
    [current.data?.messages, history.data?.pages]
  )
  const ticket = current.data?.ticket
  const terminal = ticket?.status === 'closed' || ticket?.status === 'completed'
  const admin = props.view === 'admin'
  const statusLabels = {
    close: t('Close ticket'),
    complete: t('Complete ticket'),
    reopen: t('Reopen ticket'),
  }
  const statusDescriptions = {
    close: t(
      'Close this ticket? Replies will be disabled until it is reopened.'
    ),
    complete: t(
      'Mark this ticket complete? Replies will be disabled until it is reopened.'
    ),
    reopen: t('Reopen this ticket to continue the conversation.'),
  }

  return (
    <Sheet
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
    >
      <SheetContent
        side='right'
        className={sideDrawerContentClassName('sm:max-w-xl')}
        aria-describedby={undefined}
        showCloseButton={false}
      >
        <SheetClose
          render={
            <Button
              variant='ghost'
              size='icon-sm'
              className='absolute end-3 top-3'
            />
          }
          aria-label={t('Close')}
        >
          <HugeiconsIcon icon={Cancel01Icon} aria-hidden='true' />
        </SheetClose>
        <SheetHeader
          className={sideDrawerHeaderClassName('shrink-0 gap-2 pe-14 sm:pe-14')}
        >
          <SheetTitle
            className='line-clamp-2 text-lg font-semibold [overflow-wrap:anywhere]'
            dir='auto'
          >
            {ticket?.subject || t('Ticket details')}
          </SheetTitle>
          {ticket && (
            <>
              <dl className='text-muted-foreground flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-sm'>
                <div>
                  <dt className='sr-only'>{t('Status')}</dt>
                  <dd>
                    <TicketStatusBadge status={ticket.status} />
                  </dd>
                </div>
                <div>
                  <dt className='sr-only'>{t('Category')}</dt>
                  <dd>
                    {
                      ticketCategoryOptions(t).find(
                        (option) => option.value === ticket.category
                      )?.label
                    }
                  </dd>
                </div>
                {admin && (
                  <div className='flex gap-1'>
                    <dt>{t('User ID')}</dt>
                    <dd>{formatNumber(ticket.user_id, locale)}</dd>
                  </div>
                )}
                {ticket.request_id && (
                  <TicketRequestDetails
                    view={props.view}
                    ticketId={props.id}
                    requestId={ticket.request_id}
                  />
                )}
              </dl>
              <div className='flex flex-wrap gap-2'>
                {admin && ticket.status === 'pending' && (
                  <Button
                    size='sm'
                    disabled={statusMutation.isPending}
                    onClick={() => statusMutation.mutate('start')}
                  >
                    {t('Start processing')}
                  </Button>
                )}
                {admin && !terminal && (
                  <Button
                    size='sm'
                    variant='outline'
                    disabled={statusMutation.isPending}
                    onClick={(event) => {
                      statusButton.current = event.currentTarget
                      setAction('complete')
                    }}
                  >
                    {statusLabels.complete}
                  </Button>
                )}
                <Button
                  size='sm'
                  variant='outline'
                  disabled={statusMutation.isPending}
                  onClick={(event) => {
                    statusButton.current = event.currentTarget
                    setAction(terminal ? 'reopen' : 'close')
                  }}
                >
                  {terminal ? statusLabels.reopen : statusLabels.close}
                </Button>
              </div>
            </>
          )}
        </SheetHeader>
        {!ticket && current.isPending && <LoadingState />}
        {!ticket && current.isError && (
          <ErrorState
            description={getServerErrorMessage(
              current.error,
              'Unable to process the support ticket'
            )}
            onRetry={() => void current.refetch()}
          />
        )}
        {ticket && (
          <>
            {current.isRefetchError && (
              <Alert role='status' className='m-3 w-auto shrink-0'>
                <AlertDescription>
                  {t(
                    'Ticket updates are temporarily unavailable. Retrying automatically.'
                  )}
                </AlertDescription>
              </Alert>
            )}
            <TicketMessages
              view={props.view}
              messages={messages}
              hasEarlier={
                history.data
                  ? history.hasNextPage
                  : Boolean(current.data?.has_more)
              }
              loadingEarlier={history.isFetchingNextPage}
              historyError={history.isFetchNextPageError}
              loadEarlier={() =>
                void history.fetchNextPage({ cancelRefetch: false })
              }
            />
            <SheetFooter
              className={sideDrawerFooterClassName(
                'flex shrink-0 flex-col sm:flex-col'
              )}
            >
              <ReplyForm
                view={props.view}
                id={props.id}
                status={ticket.status}
                onSent={syncAfterChange}
              />
            </SheetFooter>
          </>
        )}
        <ConfirmDialog
          open={action !== null}
          onOpenChange={(open) => {
            if (!open && !statusMutation.isPending) setAction(null)
          }}
          title={action && statusLabels[action]}
          desc={action ? statusDescriptions[action] : ''}
          confirmText={action && statusLabels[action]}
          handleConfirm={() => {
            if (action) statusMutation.mutate(action)
          }}
          isLoading={statusMutation.isPending}
          finalFocus={statusButton}
        />
      </SheetContent>
    </Sheet>
  )
}
