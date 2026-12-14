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

import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { sideDrawerSwitchItemClassName } from '@/components/drawer-layout'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'

import {
  MAX_QUOTA_RESET_INTERVAL,
  type ApiKeyFormValues,
} from '../lib/api-key-form'

export function ApiKeyQuotaResetFields(props: { currencyLabel: string }) {
  const { t } = useTranslation()

  const { control } = useFormContext<ApiKeyFormValues>()

  const enabled = useWatch({ control, name: 'quota_reset_enabled' })

  return (
    <>
      <FormField
        control={control}

        name='quota_reset_enabled'

        render={({ field }) => (
          <FormItem className={sideDrawerSwitchItemClassName()}>
            <div className='flex flex-col gap-0.5'>
              <FormLabel className='text-sm'>
                {t('Periodic quota reset')}
              </FormLabel>
              <FormDescription className='text-xs'>
                {t(
                  'Enterprise feature: Give each employee an API key with its own per-period quota.'
                )}
              </FormDescription>
            </div>
            <FormControl>
              <Switch checked={field.value} onCheckedChange={field.onChange} />
            </FormControl>
          </FormItem>
        )}
      />
      {enabled && (
        <div
          className='grid grid-cols-3 items-start gap-2'
          role='group'
          aria-label={t('Periodic quota reset')}
        >
          <FormField
            control={control}

            name='quota_reset_interval'

            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Period count')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}

                    type='number'

                    min={1}

                    max={MAX_QUOTA_RESET_INTERVAL}

                    step={1}

                    value={field.value ?? ''}

                    onChange={(event) =>
                      field.onChange(
                        Number.isNaN(event.target.valueAsNumber)
                          ? null
                          : event.target.valueAsNumber
                      )
                    }
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={control}

            name='quota_reset_unit'

            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Period unit')}</FormLabel>
                <FormControl>
                  <NativeSelect {...field} className='w-full'>
                    <NativeSelectOption value='day'>
                      {t('Day')}
                    </NativeSelectOption>
                    <NativeSelectOption value='week'>
                      {t('Week')}
                    </NativeSelectOption>
                    <NativeSelectOption value='month'>
                      {t('Month')}
                    </NativeSelectOption>
                    <NativeSelectOption value='quarter'>
                      {t('Quarter')}
                    </NativeSelectOption>
                    <NativeSelectOption value='year'>
                      {t('Year')}
                    </NativeSelectOption>
                  </NativeSelect>
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={control}

            name='quota_reset_money'

            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {t('Quota within period ({{currency}})', {
                    currency: props.currencyLabel,
                  })}
                </FormLabel>
                <FormControl>
                  <Input
                    {...field}

                    type='number'

                    inputMode='decimal'

                    step='any'
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </div>
      )}
    </>
  )
}
