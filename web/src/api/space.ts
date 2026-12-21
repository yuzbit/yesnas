import { createStore, useStore } from '../lib/store'
import { request } from '../lib/http'
import { usePoll } from '../lib/hooks'

export type Source = { kind: string; bytes: number; dir?: string }
/** exact true means net growth; when the record is too short only additions are counted, so it is an estimate */
export type Growth = { days: number; exact: boolean; total: number; sources: Source[]; left?: number; full?: string }
export type Tip = { kind: 'dupes' | 'builds' | 'images' | 'trash' | 'snaps' | 'logs'; bytes: number; count?: number }
export type Dupe = { size: number; paths: string[] }
/** A folder or large file; mod is the date of the last modification, main is the main file type */
export type Item = { kind: 'dir' | 'file'; path?: string; bytes: number; files?: number; mod?: string; main?: string; used?: boolean }
export type Group = { kind: 'installers' | 'partial' | 'junk'; bytes: number; count: number; items: Item[] }
export type Root = { name: string; path: string; used: number; free: number; kinds: Record<string, number>; system?: boolean; growth: Growth[]; months?: Record<string, Record<string, number>>; ages?: number[]; clean?: Group[] }
type Space = { report: { at: number; growth: Growth[]; tips: Tip[]; dupes: Dupe[]; roots?: Root[]; folders?: Item[]; files?: Item[] } | null; busy: boolean }

export const space = createStore<Space>({ report: null, busy: true })
const load = () => request<Space>('/api/v1/space').then(space.set, () => {})
export const rescan = () => request('/api/v1/space/scan', 'POST').then(load, () => {})

/** Check every 3 seconds while still calculating */
export function useSpace() {
  const s = useStore(space)
  usePoll(load, s.busy ? 3000 : 300_000)
  return s
}
