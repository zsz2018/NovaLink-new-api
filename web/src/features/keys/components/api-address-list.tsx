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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { LoadingState } from '@/components/loading-state'
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemTitle,
} from '@/components/ui/item'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { useApiInfo } from '@/features/dashboard/hooks/use-status-data'
import { useStatus } from '@/hooks/use-status'

export function ApiAddressList(props: { selectMultiple?: boolean }) {
  const { t } = useTranslation()
  const { status, loading } = useStatus()
  const { items } = useApiInfo()
  const [selectedValue, setSelectedValue] = useState<string | null>(null)
  const serverAddress =
    (typeof status?.server_address === 'string' &&
      status.server_address.trim()) ||
    ''
  const addresses = items.length
    ? items
    : [
        {
          url: serverAddress || window.location.origin,
          route: serverAddress ? t('Default API address') : t('Current domain'),
          description: '',
        },
      ]

  if (loading) {
    return <LoadingState inline size='sm' message={t('Loading...')} />
  }

  const options = Array.from(
    new Map(
      addresses.map((address) => [
        JSON.stringify([address.url, address.route, address.description]),
        address,
      ])
    ),
    ([value, address]) => ({ ...address, value, label: address.route })
  )

  if (props.selectMultiple && options.length > 1) {
    const selected =
      options.find((address) => address.value === selectedValue) ?? options[0]

    return (
      <div className='space-y-1.5'>
        <div className='flex items-center gap-2'>
          <Select
            items={options}
            value={selected.value}
            onValueChange={setSelectedValue}
          >
            <SelectTrigger
              className='min-w-0 flex-1'
              aria-label={t('API Addresses')}
            >
              <SelectValue className='min-w-0 overflow-hidden'>
                <span className='truncate'>{selected.url}</span>
              </SelectValue>
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false}>
              {options.map((address) => (
                <SelectItem
                  key={address.value}
                  value={address.value}
                  className='[&>[data-slot=select-item-text]]:min-w-0 [&>[data-slot=select-item-text]]:shrink [&>[data-slot=select-item-text]]:whitespace-normal'
                >
                  <span className='min-w-0 wrap-anywhere'>
                    <span className='block font-medium'>{address.route}</span>
                    <code className='block text-xs'>{address.url}</code>
                    {address.description && (
                      <span className='text-muted-foreground block text-xs'>
                        {address.description}
                      </span>
                    )}
                  </span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <CopyButton
            value={selected.url}
            size='sm'
            tooltip={t('Copy API URL')}
          />
        </div>
        <p className='text-muted-foreground text-xs wrap-anywhere'>
          {selected.route}
          {selected.description && ` · ${selected.description}`}
        </p>
      </div>
    )
  }

  return (
    <ItemGroup>
      {options.map((address) => (
        <Item
          key={address.value}
          role='listitem'
          variant='muted'
          size='xs'
          className='flex-nowrap items-start'
        >
          <ItemContent className='min-w-0 gap-1'>
            <ItemTitle className='line-clamp-none break-all'>
              {address.route}
            </ItemTitle>
            <code className='text-xs break-all select-text'>{address.url}</code>
            {address.description && (
              <ItemDescription className='line-clamp-none [overflow-wrap:anywhere]'>
                {address.description}
              </ItemDescription>
            )}
          </ItemContent>
          <ItemActions>
            <CopyButton
              value={address.url}
              size='sm'
              tooltip={t('Copy API URL')}
              aria-label={`${t('Copy API URL')}: ${address.url}`}
            />
          </ItemActions>
        </Item>
      ))}
    </ItemGroup>
  )
}
