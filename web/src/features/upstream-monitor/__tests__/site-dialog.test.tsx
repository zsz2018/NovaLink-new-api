import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { SiteDialog } from '../components/site-dialog'
import { SitesPanel } from '../components/sites-panel'
import { siteSchema } from '../lib/config'
import type { MonitorConfig, MonitorSite } from '../types'

const site: MonitorSite = {
  id: 'site',
  name: 'Provider',
  origin: 'https://provider.example',
  allowed_origins: [],
  currency: 'USD',
  fx_rate: 1,
}

const config: MonitorConfig = {
  version: 1,
  sites: [],
  accounts: [],
  flows: [],
  bindings: [],
  scenario: {
    currency: 'USD',
    usd_exchange: 1,
    input_tokens: 1000,
    output_tokens: 100,
    cache_read: 0,
    cache_write: 0,
    requests: 1,
    revenue_factor: 1,
    fee_rate: 0,
    fee_bearer: 'self',
    user_group: '',
  },
}

test('a new site defaults to USD and saves the currency code selected from the plugin currency list', async () => {
  const user = userEvent.setup()
  const onSave = vi.fn().mockResolvedValue(undefined)
  render(<SiteDialog config={config} onSave={onSave} onClose={vi.fn()} />)

  await user.type(screen.getByRole('textbox', { name: 'Site name' }), site.name)
  await user.type(
    screen.getByRole('textbox', { name: 'Website origin' }),
    site.origin
  )

  const currency = screen.getByRole('combobox', { name: 'Site currency' })
  expect(currency).toHaveTextContent(/^USD · .+/)
  await user.click(currency)
  expect(
    screen
      .getAllByRole('option')
      .map((option) => option.textContent?.split(' · ')[0])
  ).toEqual([
    'USD',
    'CNY',
    'EUR',
    'GBP',
    'HKD',
    'JPY',
    'TWD',
    'SGD',
    'KRW',
    'AUD',
    'CAD',
    'NZD',
    'CHF',
    'THB',
    'RUB',
    'VND',
  ])
  await user.click(screen.getByRole('option', { name: /^CNY · / }))
  expect(currency).toHaveTextContent(/^CNY · .+/)
  await user.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(onSave).toHaveBeenCalledOnce())
  expect(onSave).toHaveBeenCalledWith({
    ...config,
    sites: [expect.objectContaining({ currency: 'CNY', fx_rate: 1 })],
  })
})

test('editing a site keeps a previously saved currency outside the preset list', async () => {
  const user = userEvent.setup()
  const onSave = vi.fn().mockResolvedValue(undefined)
  const existingSite = { ...site, currency: 'INR', fx_rate: 0.012 }
  const existingConfig = { ...config, sites: [existingSite] }
  render(
    <SiteDialog
      site={existingSite}
      config={existingConfig}
      onSave={onSave}
      onClose={vi.fn()}
    />
  )

  const currency = screen.getByRole('combobox', { name: 'Site currency' })
  expect(currency).toHaveTextContent('INR')
  await user.click(currency)
  expect(
    screen.getByRole('option', { name: 'INR', selected: true })
  ).toBeVisible()
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: 'Save' }))

  await waitFor(() => expect(onSave).toHaveBeenCalledWith(existingConfig))
})

test('a backup origin immediately follows the primary and saves trimmed normalized distinct origins', async () => {
  const user = userEvent.setup()
  const onSave = vi.fn().mockResolvedValue(undefined)
  render(
    <SiteDialog site={site} config={config} onSave={onSave} onClose={vi.fn()} />
  )
  expect(
    screen.getAllByRole('textbox').map((input) => input.getAttribute('name'))
  ).toEqual(['name', 'origin', 'backup_origin', 'allowed_origins'])
  await user.clear(screen.getByRole('textbox', { name: 'Website origin' }))
  await user.type(
    screen.getByRole('textbox', { name: 'Website origin' }),
    '  https://PROVIDER.example:443/  '
  )
  await user.type(
    screen.getByRole('textbox', { name: 'Backup website origin' }),
    '  https://BACKUP.example:443/  '
  )
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(onSave).toHaveBeenCalledWith({
      ...config,
      sites: [{ ...site, backup_origin: 'https://backup.example' }],
    })
  )
})

test('clearing a saved backup removes it from the submitted configuration', async () => {
  const user = userEvent.setup()
  const onSave = vi.fn().mockResolvedValue(undefined)
  const savedSite = { ...site, backup_origin: 'https://backup.example' }
  render(
    <SiteDialog
      site={savedSite}
      config={{ ...config, sites: [savedSite] }}
      onSave={onSave}
      onClose={vi.fn()}
    />
  )
  const backup = screen.getByRole('textbox', { name: 'Backup website origin' })
  expect(backup).toHaveValue(savedSite.backup_origin)
  await user.clear(backup)
  await user.type(backup, '  ')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(onSave).toHaveBeenCalledWith({ ...config, sites: [site] })
  )
})

test.each([
  'https://PROVIDER.example:443/',
  'http://backup.example',
  'https://backup.example/path',
  'https://backup.example/..',
  'https://backup.example?',
  'https://backup.example#',
  'https://user:password@backup.example',
  'https://backup.example\\path',
  'not a URL',
])(
  'invalid backup %s prevents saving and identifies the backup field',
  async (backupOrigin) => {
    const user = userEvent.setup()
    const onSave = vi.fn()
    render(
      <SiteDialog
        site={site}
        config={config}
        onSave={onSave}
        onClose={vi.fn()}
      />
    )
    const backup = screen.getByRole('textbox', {
      name: 'Backup website origin',
    })
    await user.type(backup, backupOrigin)
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(backup).toHaveAttribute('aria-invalid', 'true'))
    const message =
      backupOrigin === 'https://PROVIDER.example:443/'
        ? 'The backup origin must differ from the primary origin'
        : 'Use HTTPS or loopback HTTP without a path, query, fragment or credentials'
    expect(screen.getByText(message)).toBeVisible()
    expect(onSave).not.toHaveBeenCalled()
  }
)

test('a backup matching a normalized additional origin blocks saving with a backup field error', async () => {
  const user = userEvent.setup()
  const onSave = vi.fn()
  render(
    <SiteDialog
      site={{ ...site, allowed_origins: ['https://backup.example'] }}
      config={config}
      onSave={onSave}
      onClose={vi.fn()}
    />
  )
  const backup = screen.getByRole('textbox', { name: 'Backup website origin' })
  await user.type(backup, 'https://BACKUP.example:443/')
  await user.click(screen.getByRole('button', { name: 'Save' }))
  expect(
    await screen.findByText(
      'The backup origin must not also be an additional allowed origin'
    )
  ).toBeVisible()
  expect(backup).toHaveAttribute('aria-invalid', 'true')
  expect(onSave).not.toHaveBeenCalled()
})

test.each([
  'http://localhost:3000',
  'http://127.0.0.1:3000',
  'http://[::1]:3000',
])('loopback backup %s is accepted for development', (backupOrigin) => {
  expect(
    siteSchema.parse({
      ...site,
      backup_origin: backupOrigin,
      allowed_origins: '',
    }).backup_origin
  ).toBe(backupOrigin)
})

test('site rows display a configured backup below its primary and omit the label for sites without backups', () => {
  render(
    <SitesPanel
      state={{
        config: {
          ...config,
          sites: [
            { ...site, backup_origin: 'https://backup.example' },
            {
              ...site,
              id: 'other',
              name: 'Other',
              origin: 'https://other.example',
            },
          ],
        },
        devices: [],
        has_active_jobs: false,
        snapshots: [],
        channels: [],
        groups: {},
        profit_rows: [],
        key_ready: true,
      }}
      onSave={vi.fn()}
      onRun={vi.fn()}
    />
  )
  const row = screen.getByRole('row', { name: /Provider/ })
  const primary = within(row).getByText(site.origin)
  expect(primary.nextElementSibling).toHaveTextContent(
    'Backup website origin: https://backup.example'
  )
  expect(screen.getAllByText(/Backup website origin:/)).toHaveLength(1)
})
