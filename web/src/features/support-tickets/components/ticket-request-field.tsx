import { useState } from 'react'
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
import { Input } from '@/components/ui/input'

import type { CreateTicket } from '../lib/tickets'
import type { TicketRequest } from '../types'
import {
  TicketRequestPicker,
  TicketRequestSummary,
} from './ticket-request-picker'

export function TicketRequestField(props: { disabled: boolean }) {
  const { t } = useTranslation()
  const { control, clearErrors, setFocus } = useFormContext<CreateTicket>()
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

        return (
          <FormItem className='min-w-0'>
            <FormLabel>{t('Request ID (optional)')}</FormLabel>
            <div className='flex flex-row items-start gap-2'>
              <FormControl>
                <Input
                  {...field}
                  className='min-w-0 flex-1'
                  dir='ltr'
                  autoComplete='off'
                  autoCapitalize='off'
                  spellCheck={false}
                  readOnly={props.disabled}
                  onChange={(event) => {
                    setSelection(undefined)
                    clearErrors('request_id')
                    field.onChange(event)
                  }}
                />
              </FormControl>
              <TicketRequestPicker
                open={open}
                onOpenChange={setOpen}
                selectedId={field.value}
                onSelect={(request) => {
                  setSelection(request)
                  field.onChange(request.request_id)
                  clearErrors('request_id')
                  setOpen(false)
                }}
                trigger={
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    disabled={props.disabled}
                  >
                    {action}
                  </Button>
                }
              />
            </div>
            <div>
              {selected ? (
                <TicketRequestSummary request={selected} />
              ) : (
                !field.value && (
                  <p className='text-muted-foreground text-sm'>
                    {t('No request attached')}
                  </p>
                )
              )}
            </div>
            <div className='flex flex-wrap gap-2'>
              {field.value && (
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  disabled={props.disabled}
                  onClick={() => {
                    setSelection(undefined)
                    field.onChange('')
                    clearErrors('request_id')
                    setFocus('request_id')
                  }}
                >
                  {t('Clear')}
                </Button>
              )}
            </div>
            <FormDescription>
              {t(
                'Paste a request ID or choose a request from your usage logs.'
              )}
            </FormDescription>
            <FormMessage role='alert' />
          </FormItem>
        )
      }}
    />
  )
}
