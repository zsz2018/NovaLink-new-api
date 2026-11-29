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
import type { Table } from '@tanstack/react-table'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTableBulkActions as BulkActionsToolbar } from '@/components/data-table'
import { Button } from '@/components/ui/button'

import { BULK_USER_TITLES } from '../lib/user-bulk'
import type { BulkUserAction, User } from '../types'
import { UserBulkDialog } from './user-bulk-dialog'

interface DataTableBulkActionsProps {
  table: Table<User>
  disabled?: boolean
}

export function DataTableBulkActions(props: DataTableBulkActionsProps) {
  const { t } = useTranslation()
  const [batch, setBatch] = useState<{
    action: BulkUserAction
    users: User[]
  } | null>(null)
  const [open, setOpen] = useState(false)
  const [pending, setPending] = useState(false)

  const start = (action: BulkUserAction) => {
    const users = props.table
      .getFilteredSelectedRowModel()
      .rows.map((row) => ({ ...row.original }))
    if (props.disabled || users.length === 0 || users.length > 100) return
    setBatch({ action, users })
    setOpen(true)
  }

  return (
    <>
      <BulkActionsToolbar table={props.table} entityName={t('Users')}>
        {(['disable', 'enable', 'add_quota'] as const).map((action) => (
          <Button
            key={action}
            size='sm'
            variant={action === 'disable' ? 'destructive' : 'outline'}
            disabled={
              props.disabled ||
              pending ||
              props.table.getFilteredSelectedRowModel().rows.length > 100
            }
            onClick={() => start(action)}
          >
            {t(BULK_USER_TITLES[action])}
          </Button>
        ))}
      </BulkActionsToolbar>
      {pending && !open && (
        <Button variant='outline' onClick={() => setOpen(true)}>
          {t('Retry batch')}
        </Button>
      )}
      {batch && (
        <UserBulkDialog
          key={`${batch.action}:${batch.users.map((user) => user.id).join(',')}`}
          action={batch.action}
          users={batch.users}
          open={open}
          onOpenChange={(nextOpen) => {
            setOpen(nextOpen)
            if (!nextOpen && !pending) setBatch(null)
          }}
          onPendingChange={setPending}
          onComplete={() => props.table.resetRowSelection()}
        />
      )}
    </>
  )
}
