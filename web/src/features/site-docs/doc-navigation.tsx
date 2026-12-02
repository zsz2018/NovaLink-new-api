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
import { Link } from '@tanstack/react-router'
import { ChevronDown } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from '@/components/ui/sheet'
import { cn } from '@/lib/utils'

import type { DocGroup } from './types'
import type { DocSection } from './use-doc-sections'

export function DocDirectory(props: {
  groups: DocGroup[]
  slug: string
  preview: boolean
}) {
  const { t } = useTranslation()
  const [closed, setClosed] = useState<Set<string>>(new Set())
  return (
    <nav aria-label={t('Document directory')} className='space-y-4'>
      {props.groups.map((group) => (
        <div key={group.id}>
          <Button
            variant='ghost'
            aria-expanded={!closed.has(group.id)}
            className='h-auto w-full justify-between gap-1 px-2 py-1.5 text-left whitespace-normal'
            onClick={() =>
              setClosed((previous) => {
                const next = new Set(previous)
                if (next.has(group.id)) next.delete(group.id)
                else next.add(group.id)
                return next
              })
            }
          >
            <span className='min-w-0 break-words'>{group.title}</span>
            <ChevronDown
              aria-hidden
              className={cn(
                'text-muted-foreground size-3.5',
                closed.has(group.id) && '-rotate-90'
              )}
            />
          </Button>
          {!closed.has(group.id) && (
            <ul className='border-border mt-1 ml-3 space-y-1 border-s ps-2'>
              {group.articles.map((item) => {
                const current = props.slug === item.slug
                const linkProps = {
                  'aria-current': current ? ('page' as const) : undefined,
                  className: cn(
                    'text-muted-foreground hover:text-foreground block rounded-md px-2 py-1.5 text-sm break-words',
                    current && 'bg-muted text-foreground font-medium'
                  ),
                  children: item.title,
                }
                return (
                  <li key={item.id}>
                    {props.preview ? (
                      <a
                        href={`/docs/${encodeURIComponent(item.slug)}`}
                        {...linkProps}
                      />
                    ) : (
                      <Link
                        to='/docs/$slug'
                        params={{ slug: item.slug }}
                        {...linkProps}
                      />
                    )}
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      ))}
    </nav>
  )
}

export function DocOutline(props: {
  sections: DocSection[]
  active: string
  path: string
  shareable: boolean
}) {
  const { t } = useTranslation()
  return (
    <nav aria-label={t('On this page')}>
      <ul className='border-border border-s'>
        {props.sections.map((section) => {
          const href = `${props.path}#${encodeURIComponent(section.anchor)}`
          return (
            <li key={section.anchor} className='group/section flex items-start'>
              <a
                href={href}
                aria-current={
                  props.active === section.anchor ? 'location' : undefined
                }
                className={cn(
                  'text-muted-foreground hover:text-foreground -ms-px min-w-0 flex-1 border-s-2 border-transparent py-1 pe-1 ps-3 text-sm wrap-anywhere',
                  section.level === 3 && 'ps-6',
                  section.level === 4 && 'ps-9',
                  props.active === section.anchor &&
                    'border-primary text-primary font-medium'
                )}
              >
                {section.text}
              </a>
              {props.shareable && (
                <CopyButton
                  value={new URL(href, window.location.origin).href}
                  aria-label={t('Copy section link')}
                  size='sm'
                  className='size-6 p-0 group-focus-within/section:opacity-100 group-hover/section:opacity-100 pointer-fine:opacity-0'
                />
              )}
            </li>
          )
        })}
      </ul>
    </nav>
  )
}

export function DocNavSheet(props: {
  title: string
  side: 'left' | 'right'
  icon: ReactNode
  children: ReactNode
  className: string
}) {
  const [open, setOpen] = useState(false)
  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetTrigger
        render={
          <Button variant='outline' size='sm' className={props.className} />
        }
      >
        {props.icon}
        {props.title}
      </SheetTrigger>
      <SheetContent side={props.side}>
        <SheetHeader>
          <SheetTitle>{props.title}</SheetTitle>
        </SheetHeader>
        <div
          className='min-h-0 overflow-y-auto px-4 pb-6'
          onClick={(event) => {
            if (
              event.target instanceof Element &&
              event.target.closest('a[href]')
            ) {
              setOpen(false)
            }
          }}
        >
          {props.children}
        </div>
      </SheetContent>
    </Sheet>
  )
}
