/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { PasswordInput } from '@/components/password-input'
import { Button } from '@/components/ui/button'
import { Field, FieldError, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'

import type {
  NotificationProviderDraft,
  NotificationProviderErrors,
} from '../../lib/user-settings'
import type { NativeNotifyType } from '../../types'

interface NotificationProviderFieldsProps {
  provider: NativeNotifyType
  configured: boolean
  replacing: boolean
  draft: NotificationProviderDraft
  errors: NotificationProviderErrors
  disabled: boolean
  onReplaceChange: (replacing: boolean) => void
  onFieldChange: (field: keyof NotificationProviderDraft, value: string) => void
}

export function NotificationProviderFields(
  props: NotificationProviderFieldsProps
) {
  const { t } = useTranslation()
  const id = useId()
  const isNtfy = props.provider === 'ntfy'
  const isTelegram = props.provider === 'telegram'
  const isPushover = props.provider === 'pushover'
  const isSignedWebhook =
    props.provider === 'feishu' || props.provider === 'dingtalk'
  const showFields = !props.configured || props.replacing
  const fields: {
    field: keyof NotificationProviderDraft
    label: string
    optional?: boolean
    masked?: boolean
    placeholder?: string
  }[] = []

  if (isNtfy) {
    fields.push({
      field: 'url',
      label: t('HTTPS Server URL'),
      optional: true,
      placeholder: 'https://ntfy.sh',
    })
    fields.push({ field: 'target', label: t('Topic') })
    fields.push({
      field: 'token',
      label: t('Access Token'),
      optional: true,
      masked: true,
    })
  } else if (isTelegram) {
    fields.push({ field: 'token', label: t('Bot Token'), masked: true })
    fields.push({ field: 'target', label: t('Numeric Chat ID') })
  } else if (isPushover) {
    fields.push({ field: 'token', label: t('Application Token'), masked: true })
    fields.push({
      field: 'target',
      label: t('User or Group Key'),
      masked: true,
    })
  } else {
    fields.push({ field: 'url', label: t('Webhook URL'), masked: true })
    if (isSignedWebhook) {
      fields.push({
        field: 'secret',
        label: t('Webhook Secret'),
        optional: true,
        masked: true,
      })
    }
  }

  return (
    <div className='space-y-3'>
      {props.configured && (
        <div className='flex flex-wrap items-center gap-2'>
          <p className='text-muted-foreground text-sm'>
            {t('Notification channel configured')}
          </p>
          <Button
            type='button'
            variant='outline'
            size='sm'
            disabled={props.disabled}
            aria-expanded={props.replacing}
            aria-controls={id}
            onClick={() => props.onReplaceChange(!props.replacing)}
          >
            {props.replacing
              ? t('Keep saved configuration')
              : t('Replace configuration')}
          </Button>
        </div>
      )}
      <div id={id} hidden={!showFields} className='space-y-3'>
        {props.configured && showFields && (
          <p className='text-muted-foreground text-sm'>
            {t(
              'Saving replaces the entire configuration. Blank optional fields are cleared.'
            )}
          </p>
        )}
        {showFields &&
          fields.map((field) => {
            const fieldId = `${id}-${field.field}`
            const error = props.errors[field.field]
            const Control = field.masked ? PasswordInput : Input
            return (
              <Field key={field.field} data-invalid={error ? true : undefined}>
                <FieldLabel htmlFor={fieldId}>
                  {field.label}
                  {field.optional && ` (${t('Optional')})`}
                </FieldLabel>
                <Control
                  id={fieldId}
                  value={props.draft[field.field]}
                  placeholder={field.placeholder}
                  onChange={(event) =>
                    props.onFieldChange(field.field, event.target.value)
                  }
                  disabled={props.disabled}
                  autoComplete='off'
                  autoCapitalize='none'
                  spellCheck={false}
                  required={!field.optional}
                  aria-invalid={error ? true : undefined}
                  aria-describedby={error ? `${fieldId}-error` : undefined}
                />
                {error && (
                  <FieldError id={`${fieldId}-error`}>{t(error)}</FieldError>
                )}
              </Field>
            )
          })}
      </div>
      {isNtfy && (
        <p className='text-muted-foreground text-sm'>
          {t(
            'Public ntfy topics can be read by anyone who knows the topic name. Use an access-controlled topic for private notifications.'
          )}
        </p>
      )}
    </div>
  )
}
