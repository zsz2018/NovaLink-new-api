import {
  focusManager,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useEffect, useSyncExternalStore } from 'react'

import { useAuthStore } from '@/stores/auth-store'

import { getTicket, markTicketCompletionRead, ticketKeys } from '../api'
import type { TicketConversation, TicketView } from '../types'

const POLL_INTERVAL_MS = 5000
const isPageVisible = () => focusManager.isFocused()

export function useTicketConversation(view: TicketView, id: number) {
  const userId = useAuthStore((state) => state.auth.user?.id)
  const keys = ticketKeys(view, userId)
  const queryKey = keys.detail(id)
  const queryClient = useQueryClient()
  const current = useQuery({
    queryKey,
    enabled: userId !== undefined,
    gcTime: 0,
    retry: false,
    meta: { errorToast: false, errorPage: false },
    refetchInterval: POLL_INTERVAL_MS,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: 'always',
    queryFn: async ({ signal }): Promise<TicketConversation> => {
      const previous = queryClient.getQueryData<TicketConversation>(queryKey)
      if (!previous) return getTicket(view, id, signal)

      // Only advance using ordered GET results. A reply response can omit messages
      // committed by someone else just before ours.
      const cursor = previous.messages.at(-1)?.sequence
      if (!cursor) return getTicket(view, id, signal, undefined, true)
      // Bound catch-up to one server page per tick. The next tick continues
      // from the last message actually merged, even when more pages exist.
      const next = await getTicket(view, id, signal, { after: cursor }, true)
      const incoming = next.messages.filter(
        (message) => message.sequence > cursor
      )
      return {
        ...next,
        messages: incoming.length
          ? [...previous.messages, ...incoming]
          : previous.messages,
        has_more: previous.has_more,
      }
    },
  })

  const { refetch } = current
  useEffect(() => {
    if (userId === undefined) return
    const onFocus = () => {
      if (document.visibilityState === 'visible') {
        void refetch({ cancelRefetch: false })
      }
    }
    window.addEventListener('focus', onFocus)
    return () => window.removeEventListener('focus', onFocus)
  }, [refetch, userId])

  const visible = useSyncExternalStore(focusManager.subscribe, isPageVisible)
  const completionVersion =
    view === 'personal' && current.data?.ticket.status === 'completed'
      ? current.data.unread_completion_version
      : undefined
  const {
    mutate: acknowledgeCompletion,
    variables: lastAcknowledgment,
    isError: acknowledgmentFailed,
  } = useMutation({
    mutationFn: ({ version }: { version: number; fetchedAt: number }) =>
      markTicketCompletionRead(id, version),
    meta: { errorToast: false, errorPage: false },
    onSuccess: () => queryClient.invalidateQueries({ queryKey: keys.counts }),
  })
  const fetchedAt = current.dataUpdatedAt
  const shouldAcknowledge =
    completionVersion !== undefined &&
    (completionVersion !== lastAcknowledgment?.version ||
      (acknowledgmentFailed && fetchedAt > lastAcknowledgment.fetchedAt))
  useEffect(() => {
    // The visible drawer has rendered the completion. A failed acknowledgment
    // is retried after a fresh poll confirms it is still unread.
    if (visible && shouldAcknowledge) {
      acknowledgeCompletion({ version: completionVersion, fetchedAt })
    }
  }, [
    visible,
    shouldAcknowledge,
    completionVersion,
    fetchedAt,
    acknowledgeCompletion,
  ])

  const history = useInfiniteQuery({
    queryKey: [...queryKey, 'history'],
    enabled: false,
    initialPageParam: current.data?.messages[0]?.sequence ?? 0,
    queryFn: ({ signal, pageParam }) =>
      getTicket(view, id, signal, { before: pageParam }),
    getNextPageParam: (lastPage) =>
      lastPage.has_more ? lastPage.messages[0]?.sequence : undefined,
    meta: { errorToast: false, errorPage: false },
    gcTime: 0,
    retry: false,
  })

  return { current, history, queryKey }
}
