import { fireEvent, render, screen, within } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'

import { DEFAULT_CONFIG, DEFAULT_PARAMETER_ENABLED } from '../../../constants'
import { PlaygroundParameterPanel } from '../playground-parameter-panel'

vi.mock('@/hooks/use-mobile', () => ({ useIsMobile: () => true }))

it('assigns the remaining bottom sheet height to the scrollable parameter controls', async () => {
  render(
    <TooltipProvider>
      <PlaygroundParameterPanel
        config={DEFAULT_CONFIG}
        parameterEnabled={DEFAULT_PARAMETER_ENABLED}
        onConfigChange={vi.fn()}
        onParameterEnabledChange={vi.fn()}
      />
    </TooltipProvider>
  )
  fireEvent.click(screen.getByRole('button', { name: 'Parameters' }))
  const sheet = await screen.findByRole('dialog', {
    name: 'Parameter settings',
  })
  const controls = within(sheet)
    .getByRole('switch', { name: 'Enable Temperature' })
    .closest('.overflow-y-auto')
  expect(controls).toHaveClass('min-h-0', 'flex-1', 'overscroll-contain')
  expect(controls).not.toHaveClass('max-h-[min(28rem,calc(100vh-10rem))]')
})
