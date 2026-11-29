import { Info } from 'lucide-react'
import { useId, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

export function InfoTooltip(props: { label: string; children: ReactNode }) {
  const { t } = useTranslation()
  const id = useId()
  return (
    <Tooltip>
      <TooltipTrigger
        aria-describedby={id}
        render={
          <Button
            type='button'
            variant='ghost'
            size='icon-xs'
            className='text-muted-foreground shrink-0'
            aria-label={t('Details for {{metric}}', { metric: props.label })}
          />
        }
      >
        <Info className='size-3.5' aria-hidden='true' />
      </TooltipTrigger>
      <TooltipContent
        id={id}
        role='tooltip'
        className='block max-w-[min(24rem,calc(100vw-2rem))] space-y-2 [overflow-wrap:anywhere]'
      >
        {props.children}
      </TooltipContent>
    </Tooltip>
  )
}
