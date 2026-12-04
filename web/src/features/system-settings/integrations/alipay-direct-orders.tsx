import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import {
  sideDrawerContentClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import {
  ALIPAY_ADMIN_PATH,
  getAlipayOrder,
  isLiveAlipayOrder,
  requireAlipayData,
  type AlipayOrder,
} from '@/features/wallet/alipay-direct-api'
import { AlipayCheckoutMaterial } from '@/features/wallet/components/dialogs/alipay-direct-dialog'
import {
  formatAlipayAmount,
  useAlipayStatusLabel,
} from '@/features/wallet/lib/alipay-direct'
import type { ApiResponse } from '@/features/wallet/types'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'

import type { Merchant } from './alipay-direct-merchant-dialog'

type AdminOrder = AlipayOrder & {
  kind: 'wallet' | 'subscription'
  sandbox: boolean
  merchant_id: number
  provider_trade_no: string
  paid_at: number
  payment_source?: 'verified_callback' | 'verified_query'
  refund_fen: number
  receipt_amount: string
  buyer_pay_amount: string
}

const ordersKey = ['alipay-direct-admin-orders'] as const

async function listOrders(
  tradeNo: string,
  signal?: AbortSignal,
  merchantId?: number
) {
  const response = await api.get<ApiResponse<AdminOrder[]>>(
    `${ALIPAY_ADMIN_PATH}/orders`,
    {
      params: {
        trade_no: tradeNo || undefined,
        merchant_id: merchantId || undefined,
      },
      signal,
      disableDuplicate: true,
    }
  )
  return requireAlipayData(response.data)
}

function AlipayOrderList(props: {
  initialMerchantId: number
  merchants: Merchant[]
  onRefresh: (tradeNo: string) => void
  refreshing: boolean
}) {
  const { t, i18n } = useTranslation()
  const statusLabel = useAlipayStatusLabel()
  const sourceLabels = {
    verified_callback: t('Verified callback'),
    verified_query: t('Verified Alipay query'),
  }
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const client = useQueryClient()
  const [searchInput, setSearchInput] = useState('')
  const [tradeNo, setTradeNo] = useState('')
  const [merchantId, setMerchantId] = useState(props.initialMerchantId)
  const merchantOptions = [
    { value: 0, label: t('All merchants') },
    ...props.merchants.map((merchant) => ({
      value: merchant.id,
      label: `${merchant.alias} · ${merchant.sandbox ? t('Sandbox') : t('Production')}`,
    })),
  ]
  const merchantNames = new Map(
    props.merchants.map((merchant) => [merchant.id, merchant.alias])
  )
  const orders = useQuery({
    queryKey: [...ordersKey, tradeNo, merchantId],
    queryFn: ({ signal }) => listOrders(tradeNo, signal, merchantId),
  })
  const lookup = useMutation({
    mutationFn: async (input: { order_no: string; merchant_id?: number }) =>
      requireAlipayData(
        (
          await api.post<ApiResponse<AdminOrder>>(
            `${ALIPAY_ADMIN_PATH}/orders/query`,
            input
          )
        ).data
      ),
    onSuccess: async (order) => {
      setTradeNo(order.trade_no)
      await client.invalidateQueries({ queryKey: ordersKey })
      await client.invalidateQueries({
        queryKey: ['alipay-direct-admin-settings'],
      })
    },
  })
  return (
    <div className={sideDrawerFormClassName('block space-y-3')}>
      <form
        className='grid items-end gap-2 sm:grid-cols-[minmax(0,20rem)_minmax(0,14rem)_auto] sm:justify-start'
        onSubmit={(event) => {
          event.preventDefault()
          if (lookup.isPending) return
          lookup.reset()
          const value = searchInput.trim()
          if (value === tradeNo) void orders.refetch()
          else setTradeNo(value)
        }}
      >
        <div className='grid min-w-0 gap-2'>
          <Label htmlFor='alipay-order-search'>{t('Order number')}</Label>
          <Input
            id='alipay-order-search'
            className='h-8'
            maxLength={64}
            placeholder={t('Site or Alipay order number')}
            value={searchInput}
            disabled={lookup.isPending}
            onChange={(event) => {
              lookup.reset()
              setSearchInput(event.target.value)
            }}
          />
        </div>
        <div className='grid min-w-0 gap-2'>
          <Label
            id='alipay-order-merchant-label'
            htmlFor='alipay-order-merchant'
          >
            {t('Alipay merchant')}
          </Label>
          <Select
            items={merchantOptions}
            value={merchantId}
            onValueChange={(value) => {
              lookup.reset()
              setMerchantId(value ?? 0)
            }}
            disabled={lookup.isPending}
          >
            <SelectTrigger
              id='alipay-order-merchant'
              className='h-8 w-full'
              aria-labelledby='alipay-order-merchant-label'
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {merchantOptions.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className='flex flex-wrap items-center gap-2 sm:flex-nowrap'>
          <Button
            type='submit'
            className='h-8'
            variant='outline'
            disabled={lookup.isPending}
          >
            {t('Search')}
          </Button>
          <Button
            type='button'
            className='h-8'
            disabled={
              !searchInput.trim() || lookup.isPending || props.refreshing
            }
            onClick={() =>
              lookup.mutate({
                order_no: searchInput.trim(),
                ...(merchantId > 0 ? { merchant_id: merchantId } : {}),
              })
            }
          >
            {t('Query Alipay')}
          </Button>
        </div>
      </form>
      {lookup.data && (
        <p role='status' className='text-muted-foreground text-sm break-all'>
          {lookup.data.trade_no} ·{' '}
          <span>{statusLabel(lookup.data.status)}</span>
        </p>
      )}
      {orders.isError ? (
        <Button variant='outline' onClick={() => void orders.refetch()}>
          {t('Retry')}
        </Button>
      ) : (
        <StaticDataTable<AdminOrder>
          data={orders.data || []}
          getRowKey={(row) => row.trade_no}
          emptyContent={
            orders.isPending ? t('Loading...') : t('No Alipay orders found')
          }
          columns={[
            {
              id: 'trade_no',
              header: t('Order number'),
              cell: (row) => <span className='font-mono'>{row.trade_no}</span>,
            },
            {
              id: 'provider',
              header: t('Provider order number'),
              cell: (row) => row.provider_trade_no || '—',
            },
            {
              id: 'merchant',
              header: t('Alipay merchant'),
              cell: (row) => (
                <span className='break-words'>
                  {merchantNames.get(row.merchant_id) || t('Unknown')} ·{' '}
                  {row.sandbox ? t('Sandbox') : t('Production')}
                </span>
              ),
            },
            {
              id: 'kind',
              header: t('Type'),
              cell: (row) =>
                row.kind === 'wallet' ? t('Wallet') : t('Subscription'),
            },
            {
              id: 'status',
              header: t('Status'),
              cell: (row) => statusLabel(row.status),
            },
            {
              id: 'payment_source',
              header: t('Payment confirmation source'),
              cell: (row) =>
                (row.payment_source && sourceLabels[row.payment_source]) || '—',
            },
            {
              id: 'amount',
              header: t('Amount'),
              cell: (row) => formatAlipayAmount(row.amount_fen, locale),
            },
            {
              id: 'receipt',
              header: t('Provider receipt amount (CNY)'),
              cell: (row) => row.receipt_amount || '—',
            },
            {
              id: 'buyer',
              header: t('Buyer paid (CNY)'),
              cell: (row) => row.buyer_pay_amount || '—',
            },
            {
              id: 'refund',
              header: t('Refund amount'),
              cell: (row) => formatAlipayAmount(row.refund_fen, locale),
            },
            {
              id: 'actions',
              header: t('Actions'),
              cell: (row) => (
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() => props.onRefresh(row.trade_no)}
                  disabled={props.refreshing || lookup.isPending}
                >
                  {t('Refresh payment status')}
                </Button>
              ),
            },
          ]}
        />
      )}
    </div>
  )
}

export function AlipayDirectOrders(props: {
  merchant?: Merchant
  merchants: Merchant[]
  ordersMerchantId?: number
  ordersTrigger: RefObject<HTMLButtonElement | null>
  onCloseOrders: () => void
  onCloseTest: () => void
}) {
  const { t, i18n } = useTranslation()
  const statusLabel = useAlipayStatusLabel()
  const sourceLabels = {
    verified_callback: t('Verified callback'),
    verified_query: t('Verified Alipay query'),
  }
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const client = useQueryClient()
  const [testAttempt, setTestAttempt] = useState<{
    request_id: string
    merchant_id: number
    prefer_page: boolean
  }>()
  const [testOrder, setTestOrder] = useState<AlipayOrder>()
  const activeAttempt =
    props.merchant?.id === testAttempt?.merchant_id ? testAttempt : undefined
  const activeTestOrder = activeAttempt ? testOrder : undefined
  const testTrade = activeTestOrder?.trade_no
  const sandboxStatus = useQuery({
    queryKey: [...ordersKey, testTrade, 'sandbox-status'],
    enabled: !!testTrade,
    queryFn: async ({ signal }) => {
      const rows = await listOrders(testTrade ?? '', signal)
      return (
        rows.find((row) => row.trade_no === testTrade && row.sandbox) ?? null
      )
    },
    refetchInterval: (query) => {
      const status = query.state.data?.status ?? activeTestOrder?.status
      return status === 'pending' || status === 'paid' ? 5000 : false
    },
    meta: { errorToast: false },
  })
  const refresh = useMutation({
    mutationFn: (trade: string) =>
      getAlipayOrder(ALIPAY_ADMIN_PATH, trade, true),
    onSuccess: async (order) => {
      setTestOrder((old) =>
        old?.trade_no === order.trade_no ? { ...old, ...order } : old
      )
      client.setQueryData<AdminOrder | null>(
        [...ordersKey, order.trade_no, 'sandbox-status'],
        (old) => (old ? { ...old, ...order } : old)
      )
      await client.invalidateQueries({
        queryKey: ordersKey,
      })
      await client.invalidateQueries({
        queryKey: ['alipay-direct-admin-settings'],
      })
    },
  })
  const start = useMutation({
    mutationFn: async (input: NonNullable<typeof testAttempt>) =>
      requireAlipayData(
        (
          await api.post<ApiResponse<AlipayOrder>>(
            `${ALIPAY_ADMIN_PATH}/test-pay`,
            input
          )
        ).data
      ),
    onSuccess: async (order) => {
      setTestOrder(order)
      await client.invalidateQueries({
        queryKey: ordersKey,
      })
    },
  })
  const testStatus = sandboxStatus.data ?? activeTestOrder
  const testLocked = !!activeAttempt && isLiveAlipayOrder(testStatus?.status)
  return (
    <>
      <Sheet
        open={props.ordersMerchantId !== undefined}
        onOpenChange={(open) => {
          if (!open) props.onCloseOrders()
        }}
      >
        <SheetContent
          id='alipay-orders'
          side='right'
          className={sideDrawerContentClassName('sm:max-w-7xl')}
          finalFocus={props.ordersTrigger}
        >
          <SheetHeader className={sideDrawerHeaderClassName('pr-12 sm:pr-12')}>
            <SheetTitle>{t('Alipay orders')}</SheetTitle>
          </SheetHeader>
          {props.ordersMerchantId !== undefined && (
            <AlipayOrderList
              key={props.ordersMerchantId}
              initialMerchantId={props.ordersMerchantId}
              merchants={props.merchants}
              onRefresh={refresh.mutate}
              refreshing={refresh.isPending}
            />
          )}
        </SheetContent>
      </Sheet>
      {props.merchant && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open) props.onCloseTest()
          }}
          title={t('Test sandbox checkout')}
          description={`${t('Sandbox orders do not credit wallets or activate subscriptions.')} ${t('Local sandbox checkout can be verified by querying Alipay without a callback.')}`}
          bodyClassName='space-y-3'
          footer={
            <>
              <Button variant='outline' onClick={props.onCloseTest}>
                {t('Close')}
              </Button>
              {testStatus && isLiveAlipayOrder(testStatus.status) && (
                <Button
                  variant='outline'
                  disabled={refresh.isPending}
                  onClick={() => refresh.mutate(testStatus.trade_no)}
                >
                  {t('Refresh payment status')}
                </Button>
              )}
              {(!testStatus ||
                (testStatus.status === 'pending' &&
                  activeTestOrder?.checkout_error) ||
                !testLocked) && (
                <Button
                  disabled={start.isPending}
                  onClick={() => {
                    if (!props.merchant) return
                    const input = (testLocked && activeAttempt) || {
                      request_id: crypto.randomUUID(),
                      merchant_id: props.merchant.id,
                      prefer_page:
                        window.matchMedia('(pointer: coarse)').matches,
                    }
                    if (input !== activeAttempt) setTestOrder(undefined)
                    setTestAttempt(input)
                    start.mutate(input)
                  }}
                >
                  {testLocked ? t('Retry checkout') : t('Confirm Payment')}
                </Button>
              )}
            </>
          }
        >
          <p className='break-all'>
            {props.merchant.alias} · {formatAlipayAmount(100, locale)}
          </p>
          {testStatus && (
            <>
              <p role='status'>{statusLabel(testStatus.status)}</p>
              {sandboxStatus.data?.payment_source && (
                <p className='text-muted-foreground text-sm'>
                  {sourceLabels[sandboxStatus.data.payment_source]}
                </p>
              )}
              <p className='font-mono break-all'>{testStatus.trade_no}</p>
              <AlipayCheckoutMaterial
                order={testStatus}
                checkout={activeTestOrder}
              />
            </>
          )}
        </Dialog>
      )}
    </>
  )
}
