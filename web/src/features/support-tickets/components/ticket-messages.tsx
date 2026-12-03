import { useLayoutEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import type { StickToBottomContext } from 'use-stick-to-bottom'

import {
  Conversation,
  ConversationContent,
  ConversationScrollButton,
} from '@/components/ai-elements/conversation'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { getUserAvatarFallback, getUserAvatarStyle } from '@/lib/avatar'
import { cn } from '@/lib/utils'

import { ticketDateTime } from '../lib/tickets'
import type { TicketMessage, TicketView } from '../types'

export function TicketMessages(props: {
  view: TicketView
  messages: TicketMessage[]
  hasEarlier: boolean
  loadingEarlier: boolean
  historyError: boolean
  loadEarlier: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const context = useRef<StickToBottomContext>(null)
  const list = useRef<HTMLOListElement>(null)
  const anchor = useRef<{ node: HTMLElement; top: number }>(null)

  useLayoutEffect(() => {
    const scroll = context.current?.scrollRef.current
    if (!scroll) return
    scroll.tabIndex = 0
    const firstMessage = list.current?.firstElementChild
    if (!(firstMessage instanceof HTMLElement)) return

    // Adjust only for a prepend. Appends follow the shared conversation's
    // normal scroll lock, and an in-progress reader keeps their position.
    const previous = anchor.current
    if (
      previous &&
      list.current?.contains(previous.node) &&
      previous.node !== firstMessage
    ) {
      scroll.scrollTop += previous.node.offsetTop - previous.top
    }
    anchor.current = { node: firstMessage, top: firstMessage.offsetTop }
  }, [props.messages])

  return (
    <div className='bg-muted/30 flex min-h-0 flex-1 flex-col overflow-hidden'>
      {props.hasEarlier && (
        <div className='flex flex-col items-center gap-2 border-b p-2'>
          <Button
            variant='outline'
            disabled={props.loadingEarlier}
            onClick={() => {
              context.current?.stopScroll()
              context.current?.scrollRef.current?.focus({ preventScroll: true })
              props.loadEarlier()
            }}
          >
            {props.loadingEarlier
              ? t('Loading...')
              : t('Load earlier messages')}
          </Button>
          {props.historyError && (
            <p role='alert' className='text-destructive text-sm'>
              {t('Could not load earlier messages. Try again.')}
            </p>
          )}
        </div>
      )}
      <Conversation
        aria-label={t('Ticket conversation')}
        aria-relevant='additions'
        contextRef={context}
        initial='instant'
        resize='instant'
      >
        <ConversationContent
          scrollClassName='[overflow-anchor:none] focus-visible:ring-ring focus-visible:ring-2 focus-visible:ring-inset'
          className='pb-12'
        >
          {props.messages.length ? (
            <ol
              ref={list}
              className='space-y-3'
              aria-label={t('Ticket messages')}
            >
              {props.messages.map((message) => {
                const support = message.sender_role === 'support'
                const outgoing = support === (props.view === 'admin')
                const role = support ? t('Support team') : t('Ticket requester')
                const name = message.sender_name?.trim() || role
                return (
                  <li
                    key={message.sequence}
                    className={cn(
                      'flex items-start gap-2',
                      outgoing && 'flex-row-reverse'
                    )}
                  >
                    <Avatar className='mt-0.5 shrink-0' aria-hidden='true'>
                      <AvatarFallback style={getUserAvatarStyle(name)}>
                        {getUserAvatarFallback(name)}
                      </AvatarFallback>
                    </Avatar>
                    <div
                      className={cn(
                        'flex max-w-[85%] min-w-0 flex-col items-start gap-1',
                        outgoing && 'items-end'
                      )}
                    >
                      <header
                        className={cn(
                          'flex max-w-full flex-wrap items-baseline gap-x-2 gap-y-0.5 text-xs',
                          outgoing && 'justify-end'
                        )}
                      >
                        <span
                          className='min-w-0 font-semibold [overflow-wrap:anywhere]'
                          dir='auto'
                        >
                          {name}
                        </span>
                        <time
                          className='text-muted-foreground'
                          dateTime={new Date(
                            message.created_at * 1000
                          ).toISOString()}
                        >
                          {ticketDateTime(message.created_at, locale)}
                        </time>
                      </header>
                      <p
                        className={cn(
                          'w-fit max-w-full rounded-xl px-3 py-2 text-sm [overflow-wrap:anywhere] whitespace-pre-wrap',
                          outgoing
                            ? 'bg-primary text-primary-foreground rounded-se-sm'
                            : 'bg-background rounded-ss-sm border'
                        )}
                        dir='auto'
                      >
                        {message.body}
                      </p>
                    </div>
                  </li>
                )
              })}
            </ol>
          ) : (
            <p className='text-muted-foreground text-center text-sm'>
              {t('No messages yet')}
            </p>
          )}
        </ConversationContent>
        <ConversationScrollButton aria-label={t('Scroll to latest message')} />
      </Conversation>
    </div>
  )
}
