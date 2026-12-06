import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useId, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import {
  ALIPAY_ADMIN_PATH,
  requireAlipayData,
} from '@/features/wallet/alipay-direct-api'
import { formatAlipayAmount } from '@/features/wallet/lib/alipay-direct'
import type { ApiResponse } from '@/features/wallet/types'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import {
  AlipayMerchantDialog,
  MAX_ALIPAY_FEN,
  type Merchant,
  type MerchantInput,
} from './alipay-direct-merchant-dialog'
import { AlipayDirectOrders } from './alipay-direct-orders'

const settingsSchema = z.object({
  enabled: z.boolean(),
  price: z
    .string()
    .trim()
    .regex(/^\d+(?:\.\d{1,8})?$/)
    .refine((price) => Number(price) > 0 && Number(price) <= MAX_ALIPAY_FEN),
  min_topup: z.number().int().min(1).max(MAX_ALIPAY_FEN),
  query_delay_minutes: z.number().int().min(1).max(30),
})
type Gateway = z.infer<typeof settingsSchema>
type Configuration = Gateway & {
  key_configured: boolean
  credential_unavailable?: boolean
  merchants: Merchant[]
}
const settingsKey = ['alipay-direct-admin-settings'] as const

function GatewayForm(props: { config: Configuration }) {
  const { t } = useTranslation()
  const recoveryTitleId = useId()
  const client = useQueryClient()
  const form = useForm<Gateway>({
    resolver: zodResolver(settingsSchema),
    defaultValues: {
      enabled: props.config.enabled,
      price: props.config.price,
      min_topup: props.config.min_topup,
      query_delay_minutes: props.config.query_delay_minutes,
    },
  })
  const { resetField } = form
  useEffect(() => {
    resetField('enabled', { defaultValue: props.config.enabled })
  }, [props.config.enabled, resetField])

  const save = useMutation({
    mutationFn: async (values: Gateway) => {
      const response = await api.put<ApiResponse<Configuration>>(
        ALIPAY_ADMIN_PATH,
        values
      )
      return requireServerSuccess(response.data).data
    },
    onSuccess: async (saved, values) => {
      form.reset({ ...values, enabled: saved?.enabled ?? values.enabled })
      await client.invalidateQueries({ queryKey: settingsKey })
      toast.success(t('Settings saved successfully'))
    },
  })
  return (
    <Form {...form}>
      <form
        data-no-autosubmit='true'
        className='@container/alipay-form min-w-0 space-y-4 rounded-lg border p-4'
        onSubmit={form.handleSubmit((values) => save.mutate(values))}
      >
        {!props.config.key_configured && (
          <Alert>
            <AlertDescription>
              {t(
                'Configure PAYMENT_CREDENTIAL_KEY on the server before enabling Alipay.'
              )}
            </AlertDescription>
          </Alert>
        )}
        {props.config.credential_unavailable && (
          <Alert variant='destructive' aria-labelledby={recoveryTitleId}>
            <AlertTitle id={recoveryTitleId}>
              {t('Payment credentials unavailable')}
            </AlertTitle>
            <AlertDescription>
              {t(
                'Restore the original server key if available. If it is lost, set a new PAYMENT_CREDENTIAL_KEY on the server. If credentials are still unreadable, re-enter both keys for each affected merchant and save. Then reopen each merchant you want to use and enable it. Enable the Alipay gateway if it is still off.'
              )}
            </AlertDescription>
          </Alert>
        )}
        <FormField
          control={form.control}
          name='enabled'
          render={({ field }) => (
            <FormItem>
              <div className='flex items-center justify-between gap-2'>
                <FormLabel>{t('Enable Official Alipay')}</FormLabel>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                    disabled={!props.config.key_configured && !field.value}
                  />
                </FormControl>
              </div>
              <FormMessage />
            </FormItem>
          )}
        />
        <div className='grid grid-cols-1 gap-4 @md/alipay-form:grid-cols-3 @md/alipay-form:gap-y-2'>
          <FormField
            control={form.control}
            name='price'
            render={({ field }) => (
              <FormItem className='min-w-0 @md/alipay-form:row-span-3 @md/alipay-form:grid-rows-subgrid'>
                <FormLabel>{t('Alipay top-up price (CNY / USD)')}</FormLabel>
                <FormControl>
                  <Input {...field} inputMode='decimal' />
                </FormControl>
                <div className='space-y-1'>
                  <FormDescription>
                    {t('CNY per USD of wallet credit')}
                  </FormDescription>
                  <FormMessage />
                </div>
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='min_topup'
            render={({ field }) => (
              <FormItem className='min-w-0 @md/alipay-form:row-span-3 @md/alipay-form:grid-rows-subgrid'>
                <FormLabel>{t('Minimum top-up (USD)')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    value={Number.isNaN(field.value) ? '' : field.value}
                    type='number'
                    min={1}
                    step={1}
                    onChange={(event) =>
                      field.onChange(event.target.valueAsNumber)
                    }
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='query_delay_minutes'
            render={({ field }) => (
              <FormItem className='min-w-0 @md/alipay-form:row-span-3 @md/alipay-form:grid-rows-subgrid'>
                <FormLabel>{t('Automatic query delay (minutes)')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    value={Number.isNaN(field.value) ? '' : field.value}
                    type='number'
                    min={1}
                    max={30}
                    step={1}
                    onChange={(event) =>
                      field.onChange(event.target.valueAsNumber)
                    }
                  />
                </FormControl>
                <div className='space-y-1'>
                  <FormDescription>
                    {t('Queries Alipay if payment is still unconfirmed')}
                  </FormDescription>
                  <FormMessage />
                </div>
              </FormItem>
            )}
          />
        </div>
        <Button
          type='submit'
          disabled={save.isPending || !form.formState.isDirty}
        >
          {t('Save gateway settings')}
        </Button>
      </form>
    </Form>
  )
}

function MerchantOrdersButton(props: {
  expanded: boolean
  onOpen: (trigger: HTMLButtonElement) => void
}) {
  const { t } = useTranslation()
  return (
    <Button
      size='sm'
      variant='secondary'
      className='aria-expanded:ring-ring aria-expanded:ring-2'
      aria-haspopup='dialog'
      aria-expanded={props.expanded}
      aria-controls={props.expanded ? 'alipay-orders' : undefined}
      onClick={(event) => props.onOpen(event.currentTarget)}
    >
      {t('Order list')}
    </Button>
  )
}

export function AlipayDirectSettings() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const client = useQueryClient()
  const [editing, setEditing] = useState<Merchant | null>()
  const [disabling, setDisabling] = useState<Merchant>()
  const [deleting, setDeleting] = useState<Merchant>()
  const [showArchived, setShowArchived] = useState(false)
  const [testMerchant, setTestMerchant] = useState<Merchant>()
  const [ordersMerchantId, setOrdersMerchantId] = useState<number>()
  const ordersTrigger = useRef<HTMLButtonElement>(null)
  const settings = useQuery({
    queryKey: settingsKey,
    queryFn: async () =>
      requireAlipayData(
        (await api.get<ApiResponse<Configuration>>(ALIPAY_ADMIN_PATH)).data
      ),
  })
  const saveMerchant = useMutation({
    mutationFn: async ({
      input,
      merchant,
    }: {
      input: MerchantInput
      merchant?: Merchant | null
    }) => {
      const root = `${ALIPAY_ADMIN_PATH}/merchants`
      const response = merchant
        ? await api.put<ApiResponse>(`${root}/${merchant.id}`, input)
        : await api.post<ApiResponse>(root, input)
      requireServerSuccess(response.data)
    },
    gcTime: 0,
    onSuccess: async () => {
      setEditing(undefined)
      setDisabling(undefined)
      await client.invalidateQueries({ queryKey: settingsKey })
      toast.success(t('Settings saved successfully'))
    },
  })
  const deleteMerchant = useMutation({
    mutationFn: async (merchant: Merchant) => {
      const response = await api.delete<ApiResponse<{ archived: boolean }>>(
        `${ALIPAY_ADMIN_PATH}/merchants/${merchant.id}`
      )
      return requireAlipayData(response.data)
    },
    onSuccess: async (result, merchant) => {
      setOrdersMerchantId((id) => (id === merchant.id ? undefined : id))
      await client.invalidateQueries({ queryKey: settingsKey })
      setDeleting(undefined)
      toast.success(
        result.archived
          ? t('Alipay merchant archived')
          : t('Deleted successfully')
      )
    },
  })
  const restoreMerchant = useMutation({
    mutationFn: async (merchant: Merchant) => {
      const response = await api.post<ApiResponse>(
        `${ALIPAY_ADMIN_PATH}/merchants/${merchant.id}/restore`
      )
      requireServerSuccess(response.data)
    },
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: settingsKey })
      toast.success(t('Alipay merchant restored'))
    },
  })
  if (!settings.data) {
    if (settings.isError) {
      return (
        <div className='space-y-2' role='alert'>
          <p>{t('Failed to load Alipay settings.')}</p>
          <Button onClick={() => void settings.refetch()}>{t('Retry')}</Button>
        </div>
      )
    }
    return <p role='status'>{t('Loading...')}</p>
  }
  function openOrders(merchantId: number, trigger: HTMLButtonElement) {
    ordersTrigger.current = trigger
    setOrdersMerchantId(merchantId)
  }
  const activeMerchants = settings.data.merchants.filter(
    (merchant) => !merchant.archived
  )
  const archivedMerchants = settings.data.merchants.filter(
    (merchant) => merchant.archived
  )
  return (
    <div className='@container/alipay-settings space-y-6'>
      <div className='grid grid-cols-1 items-start gap-6 @3xl/alipay-settings:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]'>
        <div className='min-w-0 space-y-4'>
          <div>
            <h3 className='text-lg font-medium'>{t('Alipay AIpay gateway')}</h3>
            <p className='text-muted-foreground text-sm'>
              {t('Configure Alipay’s AI web application payment product')}
            </p>
          </div>
          <Alert
            role='note'
            className='border-transparent bg-blue-50 p-4 text-blue-900 dark:bg-blue-950 dark:text-blue-100'
          >
            <AlertTitle>{t('AIpay integration')}</AlertTitle>
            <AlertDescription className='text-inherit [&_a]:hover:text-inherit'>
              <ul className='mt-1 list-inside list-disc space-y-1'>
                <li>
                  <a
                    href='https://aipay.alipay.com/open-flow/tech?product=AI_WEB_APP_PAY'
                    target='_blank'
                    rel='noopener noreferrer'
                  >
                    {t('AIpay console')}
                  </a>
                </li>
                <li>
                  <a
                    href='https://aipay.alipay.com/docs/vibe-pay/ai-web-app-payment-qianyi/ai-web-app-payment-integration-guide.html'
                    target='_blank'
                    rel='noopener noreferrer'
                  >
                    {t('AI web payment integration guide')}
                  </a>
                </li>
                <li>
                  {t('Callback notification URL')}{' '}
                  <code className='rounded bg-blue-100 px-1 py-0.5 text-xs break-all dark:bg-blue-900'>
                    {'<ServerAddress>/api/alipay-direct/notify'}
                  </code>
                </li>
              </ul>
            </AlertDescription>
          </Alert>
        </div>
        <GatewayForm config={settings.data} />
      </div>
      <section className='space-y-3' aria-label={t('Alipay merchants')}>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <h3 className='font-semibold'>{t('Alipay merchants')}</h3>
          <div className='flex flex-wrap gap-2'>
            {archivedMerchants.length > 0 && (
              <Button
                variant='outline'
                aria-expanded={showArchived}
                aria-controls={
                  showArchived ? 'alipay-archived-merchants' : undefined
                }
                onClick={() => setShowArchived(!showArchived)}
              >
                {t('Archived Alipay merchants')}
              </Button>
            )}
            <Button
              className='bg-blue-700 text-white hover:bg-blue-800 dark:bg-blue-400 dark:text-blue-950 dark:hover:bg-blue-300'
              onClick={() => setEditing(null)}
              disabled={!settings.data.key_configured}
            >
              {t('Add Alipay merchant')}
            </Button>
          </div>
        </div>
        {!activeMerchants.length && (
          <EmptyState title={t('No active Alipay merchants')} />
        )}
        {activeMerchants.map((merchant) => {
          const remaining =
            merchant.daily_limit_fen > 0 &&
            merchant.used_today_fen !== undefined
              ? Math.max(0, merchant.daily_limit_fen - merchant.used_today_fen)
              : undefined
          return (
            <article
              key={merchant.id}
              aria-label={merchant.alias}
              className='flex flex-wrap items-center gap-x-6 gap-y-3 rounded-lg border p-4'
            >
              <div className='@container/alipay-merchant min-w-0 flex-1 basis-96'>
                <div className='grid grid-cols-1 items-center gap-3 @md/alipay-merchant:grid-cols-[minmax(0,1fr)_minmax(0,3fr)]'>
                  <div className='min-w-0 space-y-1'>
                    <strong className='block [overflow-wrap:anywhere]'>
                      {merchant.alias}
                    </strong>
                    <div className='flex flex-wrap items-center gap-1.5'>
                      <Badge variant='outline'>
                        {merchant.sandbox ? t('Sandbox') : t('Production')}
                      </Badge>
                      <Badge
                        variant={merchant.enabled ? 'secondary' : 'outline'}
                      >
                        {merchant.enabled ? t('Enabled') : t('Disabled')}
                      </Badge>
                      {merchant.credential_unavailable && (
                        <Badge variant='destructive'>
                          {t('Payment credentials unavailable')}
                        </Badge>
                      )}
                      {remaining === 0 && (
                        <Badge variant='outline'>
                          {t('Daily limit reached')}
                        </Badge>
                      )}
                      {remaining !== undefined &&
                        remaining > 0 &&
                        remaining * 10 <= merchant.daily_limit_fen && (
                          <Badge variant='outline'>
                            {t('Near daily limit')}
                          </Badge>
                        )}
                    </div>
                  </div>
                  <dl className='grid min-w-0 grid-cols-2 gap-2 text-sm [overflow-wrap:anywhere] @xs/alipay-merchant:grid-cols-3'>
                    {[
                      {
                        title: t('Pending amount'),
                        value: merchant.pending_fen,
                      },
                      {
                        title: t('Paid today'),
                        value: merchant.paid_today_fen,
                      },
                      {
                        title: t('Used today'),
                        value: merchant.used_today_fen,
                      },
                      ...(merchant.daily_limit_fen > 0
                        ? [
                            {
                              title: t('Daily limit remaining'),
                              value: remaining,
                            },
                          ]
                        : []),
                    ].map((item) => (
                      <div key={item.title}>
                        <dt className='text-muted-foreground'>{item.title}</dt>
                        <dd>
                          {typeof item.value === 'number'
                            ? formatAlipayAmount(item.value, locale)
                            : t('Unknown')}
                        </dd>
                      </div>
                    ))}
                  </dl>
                </div>
              </div>
              <div className='ml-auto flex max-w-full flex-wrap justify-end gap-2'>
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() => setEditing(merchant)}
                >
                  {t('Edit')}
                </Button>
                {merchant.enabled && (
                  <Button
                    size='sm'
                    variant='outline'
                    className='border-warning/40 bg-warning/10 hover:bg-warning/20 dark:border-warning/40 dark:bg-warning/10 dark:hover:bg-warning/20 text-amber-800 hover:text-amber-900 dark:text-amber-200 dark:hover:text-amber-100'
                    onClick={() => setDisabling(merchant)}
                  >
                    {t('Disable')}
                  </Button>
                )}
                {merchant.sandbox &&
                  merchant.enabled &&
                  merchant.key_configured && (
                    <Button
                      size='sm'
                      variant='outline'
                      onClick={() => setTestMerchant(merchant)}
                    >
                      {t('Test sandbox checkout')}
                    </Button>
                  )}
                <MerchantOrdersButton
                  expanded={ordersMerchantId === merchant.id}
                  onOpen={(trigger) => openOrders(merchant.id, trigger)}
                />
                <Button
                  size='sm'
                  variant='destructive'
                  className='text-red-700 dark:text-red-300'
                  onClick={() => setDeleting(merchant)}
                >
                  {t('Delete')}
                </Button>
              </div>
            </article>
          )
        })}
        {showArchived && archivedMerchants.length > 0 && (
          <ul
            id='alipay-archived-merchants'
            aria-label={t('Archived Alipay merchants')}
            className='space-y-2'
          >
            {archivedMerchants.map((merchant) => (
              <li
                key={merchant.id}
                className='flex flex-wrap items-center justify-between gap-2 rounded-lg border p-4'
              >
                <div className='flex min-w-0 flex-wrap items-center gap-2'>
                  <strong className='min-w-0 break-all'>
                    {merchant.alias}
                  </strong>
                  <Badge variant='outline'>
                    {merchant.sandbox ? t('Sandbox') : t('Production')}
                  </Badge>
                  {merchant.credential_unavailable && (
                    <Badge variant='destructive'>
                      {t('Payment credentials unavailable')}
                    </Badge>
                  )}
                </div>
                <div className='ml-auto flex flex-wrap items-center gap-2'>
                  <MerchantOrdersButton
                    expanded={ordersMerchantId === merchant.id}
                    onOpen={(trigger) => openOrders(merchant.id, trigger)}
                  />
                  <Button
                    size='sm'
                    variant='outline'
                    disabled={restoreMerchant.isPending}
                    onClick={() => restoreMerchant.mutate(merchant)}
                  >
                    {t('Restore merchant')}
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>
      {editing !== undefined && (
        <AlipayMerchantDialog
          merchant={editing}
          onClose={() => {
            setEditing(undefined)
            saveMerchant.reset()
          }}
          saving={saveMerchant.isPending}
          onSave={async (input) => {
            saveMerchant.mutate({ input, merchant: editing })
          }}
        />
      )}
      <ConfirmDialog
        open={!!disabling}
        onOpenChange={(open) => {
          if (!open && !saveMerchant.isPending) setDisabling(undefined)
        }}
        title={t('Disable Alipay merchant')}
        desc={t(
          'Disabling this merchant stops new orders. Existing orders remain available for reconciliation.'
        )}
        confirmText={t('Disable')}
        isLoading={saveMerchant.isPending}
        handleConfirm={() => {
          if (disabling) {
            saveMerchant.mutate({
              merchant: disabling,
              input: {
                ...disabling,
                enabled: false,
                private_key: '',
                public_key: '',
              },
            })
          }
        }}
      />
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(open) => {
          if (!open && !deleteMerchant.isPending) setDeleting(undefined)
        }}
        title={t('Delete Alipay merchant')}
        desc={t(
          'Delete {{name}}? Merchants with orders are archived so their orders can still be reconciled.',
          { name: deleting?.alias }
        )}
        confirmText={t('Delete')}
        destructive
        isLoading={deleteMerchant.isPending}
        handleConfirm={() => {
          if (deleting) deleteMerchant.mutate(deleting)
        }}
      />
      <AlipayDirectOrders
        merchant={testMerchant}
        merchants={settings.data.merchants}
        ordersMerchantId={ordersMerchantId}
        ordersTrigger={ordersTrigger}
        onCloseOrders={() => setOrdersMerchantId(undefined)}
        onCloseTest={() => setTestMerchant(undefined)}
      />
    </div>
  )
}
