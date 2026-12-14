import { zodResolver } from '@hookform/resolvers/zod'
import { useId, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'

import { Dialog } from '@/components/dialog'
import { MultiSelect } from '@/components/multi-select'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Label } from '@/components/ui/label'
import {
  parseGroupsList,
  parseModelsList,
} from '@/features/channels/lib/channel-utils'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  monitorBindingConflicts,
  monitorBindingKey,
  monitorBindingRelationships,
  setBindingModelSync,
  updateMonitorBindingRows,
  wouldIntroduceBindingConflict,
} from '../lib/bindings'
import { bindingSchema, newMonitorID } from '../lib/config'
import { monitorGroupLabel } from '../lib/groups'
import { latestMonitorSnapshots } from '../lib/jobs'
import type { MonitorBinding, MonitorState, SaveMonitorConfig } from '../types'
import { MonitorField, type MonitorOption } from './form-fields'

function includeSavedOption(
  options: MonitorOption[],
  saved?: string
): MonitorOption[] {
  return saved && !options.some((option) => option.value === saved)
    ? [...options, { value: saved, label: saved }]
    : options
}

export function BindingDialog(props: {
  binding?: MonitorBinding
  localGroup?: string
  state: MonitorState
  onSave: SaveMonitorConfig
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const formID = useId()
  const config = props.state.config
  const [version] = useState(config.version)
  const [reconfirm, setReconfirm] = useState(false)
  const savedConfirmationID = useId()
  const stale = version !== config.version
  const binding = props.binding
  const relationships = monitorBindingRelationships(config.bindings)
  const initialPolicy =
    binding && relationships.get(monitorBindingKey(binding))?.model_sync
  const localGroup = props.localGroup
  const channels =
    localGroup === undefined
      ? props.state.channels
      : props.state.channels.filter((channel) =>
          parseGroupsList(channel.group).includes(localGroup)
        )
  const form = useForm<z.infer<typeof bindingSchema>>({
    resolver: zodResolver(bindingSchema),
    defaultValues: {
      channel_id: binding?.channel_id ?? channels[0]?.id ?? 0,
      account_id:
        binding?.account_id ?? props.state.config.accounts[0]?.id ?? '',
      upstream_group: binding?.upstream_group ?? '',
      local_models: [binding?.local_model ?? ''],
      upstream_model: binding?.upstream_model ?? '',
      token_id: initialPolicy?.token_id ?? '',
      confirmed: false,
    },
  })
  const accountID = useWatch({ control: form.control, name: 'account_id' })
  const channelID = useWatch({ control: form.control, name: 'channel_id' })
  const group = useWatch({ control: form.control, name: 'upstream_group' })
  const localModels = useWatch({ control: form.control, name: 'local_models' })
  const localModel = localModels.length === 1 ? localModels[0] : undefined
  const token = useWatch({ control: form.control, name: 'token_id' }).trim()
  const pending = form.formState.isSubmitting
  const scope = {
    channel_id: channelID,
    account_id: accountID,
    upstream_group: group,
  }
  const policy = relationships.get(monitorBindingKey(scope))?.model_sync
  const confirmedAssociation =
    !reconfirm &&
    policy !== undefined &&
    token === policy.token_id &&
    props.state.model_sync_confirmations?.[policy.id] === true
  const conflicts = monitorBindingConflicts(config.bindings)
  const repairing = binding !== undefined && conflicts.has(binding.channel_id)
  const conflict = repairing || conflicts.has(channelID)
  const invalidScope =
    Boolean(group) &&
    wouldIntroduceBindingConflict(config.bindings, scope, binding?.id)
  const snapshot = latestMonitorSnapshots(props.state.snapshots).get(accountID)
  const channel = channels.find((item) => item.id === channelID)
  const groupOptions = includeSavedOption(
    (snapshot?.data.groups ?? []).map((item) => ({
      value: item.name,
      label: `${monitorGroupLabel(item.name, item.display_name)} · ${t(
        'Upstream ratio {{ratio}}',
        {
          ratio:
            item.ratio === null
              ? t('Unknown')
              : formatNumber(item.ratio, locale, { fullPrecision: true }),
        }
      )}`,
    })),
    binding?.account_id === accountID ? binding.upstream_group : undefined
  )
  const availableGroups = new Set(groupOptions.map((option) => option.value))
  for (const item of config.bindings) {
    if (
      item.channel_id !== channelID ||
      item.account_id !== accountID ||
      availableGroups.has(item.upstream_group)
    ) {
      continue
    }
    availableGroups.add(item.upstream_group)
    groupOptions.push({
      value: item.upstream_group,
      label: item.upstream_group,
    })
  }
  const localOptions = includeSavedOption(
    [...new Set(parseModelsList(channel?.models ?? ''))].map((name) => ({
      value: name,
      label: name,
    })),
    binding?.channel_id === channelID ? binding.local_model : undefined
  )
  const upstreamOptions = includeSavedOption(
    [
      ...new Set(
        (snapshot?.data.models ?? [])
          .filter((item) => item.group === group)
          .map((item) => item.name)
      ),
    ].map((name) => ({ value: name, label: name })),
    binding?.account_id === accountID &&
      binding.channel_id === channelID &&
      binding.upstream_group === group &&
      binding.local_model === localModel
      ? binding.upstream_model
      : undefined
  )
  const clearUpstreamModel = () =>
    form.setValue('upstream_model', '', { shouldDirty: true })
  const resetConfirmation = () => {
    form.setValue('confirmed', false)
    form.clearErrors('confirmed')
  }
  const changeScope = (next: typeof scope) => {
    form.setValue(
      'token_id',
      relationships.get(monitorBindingKey(next))?.model_sync?.token_id ?? ''
    )
    form.clearErrors('token_id')
    setReconfirm(false)
    resetConfirmation()
  }
  const submit = async (
    values: z.infer<typeof bindingSchema>
  ): Promise<void> => {
    if (stale) return
    const { local_models, upstream_model, token_id, confirmed, ...target } =
      values
    if (
      props.localGroup !== undefined &&
      !channels.some((item) => item.id === target.channel_id)
    ) {
      form.setError('channel_id', { message: t('Select an option') })
      return
    }
    if (wouldIntroduceBindingConflict(config.bindings, target, binding?.id)) {
      return
    }
    const savedPolicy = relationships.get(monitorBindingKey(target))?.model_sync
    const verifyToken = Boolean(
      !conflict &&
      token_id &&
      (reconfirm || confirmed || token_id !== savedPolicy?.token_id)
    )
    if (
      verifyToken &&
      !channels.find((item) => item.id === target.channel_id)
        ?.model_sync_single_key
    ) {
      form.setError('token_id', {
        message: t('Model sync requires a single-key channel.'),
      })
      return
    }
    if (verifyToken && !confirmed) {
      form.setError('confirmed', {
        message: t('Confirm the channel and upstream token before saving.'),
      })
      return
    }
    let bindings = updateMonitorBindingRows(
      config.bindings,
      target,
      local_models,
      upstream_model,
      binding
    )
    if (repairing && bindings.length < config.bindings.length) {
      form.setError('local_models', {
        message: t(
          'This mapping already exists. Choose another model or delete the conflicting binding.'
        ),
      })
      return
    }
    if (verifyToken) {
      bindings = setBindingModelSync(bindings, target, {
        id: newMonitorID(),
        token_id,
        enabled: savedPolicy?.enabled ?? false,
        auto_rebind: savedPolicy?.auto_rebind ?? false,
        ...(savedPolicy?.allowed_models !== undefined && {
          allowed_models: savedPolicy.allowed_models,
        }),
      })
    } else if (!conflict && !token_id && savedPolicy) {
      bindings = setBindingModelSync(bindings, target, undefined)
    }
    if (bindings === config.bindings) {
      props.onClose()
      return
    }
    try {
      await props.onSave({ ...config, bindings })
      props.onClose()
    } catch (error) {
      handleServerError(error)
    }
  }
  const description =
    localGroup === undefined
      ? undefined
      : t('Channels in local group {{group}}', { group: localGroup })
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) props.onClose()
      }}
      title={t('Channel cost binding')}
      description={description}
      footer={
        <>
          <Button variant='outline' onClick={props.onClose} disabled={pending}>
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form={formID}
            disabled={
              pending ||
              stale ||
              invalidScope ||
              !group ||
              !localModels.length ||
              (props.localGroup !== undefined && !channel)
            }
          >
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
          {(invalidScope || conflict) && (
            <Alert variant='destructive'>
              <AlertDescription>
                {t(
                  'A channel can only be bound to one upstream account and group'
                )}
                {conflict && (
                  <p>
                    {t(
                      'Delete or reassign conflicting bindings to restore model sync.'
                    )}
                  </p>
                )}
              </AlertDescription>
            </Alert>
          )}
          <MonitorField
            control={form.control}
            name='channel_id'
            label={t('Channel')}
            searchable
            onValueChange={(next) => {
              form.setValue('local_models', [''], { shouldDirty: true })
              clearUpstreamModel()
              changeScope({ ...scope, channel_id: Number(next) })
            }}
            options={channels.map((channel) => ({
              value: String(channel.id),
              label: channel.name,
            }))}
          />
          <MonitorField
            control={form.control}
            name='account_id'
            label={t('Upstream account')}
            onValueChange={(next) => {
              form.setValue('upstream_group', '', { shouldDirty: true })
              clearUpstreamModel()
              changeScope({
                ...scope,
                account_id: next,
                upstream_group: '',
              })
            }}
            options={props.state.config.accounts.map((account) => ({
              value: account.id,
              label: account.name,
            }))}
          />
          <MonitorField
            control={form.control}
            name='upstream_group'
            label={t('Upstream group')}
            options={groupOptions}
            searchable
            disabled={!groupOptions.length}
            onValueChange={(next) => {
              clearUpstreamModel()
              changeScope({ ...scope, upstream_group: next })
            }}
            description={
              groupOptions.length === 0
                ? t(
                    'Run a complete collection for this account to choose an upstream group.'
                  )
                : undefined
            }
          />
          <FormField
            control={form.control}
            name='local_models'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Local models')}</FormLabel>
                <FormControl>
                  <MultiSelect
                    options={[
                      { value: '', label: t('All channel models') },
                      ...localOptions,
                    ]}
                    selected={field.value}
                    onChange={(selected) => {
                      let next = selected
                      if (selected.includes('')) {
                        next = field.value.includes('')
                          ? selected.filter(Boolean)
                          : ['']
                      }
                      field.onChange(next)
                      clearUpstreamModel()
                    }}
                    placeholder={t('Search models...')}
                    aria-label={t('Local model')}
                    allowCreate={false}
                    maxVisibleChips={5}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <MonitorField
            control={form.control}
            name='upstream_model'
            label={t('Upstream model')}
            options={[
              { value: '', label: t('Channel mapping') },
              ...upstreamOptions,
            ]}
            searchable
            disabled={!group || !localModel}
            description={
              localModel
                ? undefined
                : t('Select one local model to customize its upstream mapping.')
            }
          />
          {group &&
            accountID &&
            !invalidScope &&
            !conflict &&
            (channel?.model_sync_single_key || policy) && (
              <>
                <MonitorField
                  control={form.control}
                  name='token_id'
                  label={t('Upstream token ID')}
                  description={`${t(
                    'Bind the channel’s upstream token to detect upstream group and model changes. The model sync policy controls automatic updates.'
                  )} ${t(
                    'Optional. Compare the masked upstream key with the channel key and enter only the token ID. Clear the ID to stop model sync for this binding.'
                  )}`}
                  onValueChange={resetConfirmation}
                  disabled={pending || stale}
                />
                {token && confirmedAssociation && (
                  <div className='flex flex-wrap items-center gap-2'>
                    <Checkbox id={savedConfirmationID} checked disabled />
                    <Label htmlFor={savedConfirmationID}>
                      {t('Token binding confirmed')}
                    </Label>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      disabled={pending || stale}
                      onClick={() => {
                        resetConfirmation()
                        setReconfirm(true)
                      }}
                    >
                      {t('Reconfirm connection')}
                    </Button>
                  </div>
                )}
                {token &&
                  !confirmedAssociation &&
                  channel?.model_sync_single_key && (
                    <MonitorField
                      control={form.control}
                      name='confirmed'
                      label={
                        policy
                          ? t('Reconfirm connection')
                          : t('Confirm connection')
                      }
                      description={t(
                        'I verified that this upstream token belongs to the selected channel.'
                      )}
                      kind='checkbox'
                      disabled={pending || stale}
                    />
                  )}
              </>
            )}
        </form>
      </Form>
    </Dialog>
  )
}
