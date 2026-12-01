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
import type { AxiosResponse } from 'axios'

import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  AdminArticle,
  AdminDirectory,
  ArticleInput,
  DirectoryInput,
  DocArticle,
  DocGroup,
} from './types'

type Envelope<T> = { success: boolean; message: string; data: T }

async function result<T>(
  request: Promise<AxiosResponse<Envelope<T>>>
): Promise<T> {
  const response = await request
  return requireServerSuccess(response.data).data
}

const adminBase = '/api/option/site-docs'

export function fetchPublicDirectory() {
  return result<{ groups: DocGroup[] }>(api.get('/api/docs'))
}

export function fetchPublicArticle(slug: string) {
  return result<DocArticle>(api.get(`/api/docs/${encodeURIComponent(slug)}`))
}

export function fetchAdminDirectory() {
  return result<AdminDirectory>(api.get(`${adminBase}/directory`))
}

export function saveDirectory(input: DirectoryInput) {
  return result<AdminDirectory>(api.put(`${adminBase}/directory`, input))
}

export function fetchAdminArticle(id: number) {
  return result<AdminArticle>(api.get(`${adminBase}/articles/${id}`))
}

export function createArticle(input: ArticleInput & { group_id: string }) {
  return result<AdminArticle>(api.post(`${adminBase}/articles`, input))
}

export function saveArticle(
  id: number,
  input: ArticleInput & { version: number }
) {
  return result<AdminArticle>(api.put(`${adminBase}/articles/${id}`, input))
}

export function unpublishArticle(id: number, version: number) {
  return result<AdminArticle>(
    api.post(`${adminBase}/articles/${id}/unpublish`, { version })
  )
}
