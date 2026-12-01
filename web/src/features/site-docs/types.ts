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
export type DocSummary = {
  id: number
  slug: string
  title: string
}

export type DocArticle = DocSummary & { body: string }
export type DocGroup = { id: string; title: string; articles: DocSummary[] }

export type ArticleStatus = 'draft' | 'published' | 'modified' | 'unpublished'
export type AdminSummary = DocSummary & { status: ArticleStatus }
export type AdminGroup = Omit<DocGroup, 'articles'> & {
  articles: AdminSummary[]
}
export type AdminDirectory = { revision: number; groups: AdminGroup[] }
export type AdminArticle = DocArticle & {
  status: ArticleStatus
  version: number
  slug_locked: boolean
}

export type DirectoryInput = {
  revision: number
  groups: { id: string; title: string; article_ids: number[] }[]
}

export type ArticleInput = Pick<DocArticle, 'slug' | 'title' | 'body'> & {
  publish: boolean
}
