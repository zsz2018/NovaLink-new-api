const RESERVED_TYPES = new Set([
  '',
  'stripe',
  'creem',
  'waffo',
  'waffo_pancake',
  'balance',
  'alipay_direct',
  'epay',
])

export function isReservedEpayType(value: string): boolean {
  return RESERVED_TYPES.has(value)
}

export function isEpayChannelMinimum(value: string): boolean {
  return (
    value === '' || (/^\d+$/.test(value) && Number.isSafeInteger(Number(value)))
  )
}

function readRows(value: string): unknown[] {
  if (!value.trim()) return []
  const rows: unknown = JSON.parse(value)
  if (!Array.isArray(rows)) throw new Error('Expected an array')
  return rows
}

function isReservedRow(row: unknown): boolean {
  return (
    !!row &&
    typeof row === 'object' &&
    'type' in row &&
    typeof row.type === 'string' &&
    isReservedEpayType(row.type)
  )
}

export function editableEpayChannels(stored: string): string {
  try {
    return JSON.stringify(
      readRows(stored).filter((row) => !isReservedRow(row)),
      null,
      2
    )
  } catch {
    return stored
  }
}

export function mergeEpayChannels(value: string, stored: string): string {
  // Compare the editable projection separately so an unrelated save leaves the original value intact.
  const rows = readRows(value)
  try {
    const previous = readRows(stored)
    if (
      JSON.stringify(rows) ===
      JSON.stringify(previous.filter((row) => !isReservedRow(row)))
    ) {
      return stored.trim()
    }
    return JSON.stringify([...rows, ...previous.filter(isReservedRow)])
  } catch {
    return JSON.stringify(rows)
  }
}

export function validateEpayChannels(value: string): string | undefined {
  let rows: unknown[]
  try {
    rows = readRows(value)
  } catch {
    return 'Epay channels must be a JSON array.'
  }
  const types = new Set<string>()
  for (const row of rows) {
    if (
      !row ||
      typeof row !== 'object' ||
      Array.isArray(row) ||
      Object.values(row).some((field) => typeof field !== 'string') ||
      !('name' in row) ||
      typeof row.name !== 'string' ||
      !row.name.trim() ||
      !('type' in row) ||
      typeof row.type !== 'string' ||
      !row.type.trim() ||
      row.type.trim() !== row.type
    ) {
      return 'Each Epay channel needs a name and a type code. All fields must be strings.'
    }
    if (isReservedEpayType(row.type)) {
      return 'This type is reserved for a separate payment gateway.'
    }
    if (types.has(row.type)) return 'Epay channel type codes must be unique.'
    types.add(row.type)
    if (
      'min_topup' in row &&
      typeof row.min_topup === 'string' &&
      !isEpayChannelMinimum(row.min_topup)
    ) {
      return 'Enter a whole, non-negative minimum top-up.'
    }
  }
}
