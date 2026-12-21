import { request } from '../lib/http'
import type { Listed } from './usage'

export type Found = { path: string; name: string; size: number; modified: number }
export type Sort = 'name' | 'date' | 'size'
export type Filter = { exts: string[]; min: number; age: '' | 'week' | 'month' | 'year' | 'old' }
export type FoundPage = { total: number; bytes: number; per: number; formats: { ext: string; files: number }[]; items: Found[] }

const DAY = 86_400_000
const AGES = { week: 7, month: 30, year: 365, old: 365 }

/** One page of the files of a kind; roots are the storages to look at, none means all local ones */
export function listKind(kind: Listed, roots: string[], f: Filter, sort: Sort, desc: boolean, page: number) {
  const q = new URLSearchParams({ kind, sort, page: String(page) })
  if (desc) q.set('desc', '1')
  for (const r of roots) q.append('root', r)
  for (const e of f.exts) q.append('ext', e)
  if (f.min) q.set('min', String(f.min))
  if (f.age) q.set(f.age === 'old' ? 'until' : 'since', String(Date.now() - AGES[f.age] * DAY))
  return request<FoundPage>(`/api/v1/search/list?${q}`)
}

/** How long a video or audio file plays, in milliseconds */
const known = new Map<string, Promise<number>>()
export function lengthOf(f: Found) {
  const key = `${f.path}|${f.modified}`
  let p = known.get(key)
  if (!p) {
    p = request<{ ms: number }>(`/api/v1/files/length?path=${encodeURIComponent(f.path)}`).then((r) => r.ms)
    p.catch(() => known.delete(key))
    known.set(key, p)
  }
  return p
}
