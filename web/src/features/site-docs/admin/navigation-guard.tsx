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
import { useBlocker } from '@tanstack/react-router'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'

/** The settings guard only offers discard. Editing a document also supports saving before leaving. */
export function useDocumentNavigationGuard(
  dirty: boolean,
  busy: boolean,
  save: () => Promise<boolean>,
  discard: () => void
) {
  const { t } = useTranslation()
  const [next, setNext] = useState<(() => void) | null>(null)
  const blocker = useBlocker({
    shouldBlockFn: () => dirty || busy,
    enableBeforeUnload: dirty || busy,
    withResolver: true,
  })
  const leave = () => {
    if (blocker.status === 'blocked') blocker.proceed()
    else next?.()
    setNext(null)
  }
  const cancel = () => {
    if (blocker.status === 'blocked') blocker.reset()
    setNext(null)
  }
  const request = (action: () => void) => {
    if (busy) return
    if (dirty) setNext(() => action)
    else action()
  }
  const dialog = (
    <ConfirmDialog
      open={Boolean(next) || blocker.status === 'blocked'}
      onOpenChange={(open) => {
        if (!open && !busy) cancel()
      }}
      title={t('Unsaved changes')}
      desc={t('Save your changes before leaving?')}
      confirmText={t('Save and leave')}
      cancelBtnText={t('Continue editing')}
      isLoading={busy}
      handleConfirm={async () => {
        if (await save()) leave()
        else cancel()
      }}
    >
      <Button
        variant='ghost'
        disabled={busy}
        onClick={() => {
          discard()
          leave()
        }}
      >
        {t('Discard changes')}
      </Button>
    </ConfirmDialog>
  )
  return { request, dialog }
}
