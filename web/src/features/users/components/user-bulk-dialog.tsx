import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { nanoid } from 'nanoid'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { getCurrencyDisplay, getCurrencyLabel } from '@/lib/currency'
import { formatQuota, parseQuotaFromDollars } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'

import { bulkManageUsers } from '../api'
import {
  BULK_USER_TITLES,
  userBulkQuotaSchema,
  type UserBulkQuotaForm,
} from '../lib/user-bulk'
import type {
  BulkUserAction,
  BulkUserPayload,
  BulkUserResult,
  User,
} from '../types'
import { useUsers } from './users-provider'

interface UserBulkDialogProps {
  open: boolean
  action: BulkUserAction
  users: User[]
  onOpenChange: (open: boolean) => void
  onPendingChange: (pending: boolean) => void
  onComplete: () => void
}

export function UserBulkDialog(props: UserBulkDialogProps) {
  const { t } = useTranslation()
  const users = useUsers()
  const [verifying, setVerifying] = useState(false)
  const [pending, setPending] = useState<BulkUserPayload | null>(null)
  const [result, setResult] = useState<BulkUserResult | null>(null)
  const form = useForm<UserBulkQuotaForm>({
    resolver: zodResolver(userBulkQuotaSchema),
    defaultValues: { amount: '' },
  })
  const reportBulkError = (error: unknown) => {
    const safeError = AuthOperationError.from(error)
    const permissionMessage =
      'You do not have permission to perform this action.'
    const response = isAxiosError<{ message_key?: string }>(error)
      ? error.response?.data
      : undefined
    const denied =
      safeError.code === 'SECURITY_ACTION_FORBIDDEN' ||
      safeError.message === permissionMessage ||
      response?.message_key === permissionMessage
    handleServerError(
      safeError,
      t('Failed to update user'),
      denied
        ? { title: t('You do not have permission to perform this action') }
        : undefined
    )
  }
  const mutation = useMutation({
    mutationFn: (input: { payload: BulkUserPayload; proof?: string }) =>
      bulkManageUsers(input.payload, input.proof),
    retry: false,
    meta: { errorToast: false },
    onSuccess: (response) => {
      if (!response.data?.completed) return
      setResult(response.data)
      props.onPendingChange(false)
      props.onComplete()
      users.triggerRefresh()
    },
  })
  const busy = verifying || mutation.isPending
  const tokensOnly = getCurrencyDisplay().meta.kind === 'tokens'

  const submit = async () => {
    if (busy) return
    if (result) {
      props.onOpenChange(false)
      return
    }
    let payload = pending
    if (!payload) {
      const userIDs = props.users.map((user) => user.id).sort((a, b) => a - b)
      if (props.action === 'add_quota') {
        if (!(await form.trigger())) return
        payload = {
          batch_key: nanoid(),
          user_ids: userIDs,
          action: 'add_quota',
          quota: parseQuotaFromDollars(Number(form.getValues('amount'))),
        }
      } else {
        payload = {
          batch_key: nanoid(),
          user_ids: userIDs,
          action: props.action,
        }
      }
    }
    // A committed batch can be retrieved without another proof. If it never
    // committed, the server requests fresh verification for the same payload.
    setVerifying(true)
    try {
      if (pending) {
        try {
          await mutation.mutateAsync({ payload })
          return
        } catch (error) {
          if (
            AuthOperationError.from(error).code !== 'SECURITY_PROOF_REQUIRED'
          ) {
            throw error
          }
        }
      }
      const { batch_key: _batchKey, ...context } = payload
      const proof = await users.requestVerification({
        scope: 'admin.user.bulk',
        context,
        title: t(BULK_USER_TITLES[props.action]),
        description: t(
          'Confirm the selected user IDs and operation before continuing'
        ),
      })
      if (!proof) return
      setPending(payload)
      props.onPendingChange(true)
      await mutation.mutateAsync({ payload, proof: proof.proof_token })
    } catch (error) {
      reportBulkError(error)
    } finally {
      setVerifying(false)
    }
  }

  let confirmText = t('Confirm')
  if (pending) confirmText = t('Retry batch')
  if (result) confirmText = t('Close')
  const succeeded = result?.results.filter((item) => item.success).length ?? 0

  return (
    <ConfirmDialog
      open={props.open && !users.verificationActive}
      onOpenChange={(open) => {
        if (!busy) props.onOpenChange(open)
      }}
      title={t(BULK_USER_TITLES[props.action])}
      desc={t('Apply this operation to {{count}} selected users', {
        count: props.users.length,
      })}
      confirmText={confirmText}
      handleConfirm={submit}
      isLoading={busy}
      destructive={props.action === 'disable' && !result}
      className='sm:max-w-xl'
    >
      <div className='space-y-4'>
        {props.action === 'add_quota' && !result && (
          <div className='space-y-2'>
            <Label htmlFor='bulk-quota-amount'>
              {t('Amount')} ({getCurrencyLabel()})
            </Label>
            <Input
              id='bulk-quota-amount'
              type='number'
              min={0}
              step={tokensOnly ? 1 : 0.000001}
              disabled={busy || pending !== null}
              aria-invalid={!!form.formState.errors.amount}
              aria-describedby={
                form.formState.errors.amount
                  ? 'bulk-quota-error'
                  : 'bulk-quota-help'
              }
              {...form.register('amount')}
            />
            <p id='bulk-quota-help' className='text-muted-foreground text-sm'>
              {t('This amount will be added to each selected user')}
            </p>
            {form.formState.errors.amount && (
              <p
                id='bulk-quota-error'
                role='alert'
                className='text-destructive text-sm'
              >
                {t('Enter a positive amount within the wallet limit')}
              </p>
            )}
          </div>
        )}
        {pending?.action === 'add_quota' && !result && (
          <p>
            {t('Amount per user')}: {formatQuota(pending.quota)}
          </p>
        )}
        {pending && !result && (
          <p role='status' className='text-muted-foreground text-sm'>
            {t(
              'Retry this batch to retrieve its result without applying the operation twice'
            )}
          </p>
        )}
        {result && (
          <p role='status'>
            {succeeded} / {result.results.length}
          </p>
        )}
        <ul
          className='max-h-64 space-y-2 overflow-y-auto text-sm'
          aria-label={t('Selected users')}
        >
          {props.users.map((user) => {
            const item = result?.results.find(
              (entry) => entry.user_id === user.id
            )
            return (
              <li
                key={user.id}
                className='space-y-1 rounded-md border p-2 break-words'
              >
                <p>
                  {user.username} (ID: {user.id})
                </p>
                {item && (
                  <p
                    className={
                      item.success
                        ? 'text-muted-foreground'
                        : 'text-destructive'
                    }
                  >
                    {item.success ? t('Succeeded') : t(item.message)}
                  </p>
                )}
                {item?.success &&
                  item.before_quota !== undefined &&
                  item.after_quota !== undefined && (
                    <p>
                      {formatQuota(item.before_quota)} →{' '}
                      {formatQuota(item.after_quota)}
                    </p>
                  )}
              </li>
            )
          })}
        </ul>
      </div>
    </ConfirmDialog>
  )
}
