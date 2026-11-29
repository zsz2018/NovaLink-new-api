import { zodResolver } from '@hookform/resolvers/zod'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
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
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { getServerErrorStatus } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { useVerifiedChange } from '../hooks/use-verified-change'
import { adminChangeSchema } from '../lib/config-schema'
import type {
  UserCreditAdminChange,
  UserCreditLevel,
  UserCreditProfile,
} from '../types'

export function ProfileChangeDialog(props: {
  profile: UserCreditProfile
  levels: UserCreditLevel[]
  onClose: () => void
}) {
  const { t } = useTranslation()
  const canWrite = useAuthStore((state) => (state.auth.user?.role ?? 0) >= 100)
  const form = useForm<UserCreditAdminChange>({
    resolver: zodResolver(adminChangeSchema),
    defaultValues: {
      level_override: props.profile.level_override,
      earnings_paused: props.profile.earnings_paused,
      reason: '',
    },
  })
  const { mutation, verification } = useVerifiedChange(props.onClose)
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open && !mutation.isPending) props.onClose()
        }}
        title={t('Adjust level and earnings')}
        contentClassName='min-w-0'
        titleClassName='pr-6 leading-snug [overflow-wrap:anywhere]'
        descriptionClassName='pr-6 [overflow-wrap:anywhere]'
        bodyClassName='min-w-0 [overflow-wrap:anywhere]'
        footerClassName='flex-wrap [&>button]:h-auto [&>button]:min-h-8 [&>button]:max-w-full [&>button]:py-2 [&>button]:[overflow-wrap:anywhere] [&>button]:whitespace-normal'
        description={t(
          'Manage the level and earnings for {{username}} — Pausing earnings stops reward payouts and spending while preserving invitation relationships — Account access is managed in user management',
          { username: props.profile.username }
        )}
        footer={
          <>
            <Button
              variant='outline'
              disabled={mutation.isPending}
              onClick={props.onClose}
            >
              {t('Cancel')}
            </Button>
            <Button
              form='credit-profile-change'
              type='submit'
              disabled={!canWrite || mutation.isPending}
            >
              {t('Verify and save')}
            </Button>
          </>
        }
      >
        <Form {...form}>
          <form
            id='credit-profile-change'
            onSubmit={form.handleSubmit((change) => {
              if (!canWrite) return
              mutation.mutate({
                kind: 'profile',
                user_id: props.profile.user_id,
                change,
              })
            })}
            className='space-y-4'
          >
            <fieldset
              disabled={!canWrite || mutation.isPending}
              className='grid min-w-0 grid-cols-[repeat(auto-fit,minmax(min(100%,16rem),1fr))] items-start gap-4'
            >
              <FormField
                control={form.control}
                name='level_override'
                render={({ field }) => (
                  <FormItem className='min-w-0'>
                    <FormLabel>{t('Level override')}</FormLabel>
                    <Select
                      disabled={!canWrite || mutation.isPending}
                      value={field.value || 'automatic'}
                      onValueChange={(value) =>
                        field.onChange(value === 'automatic' ? '' : value)
                      }
                      items={[
                        { value: 'automatic', label: t('Automatic level') },
                        ...props.levels.map((level) => ({
                          value: level.id,
                          label: level.name,
                        })),
                      ]}
                    >
                      <FormControl>
                        <SelectTrigger className='w-full'>
                          <SelectValue />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent>
                        <SelectItem value='automatic'>
                          {t('Automatic level')}
                        </SelectItem>
                        {props.levels.map((level) => (
                          <SelectItem key={level.id} value={level.id}>
                            {level.name}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name='earnings_paused'
                render={({ field }) => (
                  <FormItem className='min-w-0'>
                    <FormLabel>{t('Pause earnings')}</FormLabel>
                    <FormControl>
                      <Switch
                        disabled={!canWrite || mutation.isPending}
                        checked={field.value ?? props.profile.earnings_paused}
                        onCheckedChange={field.onChange}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name='reason'
                render={({ field }) => (
                  <FormItem className='col-span-full min-w-0'>
                    <FormLabel>{t('Reason')}</FormLabel>
                    <FormControl>
                      <Input {...field} maxLength={200} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </fieldset>
            {mutation.isError && (
              <p role='alert' className='text-destructive'>
                {getServerErrorStatus(mutation.error) === 403
                  ? t(
                      'Only root administrators can adjust user levels and earnings'
                    )
                  : t(mutation.error.message)}
              </p>
            )}
          </form>
        </Form>
      </Dialog>
      <SecureVerificationDialog {...verification.dialogProps} />
    </>
  )
}
