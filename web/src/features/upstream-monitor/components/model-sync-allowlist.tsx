import { useQuery } from '@tanstack/react-query'
import { useId, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { LoadingState } from '@/components/loading-state'
import { MultiSelect } from '@/components/multi-select'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { monitorQueryKey, previewMonitorModelSync } from '../api'
import { formatMonitorModelSyncReason } from '../lib/task-messages'
import type {
  MonitorModelSyncPreview,
  MonitorModelSyncPreviewRequest,
} from '../types'
import { ModelSyncAction } from './model-sync-history'

export function ModelSyncAllowlist(props: {
  request: MonitorModelSyncPreviewRequest
  boundGroup: string
  selected: string[]
  onChange: (models: string[]) => void
  disabled: boolean
}) {
  const { t } = useTranslation()
  const inputID = useId()
  const catalogue = useQuery({
    queryKey: [...monitorQueryKey, 'model-sync-catalogue', props.request],
    queryFn: ({ signal }) => previewMonitorModelSync(props.request, signal),
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
    retry: false,
    meta: { errorToast: false },
  })
  const options = useMemo(() => {
    const captured = new Set(catalogue.data?.catalogue)
    const available = catalogue.data?.available
    const verified = available ? new Set(available) : undefined
    const candidates = new Set([
      ...captured,
      ...(available ?? []),
      ...props.selected,
    ])
    return Array.from(candidates, (model) => {
      let hint: string | undefined
      if (verified?.has(model)) {
        hint = t('Available to this channel')
      } else if (verified) {
        hint = t('Temporarily unavailable')
      }
      return { value: model, label: model, hint }
    })
  }, [catalogue.data, props.selected, t])
  const captured = catalogue.data?.catalogue ?? []
  const selected = new Set(props.selected)
  const candidateGroup = catalogue.data?.group

  return (
    <div className='space-y-2'>
      <Label htmlFor={inputID}>{t('Allowed models')}</Label>
      {candidateGroup && candidateGroup !== props.boundGroup && (
        <dl className='flex flex-wrap gap-x-2 text-sm wrap-anywhere'>
          <dt className='text-muted-foreground'>
            {t('Candidate upstream group')}
          </dt>
          <dd>{candidateGroup}</dd>
        </dl>
      )}
      <MultiSelect
        id={inputID}
        aria-label={t('Allowed models')}
        placeholder={t('Search models...')}
        options={options}
        selected={props.selected}
        onChange={props.onChange}
        maxVisibleChips={5}
        disabled={props.disabled}
      />
      <div className='flex flex-wrap gap-2'>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={
            props.disabled || captured.every((model) => selected.has(model))
          }
          onClick={() =>
            props.onChange([...new Set([...props.selected, ...captured])])
          }
        >
          {t('Select all captured models')}
        </Button>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={props.disabled || !props.selected.length}
          onClick={() => props.onChange([])}
        >
          {t('Clear selection')}
        </Button>
      </div>
      {catalogue.isFetching && (
        <div role='status'>
          <LoadingState
            inline
            size='sm'
            message={t('Loading captured models...')}
          />
        </div>
      )}
      {catalogue.isError && (
        <Alert variant='destructive'>
          <AlertDescription>
            {getServerErrorMessage(
              catalogue.error,
              t('Could not load captured models.')
            )}
          </AlertDescription>
          <Button
            type='button'
            size='sm'
            variant='outline'
            className='mt-1 w-fit'
            disabled={props.disabled || catalogue.isFetching}
            onClick={() => void catalogue.refetch()}
          >
            {t('Retry')}
          </Button>
        </Alert>
      )}
      {catalogue.isSuccess && !captured.length && (
        <p className='text-muted-foreground text-sm'>
          {t('No group models were captured.')}
        </p>
      )}
      {catalogue.data?.available === null && captured.length > 0 && (
        <p className='text-muted-foreground text-sm'>
          {t('Availability of captured models is unverified.')}
        </p>
      )}
      {!props.selected.length && (
        <p className='text-muted-foreground text-sm'>
          {t(
            'An empty allowlist can pause the channel when automatic updates are enabled.'
          )}
        </p>
      )}
    </div>
  )
}

export function ModelSyncPreview(props: {
  result?: MonitorModelSyncPreview
  error: unknown
  loading: boolean
  required: boolean
  disabled: boolean
  acknowledged: boolean
  onAcknowledge: (checked: boolean) => void
  onPreview: () => void
}) {
  const { t } = useTranslation()
  const acknowledgmentID = useId()
  const result = props.result
  const reason = result && formatMonitorModelSyncReason(result.reason, t)
  let label = t('Preview changes')
  if (props.error) label = t('Retry preview')
  if (result) label = t('Preview again')

  return (
    <div className='space-y-2'>
      <p className='text-muted-foreground text-sm'>
        {t('Automatic changes apply after the next verified collection.')}
      </p>
      {props.required && !result && (
        <p className='text-muted-foreground text-sm'>
          {t('Preview this draft before saving.')}
        </p>
      )}
      <Button
        type='button'
        variant='outline'
        size='sm'
        disabled={props.disabled || props.loading}
        onClick={props.onPreview}
      >
        {props.loading && <LoadingState inline size='sm' />}
        {label}
      </Button>
      {Boolean(props.error) && (
        <Alert variant='destructive'>
          <AlertDescription>
            {getServerErrorMessage(props.error, t('Preview unavailable'))}
          </AlertDescription>
        </Alert>
      )}
      {result && (
        <div className='space-y-2 rounded-lg border p-3 text-sm'>
          <div role='status' className='flex flex-wrap items-center gap-2'>
            {result.action && <ModelSyncAction action={result.action} />}
            {result.group && (
              <span className='wrap-anywhere'>{result.group}</span>
            )}
          </div>
          {reason && <p className='text-muted-foreground'>{reason}</p>}
          {result.available === null ? (
            <>
              <p className='text-muted-foreground'>
                {t('Model changes could not be verified.')}
              </p>
              {props.required && (
                <div className='flex items-start gap-2'>
                  <Checkbox
                    id={acknowledgmentID}
                    checked={props.acknowledged}
                    onCheckedChange={props.onAcknowledge}
                    disabled={props.disabled}
                  />
                  <Label htmlFor={acknowledgmentID} className='leading-snug'>
                    {t('Save this scope with model changes still unverified.')}
                  </Label>
                </div>
              )}
            </>
          ) : (
            <>
              <p className='text-muted-foreground'>
                {t(
                  'The preview lists channel model IDs, including any mapped aliases.'
                )}
              </p>
              <dl className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                <ModelSyncChangeList
                  label={t('Would add')}
                  models={result.added}
                  empty={t('No models to add')}
                />
                <ModelSyncChangeList
                  label={t('Would remove')}
                  models={result.removed}
                  empty={t('No models to remove')}
                />
              </dl>
            </>
          )}
        </div>
      )}
    </div>
  )
}

function ModelSyncChangeList(props: {
  label: string
  models: string[]
  empty: string
}) {
  return (
    <div className='min-w-0'>
      <dt className='font-medium'>{props.label}</dt>
      <dd className='text-muted-foreground mt-1'>
        {props.models.length ? (
          <ul className='max-h-32 space-y-1 overflow-auto'>
            {props.models.map((model) => (
              <li key={model} className='font-mono wrap-anywhere'>
                {model}
              </li>
            ))}
          </ul>
        ) : (
          props.empty
        )}
      </dd>
    </div>
  )
}
