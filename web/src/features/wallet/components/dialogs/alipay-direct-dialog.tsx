import { QRCodeSVG } from 'qrcode.react'
import { useCallback, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button, buttonVariants } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { alipayCheckoutUrl, type AlipayOrder } from '../../alipay-direct-api'
import type { useAlipayDirect } from '../../hooks/use-alipay-direct'
import {
  formatAlipayAmount,
  useAlipayStatusLabel,
} from '../../lib/alipay-direct'

function useCheckoutExpired(order?: AlipayOrder) {
  const deadline = order?.status === 'pending' ? order.expires_at * 1000 : null
  const subscribe = useCallback(
    (notify: () => void) => {
      if (deadline === null) return () => {}
      const remaining = deadline - Date.now()
      if (!Number.isFinite(remaining) || remaining <= 0) return () => {}
      const timer = window.setTimeout(notify, remaining)
      return () => window.clearTimeout(timer)
    },
    [deadline]
  )
  return useSyncExternalStore(
    subscribe,
    () => deadline !== null && !(Date.now() < deadline)
  )
}

type CheckoutProps = { order: AlipayOrder; checkout?: AlipayOrder }

export function AlipayCheckoutMaterial(props: CheckoutProps) {
  const expired = useCheckoutExpired(props.order)
  return <CheckoutMaterial {...props} expired={expired} />
}

function CheckoutMaterial(props: CheckoutProps & { expired: boolean }) {
  const { t } = useTranslation()
  const { order, checkout } = props
  if (order.status !== 'pending') return null
  if (props.expired) {
    return (
      <p>
        {t('Checkout expired. Refresh the order status before paying again.')}
      </p>
    )
  }
  if (checkout?.trade_no !== order.trade_no || checkout.checkout_error) {
    return null
  }

  const url = alipayCheckoutUrl(checkout.checkout_url)
  const pageUrl = alipayCheckoutUrl(checkout.page_url)
  if (checkout.mode === 'qr' && checkout.qr_code) {
    return (
      <div className='space-y-2 text-center'>
        <p>{t('Scan with the Alipay app')}</p>
        <QRCodeSVG
          className='mx-auto'
          value={checkout.qr_code}
          size={200}
          marginSize={4}
          title={t('Alipay payment QR code')}
        />
      </div>
    )
  }
  if (checkout.mode === 'embedded' && url) {
    return (
      <div className='space-y-2'>
        <iframe
          title={t('Alipay (Official)')}
          src={url}
          referrerPolicy='no-referrer'
          sandbox='allow-scripts allow-forms'
          className='h-80 w-full rounded-md border'
        />
        {pageUrl && <AlipayPageLink url={pageUrl} />}
      </div>
    )
  }
  if (checkout.mode === 'embedded' && pageUrl) {
    return <AlipayPageLink url={pageUrl} />
  }
  if (checkout.mode === 'page' && url) return <AlipayPageLink url={url} />
  return (
    <p role='alert'>
      {t('Alipay checkout is unavailable. Refresh the order status.')}
    </p>
  )
}

function AlipayPageLink(props: { url: string }) {
  const { t } = useTranslation()
  return (
    <a
      className={buttonVariants()}
      href={props.url}
      target='_blank'
      rel='noopener noreferrer'
    >
      {t('Open Alipay checkout')}
    </a>
  )
}

export function AlipayDirectDialog(props: {
  payment: ReturnType<typeof useAlipayDirect>
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const statusLabel = useAlipayStatusLabel()
  const { payment } = props
  const {
    order,
    attempt,
    trade,
    checkout,
    quote,
    start,
    status,
    refresh,
    resume,
  } = payment
  const amountFen =
    order?.amount_fen ?? attempt?.amount_fen ?? quote.data?.amount_fen
  const validQuote =
    quote.isSuccess &&
    quote.data.currency === 'CNY' &&
    Number.isSafeInteger(quote.data.amount_fen) &&
    quote.data.amount_fen > 0
  const expired = useCheckoutExpired(order)
  const retryPayment =
    !!attempt &&
    (!order ||
      (order.status === 'pending' && !!checkout?.checkout_error && !expired))
  const canResume =
    !attempt &&
    order?.status === 'pending' &&
    !expired &&
    (!checkout || checkout.checkout_error)
  const error =
    start.error ||
    resume.error ||
    refresh.error ||
    status.error ||
    (!trade && !attempt && quote.error)

  return (
    <Dialog
      open={payment.open}
      showCloseButton={false}
      onOpenChange={payment.setOpen}
      title={t('Alipay (Official)')}
      description={
        trade
          ? t('Track your Alipay order')
          : t('Review the exact CNY amount before starting payment.')
      }
      bodyClassName='space-y-4'
      footer={
        <>
          <Button variant='outline' onClick={() => payment.setOpen(false)}>
            {t('Close')}
          </Button>
          {trade &&
            order?.status !== 'complete' &&
            order?.status !== 'closed' && (
              <Button
                variant='outline'
                onClick={() => refresh.mutate()}
                disabled={
                  refresh.isPending || start.isPending || resume.isPending
                }
              >
                {t('Refresh payment status')}
              </Button>
            )}
          {canResume && (
            <Button
              onClick={() => resume.mutate()}
              disabled={resume.isPending || refresh.isPending}
            >
              {t('Continue payment')}
            </Button>
          )}
          {(!trade || retryPayment) && (
            <Button
              onClick={payment.confirm}
              disabled={
                start.isPending ||
                (!retryPayment && (!validQuote || quote.isFetching))
              }
            >
              {retryPayment ? t('Retry checkout') : t('Confirm Payment')}
            </Button>
          )}
          {!trade && !attempt && quote.isError && (
            <Button variant='outline' onClick={() => void quote.refetch()}>
              {t('Retry quote')}
            </Button>
          )}
        </>
      }
    >
      {typeof amountFen === 'number' && (
        <div className='flex items-center justify-between gap-2 rounded-md border p-3'>
          <span>{t('You Pay')}</span>
          <strong>{formatAlipayAmount(amountFen, locale)}</strong>
        </div>
      )}
      {(quote.isFetching ||
        start.isPending ||
        resume.isPending ||
        (trade && status.isPending)) && <p role='status'>{t('Loading...')}</p>}
      {trade && (
        <p className='text-muted-foreground text-sm'>
          {t('Order number')}:{' '}
          <span className='font-mono break-all'>{trade}</span>
        </p>
      )}
      {order && <p role='status'>{statusLabel(order.status)}</p>}
      {error && (
        <Alert variant='destructive'>
          <AlertDescription>
            {getServerErrorMessage(error, t('Payment request failed'))}
          </AlertDescription>
        </Alert>
      )}
      {checkout?.checkout_error && order?.status === 'pending' && !expired && (
        <Alert>
          <AlertDescription>
            {t('Checkout is unavailable. Retry to continue the same order.')}
          </AlertDescription>
        </Alert>
      )}
      {order && (
        <CheckoutMaterial expired={expired} order={order} checkout={checkout} />
      )}
    </Dialog>
  )
}
