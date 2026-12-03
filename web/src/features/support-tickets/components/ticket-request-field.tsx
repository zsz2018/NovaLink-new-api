import { useId, useState } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'

import type { CreateTicket } from '../lib/tickets'
import type { TicketRequest } from '../types'
import {
  TicketRequestPicker,
  TicketRequestSummary,
} from './ticket-request-picker'

export function TicketRequestField(props: {
  disabled: boolean
  error?: string
  onSelectionChange: () => void
}) {
  const { t } = useTranslation()
  const { control, setFocus } = useFormContext<CreateTicket>()
  const errorId = useId()
  const selectionId = useId()
  const [open, setOpen] = useState(false)
  const [selection, setSelection] = useState<TicketRequest>()

  return (
    <FormField
      control={control}
      name='request_id'
      render={({ field }) => {
        const selected =
          selection?.request_id === field.value ? selection : undefined
        const action = selected ? t('Change request') : t('Select a request')
        const describedBy = props.error
          ? `${selectionId} ${errorId}`
          : selectionId

        return (
          <FormItem className='min-w-0'>
            <FormLabel>{t('Request ID (optional)')}</FormLabel>
            <div id={selectionId}>
              {selected ? (
                <TicketRequestSummary request={selected} />
              ) : (
                <p className='text-muted-foreground text-sm'>
                  {t('No request attached')}
                </p>
              )}
            </div>
            <div className='flex flex-wrap gap-2'>
              <TicketRequestPicker
                open={open}
                onOpenChange={setOpen}
                selectedId={field.value}
                onSelect={(request) => {
                  setSelection(request)
                  field.onChange(request.request_id)
                  props.onSelectionChange()
                  setOpen(false)
                }}
                trigger={
                  <FormControl
                    aria-invalid={Boolean(props.error)}
                    describedBy={describedBy}
                  >
                    <Button
                      ref={field.ref}
                      onBlur={field.onBlur}
                      type='button'
                      variant='outline'
                      size='sm'
                      aria-label={action}
                      disabled={props.disabled}
                    >
                      {action}
                    </Button>
                  </FormControl>
                }
              />
              {selected && (
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  disabled={props.disabled}
                  onClick={() => {
                    setSelection(undefined)
                    field.onChange('')
                    props.onSelectionChange()
                    setFocus('request_id')
                  }}
                >
                  {t('Clear')}
                </Button>
              )}
            </div>
            <FormDescription>
              {t(
                'Choose a request from your usage logs to help support investigate.'
              )}
            </FormDescription>
            <FormMessage id={errorId} role='alert'>
              {props.error}
            </FormMessage>
          </FormItem>
        )
      }}
    />
  )
}
