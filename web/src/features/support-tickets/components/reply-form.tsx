import { zodResolver } from '@hookform/resolvers/zod'
import { ArrowUp02Icon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useMutation } from '@tanstack/react-query'
import { useRef } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import {
  InputGroup,
  InputGroupButton,
  InputGroupTextarea,
} from '@/components/ui/input-group'
import { Spinner } from '@/components/ui/spinner'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorStatus } from '@/lib/server-error-message'

import { replyToTicket } from '../api'
import { ticketReplySchema, type TicketReply } from '../lib/tickets'
import type { TicketStatus, TicketView } from '../types'

export function ReplyForm(props: {
  view: TicketView
  id: number
  status: TicketStatus
  onSent: () => void
}) {
  const { t } = useTranslation()
  const composing = useRef(false)
  const sending = useRef(false)
  const form = useForm<TicketReply>({
    resolver: zodResolver(ticketReplySchema),
    defaultValues: { body: '' },
  })
  const body = useWatch({ control: form.control, name: 'body' })
  const reply = useMutation({
    mutationFn: (values: TicketReply) =>
      replyToTicket(props.view, props.id, values.body),
    onSuccess: () => {
      form.reset()
      props.onSent()
    },
    onError: (error) => {
      const status = getServerErrorStatus(error)
      if (status === 400 || status === 413) {
        form.setError('body', {
          message:
            status === 413
              ? 'Support ticket request is too large'
              : 'Invalid support ticket message',
        })
        return
      }
      if (status === 409) props.onSent()
      handleServerError(error, 'Unable to process the support ticket')
    },
    onSettled: () => {
      sending.current = false
    },
  })

  if (props.status === 'closed' || props.status === 'completed') {
    return (
      <p role='status' className='text-muted-foreground text-sm'>
        {props.status === 'closed'
          ? t('This support ticket is closed')
          : t('This support ticket is completed')}
      </p>
    )
  }

  return (
    <Form {...form}>
      <form
        onSubmit={(event) =>
          form.handleSubmit((values) => {
            if (sending.current) return
            sending.current = true
            reply.mutate(values)
          })(event)
        }
      >
        <FormField
          control={form.control}
          name='body'
          render={({ field }) => (
            <FormItem>
              <FormLabel className='sr-only'>{t('Reply')}</FormLabel>
              <InputGroup>
                <FormControl>
                  <InputGroupTextarea
                    {...field}
                    rows={2}
                    className='max-h-40 pe-12'
                    placeholder={t('Type your reply')}
                    readOnly={reply.isPending}
                    onCompositionStart={() => {
                      composing.current = true
                    }}
                    onCompositionEnd={() => {
                      composing.current = false
                    }}
                    onKeyDown={(event) => {
                      if (
                        event.key !== 'Enter' ||
                        event.shiftKey ||
                        composing.current ||
                        event.nativeEvent.isComposing ||
                        event.nativeEvent.keyCode === 229
                      ) {
                        return
                      }
                      event.preventDefault()
                      if (
                        !event.repeat &&
                        !sending.current &&
                        event.currentTarget.value.trim()
                      ) {
                        event.currentTarget.form?.requestSubmit()
                      }
                    }}
                  />
                </FormControl>
                <InputGroupButton
                  type='submit'
                  variant='default'
                  size='icon-sm'
                  className='absolute end-2 bottom-2 rounded-full'
                  aria-label={
                    reply.isPending ? t('Sending...') : t('Send reply')
                  }
                  disabled={reply.isPending || !body.trim()}
                >
                  {reply.isPending ? (
                    <Spinner aria-hidden='true' />
                  ) : (
                    <HugeiconsIcon icon={ArrowUp02Icon} aria-hidden='true' />
                  )}
                </InputGroupButton>
              </InputGroup>
              <FormDescription className='flex flex-wrap justify-between gap-x-3 gap-y-0.5 text-xs'>
                <span>
                  {t('Do not include API keys, passwords, or other secrets.')}
                </span>
                <span>{t('Enter to send, Shift+Enter for a new line')}</span>
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
      </form>
    </Form>
  )
}
