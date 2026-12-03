import type { ComponentProps } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'

import { ticketStatusLabels } from '../lib/tickets'
import type { TicketStatus } from '../types'

export function TicketStatusBadge(props: { status: TicketStatus }) {
  const { t } = useTranslation()
  return (
    <Badge
      variant={props.status === 'closed' ? 'outline' : 'secondary'}
      className={cn(
        'max-w-full whitespace-normal',
        props.status === 'pending' &&
          'bg-amber-100 text-amber-900 dark:bg-amber-950 dark:text-amber-200',
        props.status === 'in_progress' &&
          'bg-blue-100 text-blue-900 dark:bg-blue-950 dark:text-blue-200',
        props.status === 'completed' &&
          'bg-emerald-100 text-emerald-900 dark:bg-emerald-950 dark:text-emerald-200'
      )}
    >
      {ticketStatusLabels(t)[props.status]}
    </Badge>
  )
}

type TicketSelectProps<Value extends string> = Omit<
  ComponentProps<typeof SelectTrigger>,
  'onChange' | 'value' | 'children'
> & {
  items: readonly { value: Value; label: string }[]
  value: Value
  selectedLabel?: string
  onChange: (value: Value) => void
}

export function TicketSelect<Value extends string>({
  items,
  value,
  selectedLabel,
  onChange,
  disabled,
  ...triggerProps
}: TicketSelectProps<Value>) {
  return (
    <Select
      items={items}
      value={value}
      onValueChange={(next) => {
        if (next !== null) onChange(next)
      }}
      disabled={disabled}
    >
      <SelectTrigger className='w-full min-w-0' {...triggerProps}>
        <SelectValue className='min-w-0 overflow-hidden'>
          {selectedLabel}
        </SelectValue>
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false}>
        <SelectGroup>
          {items.map((item) => (
            <SelectItem
              key={item.value}
              value={item.value}
              className='[&>[data-slot=select-item-text]]:min-w-0 [&>[data-slot=select-item-text]]:[overflow-wrap:anywhere] [&>[data-slot=select-item-text]]:whitespace-normal'
            >
              {item.label}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  )
}
