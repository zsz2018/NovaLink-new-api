import { useInfiniteQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { getReferralModeHistory } from '../api'

export function ReferralModeHistory() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const date = new Intl.DateTimeFormat(locale, {
    dateStyle: 'medium',
    timeStyle: 'medium',
  })
  const modeLabels = {
    off: t('Off'),
    purchase: t('Top-up commission'),
    consumption: t('Consumption commission'),
  }
  const query = useInfiniteQuery({
    queryKey: ['user-operations', 'config', 'referral-mode-history'],
    initialPageParam: undefined as number | undefined,
    queryFn: ({ pageParam, signal }) =>
      getReferralModeHistory(pageParam, signal),
    getNextPageParam: (page) => page.next_before_version,
    meta: { errorToast: false },
  })
  const items = query.data?.pages.flatMap((page) => page.items ?? []) ?? []
  const errorTitle = t('Unable to load referral mode history')
  const errorMessage = query.isError
    ? getServerErrorMessage(query.error)
    : undefined
  return (
    <section
      aria-label={t('Referral mode history')}
      className='min-w-0 space-y-2 [overflow-wrap:anywhere]'
    >
      <h3 className='text-sm font-medium'>{t('Referral mode history')}</h3>
      {query.isPending && <LoadingState className='min-h-24' />}
      {items.length === 0 && query.isSuccess && (
        <EmptyState className='min-h-24 p-3' title={t('No records')} />
      )}
      {items.length > 0 && (
        <ol className='divide-y rounded-lg border px-3'>
          {items.map((item) => (
            <li key={item.config_version} className='space-y-1 py-2 text-sm'>
              <p className='font-medium'>
                {t('{{from}} → {{to}}', {
                  from: modeLabels[item.from_mode],
                  to: modeLabels[item.to_mode],
                })}
              </p>
              <p className='text-muted-foreground flex flex-wrap gap-x-2'>
                <time
                  dateTime={new Date(item.effective_at * 1000).toISOString()}
                >
                  {date.format(item.effective_at * 1000)}
                </time>
                <span>
                  {t('Policy version {{version}}', {
                    version: formatNumber(item.config_version, locale),
                  })}
                </span>
              </p>
              {item.actor_name ? (
                <p>{item.actor_name}</p>
              ) : (
                item.actor_id != null &&
                item.actor_id > 0 && (
                  <p>
                    {t('Operator ID {{id}}', {
                      id: formatNumber(item.actor_id, locale),
                    })}
                  </p>
                )
              )}
            </li>
          ))}
        </ol>
      )}
      {query.isError && (
        <ErrorState
          className='min-h-24 p-3'
          title={errorTitle}
          description={errorMessage === errorTitle ? undefined : errorMessage}
          onRetry={() =>
            void (query.isFetchNextPageError
              ? query.fetchNextPage()
              : query.refetch())
          }
        />
      )}
      {query.hasNextPage && !query.isFetchNextPageError && (
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={query.isFetching}
          onClick={() => void query.fetchNextPage()}
        >
          {query.isFetchingNextPage ? t('Loading...') : t('Load more changes')}
        </Button>
      )}
    </section>
  )
}
