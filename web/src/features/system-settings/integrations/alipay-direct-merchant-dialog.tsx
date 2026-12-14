import { zodResolver } from '@hookform/resolvers/zod'
import { useId } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { Dialog } from '@/components/dialog'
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

export const MAX_ALIPAY_FEN = 1_000_000_000_000
function amountToFen(value: string): number {
  if (!/^\d{1,11}(?:[.,]\d{1,2})?$/.test(value)) return Number.NaN
  const [yuan, cents = ''] = value.split(/[.,]/)
  return Number(yuan) * 100 + Number(cents.padEnd(2, '0'))
}
const yuanInput = z
  .string()
  .trim()
  .refine((value) => {
    const amount = amountToFen(value)
    return Number.isSafeInteger(amount) && amount <= MAX_ALIPAY_FEN
  }, 'Enter a CNY amount with up to two decimal places.')

const merchantSchema = z.object({
  alias: z.string().trim().min(1).max(128),
  app_id: z
    .string()
    .trim()
    .regex(/^\d{1,32}$/),
  seller_id: z
    .string()
    .trim()
    .regex(/^\d{1,32}$/),
  enabled: z.boolean(),
  sandbox: z.boolean(),
  priority: z.number().int().min(0).max(1_000_000),
  mode: z.enum(['page', 'qr', 'embedded']),
  embedded_verified: z.boolean(),
  max_order: yuanInput,
  daily_limit: yuanInput,
  private_key: z.string().trim().max(16384),
  public_key: z.string().trim().max(16384),
})

type MerchantForm = z.infer<typeof merchantSchema>
export type MerchantInput = Omit<MerchantForm, 'max_order' | 'daily_limit'> & {
  max_order_fen: number
  daily_limit_fen: number
}
export type Merchant = Omit<MerchantInput, 'private_key' | 'public_key'> & {
  id: number
  archived: boolean
  key_configured: boolean
  credential_unavailable?: boolean
  pending_fen?: number
  paid_today_fen?: number
  used_today_fen?: number
}

export function AlipayMerchantDialog(props: {
  merchant: Merchant | null
  onClose: () => void
  onSave: (input: MerchantInput) => Promise<void>
  saving: boolean
}) {
  const { t } = useTranslation()
  const formId = useId()
  const credentialUnavailable = props.merchant?.credential_unavailable === true
  const form = useForm<MerchantForm>({
    resolver: zodResolver(merchantSchema),
    defaultValues: props.merchant
      ? {
          ...props.merchant,
          enabled: props.merchant.enabled && !credentialUnavailable,
          max_order: (props.merchant.max_order_fen / 100).toFixed(2),
          daily_limit: (props.merchant.daily_limit_fen / 100).toFixed(2),
          private_key: '',
          public_key: '',
        }
      : {
          alias: '',
          app_id: '',
          seller_id: '',
          enabled: false,
          sandbox: true,
          priority: 0,
          mode: 'page',
          embedded_verified: false,
          max_order: '0',
          daily_limit: '0',
          private_key: '',
          public_key: '',
        },
  })
  const mode = useWatch({ control: form.control, name: 'mode' })
  const options = [
    { value: 'page', label: t('Alipay checkout page') },
    { value: 'qr', label: t('Alipay QR checkout') },
    { value: 'embedded', label: t('Embedded Alipay checkout') },
  ]
  const needsKeys = !props.merchant?.key_configured
  const onSubmit = form.handleSubmit(async (values) => {
    if (
      (needsKeys || values.private_key || values.public_key) &&
      (!values.private_key || !values.public_key)
    ) {
      form.setError(!values.private_key ? 'private_key' : 'public_key', {
        message: t('Enter both Alipay keys to save credentials.'),
      })
      return
    }
    if (values.mode === 'embedded' && !values.embedded_verified) {
      form.setError('embedded_verified', {
        message: t(
          'Confirm that the merchant is approved for embedded checkout.'
        ),
      })
      return
    }
    const { max_order, daily_limit, ...merchant } = values
    await props.onSave({
      ...merchant,
      max_order_fen: amountToFen(max_order),
      daily_limit_fen: amountToFen(daily_limit),
      embedded_verified: values.mode === 'embedded' && values.embedded_verified,
    })
  })

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !props.saving) props.onClose()
      }}
      title={
        props.merchant ? t('Edit Alipay merchant') : t('Add Alipay merchant')
      }
      footer={
        <>
          <Button
            variant='outline'
            onClick={props.onClose}
            disabled={props.saving}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={formId} disabled={props.saving}>
            {t('Save')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={formId}
          data-no-autosubmit='true'
          className='grid gap-4 sm:grid-cols-2'
          onSubmit={onSubmit}
        >
          {(
            [
              { name: 'alias', label: t('Merchant alias') },
              { name: 'app_id', label: t('Alipay app ID') },
              { name: 'seller_id', label: t('Alipay seller ID') },
            ] as const
          ).map(({ name, label }) => (
            <FormField
              key={name}
              control={form.control}
              name={name}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{label}</FormLabel>
                  <FormControl>
                    <Input
                      {...field}
                      autoComplete='off'
                      readOnly={!!props.merchant && name !== 'alias'}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          ))}
          <FormField
            control={form.control}
            name='mode'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Checkout mode')}</FormLabel>
                <Select
                  items={options}
                  value={field.value}
                  onValueChange={(value) => {
                    if (value) field.onChange(value)
                  }}
                >
                  <FormControl>
                    <SelectTrigger className='w-full'>
                      <SelectValue />
                    </SelectTrigger>
                  </FormControl>
                  <SelectContent>
                    {options.map((option) => (
                      <SelectItem key={option.value} value={option.value}>
                        {option.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <FormMessage />
                {mode === 'qr' && (
                  <FormDescription>
                    {t(
                      'Use QR checkout only when Alipay has approved this app for QR payments.'
                    )}
                  </FormDescription>
                )}
              </FormItem>
            )}
          />
          {(
            [
              { name: 'sandbox', label: t('Sandbox') },
              { name: 'enabled', label: t('Enabled') },
              ...(mode === 'embedded'
                ? ([
                    {
                      name: 'embedded_verified',
                      label: t(
                        'Alipay has approved this app for embedded payments'
                      ),
                    },
                  ] as const)
                : []),
            ] as const
          ).map(({ name, label }) => (
            <FormField
              key={name}
              control={form.control}
              name={name}
              render={({ field }) => (
                <FormItem>
                  <div className='flex items-center justify-between gap-2'>
                    <FormLabel>{label}</FormLabel>
                    <FormControl>
                      <Switch
                        checked={field.value}
                        onCheckedChange={field.onChange}
                        disabled={
                          (credentialUnavailable && name === 'enabled') ||
                          (!!props.merchant && name === 'sandbox')
                        }
                      />
                    </FormControl>
                  </div>
                  {credentialUnavailable && name === 'enabled' && (
                    <FormDescription>
                      {t(
                        'Save both replacement keys before enabling this merchant.'
                      )}
                    </FormDescription>
                  )}
                  <FormMessage />
                </FormItem>
              )}
            />
          ))}
          {(
            [
              {
                name: 'priority',
                label: t('Routing priority'),
                description: t('Lower numbers are tried first.'),
              },
              {
                name: 'max_order',
                label: t('Maximum order amount (CNY)'),
                description: t('Zero means no limit.'),
              },
              {
                name: 'daily_limit',
                label: t('Daily seller limit (CNY)'),
                description: t(
                  'Applies across apps with the same seller ID. Zero means no limit.'
                ),
              },
            ] as const
          ).map(({ name, label, description }) => (
            <FormField
              key={name}
              control={form.control}
              name={name}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{label}</FormLabel>
                  <FormControl>
                    {name === 'priority' ? (
                      <Input
                        {...field}
                        value={Number.isNaN(field.value) ? '' : field.value}
                        type='number'
                        min={0}
                        step={1}
                        onChange={(event) =>
                          field.onChange(event.target.valueAsNumber)
                        }
                      />
                    ) : (
                      <Input {...field} inputMode='decimal' />
                    )}
                  </FormControl>
                  <FormDescription>{description}</FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          ))}
          {(
            [
              { name: 'private_key', label: t('Alipay app private key') },
              { name: 'public_key', label: t('Alipay platform public key') },
            ] as const
          ).map(({ name, label }) => (
            <FormField
              key={name}
              control={form.control}
              name={name}
              render={({ field }) => (
                <FormItem className='sm:col-span-2'>
                  <FormLabel>{label}</FormLabel>
                  <FormControl>
                    <Textarea
                      {...field}
                      className='font-mono'
                      aria-required={needsKeys}
                      autoComplete='off'
                      spellCheck={false}
                    />
                  </FormControl>
                  {!needsKeys && (
                    <FormDescription>
                      {t('Leave both fields blank to keep the current keys.')}
                    </FormDescription>
                  )}
                  <FormMessage />
                </FormItem>
              )}
            />
          ))}
        </form>
      </Form>
    </Dialog>
  )
}
