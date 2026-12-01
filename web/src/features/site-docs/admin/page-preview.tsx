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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'

import { fetchPublicArticle, fetchPublicDirectory } from '../api'
import { DocReader } from '../doc-reader'
import type { AdminGroup, DocArticle, DocGroup, DocSummary } from '../types'

export function PagePreview(props: {
  article: DocArticle
  groups: AdminGroup[]
  groupId: string
  onClose: () => void
}) {
  const { t } = useTranslation()
  const [{ slug, anchor }, setTarget] = useState({
    slug: props.article.slug,
    anchor: '',
  })
  const published = useQuery({
    queryKey: ['site-docs', 'public', 'preview-directory'],
    queryFn: fetchPublicDirectory,
  })
  const other = useQuery({
    queryKey: ['site-docs', 'public', 'preview-article', slug],
    queryFn: () => fetchPublicArticle(slug),
    enabled: slug !== props.article.slug,
  })
  const live = new Map(
    published.data?.groups.flatMap((g) =>
      g.articles.map((a) => [a.id, a] as const)
    )
  )
  const groups: DocGroup[] = props.groups
    .map((group) => {
      const articles: DocSummary[] = []
      for (const item of group.articles) {
        const entry =
          item.id === props.article.id ? props.article : live.get(item.id)
        if (entry) articles.push(entry)
      }
      if (!props.article.id && group.id === props.groupId) {
        articles.push(props.article)
      }
      return { ...group, articles }
    })
    .filter((group) => group.articles.length > 0)
  const shown = slug === props.article.slug ? props.article : other.data
  let content = <LoadingState />
  if (published.isError) {
    content = <ErrorState onRetry={() => void published.refetch()} />
  } else if (other.isError && slug !== props.article.slug) {
    content = <ErrorState onRetry={() => void other.refetch()} />
  } else if (published.data && shown) {
    content = (
      <DocReader
        groups={groups}
        article={shown}
        preview
        previewAnchor={anchor}
        onSelect={(slug, anchor = '') => setTarget({ slug, anchor })}
      />
    )
  }
  return (
    <Dialog
      open
      title={t('Full page preview')}
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      contentClassName='inset-0 m-0 h-dvh max-h-dvh w-screen max-w-none translate-0 rounded-none sm:max-w-none'
      contentHeight='100%'
    >
      {content}
    </Dialog>
  )
}
