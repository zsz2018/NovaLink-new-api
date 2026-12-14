import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation } from '@tanstack/react-query'
import { ChevronDown } from 'lucide-react'
import { useId, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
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

import { previewMonitorModelSync } from '../api'
import { setBindingModelSync } from '../lib/bindings'
import { modelSyncSchema } from '../lib/config'
import type {
  MonitorBinding,
  MonitorConfig,
  MonitorModelSyncPolicy,
  MonitorModelSyncPreviewRequest,
  MonitorModelSyncSettings,
  SaveMonitorConfig,
} from '../types'
import { MonitorField } from './form-fields'
import { ModelSyncAllowlist, ModelSyncPreview } from './model-sync-allowlist'

type ModelSyncForm = z.infer<typeof modelSyncSchema>

function modelSyncSettings(values: ModelSyncForm): MonitorModelSyncSettings {
  return {
    enabled: values.enabled,
    auto_rebind: values.auto_rebind,
    ...(values.model_scope === 'allowlist' && {
      allowed_models: values.allowed_models,
    }),
  }
}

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
  const savedModels = props.policy.allowed_models
  const form = useForm<ModelSyncForm>({
    resolver: zodResolver(modelSyncSchema),
    defaultValues: {
      enabled: props.policy.enabled,
      auto_rebind: props.policy.auto_rebind,
      model_scope: savedModels === undefined ? 'all' : 'allowlist',
      allowed_models: savedModels ?? [],
    },
  })
  const pending = form.formState.isSubmitting
  const allowlist =
    useWatch({ control: form.control, name: 'model_scope' }) === 'allowlist'
  const selectedModels = useWatch({
    control: form.control,
    name: 'allowed_models',
  })
  const enabled = useWatch({ control: form.control, name: 'enabled' })
  const autoRebind = useWatch({ control: form.control, name: 'auto_rebind' })
  const scopeChanged = allowlist
    ? savedModels === undefined ||
      savedModels.length !== selectedModels.length ||
      new Set([...savedModels, ...selectedModels]).size !== savedModels.length
    : savedModels !== undefined
  const previewRequired =
    scopeChanged || (allowlist && enabled && !props.policy.enabled)
  const [unverifiedAcknowledged, setUnverifiedAcknowledged] = useState(false)
  const preview = useMutation({
    mutationFn: (request: MonitorModelSyncPreviewRequest) =>
      previewMonitorModelSync(request),
    meta: { errorToast: false },
  })
  const saveBlocked =
    stale ||
    (previewRequired &&
      (!preview.isSuccess ||
        (preview.data.available === null && !unverifiedAcknowledged)))
  const resetPreview = (): void => {
    preview.reset()
    setUnverifiedAcknowledged(false)
  }
  const requestPreview = (): void => {
    setUnverifiedAcknowledged(false)
    preview.mutate({
      version,
      policy_id: props.policy.id,
      ...modelSyncSettings(form.getValues()),
    })
  }

  const submit = async (values: ModelSyncForm): Promise<void> => {
    if (saveBlocked) return
    try {
      await props.onSave({
        ...props.config,
        bindings: setBindingModelSync(props.config.bindings, props.binding, {
          id: props.policy.id,
          token_id: props.policy.token_id,
          ...modelSyncSettings(values),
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
          <Button type='submit' form={formID} disabled={pending || saveBlocked}>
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
            onCheckedChange={resetPreview}
          />
          <MonitorField
            control={form.control}
            name='auto_rebind'
            label={t('Automatically rebind the upstream group')}
            kind='switch'
            disabled={pending || stale || !enabled}
            onCheckedChange={resetPreview}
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
          <MonitorField
            control={form.control}
            name='model_scope'
            label={t('Model scope')}
            options={[
              { value: 'all', label: t('All verified upstream models') },
              { value: 'allowlist', label: t('Only allowlisted models') },
            ]}
            disabled={pending || stale}
            onValueChange={resetPreview}
          />
          {allowlist && !stale && (
            <ModelSyncAllowlist
              request={{
                version,
                policy_id: props.policy.id,
                enabled,
                auto_rebind: autoRebind,
                allowed_models: [],
              }}
              boundGroup={props.binding.upstream_group}
              selected={selectedModels}
              onChange={(models) => {
                form.setValue('allowed_models', models)
                resetPreview()
              }}
              disabled={pending}
            />
          )}
          {!stale && (allowlist || scopeChanged) && (
            <ModelSyncPreview
              result={preview.data}
              error={preview.error}
              loading={preview.isPending}
              required={previewRequired}
              disabled={pending}
              acknowledged={unverifiedAcknowledged}
              onAcknowledge={setUnverifiedAcknowledged}
              onPreview={requestPreview}
            />
          )}
        </form>
      </Form>
    </Dialog>
  )
}
