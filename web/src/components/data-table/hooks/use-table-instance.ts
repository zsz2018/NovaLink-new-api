import {
  createTable,
  type RowData,
  type TableOptions,
} from '@tanstack/react-table'
import { useState } from 'react'

/** Keep TanStack's column and row caches across renders, but let React own
 * uncontrolled state. Explicit state slices always belong to the caller. */
export function useTableInstance<TData extends RowData>(
  options: TableOptions<TData>
) {
  const [table] = useState(() =>
    createTable<TData>({
      state: {},
      renderFallbackValue: null,
      onStateChange: () => {},
      ...options,
    })
  )
  const [state, setState] = useState(table.initialState)
  table.setOptions((previous) => ({
    ...previous,
    ...options,
    state: { ...state, ...options.state },
    onStateChange: (updater) => {
      setState(updater)
      options.onStateChange?.(updater)
    },
  }))
  return table
}
