import { useState, type ReactNode } from 'react'
import { useFormContext, type FieldPath } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { useQuotaCurrency } from '@/hooks/use-quota-currency'
import { toIntlLocale } from '@/i18n/languages'
import { cn } from '@/lib/utils'

import { formatPolicyDelay, SECONDS_PER_MINUTE } from '../lib/delay'
import type { UserCreditConfig } from '../types'

export function ConfigField(props: {
  disabled?: boolean
  readOnly?: boolean
  name: FieldPath<UserCreditConfig>
  label: string
  hideLabel?: boolean
  labelAdornment?: ReactNode
  kind?: 'text' | 'number' | 'minutes' | 'currency' | 'switch'
  switchValues?: { on: string; off: string }
  description?: string
  min?: number
  max?: number
  step?: number
  options?: { value: string; label: string }[]
}) {
  const { t, i18n } = useTranslation()
  const form = useFormContext<UserCreditConfig>()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const currency = useQuotaCurrency()
  const currencyKey = props.kind === 'currency' ? currency.key : undefined
  const [inputDraft, setInputDraft] = useState<{
    text: string
    value: number
    currencyKey?: string
  } | null>(null)
  return (
    <FormField
      control={form.control}
      name={props.name}
      render={({ field }) => {
        const legacyDelay =
          props.kind === 'minutes' &&
          typeof field.value === 'number' &&
          Number.isFinite(field.value) &&
          field.value % SECONDS_PER_MINUTE !== 0
            ? field.value
            : undefined
        let control
        if (props.options) {
          control = (
            <Select
              value={String(field.value)}
              disabled={props.disabled || field.disabled}
              onValueChange={field.onChange}
              items={props.options.map((option) => ({
                ...option,
                label: t(option.label),
              }))}
            >
              <FormControl>
                <SelectTrigger
                  className='w-full max-w-full min-w-0 py-1 data-[size=default]:h-8'
                  title={t(
                    props.options.find(
                      (option) => option.value === String(field.value)
                    )?.label ?? ''
                  )}
                >
                  <SelectValue className='min-w-0 truncate' />
                </SelectTrigger>
              </FormControl>
              <SelectContent className='max-w-[calc(100vw-2rem)]'>
                {props.options.map((option) => (
                  <SelectItem
                    key={option.value}
                    value={option.value}
                    className='min-w-0 [&_[data-slot=select-item-text]]:min-w-0 [&_[data-slot=select-item-text]]:shrink [&_[data-slot=select-item-text]]:[overflow-wrap:anywhere] [&_[data-slot=select-item-text]]:whitespace-normal'
                  >
                    {t(option.label)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )
        } else if (props.kind === 'switch') {
          control = (
            <FormControl>
              <Switch
                checked={
                  props.switchValues
                    ? field.value === props.switchValues.on
                    : Boolean(field.value)
                }
                disabled={props.disabled || field.disabled}
                onCheckedChange={(checked) => {
                  if (!props.switchValues) {
                    field.onChange(checked)
                  } else if (checked) {
                    field.onChange(props.switchValues.on)
                  } else if (field.value === props.switchValues.on) {
                    field.onChange(props.switchValues.off)
                  }
                }}
              />
            </FormControl>
          )
        } else {
          const numeric = props.kind !== 'text'
          let displayValue = field.value
          const money = props.kind === 'currency'
          const converted = money || props.kind === 'minutes'
          if (typeof field.value === 'number' && converted) {
            if (
              inputDraft &&
              inputDraft.currencyKey === currencyKey &&
              Object.is(inputDraft.value, field.value)
            ) {
              displayValue = inputDraft.text
            } else if (money) {
              displayValue = currency.toInput(field.value)
            } else {
              displayValue =
                legacyDelay === undefined
                  ? field.value / SECONDS_PER_MINUTE
                  : ''
            }
          }
          const value =
            typeof displayValue === 'number' && Number.isNaN(displayValue)
              ? ''
              : String(displayValue ?? '')
          control = (
            <FormControl>
              <Input
                {...field}
                disabled={props.disabled || field.disabled}
                readOnly={props.readOnly}
                className='w-full max-w-full min-w-0'
                value={value}
                type={numeric ? 'number' : 'text'}
                min={numeric ? (props.min ?? 0) : undefined}
                max={numeric ? props.max : undefined}
                step={
                  props.kind === 'minutes'
                    ? 1
                    : (props.step ?? (numeric ? 'any' : undefined))
                }
                onBlur={() => {
                  if (converted && !Number.isNaN(field.value)) {
                    setInputDraft(null)
                  }
                  field.onBlur()
                }}
                onChange={(event) => {
                  const input = event.target
                  let next: string | number = numeric
                    ? input.valueAsNumber
                    : input.value
                  if (props.kind === 'minutes') {
                    const minutes = input.valueAsNumber
                    next = Number.isInteger(minutes)
                      ? minutes * SECONDS_PER_MINUTE
                      : Number.NaN
                  } else if (money) {
                    next = currency.parse(input.value)
                  }
                  if (converted && typeof next === 'number') {
                    setInputDraft({
                      text: input.value,
                      value: next,
                      currencyKey,
                    })
                  }
                  field.onChange(next)
                }}
              />
            </FormControl>
          )
        }
        const label = (
          <FormLabel
            className={cn(
              'min-w-0 leading-5 [overflow-wrap:anywhere]',
              props.kind !== 'switch' && 'self-end',
              props.hideLabel && 'sr-only'
            )}
          >
            {t(props.label, { unit: currency.unit })}
          </FormLabel>
        )
        return (
          <FormItem
            className={cn(
              'min-w-0 scroll-mt-36 @xl/operations:scroll-mt-20',
              !props.hideLabel && 'row-span-3',
              props.kind === 'switch'
                ? 'self-start grid-cols-[minmax(0,1fr)_auto] items-center gap-y-1 rounded-lg border px-2 py-1.5'
                : 'gap-y-1',
              !props.hideLabel && props.kind !== 'switch' && 'grid-rows-subgrid'
            )}
          >
            {props.labelAdornment ? (
              <div className='flex min-w-0 items-center gap-1'>
                {label}
                {props.labelAdornment}
              </div>
            ) : (
              label
            )}
            {control}
            <div
              className={cn(
                'col-span-full min-w-0 space-y-1',
                props.kind === 'switch' && 'empty:hidden'
              )}
            >
              {(props.description || legacyDelay !== undefined) && (
                <FormDescription className='min-w-0 text-xs leading-4 [overflow-wrap:anywhere]'>
                  {props.description && (
                    <span className='block'>{t(props.description)}</span>
                  )}
                  {legacyDelay !== undefined && (
                    <span className='block'>
                      {t(
                        'Saved delay: {{duration}}. Enter whole minutes to change it.',
                        { duration: formatPolicyDelay(legacyDelay, locale) }
                      )}
                    </span>
                  )}
                </FormDescription>
              )}
              <FormMessage className='min-w-0 text-xs leading-4 [overflow-wrap:anywhere]' />
            </div>
          </FormItem>
        )
      }}
    />
  )
}
