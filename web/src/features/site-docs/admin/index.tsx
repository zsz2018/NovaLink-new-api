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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { BookOpen, PanelLeft, Plus, Settings2 } from 'lucide-react'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { Main } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import { fetchAdminDirectory, fetchAdminArticle } from '../api'
import type { AdminArticle } from '../types'
import { ArticleEditor, type EditorActions } from './article-editor'
import { DirectoryEditor } from './directory-editor'
import { directoryKey } from './query-keys'

type Selection = { groupId: string; id: number; key: number }

export function SiteDocsAdmin() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const directory = useQuery({
    queryKey: directoryKey,
    queryFn: fetchAdminDirectory,
  })
  const [selection, setSelection] = useState<Selection | null>(null)
  const [managing, setManaging] = useState<'add' | 'edit' | null>(null)
  const [open, setOpen] = useState(true)
  const editor = useRef<EditorActions | null>(null)
  const revision = useRef(0)
  const originalGroup =
    selection &&
    directory.data?.groups.find((group) =>
      group.articles.some((a) => a.id === selection.id)
    )
  const groupId = originalGroup?.id ?? selection?.groupId ?? ''
  const id = selection?.id ?? 0
  const article = useQuery({
    queryKey: ['site-docs', 'admin', 'article', id],
    queryFn: () => fetchAdminArticle(id),
    enabled: Boolean(id),
  })
  const labels = {
    draft: t('Draft'),
    modified: t('Unpublished changes'),
    published: t('Published'),
    unpublished: t('Unpublished'),
  }
  function leave(action: () => void) {
    if (editor.current) editor.current.leave(action)
    else action()
  }
  function select(nextId: number, nextGroup: string) {
    if (nextId && nextId === id) return
    leave(() => {
      setSelection({ id: nextId, groupId: nextGroup, key: ++revision.current })
    })
  }
  function stored(result: AdminArticle) {
    client.setQueryData(['site-docs', 'admin', 'article', result.id], result)
    if (selection && !selection.id) {
      setSelection({ ...selection, id: result.id })
    }
    void client.invalidateQueries({ queryKey: directoryKey })
    void client.invalidateQueries({ queryKey: ['site-docs', 'public'] })
  }
  if (!directory.data) {
    return directory.isPending ? (
      <LoadingState />
    ) : (
      <ErrorState onRetry={() => void directory.refetch()} />
    )
  }
  const groups = directory.data.groups
  const manage = () => setManaging('edit')
  let content = (
    <EmptyState
      icon={BookOpen}
      title={
        groups.length
          ? t('Select or create a document')
          : t('Create your first document group')
      }
      bordered
      action={
        !groups.length && (
          <Button variant='outline' onClick={() => setManaging('add')}>
            <Plus />
            {t('Add group')}
          </Button>
        )
      }
    />
  )
  if (id && !article.data) {
    content = article.isError ? (
      <ErrorState onRetry={() => void article.refetch()} />
    ) : (
      <LoadingState />
    )
  }
  return (
    <Main
      className={cn(
        'gap-3 overflow-y-auto p-3 sm:p-4 lg:grid lg:grid-cols-[14rem_minmax(0,1fr)] lg:grid-rows-[auto_auto_minmax(10rem,1fr)] lg:gap-y-0',
        open ? 'lg:[--docs-pane-start:2]' : 'lg:[--docs-pane-start:1]'
      )}
    >
      <header className='flex shrink-0 flex-col gap-1 lg:col-start-1 lg:row-start-1 lg:self-end'>
        <h2 className='text-base font-bold tracking-tight sm:text-lg'>
          {t('Site documents')}
        </h2>
        <div className='flex flex-wrap gap-2'>
          <Button
            variant='outline'
            size='sm'
            className='lg:h-8'
            aria-expanded={open}
            aria-controls='site-docs-admin-directory'
            onClick={() => setOpen(!open)}
          >
            <PanelLeft />
            {t('Document directory')}
          </Button>
          <Button
            variant='outline'
            size='sm'
            className='lg:h-8'
            onClick={manage}
          >
            <Settings2 />
            {t('Manage document directory')}
          </Button>
        </div>
      </header>
      {open && (
        <nav
          id='site-docs-admin-directory'
          aria-label={t('Document directory')}
          className='max-h-[25dvh] min-h-0 space-y-4 overflow-y-auto overscroll-contain rounded-lg border p-2 lg:col-start-1 lg:row-start-3 lg:mt-3 lg:max-h-none'
        >
          {groups.map((group) => (
            <section key={group.id}>
              <div className='flex items-center justify-between gap-1 px-1'>
                <span
                  className='min-w-0 truncate font-medium'
                  title={group.title}
                >
                  {group.title}
                </span>
                <Button
                  variant='ghost'
                  size='icon-sm'
                  aria-label={t('New document in {{group}}', {
                    group: group.title,
                  })}
                  title={t('New document')}
                  onClick={() => select(0, group.id)}
                >
                  <Plus />
                </Button>
              </div>
              {group.articles.map((item) => (
                <Button
                  key={item.id}
                  variant={item.id === id ? 'secondary' : 'ghost'}
                  className='w-full justify-start gap-1 px-1'
                  aria-current={item.id === id ? 'page' : undefined}
                  onClick={() => select(item.id, group.id)}
                >
                  <span
                    className='min-w-0 flex-1 truncate text-start'
                    title={item.title}
                  >
                    {item.title}
                  </span>
                  <Badge variant='outline' className='text-[10px]'>
                    {labels[item.status]}
                  </Badge>
                </Button>
              ))}
            </section>
          ))}
        </nav>
      )}
      {selection && (!id || article.data) ? (
        <ArticleEditor
          key={selection.key}
          ref={editor}
          initial={id ? article.data : undefined}
          groupId={groupId}
          onGroupChange={(groupId) => setSelection({ ...selection, groupId })}
          groups={groups}
          onSaved={stored}
        />
      ) : (
        <div className='min-h-0 min-w-0 overflow-y-auto lg:col-start-(--docs-pane-start) lg:col-end-3 lg:row-start-3 lg:mt-3'>
          {content}
        </div>
      )}
      {managing && (
        <DirectoryEditor
          initial={directory.data}
          addGroup={managing === 'add'}
          onClose={() => setManaging(null)}
        />
      )}
    </Main>
  )
}
