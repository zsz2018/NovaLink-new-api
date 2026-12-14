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
import { useSettingsDraft } from '../hooks/use-settings-draft'

function parseContentList<T extends { id: number }>(data: string): T[] {
  try {
    const parsed = JSON.parse(data || '[]')
    if (!Array.isArray(parsed)) return []
    return parsed.map((item, index) => ({ ...item, id: item.id || index + 1 }))
  } catch {
    return []
  }
}

export function useContentSettings<T extends { id: number }>(
  data: string,
  enabled: boolean
) {
  const [items, setItems] = useSettingsDraft(data, parseContentList<T>)
  const [isEnabled, setIsEnabled] = useSettingsDraft(enabled, (value) => value)
  return { items, setItems, isEnabled, setIsEnabled }
}
