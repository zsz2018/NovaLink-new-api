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

/** Keep local edits until the server value (or an explicit reset revision) changes. */
export function useSettingsDraft<Source, Value>(
  source: Source,
  initialize: (source: Source) => Value,
  revision = 0
) {
  const [origin, setOrigin] = useState({ source, revision })
  const [draft, setDraft] = useState(() => initialize(source))
  if (!Object.is(origin.source, source) || origin.revision !== revision) {
    setOrigin({ source, revision })
    setDraft(() => initialize(source))
  }
  return [draft, setDraft] as const
}
