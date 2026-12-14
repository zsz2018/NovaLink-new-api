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
import { useCallback, useEffect, useRef, useState } from 'react'

export interface DocSection {
  anchor: string
  level: number
  text: string
  element: HTMLElement
}

export function sectionFromHash(hash: string) {
  try {
    return decodeURIComponent(hash.replace(/^#/, ''))
  } catch {
    return ''
  }
}

/** Index the sanitized document that the reader actually sees, including inline markup. */
export function useDocSections(preview: boolean) {
  const viewport = useRef<HTMLDivElement>(null)
  const [sections, setSections] = useState<DocSection[]>([])
  const [codeBlocks, setCodeBlocks] = useState<
    { element: HTMLElement; value: string }[]
  >([])
  const [active, setActive] = useState('')

  const content = useCallback(
    (node: HTMLDivElement | null) => {
      if (!node) {
        setSections([])
        setCodeBlocks([])
        return
      }
      const nextSections: DocSection[] = []
      const used = new Set<string>()
      const suffixes = new Map<string, number>()
      const existingIds = new Set(
        preview
          ? []
          : Array.from(
              document.querySelectorAll('[id]'),
              (element) => element.id
            )
      )
      const headings = node.querySelectorAll<HTMLElement>('h2, h3, h4')
      for (const heading of headings) {
        const text = heading.textContent.trim()
        if (!text) continue
        const base =
          text
            .normalize('NFKC')
            .toLowerCase()
            .replaceAll(/[^\p{L}\p{M}\p{N}\s_-]/gu, '')
            .trim()
            .replaceAll(/\s+/g, '-') || 'section'
        let anchor = base
        let suffix = suffixes.get(base) ?? 2
        while (used.has(anchor)) anchor = `${base}-${suffix++}`
        used.add(anchor)
        suffixes.set(base, suffix)
        // Native public anchors also work with keyboard navigation and the browser history.
        // Previews can be mounted twice, so their chapter jumps stay in this component.
        if (!preview && !existingIds.has(anchor)) heading.id = anchor
        nextSections.push({
          anchor,
          text,
          level: Number(heading.tagName.slice(1)),
          element: heading,
        })
      }
      setSections(nextSections)
      setCodeBlocks(
        [...node.querySelectorAll<HTMLElement>('pre')].flatMap((element) => {
          const code = element.querySelector(':scope > code')
          return code ? [{ element, value: code.textContent ?? '' }] : []
        })
      )
    },
    [preview]
  )

  const jump = useCallback(
    (anchor: string) => {
      const section = sections.find((item) => item.anchor === anchor)
      if (!section) return
      const local = viewport.current
      if (preview && local) {
        local.scrollTop +=
          section.element.getBoundingClientRect().top -
          local.getBoundingClientRect().top -
          16
      } else {
        section.element.scrollIntoView({ block: 'start' })
      }
      setActive(anchor)
    },
    [sections, preview]
  )

  useEffect(() => {
    const local = preview ? viewport.current : null
    const target = local ?? window
    const update = () => {
      const threshold = local ? local.getBoundingClientRect().top + 18 : 82
      let selected = sections[0]?.anchor ?? ''
      for (const section of sections) {
        if (section.element.getBoundingClientRect().top > threshold) break
        selected = section.anchor
      }
      const scroll = local ?? document.scrollingElement
      if (
        scroll &&
        scroll.scrollTop > 0 &&
        scroll.scrollTop + scroll.clientHeight >= scroll.scrollHeight - 2
      ) {
        selected = sections.at(-1)?.anchor ?? ''
      }
      setActive(selected)
    }
    update()
    let frame = 0
    const schedule = () => {
      if (!frame) {
        frame = requestAnimationFrame(() => {
          frame = 0
          update()
        })
      }
    }
    target.addEventListener('scroll', schedule, { passive: true })
    window.addEventListener('resize', schedule)
    return () => {
      target.removeEventListener('scroll', schedule)
      window.removeEventListener('resize', schedule)
      cancelAnimationFrame(frame)
    }
  }, [sections, preview])

  useEffect(() => {
    if (preview) return
    const restore = () => jump(sectionFromHash(window.location.hash))
    restore()
    window.addEventListener('hashchange', restore)
    window.addEventListener('popstate', restore)
    return () => {
      window.removeEventListener('hashchange', restore)
      window.removeEventListener('popstate', restore)
    }
  }, [jump, preview])
  const resetScroll = () => {
    if (preview && viewport.current) viewport.current.scrollTop = 0
  }
  return { sections, codeBlocks, active, jump, viewport, content, resetScroll }
}
