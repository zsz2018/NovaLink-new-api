import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useId, useRef, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorSources } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { createTicket, ticketKeys } from '../api'
import {
  createTicketSchema,
  ticketCategoryOptions,
  type CreateTicket,
} from '../lib/tickets'
import type { Ticket } from '../types'
import { TicketSelect } from './ticket-fields'
import { TicketRequestField } from './ticket-request-field'

const REQUEST_ERROR = 'Select a request from your usage logs'

export function NewTicketDialog(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated: (ticket: Ticket) => void
}) {
  const { t } = useTranslation()
  const formId = useId()
  const isMounted = useRef<HTMLFormElement>(null)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const queryClient = useQueryClient()
  const [requestError, setRequestError] = useState(false)
  const form = useForm<CreateTicket>({
    resolver: zodResolver(createTicketSchema),
    defaultValues: {
      category: 'api_error',
      body: '',
      request_id: '',
    },
  })
  const category = useWatch({ control: form.control, name: 'category' })
  const mutation = useMutation({
    mutationFn: createTicket,
    onError: (error) => {
      if (!isMounted.current) return
      const sources = getServerErrorSources(error)
      const fieldError = sources.some(
        (source) =>
          source.message_key === REQUEST_ERROR ||
          source.message === REQUEST_ERROR
      )
      if (fieldError) {
        form.resetField('request_id')
        setRequestError(true)
        void queryClient.resetQueries({
          queryKey: ticketKeys('personal', userId).requests,
        })
        return
      }
      const message = [
        'Invalid support ticket data',
        'Support ticket request is too large',
        'Invalid support ticket message',
      ].find((key) =>
        sources.some(
          (source) => source.message_key === key || source.message === key
        )
      )
      if (message) {
        form.setError('root.server', { message })
        return
      }
      handleServerError(error, 'Unable to process the support ticket')
    },
  })

  return (
    <Dialog
      open={props.open}
      onOpenChange={(open) => {
        if (!mutation.isPending) props.onOpenChange(open)
      }}
      title={t('New ticket')}
      description={t('Do not include API keys, passwords, or other secrets.')}
      footer={
        <>
          <Button
            variant='outline'
            disabled={mutation.isPending}
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={formId} disabled={mutation.isPending}>
            {mutation.isPending ? t('Sending...') : t('Create ticket')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={formId}
          ref={isMounted}
          className='flex flex-col gap-4'
          onSubmit={form.handleSubmit(async (values) => {
            setRequestError(false)
            try {
              const ticket = await mutation.mutateAsync(values)
              form.reset()
              props.onCreated(ticket)
            } catch {
              // The mutation's onError presents the failure in the dialog.
            }
          })}
        >
          <FormField
            control={form.control}
            name='category'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Category')}</FormLabel>
                <FormControl>
                  <TicketSelect
                    items={ticketCategoryOptions(t)}
                    {...field}
                    onChange={(value) => {
                      if (value !== 'api_error') {
                        form.resetField('request_id')
                        setRequestError(false)
                      }
                      field.onChange(value)
                    }}
                    disabled={mutation.isPending}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='body'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Issue description')}</FormLabel>
                <FormControl>
                  <Textarea {...field} rows={5} readOnly={mutation.isPending} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          {props.open && category === 'api_error' && (
            <TicketRequestField
              disabled={mutation.isPending}
              error={requestError ? t(REQUEST_ERROR) : undefined}
              onSelectionChange={() => setRequestError(false)}
            />
          )}
          {form.formState.errors.root?.server?.message && (
            <p role='alert' className='text-destructive text-sm'>
              {t(form.formState.errors.root.server.message)}
            </p>
          )}
        </form>
      </Form>
    </Dialog>
  )
}
