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
import type { Row } from '@tanstack/react-table'
import {
  Trash2,
  Edit,
  Power,
  PowerOff,
  ExternalLink,
  ArrowRightLeft,
  Copy,
  Link,
  Loader2,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DataTableRowActionMenu } from '@/components/data-table/core/row-action-menu'
import { Button } from '@/components/ui/button'
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuShortcut,
} from '@/components/ui/dropdown-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { ChatPresetIcon } from '@/features/chat/components/chat-preset-icon'
import { useChatPresets } from '@/features/chat/hooks/use-chat-presets'
import {
  MAX_CHAT_SHORTCUTS,
  chatLinkRequiresApiKey,
  resolveChatUrl,
  type ChatPreset,
} from '@/features/chat/lib/chat-links'
import { sendToFluent } from '@/features/chat/lib/send-to-fluent'
import { useStatus } from '@/hooks/use-status'
import { getUserModels } from '@/lib/api'
import { encodeChannelConnectionInfo } from '@/lib/channel-connection-info'
import { copyToClipboard } from '@/lib/copy-to-clipboard'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { updateApiKeyStatus } from '../api'
import { API_KEY_STATUS, ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import { buildAstrLinkImportUrl, getAstrLinkModelGroups } from '../lib'
import { apiKeySchema } from '../types'
import { useApiKeys } from './api-keys-provider'

function getServerAddress(): string {
  try {
    const raw = localStorage.getItem('status')
    if (raw) {
      const status = JSON.parse(raw)
      if (status.server_address) return status.server_address as string
    }
  } catch {
    /* empty */
  }
  return window.location.origin
}

type DataTableRowActionsProps<TData> = {
  row: Row<TData>
}

export function DataTableRowActions<TData>({
  row,
}: DataTableRowActionsProps<TData>) {
  const { t } = useTranslation()
  const apiKey = apiKeySchema.parse(row.original)
  const {
    setOpen,
    setCurrentRow,
    triggerRefresh,
    setResolvedKey,
    resolveRealKey,
    loadingKeys,
  } = useApiKeys()
  const isEnabled = apiKey.status === API_KEY_STATUS.ENABLED
  const willDisable = isEnabled || apiKey.status === API_KEY_STATUS.PRICE_PAUSED
  const canToggleStatus = willDisable || apiKey.price_pause_to == null
  const { status } = useStatus()
  const { chatPresets, serverAddress } = useChatPresets()
  const userGroup = useAuthStore((s) => s.auth.user?.group) ?? ''
  const [isTogglingStatus, setIsTogglingStatus] = useState(false)
  const [isOpeningAstrLink, setIsOpeningAstrLink] = useState(false)
  const isRealKeyLoading = Boolean(loadingKeys[apiKey.id])

  const systemName =
    (typeof status?.system_name === 'string' && status.system_name) ||
    (typeof status?.data?.system_name === 'string' &&
      status.data.system_name) ||
    ''

  const hasChatPresets = chatPresets.length > 0
  const toggleLabel = willDisable ? t('Disable') : t('Enable')

  const openCcSwitch = async () => {
    const key = await resolveRealKey(apiKey.id)
    if (key) {
      setResolvedKey(key)
      setCurrentRow(apiKey)
      setOpen('cc-switch')
    }
  }

  const handleOpenAstrLink = async () => {
    if (isOpeningAstrLink) return
    setIsOpeningAstrLink(true)
    try {
      const hasExplicitLimits =
        apiKey.model_limits_enabled &&
        Boolean(apiKey.model_limits?.split(',').some((item) => item.trim()))

      let modelsPromise: Promise<string[]>
      if (hasExplicitLimits) {
        modelsPromise = Promise.resolve([])
      } else {
        const groups = getAstrLinkModelGroups({
          tokenGroup: apiKey.group,
          autoGroups: apiKey.auto_groups,
          userGroup,
        })
        const request =
          groups === null
            ? getUserModels().then((res) => [res])
            : Promise.all(groups.map((group) => getUserModels(group)))
        modelsPromise = request
          .then((results) =>
            results.flatMap((res) =>
              res.success && Array.isArray(res.data) ? res.data : []
            )
          )
          .catch(() => [])
      }

      const [realKey, fetchedModels] = await Promise.all([
        resolveRealKey(apiKey.id),
        modelsPromise,
      ])
      if (!realKey) return

      const fallbackOrigin =
        typeof window !== 'undefined' ? window.location.origin : undefined
      const astrLinkUrl = buildAstrLinkImportUrl({
        serverAddress,
        apiKey: realKey,
        systemName,
        tokenName: apiKey.name,
        models: fetchedModels,
        modelLimitsEnabled: apiKey.model_limits_enabled,
        modelLimits: apiKey.model_limits,
        fallbackOrigin,
      })

      if (!astrLinkUrl) {
        toast.error(
          t('Invalid AstrLink import link. Please contact your administrator.')
        )
        return
      }

      if (typeof window === 'undefined') return

      try {
        window.open(astrLinkUrl, '_blank', 'noopener')
      } catch {
        window.location.href = astrLinkUrl
      }
    } finally {
      setIsOpeningAstrLink(false)
    }
  }

  const handleOpenChatPreset = async (preset: ChatPreset) => {
    if (preset.url === 'ccswitch') return openCcSwitch()
    const needsKey =
      preset.type === 'fluent' || chatLinkRequiresApiKey(preset.url)
    if (
      preset.type !== 'fluent' &&
      (!/^[a-z][a-z\d+.-]*:\/\//i.test(preset.url) ||
        /^(javascript|data|file|vbscript|blob):/i.test(preset.url))
    ) {
      toast.error(t('Invalid chat link. Please contact your administrator.'))
      return
    }
    const realKey = needsKey ? await resolveRealKey(apiKey.id) : ''
    if (realKey === null) return

    if (preset.type === 'fluent') {
      const success = sendToFluent(realKey, serverAddress)
      if (success) {
        toast.success(t('Sent the API key to FluentRead.'))
      } else {
        toast.info(
          t(
            'FluentRead extension not detected. Please ensure it is installed and active.'
          )
        )
      }
      return
    }

    const resolvedUrl = resolveChatUrl({
      template: preset.url,
      apiKey: realKey,
      serverAddress,
    })

    if (!resolvedUrl) {
      toast.error(t('Invalid chat link. Please contact your administrator.'))
      return
    }

    if (typeof window === 'undefined') return

    try {
      window.open(resolvedUrl, '_blank', 'noopener,noreferrer')
    } catch {
      window.location.href = resolvedUrl
    }
  }

  const handleToggleStatus = async (
    event?: React.MouseEvent<HTMLButtonElement>
  ) => {
    event?.stopPropagation()
    const newStatus = willDisable
      ? API_KEY_STATUS.DISABLED
      : API_KEY_STATUS.ENABLED

    setIsTogglingStatus(true)
    try {
      const result = await updateApiKeyStatus(apiKey.id, newStatus)
      if (result.success) {
        const message = willDisable
          ? t(SUCCESS_MESSAGES.API_KEY_DISABLED)
          : t(SUCCESS_MESSAGES.API_KEY_ENABLED)
        toast.success(message)
        triggerRefresh()
      } else {
        handleServerError(result, t(ERROR_MESSAGES.STATUS_UPDATE_FAILED))
      }
    } catch (error) {
      handleServerError(error, t(ERROR_MESSAGES.UNEXPECTED))
    } finally {
      setIsTogglingStatus(false)
    }
  }

  let statusIcon = <Power className='size-4' />
  if (isTogglingStatus) {
    statusIcon = <Loader2 className='size-4 animate-spin' />
  } else if (willDisable) {
    statusIcon = <PowerOff className='size-4' />
  }

  return (
    <div className='-ml-1.5 flex items-center gap-1'>
      {canToggleStatus && (
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                variant='ghost'
                size='icon-sm'
                onClick={handleToggleStatus}
                disabled={isTogglingStatus}
                aria-label={toggleLabel}
                className={
                  willDisable
                    ? 'text-destructive hover:text-destructive'
                    : 'text-emerald-600 hover:text-emerald-600 dark:text-emerald-400 dark:hover:text-emerald-400'
                }
              />
            }
          >
            {statusIcon}
          </TooltipTrigger>
          <TooltipContent>{toggleLabel}</TooltipContent>
        </Tooltip>
      )}

      <Tooltip>
        <TooltipTrigger
          render={
            <Button
              variant='ghost'
              size='icon-sm'
              onClick={() => {
                setCurrentRow(apiKey)
                setOpen('update')
              }}
              aria-label={t('Edit')}
            />
          }
        >
          <Edit />
        </TooltipTrigger>
        <TooltipContent>{t('Edit')}</TooltipContent>
      </Tooltip>

      {chatPresets
        .filter((preset) => preset.shortcut)
        .slice(0, MAX_CHAT_SHORTCUTS)
        .map((preset) => {
          const label = t('Import to {{name}}', { name: preset.name })
          return (
            <Tooltip key={preset.id}>
              <TooltipTrigger
                render={
                  <Button
                    variant='ghost'
                    size='icon-sm'
                    aria-label={label}
                    title={label}
                    disabled={isRealKeyLoading}
                    onClick={() => handleOpenChatPreset(preset)}
                  />
                }
              >
                <ChatPresetIcon name={preset.name} icon={preset.icon} />
              </TooltipTrigger>
              <TooltipContent>{label}</TooltipContent>
            </Tooltip>
          )
        })}

      <DataTableRowActionMenu
        ariaLabel={t('Open menu')}
        contentClassName='w-[200px]'
        modal={false}
      >
        <DropdownMenuItem
          disabled={isRealKeyLoading}
          onClick={async () => {
            const realKey = await resolveRealKey(apiKey.id)
            if (!realKey) return
            const ok = await copyToClipboard(realKey)
            if (ok) toast.success(t('Copied'))
          }}
        >
          {t('Copy Key')}
          <DropdownMenuShortcut>
            <Copy size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuItem
          disabled={isRealKeyLoading}
          onClick={async () => {
            const realKey = await resolveRealKey(apiKey.id)
            if (!realKey) return
            const connStr = encodeChannelConnectionInfo(
              realKey,
              getServerAddress()
            )
            const ok = await copyToClipboard(connStr)
            if (ok) toast.success(t('Copied'))
          }}
        >
          {t('Copy Connection Info')}
          <DropdownMenuShortcut>
            <Link size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem
          disabled={isRealKeyLoading || isOpeningAstrLink}
          onClick={handleOpenAstrLink}
        >
          {t('AstrLink')}
          <DropdownMenuShortcut>
            <ExternalLink size={16} aria-hidden='true' />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuItem disabled={isRealKeyLoading} onClick={openCcSwitch}>
          {t('CC Switch')}
          <DropdownMenuShortcut>
            <ArrowRightLeft size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        {hasChatPresets && (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>{t('Chat')}</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              {chatPresets.map((preset) => (
                <DropdownMenuItem
                  key={preset.id}
                  onClick={() => handleOpenChatPreset(preset)}
                >
                  {preset.name}
                  {preset.type !== 'web' && (
                    <DropdownMenuShortcut>
                      <ExternalLink size={16} />
                    </DropdownMenuShortcut>
                  )}
                </DropdownMenuItem>
              ))}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        )}
        <DropdownMenuSeparator />
        <DropdownMenuItem
          onClick={() => {
            setCurrentRow(apiKey)
            setOpen('delete')
          }}
          className='text-destructive focus:text-destructive'
        >
          {t('Delete')}
          <DropdownMenuShortcut>
            <Trash2 size={16} />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
      </DataTableRowActionMenu>
    </div>
  )
}
