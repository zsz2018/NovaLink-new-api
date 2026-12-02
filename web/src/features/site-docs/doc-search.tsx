import { FileText } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  Command,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import { useSearch } from '@/context/search-provider'

import type { DocGroup } from './types'

export function DocSearch(props: {
  groups: DocGroup[]
  onSelect: (slug: string) => void
}) {
  const { t } = useTranslation()
  const { open, setOpen } = useSearch()
  const title = t('Search documents')
  const description = t('Search by title or group')

  return (
    <CommandDialog
      open={open}
      onOpenChange={setOpen}
      title={title}
      description={description}
      showCloseButton
    >
      <Command label={title}>
        <CommandInput placeholder={description} className='pe-8' />
        <CommandList>
          <CommandEmpty>{t('No results found.')}</CommandEmpty>
          {props.groups.map((group) => (
            <CommandGroup key={group.id} heading={group.title}>
              {group.articles.map((article) => (
                <CommandItem
                  key={article.id}
                  value={`${article.title} ${article.slug}`}
                  keywords={[group.title]}
                  onSelect={() => {
                    setOpen(false)
                    props.onSelect(article.slug)
                  }}
                >
                  <FileText aria-hidden='true' />
                  <span className='min-w-0 wrap-anywhere'>{article.title}</span>
                </CommandItem>
              ))}
            </CommandGroup>
          ))}
        </CommandList>
      </Command>
    </CommandDialog>
  )
}
