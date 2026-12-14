import { render, screen } from '@testing-library/react'
import { expect, it } from 'vitest'

import { WebPreview, WebPreviewBody } from '../web-preview'

it('isolates preview scripts from the dashboard origin even for a local URL', () => {
  render(
    <WebPreview defaultUrl='/preview'>
      <WebPreviewBody />
    </WebPreview>
  )
  const preview = screen.getByTitle('Preview')
  expect(preview).toHaveAttribute('src', '/preview')
  const permissions = preview.getAttribute('sandbox')?.split(/\s+/)
  expect(permissions).toContain('allow-scripts')
  expect(permissions).not.toContain('allow-same-origin')
})
