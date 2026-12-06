import { zodResolver } from '@hookform/resolvers/zod'
import { ChevronDown } from 'lucide-react'
import { useId, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Form } from '@/components/ui/form'
import { handleServerError } from '@/lib/handle-server-error'

import { setBindingModelSync } from '../lib/bindings'
import { modelSyncSchema } from '../lib/config'
import type {
  MonitorBinding,
  MonitorConfig,
  MonitorModelSyncPolicy,
  SaveMonitorConfig,
} from '../types'
import { MonitorField } from './form-fields'

type ModelSyncForm = z.infer<typeof modelSyncSchema>

export function ModelSyncDialog(props: {
  config: MonitorConfig
  binding: MonitorBinding
  policy: MonitorModelSyncPolicy
  description: string
  onSave: SaveMonitorConfig
  onClose: () => void
}) {
  const { t } = useTranslation()
  const formID = useId()
  const [version] = useState(props.config.version)
  const stale = version !== props.config.version
  const form = useForm<ModelSyncForm>({
    resolver: zodResolver(modelSyncSchema),
    defaultValues: {
      enabled: props.policy.enabled,
      auto_rebind: props.policy.auto_rebind,
    },
  })
  const pending = form.formState.isSubmitting

  const submit = async (values: ModelSyncForm): Promise<void> => {
    if (stale) return
    try {
      await props.onSave({
        ...props.config,
        bindings: setBindingModelSync(props.config.bindings, props.binding, {
          ...props.policy,
          ...values,
        }),
      })
      props.onClose()
    } catch (error) {
      handleServerError(error)
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) props.onClose()
      }}
      title={t('Model sync policy')}
      description={props.description}
      footer={
        <>
          <Button variant='outline' disabled={pending} onClick={props.onClose}>
            {t('Cancel')}
          </Button>
          <Button type='submit' form={formID} disabled={pending || stale}>
            {t('Save')}
          </Button>
        </>
      }
    >
      {stale && (
        <p role='status' className='text-destructive mb-3 text-sm'>
          {t(
            'The monitor configuration changed. Reopen this dialog to continue.'
          )}
        </p>
      )}
      <Form {...form}>
        <form
          id={formID}
          className='space-y-4'
          onSubmit={form.handleSubmit(submit)}
        >
          <MonitorField
            control={form.control}
            name='enabled'
            label={t('Automatically update channel models and status')}
            kind='switch'
            disabled={pending || stale}
          />
          <MonitorField
            control={form.control}
            name='auto_rebind'
            label={t('Automatically rebind the upstream group')}
            kind='switch'
            disabled={pending || stale || !form.watch('enabled')}
          />
          <Collapsible>
            <CollapsibleTrigger
              render={<Button type='button' variant='ghost' size='sm' />}
              className='group/help text-muted-foreground'
            >
              <ChevronDown
                aria-hidden='true'
                className='group-aria-expanded/help:rotate-180'
              />
              {t('Switch explanations')}
            </CollapsibleTrigger>
            <CollapsibleContent>
              <dl className='space-y-3 pt-2 text-sm'>
                <div>
                  <dt className='font-medium'>
                    {t('Automatically update channel models and status')}
                  </dt>
                  <dd className='text-muted-foreground'>
                    {t(
                      'When enabled, the server applies verified model additions and removals. It pauses the channel if the upstream model list is confirmed empty, keeps the saved model list, and resumes the channel when models return if model sync paused it. When disabled, it only records the findings.'
                    )}
                  </dd>
                </div>
                <div>
                  <dt className='font-medium'>
                    {t('Automatically rebind the upstream group')}
                  </dt>
                  <dd className='text-muted-foreground'>
                    {t(
                      'Updates the group in the cost binding when a change to the upstream token’s group is verified. Requires automatic channel updates. If this switch is off, group changes are reported for review.'
                    )}
                  </dd>
                </div>
              </dl>
            </CollapsibleContent>
          </Collapsible>
        </form>
      </Form>
    </Dialog>
  )
}
