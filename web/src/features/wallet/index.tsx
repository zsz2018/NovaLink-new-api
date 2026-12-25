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
import { useQuery } from '@tanstack/react-query'
import { useState, useEffect, useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { referralAccountQuery } from '@/features/referrals/api'
import {
  PurchaseEarningsActions,
  PurchaseEarningsSummary,
} from '@/features/referrals/components/purchase-earnings-card'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import { getSelf } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { AffiliateRewardsCard } from './components/affiliate-rewards-card'
import { AlipayDirectDialog } from './components/dialogs/alipay-direct-dialog'
import { BillingHistoryDialog } from './components/dialogs/billing-history-dialog'
import { CreemConfirmDialog } from './components/dialogs/creem-confirm-dialog'
import { EpayRechargeDialog } from './components/dialogs/epay-recharge-dialog'
import { PaymentConfirmDialog } from './components/dialogs/payment-confirm-dialog'
import { TransferDialog } from './components/dialogs/transfer-dialog'
import { RechargeFormCard } from './components/recharge-form-card'
import { SubscriptionPlansCard } from './components/subscription-plans-card'
import { WalletStatsCard } from './components/wallet-stats-card'
import { DEFAULT_DISCOUNT_RATE, PAYMENT_TYPES } from './constants'
import {
  useTopupInfo,
  usePayment,
  useAffiliate,
  useRedemption,
  useCreemPayment,
  useWaffoPayment,
  useWaffoPancakePayment,
} from './hooks'
import { useAlipayDirect } from './hooks/use-alipay-direct'
import {
  getDefaultPaymentType,
  getLowestTopupAmount,
  getPaymentMinimum,
  dispatchSelectedPayment,
  isRechargeAmountAllowed,
} from './lib'
import type {
  UserWalletData,
  PaymentMethod,
  CreemProduct,
  WaffoPayMethod,
} from './types'

interface WalletProps {
  initialShowHistory?: boolean
  alipayOrder?: string
}

export function Wallet(props: WalletProps) {
  const { t } = useTranslation()
  const accountId = useAuthStore((state) => state.auth.user?.id)
  const [subscriptionVersion, setSubscriptionVersion] = useState(0)
  const referral = useQuery(referralAccountQuery)
  const refetchReferral = referral.refetch
  const {
    data: user = null,
    isFetching: userLoading,
    refetch: fetchUser,
  } = useQuery({
    queryKey: ['wallet', 'self', accountId],
    queryFn: async () => {
      const response = requireServerSuccess(await getSelf())
      return (response.data as UserWalletData | undefined) ?? null
    },
    gcTime: 0,
    retry: false,
  })
  const [enteredAmount, setTopupAmount] = useState<number>()
  const [selectedPreset, setSelectedPreset] = useState<number | null>(null)
  const [checkout, setCheckout] = useState<{
    method: PaymentMethod
    amount: number
    quote: number
    waffoIndex: number | null
  }>()
  const [paymentLoading, setPaymentLoading] = useState<string | null>(null)
  const [epayOpen, setEpayOpen] = useState(false)
  const [confirmDialogOpen, setConfirmDialogOpen] = useState(false)
  const [transferDialogOpen, setTransferDialogOpen] = useState(false)
  const showHistory = !!props.initialShowHistory
  const [previousShowHistory, setPreviousShowHistory] = useState(showHistory)
  const [billingDialogOpen, setBillingDialogOpen] = useState(showHistory)
  if (previousShowHistory !== showHistory) {
    setPreviousShowHistory(showHistory)
    if (showHistory) setBillingDialogOpen(true)
  }
  const [redemptionCode, setRedemptionCode] = useState('')
  const [creemDialogOpen, setCreemDialogOpen] = useState(false)
  const [selectedCreemProduct, setSelectedCreemProduct] =
    useState<CreemProduct | null>(null)
  const [showSubscriptionPanel, setShowSubscriptionPanel] = useState(true)

  const { status } = useStatus()
  const { currency } = useSystemConfig()
  const { topupInfo, presetAmounts, loading: topupLoading } = useTopupInfo()

  // Calculate effective exchange rate - when display type is USD, use rate of 1
  const effectiveUsdExchangeRate = useMemo(() => {
    return currency?.quotaDisplayType === 'USD'
      ? 1
      : currency?.usdExchangeRate || 1
  }, [currency?.quotaDisplayType, currency?.usdExchangeRate])
  const {
    amount: paymentAmount,
    calculating,
    processing,
    calculatePaymentAmount,
    processPayment,
  } = usePayment()
  const {
    affiliateLink,
    loading: affiliateLoading,
    transferQuota,
    transferring,
  } = useAffiliate()
  const { redeeming, redeemCode } = useRedemption()
  const { processing: creemProcessing, processCreemPayment } = useCreemPayment()
  const { processing: waffoProcessing, processWaffoPayment } = useWaffoPayment()
  const { processing: pancakeProcessing, processWaffoPancakePayment } =
    useWaffoPancakePayment()

  const refreshAfterAlipay = useCallback(() => {
    void fetchUser()
    void refetchReferral()
    setSubscriptionVersion((value) => value + 1)
  }, [fetchUser, refetchReferral])
  const alipay = useAlipayDirect(
    props.alipayOrder,
    refreshAfterAlipay,
    accountId
  )

  useEffect(() => {
    if (props.initialShowHistory) {
      window.history.replaceState({}, '', window.location.pathname)
    }
  }, [props.initialShowHistory])

  const minimum = Math.max(
    getLowestTopupAmount(topupInfo),
    topupInfo?.custom_amount?.min ?? 1
  )
  const defaultAmount =
    topupInfo &&
    topupInfo.custom_amount?.enabled !== false &&
    isRechargeAmountAllowed(topupInfo, minimum)
      ? minimum
      : 0
  const topupAmount = enteredAmount ?? defaultAmount

  useEffect(() => {
    if (
      enteredAmount === undefined &&
      defaultAmount &&
      topupInfo &&
      !topupInfo.enable_alipay_direct
    ) {
      void calculatePaymentAmount(
        defaultAmount,
        getDefaultPaymentType(topupInfo, defaultAmount)
      )
    }
  }, [enteredAmount, defaultAmount, topupInfo, calculatePaymentAmount])

  const updateTopupAmount = (amount: number, preset: number | null) => {
    setTopupAmount(amount)
    setSelectedPreset(preset)
    let quoteType: string | undefined
    if (
      !topupInfo?.enable_alipay_direct &&
      isRechargeAmountAllowed(topupInfo, amount)
    ) {
      quoteType = getDefaultPaymentType(topupInfo, amount)
      if (checkout && amount >= getPaymentMinimum(topupInfo, checkout.method)) {
        quoteType = checkout.method.type
      }
    }
    // Even without an eligible method, invalidate any quote for the previous amount.
    void calculatePaymentAmount(amount, quoteType)
  }

  const handlePaymentMethodSelect = async (
    method: PaymentMethod,
    waffoIndex: number | null = null
  ) => {
    if (
      alipay.locked ||
      !isRechargeAmountAllowed(topupInfo, topupAmount) ||
      topupAmount < getPaymentMinimum(topupInfo, method)
    ) {
      return
    }
    setPaymentLoading(waffoIndex === null ? method.type : `waffo-${waffoIndex}`)

    try {
      const quote = await calculatePaymentAmount(topupAmount, method.type, true)
      if (quote > 0) {
        setCheckout({ method, amount: topupAmount, quote, waffoIndex })
        setConfirmDialogOpen(true)
      }
    } finally {
      setPaymentLoading(null)
    }
  }

  const handlePaymentConfirm = async () => {
    if (!checkout || alipay.locked) return

    const success = await dispatchSelectedPayment(
      checkout.method,
      checkout.amount,
      checkout.waffoIndex,
      {
        regular: processPayment,
        waffo: processWaffoPayment,
        waffoPancake: processWaffoPancakePayment,
      }
    )

    if (success) {
      setConfirmDialogOpen(false)
      await fetchUser()
    }
  }

  // Handle redemption
  const handleRedeem = async () => {
    if (!redemptionCode) return

    const success = await redeemCode(redemptionCode)
    if (success) {
      setRedemptionCode('')
      await fetchUser()
    }
  }

  // Handle transfer
  const handleTransfer = async (amount: number) => {
    const success = await transferQuota(amount)
    if (success) {
      await fetchUser()
    }
    return success
  }

  // Handle Creem product selection
  const handleCreemProductSelect = (product: CreemProduct) => {
    setSelectedCreemProduct(product)
    setCreemDialogOpen(true)
  }

  // Handle Creem payment confirmation
  const handleCreemConfirm = async () => {
    if (!selectedCreemProduct) return

    const success = await processCreemPayment(selectedCreemProduct.productId)
    if (success) {
      setCreemDialogOpen(false)
      setSelectedCreemProduct(null)
      await fetchUser()
    }
  }

  const handleWaffoMethodSelect = (method: WaffoPayMethod, index: number) =>
    handlePaymentMethodSelect(
      { name: method.name, type: PAYMENT_TYPES.WAFFO, icon: method.icon },
      index
    )

  const handleSubscriptionAvailabilityChange = useCallback(
    (available: boolean) => {
      setShowSubscriptionPanel(available)
    },
    []
  )

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Wallet')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='mx-auto flex w-full max-w-7xl flex-col gap-4 sm:gap-5'>
            <WalletStatsCard user={user} loading={userLoading} />

            <div
              className={
                showSubscriptionPanel
                  ? 'grid gap-4 xl:grid-cols-[minmax(0,1.05fr)_minmax(360px,0.95fr)] xl:items-start'
                  : 'grid gap-4'
              }
            >
              <div id='wallet-add-funds' className='scroll-mt-4'>
                <RechargeFormCard
                  topupInfo={topupInfo}
                  presetAmounts={presetAmounts}
                  selectedPreset={selectedPreset}
                  onSelectPreset={(preset) =>
                    updateTopupAmount(preset.value, preset.value)
                  }
                  topupAmount={topupAmount}
                  onTopupAmountChange={(amount) =>
                    updateTopupAmount(amount, null)
                  }
                  paymentAmount={paymentAmount}
                  calculating={calculating}
                  onPaymentMethodSelect={handlePaymentMethodSelect}
                  paymentLoading={paymentLoading}
                  checkoutLocked={alipay.locked}
                  onResumeAlipay={
                    alipay.trade || alipay.attempt
                      ? () => alipay.show()
                      : undefined
                  }
                  onEpaySelect={() => setEpayOpen(true)}
                  onAlipaySelect={() => alipay.show({ amount: topupAmount })}
                  redemptionCode={redemptionCode}
                  onRedemptionCodeChange={setRedemptionCode}
                  onRedeem={handleRedeem}
                  redeeming={redeeming}
                  topupLink={topupInfo?.topup_link}
                  loading={topupLoading}
                  priceRatio={(status?.price as number) || 1}
                  usdExchangeRate={effectiveUsdExchangeRate}
                  onOpenBilling={() => setBillingDialogOpen(true)}
                  creemProducts={topupInfo?.creem_products}
                  enableCreemTopup={topupInfo?.enable_creem_topup}
                  onCreemProductSelect={handleCreemProductSelect}
                  enableWaffoTopup={topupInfo?.enable_waffo_topup}
                  waffoPayMethods={topupInfo?.waffo_pay_methods}
                  onWaffoMethodSelect={handleWaffoMethodSelect}
                  enableWaffoPancakeTopup={
                    topupInfo?.enable_waffo_pancake_topup
                  }
                />
              </div>

              <SubscriptionPlansCard
                key={subscriptionVersion}
                topupInfo={topupInfo}
                onAvailabilityChange={handleSubscriptionAvailabilityChange}
                userQuota={user?.quota}
                alipayLocked={alipay.locked}
                onAlipaySelect={(planId) => alipay.show({ plan_id: planId })}
                onPurchaseSuccess={async () => {
                  await fetchUser()
                }}
              />
            </div>

            <AffiliateRewardsCard
              user={user}
              affiliateLink={affiliateLink}
              onTransfer={() => setTransferDialogOpen(true)}
              complianceConfirmed={
                topupInfo?.payment_compliance_confirmed !== false
              }
              loading={affiliateLoading}
              commissionBasis={
                referral.isError ? undefined : referral.data?.commission_basis
              }
              referralLoading={referral.isPending}
              referralError={referral.error}
              onRetryReferral={() => void referral.refetch()}
              earningsSummary={
                <PurchaseEarningsSummary invitedCount={user?.aff_count} />
              }
              earningsActions={
                <PurchaseEarningsActions
                  onTransferred={() => void fetchUser()}
                />
              }
            />
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <AlipayDirectDialog payment={alipay} />
      {epayOpen && topupInfo && (
        <EpayRechargeDialog
          info={topupInfo}
          initialAmount={topupAmount}
          onOpenChange={setEpayOpen}
          onSuccess={() => {
            setEpayOpen(false)
            void fetchUser()
          }}
        />
      )}
      {checkout && (
        <PaymentConfirmDialog
          open={confirmDialogOpen}
          onOpenChange={setConfirmDialogOpen}
          onConfirm={handlePaymentConfirm}
          topupAmount={checkout.amount}
          paymentAmount={checkout.quote}
          paymentMethod={checkout.method}
          calculating={false}
          processing={processing || waffoProcessing || pancakeProcessing}
          discountRate={
            topupInfo?.discount?.[checkout.amount] || DEFAULT_DISCOUNT_RATE
          }
          usdExchangeRate={effectiveUsdExchangeRate}
        />
      )}

      <TransferDialog
        open={transferDialogOpen}
        onOpenChange={setTransferDialogOpen}
        onConfirm={handleTransfer}
        availableQuota={user?.aff_quota ?? 0}
        transferring={transferring}
      />

      <BillingHistoryDialog
        open={billingDialogOpen}
        onOpenChange={setBillingDialogOpen}
        onTrackAlipay={alipay.track}
      />

      <CreemConfirmDialog
        open={creemDialogOpen}
        onOpenChange={setCreemDialogOpen}
        onConfirm={handleCreemConfirm}
        product={selectedCreemProduct}
        processing={creemProcessing}
      />
    </>
  )
}
