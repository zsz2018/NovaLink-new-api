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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowDown, ArrowUp, Plus, Trash2 } from 'lucide-react'
import { customAlphabet } from 'nanoid'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorStatus } from '@/lib/server-error-message'

import { fetchAdminDirectory, saveDirectory } from '../api'
import type { AdminDirectory, AdminGroup } from '../types'
import { useDocumentNavigationGuard } from './navigation-guard'
import { directoryKey } from './query-keys'

const newGroupId = customAlphabet('0123456789abcdef', 32)

function validTitle(title: string) {
  return title.trim().length > 0 && [...title.trim()].length <= 200
}

function move<T>(items: T[], index: number, offset: number) {
  const result = [...items]
  ;[result[index], result[index + offset]] = [
    result[index + offset],
    result[index],
  ]
  return result
}

function Reorder(props: {
  title: string
  index: number
  length: number
  onMove: (offset: number) => void
}) {
  const { t } = useTranslation()
  return (
    <>
      <Button
        variant='ghost'
        size='icon-sm'
        aria-label={t('Move {{title}} up', { title: props.title })}
        disabled={props.index === 0}
        onClick={() => props.onMove(-1)}
      >
        <ArrowUp />
      </Button>
      <Button
        variant='ghost'
        size='icon-sm'
        aria-label={t('Move {{title}} down', { title: props.title })}
        disabled={props.index === props.length - 1}
        onClick={() => props.onMove(1)}
      >
        <ArrowDown />
      </Button>
    </>
  )
}

export function DirectoryEditor(props: {
  initial: AdminDirectory
  addGroup: boolean
  onClose: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [baseline, setBaseline] = useState(props.initial)
  const [groups, setGroups] = useState(() =>
    props.addGroup
      ? [...props.initial.groups, { id: newGroupId(), title: '', articles: [] }]
      : props.initial.groups
  )
  const [reload, setReload] = useState(false)
  const [invalid, setInvalid] = useState(false)
  const [conflict, setConflict] = useState(false)
  const save = useMutation({
    mutationFn: saveDirectory,
    onSuccess(result) {
      setBaseline(result)
      setGroups(result.groups)
      client.setQueryData(directoryKey, result)
      void client.invalidateQueries({ queryKey: ['site-docs', 'public'] })
    },
    onError(error) {
      setConflict(getServerErrorStatus(error) === 409)
      handleServerError(error)
    },
  })
  const reloadLatest = useMutation({
    mutationFn: fetchAdminDirectory,
    onSuccess(result) {
      setBaseline(result)
      setGroups(result.groups)
      setReload(false)
      setConflict(false)
      setInvalid(false)
      client.setQueryData(directoryKey, result)
    },
    onError: (error) => handleServerError(error),
  })
  const dirty = JSON.stringify(groups) !== JSON.stringify(baseline.groups)
  const busy = save.isPending || reloadLatest.isPending
  async function persist() {
    if (!dirty) return true
    if (groups.some((group) => !validTitle(group.title))) {
      setInvalid(true)
      return false
    }
    try {
      await save.mutateAsync({
        revision: baseline.revision,
        groups: groups.map((group) => ({
          id: group.id,
          title: group.title.trim(),
          article_ids: group.articles.map((a) => a.id),
        })),
      })
      return true
    } catch {
      return false
    }
  }
  const guard = useDocumentNavigationGuard(dirty, busy, persist, () =>
    setGroups(baseline.groups)
  )
  const updateGroup = (id: string, change: Partial<AdminGroup>) =>
    setGroups((items) =>
      items.map((group) => (group.id === id ? { ...group, ...change } : group))
    )
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) guard.request(props.onClose)
        }}
        title={t('Manage document directory')}
        footer={
          <>
            <Button
              variant='outline'
              disabled={busy}
              onClick={() => guard.request(props.onClose)}
            >
              {t('Close')}
            </Button>
            <Button
              disabled={busy || !dirty || conflict}
              onClick={async () => {
                if (await persist()) props.onClose()
              }}
            >
              {t('Save directory')}
            </Button>
          </>
        }
      >
        <div className='space-y-4' inert={busy}>
          {groups.map((group, gi) => (
            <section key={group.id} className='space-y-2 rounded-lg border p-3'>
              <div className='flex items-center gap-1'>
                <Input
                  className='min-w-0 flex-1'
                  aria-label={t('Group name')}
                  value={group.title}
                  aria-invalid={invalid && !validTitle(group.title)}
                  onChange={(event) =>
                    updateGroup(group.id, { title: event.target.value })
                  }
                />
                <Reorder
                  title={group.title}
                  index={gi}
                  length={groups.length}
                  onMove={(offset) => setGroups(move(groups, gi, offset))}
                />
                <Button
                  size='icon-sm'
                  variant='ghost'
                  aria-label={t('Delete group')}
                  title={
                    group.articles.length
                      ? t('Move all documents before deleting this group')
                      : t('Delete group')
                  }
                  disabled={group.articles.length > 0}
                  onClick={() =>
                    setGroups(groups.filter((item) => item.id !== group.id))
                  }
                >
                  <Trash2 />
                </Button>
              </div>
              {invalid && !validTitle(group.title) && (
                <p className='text-destructive text-sm'>
                  {t('Enter a group name of 1 to 200 characters')}
                </p>
              )}
              {group.articles.map((article, ai) => (
                <div
                  key={article.id}
                  className='flex flex-wrap items-center gap-1 pl-2'
                >
                  <span
                    className='min-w-24 flex-1 truncate text-sm'
                    title={article.title}
                  >
                    {article.title}
                  </span>
                  <Reorder
                    title={article.title}
                    index={ai}
                    length={group.articles.length}
                    onMove={(offset) =>
                      updateGroup(group.id, {
                        articles: move(group.articles, ai, offset),
                      })
                    }
                  />
                  <NativeSelect
                    className='max-w-36'
                    aria-label={t('Group for {{title}}', {
                      title: article.title,
                    })}
                    value={group.id}
                    onChange={(event) => {
                      const destination = event.target.value
                      setGroups(
                        groups.map((item) => {
                          if (item.id === destination) {
                            return {
                              ...item,
                              articles: [...item.articles, article],
                            }
                          }
                          if (item.id === group.id) {
                            return {
                              ...item,
                              articles: item.articles.filter(
                                (a) => a.id !== article.id
                              ),
                            }
                          }
                          return item
                        })
                      )
                    }}
                  >
                    {groups.map((item) => (
                      <NativeSelectOption key={item.id} value={item.id}>
                        {item.title || t('Untitled group')}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </div>
              ))}
            </section>
          ))}
          <Button
            variant='outline'
            onClick={() =>
              setGroups([
                ...groups,
                { id: newGroupId(), title: '', articles: [] },
              ])
            }
          >
            <Plus />
            {t('Add group')}
          </Button>
          {conflict && (
            <div role='alert' className='space-y-2 text-sm'>
              <p>
                {t(
                  'The directory has changed. Reload the latest version before saving.'
                )}
              </p>
              <Button variant='outline' onClick={() => setReload(true)}>
                {t('Reload latest version')}
              </Button>
            </div>
          )}
        </div>
      </Dialog>
      <ConfirmDialog
        open={reload}
        onOpenChange={setReload}
        title={t('Reload latest version')}
        desc={t('Discard your unsaved changes and load the latest version?')}
        handleConfirm={() => reloadLatest.mutate()}
        isLoading={reloadLatest.isPending}
      />
      {guard.dialog}
    </>
  )
}
