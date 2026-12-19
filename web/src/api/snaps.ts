import { mdhm } from '../lib/format'
import { createStore } from '../lib/store'
import { attempt, request } from '../lib/http'
import { t } from '../lib/i18n'

/** total is the total content inside, absent means not yet calculated; size is the space used only by this one, -1 means not yet calculated (the latest one has to wait for the next) */
export type Snap = { id: string; name: string; t: number; total?: number; size: number; auto: boolean; locked: boolean }
export type SnapPolicy = {
  on: boolean
  every: 'hour' | 'day' | 'week'
  at: string
  /** Weekday for weekly ones, 1–7; 0 was saved earlier and is treated as Monday */
  weekday: number
  keep: number
  /** Take a snapshot before restoring */
  preSnap: boolean
  /** Allow browsing in Files */
  browse: boolean
}
/** When busy is non-empty a restore or clone is in progress; next is the next automatic snapshot, 0 if off */
export type PoolSnaps = { policy: SnapPolicy; snaps: Snap[]; busy: string; pct: number; error: string; next: number }
/** setup is the command when the root component needs updating */
export type Snaps = { pools: Record<string, PoolSnaps>; setup?: string }

export const snaps = createStore<Snaps | null>(null)
export const loadSnaps = () => request<Snaps>('/api/v1/snaps').then(snaps.set, () => {})

/** Automatic names contain server time; show it in this device's time, consistent with the adjacent times */
export const snapName = (x: Snap) => defaultName(x.auto ? x.name.replace(/\d\d-\d\d \d\d:\d\d$/, () => mdhm(x.t)) : x.name)

/** Names YesNAS gives snapshots itself are stored in English; show them in the page's language. Names people typed stay as they are */
export function defaultName(name: string) {
  const manual = /^Manual snapshot (\d+)$/.exec(name)
  if (manual) return t`Manual snapshot ${manual[1]}`
  const auto = /^Automatic snapshot of (.+)$/.exec(name)
  if (auto) return t`Automatic snapshot ${auto[1]}`
  const before = /^Before restore (.+)$/.exec(name)
  if (before) return t`Before restore ${before[1]}`
  return name
}

export async function snapAction(action: string, body: object, done: string) {
  const now = await attempt(request<Snaps>(`/api/v1/snaps/${action}`, 'POST', body), done)
  if (now) snaps.set(now)
  else void loadSnaps()
  return !!now
}

/** Top-level folders in the snapshot, including ones since deleted; empty means no visible content inside; files is the number of files not in any folder, absent means the component doesn't support it yet */
export const snapDirs = (pool: string, id: string) =>
  request<{ dirs?: string[]; empty?: string[]; files?: number }>('/api/v1/snaps/dirs', 'POST', { pool, ids: [id] }).then((r) => ({ dirs: r.dirs ?? [], empty: r.empty ?? [], files: r.files }))

/** In dirs this stands for the top level of the storage pool: clone takes everything, restore takes the files not in any folder */
export const SNAP_TOP = '.'

export const SNAP_EVERY: Record<SnapPolicy['every'], string> = { hour: t`Hourly`, day: t`Daily`, week: t`Weekly` }
export const WEEKDAYS = [t`Mon`, t`Tue`, t`Wed`, t`Thu`, t`Fri`, t`Sat`, t`Sun`]
const dayOf = (p: SnapPolicy) => WEEKDAYS[Math.max(p.weekday, 1) - 1]
export const planText = (p: SnapPolicy) => t`${p.every === 'hour' ? t`Every hour on the hour` : p.every === 'week' ? t`Every ${dayOf(p)} at ${p.at}` : t`Daily at ${p.at}`} · Keep ${p.keep} days`
