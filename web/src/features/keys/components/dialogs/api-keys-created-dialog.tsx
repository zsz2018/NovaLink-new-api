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
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { DialogClose } from '@/components/ui/dialog'
import {
  Item,
  ItemActions,
  ItemContent,
  ItemGroup,
  ItemTitle,
} from '@/components/ui/item'

import { ApiAddressList } from '../api-address-list'

export type CreatedApiKey = {
  id?: number
  name: string
  key?: string
}

type ApiKeysCreatedDialogProps = {
  keys: CreatedApiKey[]
  onClose: () => void
}

export function ApiKeysCreatedDialog(props: ApiKeysCreatedDialogProps) {
  const { t } = useTranslation()
  const singleKey = props.keys.length === 1

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && props.onClose()}
      title={
        singleKey
          ? t('API Key created successfully')
          : t('Successfully created {{count}} API Key(s)', {
              count: props.keys.length,
            })
      }
      description={
        props.keys.some((entry) => !entry.key)
          ? t('If a key is missing here, copy it from the API key list.')
          : t('You can also copy your keys later from the API key list.')
      }
      contentClassName='sm:max-w-lg'
      titleClassName='pe-8'
      bodyClassName='space-y-5'
      footer={
        <DialogClose render={<Button variant='outline' />}>
          {t('Close')}
        </DialogClose>
      }
    >
      <section className='space-y-2'>
        <h3 className='text-sm font-medium'>
          {singleKey ? t('API Key') : t('API Keys')}
        </h3>
        <ItemGroup>
          {props.keys.map((entry, index) => (
            <Item
              key={entry.id ?? `key-${index}`}
              role='listitem'
              variant='muted'
              size='xs'
              className='flex-nowrap items-start'
            >
              <ItemContent className='min-w-0 gap-1'>
                <ItemTitle className='line-clamp-none wrap-anywhere'>
                  {entry.name}
                </ItemTitle>
                {entry.key && (
                  <code className='text-xs break-all select-text'>
                    {entry.key}
                  </code>
                )}
              </ItemContent>
              {entry.key && (
                <ItemActions>
                  <CopyButton
                    value={entry.key}
                    size='sm'
                    tooltip={t('Copy API key')}
                    aria-label={
                      singleKey
                        ? t('Copy API key')
                        : `${t('Copy API key')}: ${entry.name}`
                    }
                  />
                </ItemActions>
              )}
            </Item>
          ))}
        </ItemGroup>
      </section>
      <section className='space-y-2'>
        <h3 className='text-sm font-medium'>{t('API Addresses')}</h3>
        <ApiAddressList selectMultiple />
      </section>
    </Dialog>
  )
}
