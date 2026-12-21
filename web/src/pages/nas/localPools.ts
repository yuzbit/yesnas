import type { Root } from '../../api/space'
import { listed, partsOf, type Part, type useKinds } from '../../api/usage'
import type { Disk, Layout, Pool } from '../../api/types'

/** On a USB drive: comes and goes, so it isn't counted as this NAS's own storage */
export const onUsb = (p: Pool, disks: Disk[]) => p.disks.some((id) => disks.find((d) => d.id === id)?.kind === 'USB')

/** Storage pools on this NAS's own drives */
export const localPools = ({ pools, disks }: Layout) => pools.filter((p) => !onUsb(p, disks))

/** Capacity of the mounted ones; total is what files can use, so used and free add up to it */
export function capacity(pools: Pool[]) {
  const on = pools.filter((p) => p.mount)
  const used = on.reduce((a, p) => a + p.used, 0)
  const free = on.reduce((a, p) => a + p.free, 0)
  return { used, free, total: used + free }
}

export const poolParts = (p: Pool, kinds: ReturnType<typeof useKinds>, roots?: Root[]) => partsOf(kinds?.[p.mount], roots?.find((r) => r.path === p.mount)?.kinds, p.mount ? p.used : 0)

/** Percentage of the total: write <1% when under 1% */
export const share = (n: number, total: number) => (!total || !n ? '0%' : n / total < 0.01 ? '<1%' : `${Math.round((n / total) * 100)}%`)

export const spaceLink = (view: string, pool?: string) => `#/nas?tab=pools&view=${view}${pool ? `&in=${encodeURIComponent(pool)}` : ''}`

/** Where a part opens: files as a list, the others on the page that manages them. each holds the parts of every pool in pools, picked the pool chosen on the page */
export function partLink(id: string, pools: Pool[], each: Part[][], picked = '') {
  if (listed(id)) return spaceLink(id, picked)
  if (id === 'docker') return '#/apps'
  if (id === 'vm') return '#/vm'
  if (id === 'trash') return '#/files?place=trash'
  if (id !== 'snaps') return ''
  // the pool whose snapshots take the most
  const of = (i: number) => each[i].find((x) => x.id === 'snaps')?.n ?? 0
  const i = pools.reduce((best, _, i) => (of(i) > of(best) ? i : best), 0)
  return `#/nas?tab=pools&pool=${encodeURIComponent(pools[i].id)}`
}

/** Largest first, with Other at the end */
export const bySize = (parts: Part[]) => [...parts].sort((a, b) => Number(a.id === 'other') - Number(b.id === 'other') || b.n - a.n)
