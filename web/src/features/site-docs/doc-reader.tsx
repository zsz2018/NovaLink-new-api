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
import { BookOpen, ListTree } from 'lucide-react'
import { useEffect, type MouseEvent, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Markdown } from '@/components/ui/markdown'
import { cn } from '@/lib/utils'

import { DocDirectory, DocNavSheet, DocOutline } from './doc-navigation'
import type { DocArticle, DocGroup } from './types'
import { sectionFromHash, useDocSections } from './use-doc-sections'

interface DocReaderProps {
  groups: DocGroup[]
  article?: DocArticle
  slug?: string
  articleFallback?: ReactNode
  search?: ReactNode
  preview?: boolean
  compact?: boolean
  outlineOpen?: boolean
  outlineId?: string
  onOutlineAvailableChange?: (available: boolean) => void
  previewAnchor?: string
  onSelect?: (slug: string, anchor?: string) => void
}

export function DocReader(props: DocReaderProps) {
  const { t } = useTranslation()
  const { article, compact, preview = false } = props
  const slug = props.slug ?? article?.slug ?? ''
  const page = `/docs/${encodeURIComponent(slug)}`
  const articleUrl = new URL(page, window.location.origin).href
  const { active, sections, codeBlocks, content, viewport, jump } =
    useDocSections(article?.body, slug, preview)
  useEffect(() => {
    if (preview && props.previewAnchor) jump(props.previewAnchor)
  }, [jump, preview, props.previewAnchor])

  const follow = (event: MouseEvent<HTMLDivElement>) => {
    if (
      event.defaultPrevented ||
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey
    ) {
      return
    }
    const link =
      event.target instanceof Element ? event.target.closest('a') : null
    if (
      !(link instanceof HTMLAnchorElement) ||
      !link.hasAttribute('href') ||
      link.hasAttribute('download') ||
      (link.target && link.target !== '_self')
    ) {
      return
    }
    const url = new URL(link.href)
    if (url.origin !== window.location.origin) return
    const anchor = sectionFromHash(url.hash)
    const pathname = url.pathname.replace(/\/$/, '')
    if (url.pathname === page && url.hash) {
      if (preview || window.location.hash === url.hash) {
        event.preventDefault()
        jump(anchor)
      }
      return
    }
    const selected = props.groups
      .flatMap((group) => group.articles)
      .find((doc) => `/docs/${encodeURIComponent(doc.slug)}` === pathname)
    if (selected && props.onSelect) {
      event.preventDefault()
      if (preview && viewport.current) viewport.current.scrollTop = 0
      props.onSelect(selected.slug, anchor)
    } else if (!preview && pathname === '/docs' && props.onSelect) {
      event.preventDefault()
      props.onSelect('')
    } else if (preview) {
      event.preventDefault()
      window.open(url.href, '_blank', 'noopener,noreferrer')
    }
  }

  const directory = (
    <DocDirectory groups={props.groups} slug={slug} preview={preview} />
  )
  const outline = (
    <DocOutline
      path={page}
      active={active}
      sections={sections}
      shareable={!preview}
    />
  )
  const hasOutline = Boolean(article && sections.length > 0)
  const { onOutlineAvailableChange } = props
  useEffect(() => {
    onOutlineAvailableChange?.(hasOutline)
  }, [hasOutline, onOutlineAvailableChange])
  return (
    <div
      ref={compact ? undefined : viewport}
      onClick={follow}
      className={cn(
        '@container/docs min-w-0',
        preview &&
          !compact &&
          'max-h-[calc(100dvh-6rem)] overflow-y-auto overscroll-contain px-3 py-4',
        compact && 'flex h-full min-h-0 overflow-hidden'
      )}
    >
      <div
        className={cn(
          'flex flex-wrap items-center gap-2',
          !compact && 'mb-5 @min-[64rem]/docs:hidden',
          compact && 'hidden'
        )}
      >
        {props.search && (
          <div className='w-full @min-[46rem]/docs:hidden'>{props.search}</div>
        )}
        {!compact && (
          <DocNavSheet
            side='left'
            title={t('Document directory')}
            icon={<BookOpen aria-hidden />}
            className='@min-[46rem]/docs:hidden'
          >
            {directory}
          </DocNavSheet>
        )}
        {hasOutline && !compact && (
          <DocNavSheet
            side='right'
            title={t('On this page')}
            icon={<ListTree aria-hidden />}
            className='@min-[64rem]/docs:hidden'
          >
            {outline}
          </DocNavSheet>
        )}
      </div>
      <div
        ref={compact ? viewport : undefined}
        className={cn(
          'mx-auto grid min-w-0 items-start gap-y-5',
          compact &&
            'h-full flex-1 content-start overflow-y-auto overscroll-contain px-3 py-4',
          !compact &&
            '@min-[46rem]/docs:grid-cols-[minmax(10rem,13rem)_minmax(0,1fr)] @min-[46rem]/docs:gap-x-8',
          !compact &&
            (!preview || hasOutline) &&
            '@min-[64rem]/docs:grid-cols-[minmax(10rem,14rem)_minmax(0,1fr)_minmax(9rem,13rem)]'
        )}
      >
        {!compact && (
          <aside
            className={cn(
              'hidden max-h-[calc(100dvh-7rem)] min-w-0 flex-col @min-[46rem]/docs:sticky @min-[46rem]/docs:flex',
              preview ? 'top-0' : 'top-20'
            )}
          >
            {props.search && <div className='mb-3'>{props.search}</div>}
            <h2 className='text-muted-foreground px-2 pb-3 text-xs font-semibold'>
              {t('Document directory')}
            </h2>
            <div className='min-h-0 overflow-y-auto overscroll-contain'>
              {directory}
            </div>
          </aside>
        )}
        <article
          className={cn('mx-auto w-full min-w-0', !compact && 'max-w-[52rem]')}
        >
          {article ? (
            <>
              <header className='mb-6 flex items-start justify-between gap-4 border-b pb-4'>
                <h1 className='text-foreground min-w-0 text-2xl font-semibold tracking-tight wrap-anywhere sm:text-3xl'>
                  {article.title}
                </h1>
                {!preview && (
                  <CopyButton
                    key={slug}
                    value={articleUrl}
                    aria-label={t('Copy article link')}
                  />
                )}
              </header>
              <div ref={content} key={slug}>
                <Markdown
                  baseUrl={articleUrl}
                  siteDocument
                  className='text-base leading-7 [&_h2]:scroll-mt-20 [&_h3]:scroll-mt-20 [&_h4]:scroll-mt-20 [&_pre]:relative [&_pre]:pe-12'
                >
                  {article.body}
                </Markdown>
              </div>
              {codeBlocks.map((block, index) =>
                createPortal(
                  <CopyButton
                    value={block.value}
                    aria-label={t('Copy code')}
                    size='sm'
                    className='bg-muted absolute end-1 top-1 size-7 p-0'
                  />,
                  block.element,
                  `code-${index}`
                )
              )}
            </>
          ) : (
            props.articleFallback
          )}
        </article>
        {!compact && hasOutline && (
          <aside
            className={cn(
              'hidden max-h-[calc(100dvh-7rem)] overflow-y-auto overscroll-contain @min-[64rem]/docs:sticky @min-[64rem]/docs:block',
              preview ? 'top-0' : 'top-20'
            )}
          >
            <h2 className='text-muted-foreground pb-3 text-xs font-semibold'>
              {t('On this page')}
            </h2>
            {outline}
          </aside>
        )}
      </div>
      {compact && hasOutline && (
        <aside
          id={props.outlineId}
          hidden={props.outlineOpen === false}
          className='w-[30%] max-w-52 shrink-0 overflow-y-auto overscroll-contain border-s px-2 py-4'
        >
          <h2 className='text-muted-foreground mb-2 text-xs font-semibold'>
            {t('On this page')}
          </h2>
          {outline}
        </aside>
      )}
    </div>
  )
}
