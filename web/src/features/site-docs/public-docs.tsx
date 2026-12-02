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
import { Link, Navigate, useNavigate } from '@tanstack/react-router'
import { isAxiosError } from 'axios'
import { BookOpen } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { PublicLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Search } from '@/components/search'
import { buttonVariants } from '@/components/ui/button'
import { SearchProvider } from '@/context/search-provider'

import { fetchPublicArticle, fetchPublicDirectory } from './api'
import { DocReader } from './doc-reader'
import { DocSearch } from './doc-search'

export function PublicDocs(props: { slug?: string } = {}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const slug = props.slug ?? ''
  const directory = useQuery({
    queryKey: ['site-docs', 'public', 'directory'],
    queryFn: fetchPublicDirectory,
    meta: { errorToast: false },
  })
  const article = useQuery({
    queryKey: ['site-docs', 'public', 'article', slug],
    queryFn: () => fetchPublicArticle(slug),
    enabled: Boolean(slug),
    retry: (attempt, error) =>
      !(isAxiosError(error) && error.response?.status === 404) && attempt < 1,
    meta: { errorToast: false },
  })

  let content
  if (isAxiosError(article.error) && article.error.response?.status === 404) {
    content = (
      <EmptyState
        icon={BookOpen}
        title={t('Document unavailable')}
        action={
          <Link to='/docs' className={buttonVariants({ variant: 'outline' })}>
            {t('Back to documentation')}
          </Link>
        }
      />
    )
  } else if (directory.isError || article.isError) {
    content = (
      <ErrorState
        title={t('Could not load documentation')}
        onRetry={() => {
          if (directory.isError) void directory.refetch()
          if (article.isError) void article.refetch()
        }}
      />
    )
  } else if (!directory.data || (slug && !article.data)) {
    content = <LoadingState />
  } else if (!slug) {
    const first = directory.data.groups.find(
      (group) => group.articles.length > 0
    )?.articles[0]
    if (first) {
      return <Navigate to='/docs/$slug' params={{ slug: first.slug }} replace />
    }
    content = <EmptyState icon={BookOpen} title={t('No documents yet')} />
  }

  const selectArticle = (nextSlug: string, anchor?: string) => {
    if (!nextSlug) {
      void navigate({ to: '/docs' })
      return
    }
    void navigate({
      to: '/docs/$slug',
      params: { slug: nextSlug },
      hash: anchor || undefined,
    })
  }
  const groups = directory.data?.groups
  const searchLabel = t('Search documents')

  return (
    <PublicLayout showMainContainer={false}>
      <main className='mx-auto w-full max-w-[94rem] px-4 pt-20 pb-16 sm:px-6 lg:px-10 lg:pt-24'>
        {slug && groups ? (
          <SearchProvider>
            <DocReader
              groups={groups}
              slug={slug}
              article={content ? undefined : article.data}
              articleFallback={content}
              onSelect={selectArticle}
              search={
                <Search
                  className='w-full rounded-full sm:w-full lg:w-full xl:w-full [&>span]:truncate'
                  placeholder={searchLabel}
                  shortcutModifier={
                    /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘' : 'Ctrl'
                  }
                />
              }
            />
            <DocSearch groups={groups} onSelect={selectArticle} />
          </SearchProvider>
        ) : (
          content
        )}
      </main>
    </PublicLayout>
  )
}
