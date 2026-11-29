import { Plus, X } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

interface AmountOptionsEditorProps {
  amounts: number[]
  onChange: (amounts: number[]) => void
  formatAmount: (amount: number) => string
  parseAmount?: (input: string) => number
  invalidMessage?: string
  limitMessage?: string
  validateAmount?: (amount: number) => string | undefined
  addLabel: string
  maxOptions?: number
  step?: string
  disabled?: boolean
}

export function AmountOptionsEditor(props: AmountOptionsEditorProps) {
  const { t } = useTranslation()
  const id = useId()
  const [input, setInput] = useState('')
  const amounts = [...new Set(props.amounts)].sort((a, b) => a - b)
  const amount = (props.parseAmount ?? Number)(input)
  const atLimit =
    props.maxOptions !== undefined && amounts.length >= props.maxOptions
  const isValid = Number.isFinite(amount) && amount > 0
  const validationError = isValid
    ? props.validateAmount?.(amount)
    : props.invalidMessage
  const error = input ? validationError : undefined
  const message = error ?? (atLimit ? props.limitMessage : undefined)
  const canAdd =
    Boolean(input) &&
    isValid &&
    !error &&
    !props.disabled &&
    (!atLimit || amounts.includes(amount))
  const add = () => {
    if (!canAdd) return
    if (!amounts.includes(amount)) {
      props.onChange([...amounts, amount].sort((a, b) => a - b))
    }
    setInput('')
  }
  return (
    <div className='min-w-0 space-y-3'>
      {amounts.length === 0 ? (
        <p className='text-muted-foreground rounded-lg border border-dashed p-3 text-sm'>
          {t('No amount options configured. Add amounts below to get started.')}
        </p>
      ) : (
        <ul
          className='flex min-w-0 flex-wrap gap-2'
          aria-label={t('Amount options')}
        >
          {amounts.map((value) => {
            const label = props.formatAmount(value)
            return (
              <li key={value} className='max-w-full min-w-0'>
                <StatusBadge
                  variant='neutral'
                  copyable={false}
                  className='h-auto max-w-full whitespace-normal'
                >
                  <span className='min-w-0 font-mono [overflow-wrap:anywhere]'>
                    {label}
                  </span>
                  <Button
                    type='button'
                    variant='ghost'
                    size='icon-sm'
                    disabled={props.disabled}
                    onClick={() =>
                      props.onChange(amounts.filter((item) => item !== value))
                    }
                    className='hover:bg-muted-foreground/20 size-6 shrink-0 p-0.5'
                    aria-label={t('Remove amount {{amount}}', {
                      amount: label,
                    })}
                  >
                    <X aria-hidden='true' className='size-3.5' />
                  </Button>
                </StatusBadge>
              </li>
            )
          })}
        </ul>
      )}
      <div className='flex min-w-0 flex-wrap items-end gap-2'>
        <div className='min-w-0 flex-1 space-y-2'>
          <Label htmlFor={id} className='[overflow-wrap:anywhere]'>
            {props.addLabel}
          </Label>
          <Input
            id={id}
            type='number'
            min='0'
            step={props.step ?? 'any'}
            value={input}
            disabled={props.disabled}
            onChange={(event) => setInput(event.target.value)}
            aria-invalid={Boolean(error)}
            aria-describedby={message ? `${id}-message` : undefined}
            onKeyDown={(event) => {
              if (event.key === 'Enter') {
                event.preventDefault()
                add()
              }
            }}
          />
        </div>
        <Button type='button' onClick={add} disabled={!canAdd}>
          <Plus aria-hidden='true' />
          {t('Add')}
        </Button>
      </div>
      {message && (
        <p
          id={`${id}-message`}
          role='status'
          className='text-destructive text-sm [overflow-wrap:anywhere]'
        >
          {message}
        </p>
      )}
    </div>
  )
}
