import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'

import { api } from '@/lib/api'

import {
  ALIPAY_USER_PATH,
  getAlipayOrder,
  isLiveAlipayOrder,
  quoteAlipay,
  requireAlipayData,
  type AlipayOrder,
  type AlipayRequest,
  type AlipayTarget,
} from '../alipay-direct-api'
import type { ApiResponse } from '../types'

export function useAlipayDirect(
  returnTrade: string | undefined,
  onComplete: () => void,
  userId?: number
) {
  const storageKey = userId ? `alipay-direct-order:${userId}` : undefined
  const client = useQueryClient()
  const [open, setOpen] = useState(!!returnTrade)
  const [target, setTarget] = useState<AlipayTarget>()
  const [attempt, setAttempt] = useState<AlipayRequest>()
  const [checkout, setCheckout] = useState<AlipayOrder>()
  const [lookupTrade, setLookupTrade] = useState(() => {
    if (returnTrade) return returnTrade
    try {
      const stored = storageKey && sessionStorage.getItem(storageKey)
      return stored && /^[A-Za-z0-9_-]{1,64}$/.test(stored) ? stored : undefined
    } catch {
      return undefined
    }
  })
  const lockedSubmit = useRef(false)
  const completedTrade = useRef<string>(undefined)
  const trade = checkout?.trade_no ?? lookupTrade
  const statusKey = ['alipay-direct-order', trade] as const
  const status = useQuery({
    queryKey: statusKey,
    queryFn: () => {
      if (!trade) throw new Error('Missing Alipay order')
      return getAlipayOrder(ALIPAY_USER_PATH, trade)
    },
    enabled: !!trade,
    gcTime: 0,
    refetchInterval: (query) => {
      const current = query.state.data?.status ?? checkout?.status
      return current === 'pending' || current === 'paid' ? 4000 : false
    },
    retry: false,
    meta: { errorToast: false },
  })
  const order = status.data || checkout
  const locked = !!(attempt || trade) && isLiveAlipayOrder(order?.status)
  const quote = useQuery({
    queryKey: ['alipay-direct-quote', target],
    queryFn: () => {
      if (!target) throw new Error('Missing Alipay checkout target')
      return quoteAlipay(target)
    },
    enabled: open && !!target && !attempt && !trade,
    gcTime: 0,
    retry: false,
    meta: { errorToast: false },
  })
  const start = useMutation({
    mutationFn: async (request: AlipayRequest) => {
      const response = await api.post<
        ApiResponse<AlipayOrder> & { order_created?: boolean }
      >(`${ALIPAY_USER_PATH}/pay`, request)
      if (
        response.data.success === false &&
        response.data.order_created === false
      ) {
        setAttempt(undefined)
        void client.invalidateQueries({
          queryKey: ['alipay-direct-quote', target],
        })
      }
      return requireAlipayData(response.data)
    },
    onSuccess: (data) => {
      setCheckout(data)
      const { trade_no, status, amount_fen, mode, expires_at } = data
      client.setQueryData(['alipay-direct-order', trade_no], {
        trade_no,
        status,
        amount_fen,
        mode,
        expires_at,
      })
    },
    meta: { errorToast: false },
    onSettled: () => {
      lockedSubmit.current = false
    },
  })
  const resume = useMutation({
    meta: { errorToast: false },
    mutationFn: async () => {
      if (!trade) throw new Error('Missing Alipay order')
      const response = await api.post<ApiResponse<AlipayOrder>>(
        `${ALIPAY_USER_PATH}/orders/${encodeURIComponent(trade)}/checkout`
      )
      return requireAlipayData(response.data)
    },
    onSuccess: async (data) => {
      await client.cancelQueries({
        queryKey: ['alipay-direct-order', data.trade_no],
        exact: true,
      })
      setCheckout(data)
      const { trade_no, status, amount_fen, mode, expires_at } = data
      client.setQueryData(['alipay-direct-order', trade_no], {
        trade_no,
        status,
        amount_fen,
        mode,
        expires_at,
      })
    },
  })
  const refresh = useMutation({
    meta: { errorToast: false },
    mutationFn: () => {
      if (!trade) throw new Error('Missing Alipay order')
      return getAlipayOrder(ALIPAY_USER_PATH, trade, true)
    },
    onSuccess: async (data) => {
      await client.cancelQueries({
        queryKey: ['alipay-direct-order', data.trade_no],
        exact: true,
      })
      client.setQueryData(['alipay-direct-order', data.trade_no], data)
    },
  })

  useEffect(() => {
    if (!storageKey || !trade || !order) return
    try {
      if (isLiveAlipayOrder(order.status)) {
        sessionStorage.setItem(storageKey, trade)
      } else if (sessionStorage.getItem(storageKey) === trade) {
        sessionStorage.removeItem(storageKey)
      }
    } catch {
      /* Storage may be disabled. Wallet orders remain in billing history. */
    }
  }, [storageKey, trade, order])

  function track(tradeNo: string) {
    if (!locked && tradeNo !== trade) {
      setTarget(undefined)
      setCheckout(undefined)
      setAttempt(undefined)
      setLookupTrade(tradeNo)
      start.reset()
      refresh.reset()
      resume.reset()
    }
    setOpen(true)
  }

  useEffect(() => {
    if (
      order?.status === 'complete' &&
      completedTrade.current !== order.trade_no
    ) {
      completedTrade.current = order.trade_no
      onComplete()
    }
  }, [onComplete, order])

  function show(next?: AlipayTarget) {
    if (!locked && next) {
      void client.removeQueries({ queryKey: ['alipay-direct-quote'] })
      setTarget(next)
      setLookupTrade(undefined)
      setCheckout(undefined)
      setAttempt(undefined)
      start.reset()
      refresh.reset()
      resume.reset()
    }
    setOpen(true)
  }

  function confirm() {
    if (lockedSubmit.current || (trade && !locked)) return
    let request = attempt
    if (!request) {
      if (
        !target ||
        quote.isFetching ||
        !quote.isSuccess ||
        quote.data.currency !== 'CNY' ||
        !Number.isSafeInteger(quote.data.amount_fen) ||
        quote.data.amount_fen <= 0
      ) {
        return
      }
      request = {
        ...target,
        request_id: crypto.randomUUID(),
        amount_fen: quote.data.amount_fen,
        prefer_page: window.matchMedia('(pointer: coarse)').matches,
      }
      setAttempt(request)
    }
    lockedSubmit.current = true
    start.mutate(request)
  }

  return {
    open,
    setOpen,
    show,
    track,
    locked,
    confirm,
    attempt,
    checkout,
    order,
    trade,
    status,
    quote,
    start,
    refresh,
    resume,
  }
}
