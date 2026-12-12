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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Textarea } from '@/components/ui/textarea'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { updateMonitorAnnouncement } from '../api'

const FORM_ID = 'automatic-announcement-form'

function announcementTextSchema(originalContent?: string) {
  return z.object({
    content: z
      .string()
      .trim()
      .refine(
        (value) =>
          value === originalContent ||
          (value.length > 0 &&
            !value.includes('\0') &&
            [...value].length <= 50000),
        'Announcement text must contain 1 to 50,000 characters'
      ),
  })
}

type AutomaticAnnouncementEditorProps = {
  announcement: { id: string; content: string; originalContent?: string }
  onClose: () => void
}

export function AutomaticAnnouncementEditor(
  props: AutomaticAnnouncementEditorProps
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { announcement } = props
  const schema = announcementTextSchema(announcement.originalContent)
  const form = useForm<z.infer<typeof schema>>({
    resolver: zodResolver(schema),
    defaultValues: { content: announcement.content },
  })
  const mutation = useMutation({
    mutationFn: async (content: string) =>
      requireServerSuccess(
        await updateMonitorAnnouncement(
          announcement.id,
          content === announcement.originalContent
            ? { restore: true }
            : { content }
        )
      ),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['system-options'] }),
        queryClient.invalidateQueries({ queryKey: STATUS_QUERY_KEY }),
      ])
      toast.success(t('Announcements saved successfully'))
      props.onClose()
    },
    onError: (error) =>
      handleServerError(error, t('Failed to save announcements')),
  })
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !mutation.isPending) props.onClose()
      }}
      title={t('Edit Announcement')}
      description={t(
        'Only the public text changes. The original record is preserved. Edited text is shown in all languages.'
      )}
      contentClassName='max-w-2xl'
      contentHeight='auto'
      footer={
        <>
          {announcement.originalContent !== undefined && (
            <Button
              variant='outline'
              disabled={mutation.isPending}
              onClick={() =>
                form.setValue('content', announcement.originalContent ?? '', {
                  shouldDirty: true,
                  shouldValidate: true,
                })
              }
            >
              {t('Restore original text')}
            </Button>
          )}
          <Button
            variant='outline'
            disabled={mutation.isPending}
            onClick={props.onClose}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form={FORM_ID}
            disabled={mutation.isPending || !form.formState.isDirty}
          >
            {mutation.isPending ? t('Saving...') : t('Save changes')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={FORM_ID}
          onSubmit={form.handleSubmit(({ content }) =>
            mutation.mutate(content)
          )}
        >
          <FormField
            control={form.control}
            name='content'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Content')}</FormLabel>
                <FormControl>
                  <Textarea
                    {...field}
                    rows={10}
                    readOnly={mutation.isPending}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </form>
      </Form>
    </Dialog>
  )
}
