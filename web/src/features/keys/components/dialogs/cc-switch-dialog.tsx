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
import { useState, useEffect, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { getUserModels } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import {
  buildCCSwitchLink,
  CC_SWITCH_APPS,
  getCCSwitchAddress,
  type CCSwitchApp,
  type CCSwitchModelField,
} from '../../lib/cc-switch'

const appOptions = Object.entries(CC_SWITCH_APPS)
const DEFAULT_APP = 'claude'

const modelFields = [
  { key: 'model', labelKey: 'Primary Model' },
  { key: 'haikuModel', labelKey: 'Haiku Model' },
  { key: 'sonnetModel', labelKey: 'Sonnet Model' },
  { key: 'opusModel', labelKey: 'Opus Model' },
] as const

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  tokenKey: string
  serverAddress: string
}

export function CCSwitchDialog(props: Props) {
  const { t } = useTranslation()
  const [app, setApp] = useState<CCSwitchApp>(DEFAULT_APP)
  const [name, setName] = useState<string | null>(null)
  const [models, setModels] = useState<
    Partial<Record<CCSwitchModelField, string>>
  >({})

  const { data: modelsData } = useQuery({
    queryKey: ['user-models-ccswitch'],
    queryFn: async () => requireServerSuccess(await getUserModels()),
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
  })

  const modelOptions = useMemo(() => {
    const items = modelsData?.data ?? []
    return items.map((m) => ({ value: m, label: m }))
  }, [modelsData?.data])

  useEffect(() => {
    if (props.open) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setModels({})

      setApp(DEFAULT_APP)
      setName(null)
    }
  }, [props.open])

  const currentConfig = CC_SWITCH_APPS[app]
  const modelRequired = 'modelRequired' in currentConfig
  const address = getCCSwitchAddress(props.serverAddress)
  const defaultName = address ? new URL(address).hostname : currentConfig.label
  const providerName = name ?? defaultName
  const tokenKey = props.tokenKey.trim()
  const canImport = Boolean(
    address &&
    tokenKey &&
    tokenKey !== 'sk-' &&
    providerName.trim() &&
    (!modelRequired || models.model?.trim())
  )

  const handleAppChange = (value: string): void => {
    if (!Object.hasOwn(CC_SWITCH_APPS, value)) return
    setApp(value as CCSwitchApp)
    setModels({})
  }

  const handleSubmit = (): void => {
    if (!canImport || !address) return
    const link = buildCCSwitchLink(app, providerName, address, tokenKey, models)
    // The browser must launch the native app within the user's click gesture.
    window.open(link, '_blank', 'noopener,noreferrer')
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Import to CC Switch')}
      contentClassName='sm:max-w-md'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button variant='outline' onClick={() => props.onOpenChange(false)}>
            {t('Cancel')}
          </Button>
          <Button onClick={handleSubmit} disabled={!canImport}>
            {t('Open CC Switch')}
          </Button>
        </>
      }
    >
      <div className='space-y-4'>
        <div className='space-y-2'>
          <Label id='cc-switch-application'>{t('Application')}</Label>
          <RadioGroup
            aria-labelledby='cc-switch-application'
            value={app}
            onValueChange={handleAppChange}
            className='grid grid-cols-2 gap-2 sm:grid-cols-3'
          >
            {appOptions.map(([key, cfg]) => (
              <div key={key} className='flex items-center gap-2'>
                <RadioGroupItem value={key} id={`app-${key}`} />
                <Label htmlFor={`app-${key}`} className='cursor-pointer'>
                  {cfg.label}
                </Label>
              </div>
            ))}
          </RadioGroup>
        </div>

        <div className='space-y-2'>
          <Label htmlFor='cc-switch-name'>{t('Name')}</Label>
          <Input
            id='cc-switch-name'
            value={providerName}
            onChange={(event) => setName(event.target.value)}
            placeholder={defaultName}
          />
        </div>

        {(currentConfig.apiFormat === 'anthropic'
          ? modelFields
          : modelFields.slice(0, 1)
        ).map((field) => {
          const required = field.key === 'model' && modelRequired
          const options =
            !required && models[field.key]
              ? [{ value: '', label: t('Use default') }, ...modelOptions]
              : modelOptions
          return (
            <div key={field.key} className='space-y-2'>
              <Label htmlFor={`cc-switch-${field.key}`} required={required}>
                {t(field.labelKey)}
              </Label>
              <Combobox
                id={`cc-switch-${field.key}`}
                aria-label={t(field.labelKey)}
                aria-required={required}
                options={options}
                value={models[field.key] ?? ''}
                onValueChange={(value) =>
                  setModels((prev) => ({ ...prev, [field.key]: value ?? '' }))
                }
                placeholder={t('Select model')}
                emptyText={t('No models found')}
              />
            </div>
          )
        })}

        {!address && (
          <p role='alert' className='text-destructive text-sm'>
            {t(
              'CC Switch import requires an HTTPS server address or a local loopback address.'
            )}
          </p>
        )}
        <p className='text-muted-foreground text-sm'>
          {t('Use CC Switch v4.0.47 or later to confirm the import.')}{' '}
          <a
            href='https://github.com/farion1231/cc-switch/releases/latest'
            target='_blank'
            rel='noopener noreferrer'
            className='underline underline-offset-4'
          >
            {t('Download')}
          </a>
        </p>
      </div>
    </Dialog>
  )
}
