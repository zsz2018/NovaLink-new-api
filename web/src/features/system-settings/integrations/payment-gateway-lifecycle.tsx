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
import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

import { SettingsControlGroup } from '../components/settings-form-layout'
import type {
  Gateway,
  usePaymentGatewayLifecycle,
} from './use-payment-gateway-lifecycle'

export function PaymentGatewayLifecycle(props: {
  gateway: Gateway
  lifecycle: ReturnType<typeof usePaymentGatewayLifecycle>
  isSaving: boolean
  canEnable: boolean
}) {
  const { t } = useTranslation()
  const recoveryTitleId = useId()
  const [confirmClear, setConfirmClear] = useState(false)
  const clearButton = useRef<HTMLButtonElement>(null)
  const { status, change } = props.lifecycle
  const gateway = status.data?.[props.gateway]
  const busy = props.isSaving || change.isPending

  if (status.isError) {
    return (
      <ErrorState
        className='mb-4 min-h-0 py-4'
        title={t('Failed to load payment gateway status')}
        onRetry={() => void status.refetch()}
      />
    )
  }

  if (!gateway) {
    return (
      <SettingsControlGroup className='mb-4' role='status'>
        <LoadingState inline size='sm' message={t('Loading...')} />
      </SettingsControlGroup>
    )
  }

  const credentialUnavailable = gateway.credential_unavailable === true
  // An unreadable draft can coexist with a usable active credential revision.
  const active =
    gateway.enabled &&
    (gateway.configured || credentialUnavailable) &&
    props.canEnable
  let stateLabel = t('Not configured')
  if (active) {
    stateLabel = t('Active')
  } else if (credentialUnavailable) {
    stateLabel = t('Unavailable')
  } else if (gateway.enabled) {
    stateLabel = gateway.configured
      ? t('Payment gateway is unavailable')
      : t('Payment gateway configuration is incomplete')
  } else if (gateway.configured) {
    stateLabel = t('Stopped')
  }

  return (
    <SettingsControlGroup className='mb-4'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <div className='flex flex-wrap items-center gap-2' role='status'>
          <span className='font-medium'>{t('Payment gateway status')}</span>
          <Badge variant={active ? 'default' : 'secondary'}>{stateLabel}</Badge>
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          <Button
            type='button'
            variant='outline'
            size='sm'
            disabled={
              busy ||
              (!gateway.enabled &&
                (credentialUnavailable ||
                  !gateway.configured ||
                  !props.canEnable))
            }
            onClick={() =>
              change.mutate({
                kind: 'set-enabled',
                gateway: props.gateway,
                enabled: !gateway.enabled,
              })
            }
          >
            {gateway.enabled ? t('Stop') : t('Enable')}
          </Button>
          <Button
            ref={clearButton}
            type='button'
            variant='destructive'
            size='sm'
            aria-haspopup='dialog'
            disabled={busy || gateway.enabled}
            onClick={() => setConfirmClear(true)}
          >
            {t('Clear configuration')}
          </Button>
        </div>
      </div>
      {credentialUnavailable && (
        <Alert variant='destructive' aria-labelledby={recoveryTitleId}>
          <AlertTitle id={recoveryTitleId}>
            {t('Payment credentials unavailable')}
          </AlertTitle>
          <AlertDescription>
            {t(
              'Restore the original PAYMENT_CREDENTIAL_KEY if it was changed. If the credentials are still unreadable, stop the gateway if enabled, clear its configuration, and confirm a valid server key is set. Then re-enter the gateway credentials and enable it again.'
            )}
          </AlertDescription>
        </Alert>
      )}
      {active && (
        <p className='text-muted-foreground text-sm'>
          {t(
            'Changing gateway credentials or routing settings stops new payments until you enable the gateway again.'
          )}
        </p>
      )}
      <ConfirmDialog
        open={confirmClear}
        onOpenChange={(open) => {
          if (!change.isPending) setConfirmClear(open)
        }}
        title={t('Clear payment gateway configuration?')}
        desc={
          credentialUnavailable
            ? t(
                'This clears the gateway configuration for future payments and discards unsaved payment settings. Existing order history is retained. Orders that can no longer be verified may require manual reconciliation.'
              )
            : t(
                'This clears the gateway configuration for future payments and discards unsaved payment settings. Credentials needed for existing orders are retained.'
              )
        }
        destructive
        confirmText={t('Clear configuration')}
        finalFocus={clearButton}
        disabled={props.isSaving || gateway.enabled}
        isLoading={change.isPending}
        handleConfirm={() =>
          change.mutate(
            { kind: 'clear', gateway: props.gateway },
            { onSuccess: () => setConfirmClear(false) }
          )
        }
      />
    </SettingsControlGroup>
  )
}
