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
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { acceptApiKeyGroupPrice } from '../api'
import type { ApiKey } from '../types'

export function ApiKeyNameCell(props: { apiKey: ApiKey }) {
  const { t, i18n } = useTranslation()
  const client = useQueryClient()
  const {
    id,
    price_pause_from: previous,
    price_pause_to: next,
    price_pause_version: version,
  } = props.apiKey
  const acceptance = useMutation({
    mutationFn: async (quote: {
      previous_ratio: number
      ratio: number
      version: number
    }) => requireServerSuccess(await acceptApiKeyGroupPrice(id, quote)),
    onError: (error) => {
      handleServerError(error, t('Failed to accept the new group price.'))
    },
    onSuccess: () => {
      toast.success(t('New group price accepted.'))
    },
    onSettled: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey: ['keys'] }),
        client.invalidateQueries({ queryKey: ['api-key', id] }),
        client.invalidateQueries({ queryKey: ['user-groups'] }),
      ])
    },
  })
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const quote = {
    previous: formatNumber(previous, locale, { fullPrecision: true }),
    next: formatNumber(next, locale, { fullPrecision: true }),
  }

  return (
    <div className='min-w-0'>
      <div className='text-sm leading-5 font-medium wrap-anywhere'>
        {props.apiKey.name}
      </div>
      {next != null && (
        <div className='mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1'>
          <span className='text-muted-foreground text-xs tabular-nums'>
            {previous != null && next > previous
              ? t('Price increase: {{previous}} → {{next}}', quote)
              : t('Price change: {{previous}} → {{next}}', quote)}
          </span>
          <Button
            type='button'
            size='xs'
            variant='outline'
            disabled={
              previous == null || version == null || acceptance.isPending
            }
            onClick={() => {
              if (previous == null || version == null) return
              acceptance.mutate({
                previous_ratio: previous,
                ratio: next,
                version,
              })
            }}
          >
            {t('Accept new price')}
          </Button>
        </div>
      )}
    </div>
  )
}
