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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation } from '@tanstack/react-query'
import { ExternalLink, Maximize2, PanelRight } from 'lucide-react'
import { type Ref, useId, useImperativeHandle, useState } from 'react'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { CodeBlockEditor } from '@/components/ai-elements/code-block'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import {
  ResizableHandle,
  ResizablePanel,
  ResizablePanelGroup,
} from '@/components/ui/resizable'
import { useMediaQuery } from '@/hooks/use-media-query'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessage,
  getServerErrorStatus,
} from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import {
  createArticle,
  fetchAdminArticle,
  saveArticle,
  unpublishArticle,
} from '../api'
import { DocReader } from '../doc-reader'
import type { AdminArticle, AdminGroup, DocArticle } from '../types'
import { useDocumentNavigationGuard } from './navigation-guard'
import { PagePreview } from './page-preview'

export type EditorActions = { leave: (action: () => void) => void }

const schema = z.object({
  title: z
    .string()
    .trim()
    .min(1, 'Enter a document title')
    .refine(
      (value) => [...value].length <= 200,
      'Titles can contain up to 200 characters'
    ),
  slug: z
    .string()
    .max(96, 'Document addresses can contain up to 96 characters')
    .regex(
      /^[a-z0-9]+(?:-[a-z0-9]+)*$/,
      'Use lowercase letters, numbers and single hyphens'
    ),
  body: z
    .string()
    .refine(
      (value) => new TextEncoder().encode(value).length <= 1024 * 1024,
      'Document content cannot exceed 1 MiB'
    ),
})
type Fields = z.infer<typeof schema>
function fields(article?: AdminArticle): Fields {
  return {
    title: article?.title ?? '',
    slug: article?.slug ?? '',
    body: article?.body ?? '',
  }
}

export function ArticleEditor({
  ref,
  ...props
}: {
  initial?: AdminArticle
  groupId: string
  onGroupChange: (groupId: string) => void
  groups: AdminGroup[]
  ref: Ref<EditorActions>
  onSaved: (article: AdminArticle) => void
}) {
  const { t } = useTranslation()
  const [saved, setSaved] = useState(props.initial)
  const [preview, setPreview] = useState(false)
  const isSplitView = useMediaQuery('(min-width: 80rem)')
  const [mobilePreview, setMobilePreview] = useState(false)
  const [outlineOpen, setOutlineOpen] = useState(true)
  const [hasOutline, setHasOutline] = useState(false)
  const outlineId = useId()
  const [confirm, setConfirm] = useState<'unpublish' | 'reload' | null>(null)
  const [conflict, setConflict] = useState(false)
  const form = useForm<Fields>({
    resolver: zodResolver(schema),
    defaultValues: fields(props.initial),
  })
  const [title, slug, body] = useWatch({
    control: form.control,
    name: ['title', 'slug', 'body'],
  })
  const { errors, isDirty } = form.formState
  const draft: DocArticle = {
    id: saved?.id ?? 0,
    title: title || t('Untitled document'),
    slug: slug || 'preview',
    body,
  }
  const selectedGroup = props.groups.find((group) => group.id === props.groupId)
  const online = saved?.status === 'published' || saved?.status === 'modified'
  const address = `/docs/${encodeURIComponent(slug || '')}`
  const write = useMutation({
    mutationFn: async (input: Fields & { publish: boolean }) =>
      saved
        ? saveArticle(saved.id, { ...input, version: saved.version })
        : createArticle({ ...input, group_id: props.groupId }),
    onSuccess(article) {
      setSaved(article)
      form.reset(fields(article))
      setConflict(false)
      props.onSaved(article)
    },
    onError(error) {
      const message = getServerErrorMessage(error)
      if (message === t('This document address is already in use')) {
        form.setError('slug', {
          message: 'This document address is already in use',
        })
      } else {
        setConflict(getServerErrorStatus(error) === 409)
        handleServerError(error)
      }
    },
  })
  const unpublish = useMutation({
    mutationFn: (article: AdminArticle) =>
      unpublishArticle(article.id, article.version),
    onSuccess(article) {
      setSaved(article)
      setConfirm(null)
      setConflict(false)
      props.onSaved(article)
    },
    onError(error) {
      setConfirm(null)
      setConflict(getServerErrorStatus(error) === 409)
      handleServerError(error)
    },
  })
  const reload = useMutation({
    mutationFn: fetchAdminArticle,
    onSuccess(article) {
      form.reset(fields(article))
      setSaved(article)
      setConflict(false)
      setConfirm(null)
      props.onSaved(article)
    },
    onError: (error) => handleServerError(error),
  })
  const busy = write.isPending || unpublish.isPending || reload.isPending
  async function persist(publish: boolean) {
    if (!saved && !selectedGroup) {
      form.setError('root', { message: 'Select a group' })
      return false
    }
    let committed = false
    await form.handleSubmit(async (values) => {
      if (publish && !values.body.trim()) {
        form.setError('body', {
          message: 'Enter document content before publishing',
        })
        return
      }
      try {
        await write.mutateAsync({ ...values, publish })
        committed = true
      } catch {
        /* mutation displays the error, retain the fields */
      }
    })()
    return committed
  }
  const guard = useDocumentNavigationGuard(
    isDirty,
    busy,
    () => persist(false),
    () => form.reset(fields(saved))
  )
  useImperativeHandle(ref, () => ({ leave: guard.request }))

  const editorPane = (
    <div className='flex h-full min-h-0 min-w-0 flex-col'>
      <Controller
        name='body'
        control={form.control}
        render={({ field }) => (
          <CodeBlockEditor
            ariaLabel={t('Markdown content')}
            language='markdown'
            title={t('Markdown content')}
            autoFocus={false}
            value={field.value}
            rows='fill'
            onChange={field.onChange}
          />
        )}
      />
      {errors.body?.message && (
        <p className='text-destructive text-sm' role='alert'>
          {t(errors.body.message)}
        </p>
      )}
    </div>
  )
  const previewPane = (
    <div
      className='h-full min-h-0 min-w-0 overflow-hidden rounded-lg border'
      aria-label={t('Live preview')}
    >
      <DocReader
        article={draft}
        groups={[]}
        compact
        preview
        outlineId={outlineId}
        outlineOpen={outlineOpen}
        onOutlineAvailableChange={setHasOutline}
      />
    </div>
  )

  return (
    <>
      <div
        inert={busy}
        aria-busy={busy}
        className='flex min-h-64 min-w-0 flex-1 flex-col gap-3 lg:contents'
      >
        <div className='flex flex-wrap items-end gap-3 lg:col-start-2 lg:row-start-1 lg:self-end'>
          {!saved && (
            <div className='space-y-1'>
              <Label htmlFor='site-doc-group'>{t('Group')}</Label>
              <NativeSelect
                id='site-doc-group'
                value={selectedGroup?.id || ''}
                aria-invalid={Boolean(errors.root)}
                onChange={(event) => {
                  props.onGroupChange(event.target.value)
                  form.clearErrors('root')
                }}
              >
                {!selectedGroup && (
                  <NativeSelectOption value='' disabled>
                    {t('Select a group')}
                  </NativeSelectOption>
                )}
                {props.groups.map((group) => (
                  <NativeSelectOption key={group.id} value={group.id}>
                    {group.title}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              {errors.root?.message && (
                <p className='text-destructive text-sm' role='alert'>
                  {t(errors.root.message)}
                </p>
              )}
            </div>
          )}
          <div className='min-w-48 flex-1 space-y-1'>
            <Label htmlFor='site-doc-title'>{t('Document title')}</Label>
            <Input
              id='site-doc-title'
              {...form.register('title')}
              aria-invalid={Boolean(errors.title)}
            />
            {errors.title?.message && (
              <p className='text-destructive text-sm' role='alert'>
                {t(errors.title.message)}
              </p>
            )}
          </div>
          <div className='min-w-48 flex-1 space-y-1'>
            <Label htmlFor='site-doc-slug'>{t('Document address')}</Label>
            <div className='flex items-center gap-1'>
              <span className='text-muted-foreground text-sm'>/docs/</span>
              <Input
                id='site-doc-slug'
                {...form.register('slug')}
                readOnly={saved?.slug_locked}
                aria-invalid={Boolean(errors.slug)}
              />
            </div>
            {errors.slug?.message && (
              <p className='text-destructive text-sm' role='alert'>
                {t(errors.slug.message)}
              </p>
            )}
          </div>
          <div className='flex max-w-full flex-wrap items-center gap-2'>
            {online && (
              <CopyButton
                value={new URL(address, window.location.origin).href}
                tooltip={t('Copy document link')}
              />
            )}
            <Button
              variant='outline'
              disabled={!isDirty || conflict}
              onClick={() => void persist(false)}
            >
              {t('Save draft')}
            </Button>
            <Button
              disabled={conflict || (saved?.status === 'published' && !isDirty)}
              onClick={() => void persist(true)}
            >
              {t('Publish document')}
            </Button>
            <Button variant='outline' onClick={() => setPreview(true)}>
              <Maximize2 />
              {t('Full page preview')}
            </Button>
            {online && (
              <>
                <Button
                  variant='ghost'
                  size='sm'
                  render={
                    <a
                      href={address}
                      target='_blank'
                      rel='noopener noreferrer'
                    />
                  }
                >
                  <ExternalLink />
                  {t('View published document')}
                </Button>
                <Button
                  variant='ghost'
                  size='sm'
                  onClick={() => setConfirm('unpublish')}
                >
                  {t('Unpublish')}
                </Button>
              </>
            )}
            <Button
              variant='outline'
              size='icon'
              className={cn(!mobilePreview && 'hidden xl:inline-flex')}
              title={t('On this page')}
              aria-label={t('On this page')}
              aria-expanded={hasOutline && outlineOpen}
              aria-controls={hasOutline ? outlineId : undefined}
              disabled={!hasOutline}
              onClick={() => setOutlineOpen((open) => !open)}
            >
              <PanelRight aria-hidden />
            </Button>
            {isDirty && (
              <span className='text-muted-foreground text-xs' role='status'>
                {t('Unsaved changes')}
              </span>
            )}
          </div>
        </div>
        <div
          className={cn(
            'flex flex-col gap-3 lg:col-start-2 lg:row-start-2 lg:pt-3',
            !conflict && 'xl:hidden'
          )}
        >
          {conflict && (
            <div
              role='alert'
              className='flex flex-wrap items-center gap-2 rounded-lg border p-2 text-sm'
            >
              {t(
                'This document has changed. Copy your edits or reload the latest version.'
              )}
              <CopyButton value={body} tooltip={t('Copy Markdown')} />
              <Button
                variant='outline'
                size='sm'
                onClick={() => setConfirm('reload')}
              >
                {t('Reload latest version')}
              </Button>
            </div>
          )}
          <div className='flex gap-2 xl:hidden'>
            <Button
              size='sm'
              variant={mobilePreview ? 'ghost' : 'secondary'}
              aria-pressed={!mobilePreview}
              onClick={() => setMobilePreview(false)}
            >
              {t('Edit')}
            </Button>
            <Button
              size='sm'
              variant={mobilePreview ? 'secondary' : 'ghost'}
              aria-pressed={mobilePreview}
              onClick={() => setMobilePreview(true)}
            >
              {t('Preview')}
            </Button>
          </div>
        </div>
        <div className='grid min-h-40 min-w-0 flex-1 grid-cols-[minmax(0,1fr)] grid-rows-[minmax(0,1fr)] lg:col-start-(--docs-pane-start) lg:col-end-3 lg:row-start-3 lg:mt-3 lg:min-h-0'>
          {isSplitView ? (
            <ResizablePanelGroup orientation='horizontal'>
              <ResizablePanel defaultSize='50%' minSize='25%'>
                {editorPane}
              </ResizablePanel>
              <ResizableHandle
                withHandle
                className='hover:bg-muted focus-visible:bg-muted w-1.5 bg-transparent'
                aria-label={t('Drag to resize')}
                title={t('Drag to resize')}
              />
              <ResizablePanel defaultSize='50%' minSize='25%'>
                {previewPane}
              </ResizablePanel>
            </ResizablePanelGroup>
          ) : (
            <>
              <div hidden={mobilePreview} className='min-h-0 min-w-0'>
                {editorPane}
              </div>
              <div hidden={!mobilePreview} className='min-h-0 min-w-0'>
                {previewPane}
              </div>
            </>
          )}
        </div>
      </div>
      {preview && (
        <PagePreview
          article={draft}
          groups={props.groups}
          groupId={props.groupId}
          onClose={() => setPreview(false)}
        />
      )}
      <ConfirmDialog
        open={Boolean(confirm)}
        onOpenChange={(open) => {
          if (!open) setConfirm(null)
        }}
        title={
          confirm === 'reload'
            ? t('Reload latest version')
            : t('Unpublish document')
        }
        desc={
          confirm === 'reload'
            ? t('Discard your unsaved changes and load the latest version?')
            : t('Visitors will no longer be able to open this document.')
        }
        destructive
        isLoading={busy}
        handleConfirm={() => {
          if (!saved) return
          if (confirm === 'reload') reload.mutate(saved.id)
          else unpublish.mutate(saved)
        }}
      />
      {guard.dialog}
    </>
  )
}
