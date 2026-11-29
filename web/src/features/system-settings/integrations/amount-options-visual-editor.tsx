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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { AmountOptionsEditor } from '@/components/amount-options-editor'

import { safeJsonParseWithValidation } from '../utils/json-parser'
import { isArray } from '../utils/json-validators'

type AmountOptionsVisualEditorProps = {
  value: string
  onChange: (value: string) => void
}

export function AmountOptionsVisualEditor(
  props: AmountOptionsVisualEditorProps
) {
  const { t } = useTranslation()
  const amounts = useMemo(() => {
    const parsed = safeJsonParseWithValidation<unknown[]>(props.value, {
      fallback: [],
      validator: isArray,
      validatorMessage: t('Amount options must be a JSON array'),
      context: 'amount options',
    })
    return parsed
      .map(Number)
      .filter(Number.isFinite)
      .sort((a, b) => a - b)
  }, [props.value, t])

  return (
    <div className='space-y-3'>
      <p className='text-muted-foreground text-sm'>
        {t('Preset recharge amounts displayed to users')}
      </p>
      <AmountOptionsEditor
        amounts={amounts}
        onChange={(next) => props.onChange(JSON.stringify(next, null, 2))}
        formatAmount={(amount) => `$${amount}`}
        addLabel={t('Add new amount')}
        step='0.01'
      />
    </div>
  )
}
