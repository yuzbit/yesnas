import { createStore } from '../lib/store'
import { toast } from '../lib/toast'
import { disks } from './live'
import { t } from '../lib/i18n'
import { shownInPage } from './tasks'

export type PoolAction =
  'mount' | 'unmount' | 'eject' | 'rename' | 'create' | 'format' | 'delete' | 'expand' | 'replace' | 'spare' | 'unspare' | 'scrub' | 'bench' | 'key' | 'test' | 'wipe' | 'system' | 'locate'
type Body = { pool?: string; name?: string; disks?: string[]; from?: string; level?: string; fs?: string; enc?: boolean; full?: boolean; system?: boolean }

const DOING: Partial<Record<PoolAction, string>> = { mount: t`Mounting…`, unmount: t`Unmounting…`, eject: t`Ejecting`, format: t`Formatting…`, delete: t`Deleting…`, bench: t`Testing speed…` }

/** Operations in progress, keyed by storage pool or drive id (new for creating), valued with the displayed text */
export const poolBusy = createStore<Record<string, string>>({})

/** Run a storage operation; on success drives and pools are already up to date, on failure show the reason and return null */
export async function manage(action: PoolAction, done: string, body: Body): Promise<{ key?: string } | null> {
  const id = body.pool ?? (action === 'create' ? 'new' : body.disks![0])
  if (poolBusy.get()[id]) return null
  poolBusy.set((b) => ({ ...b, [id]: DOING[action] ?? t`Please wait` }))
  // the pool or drive shows it is busy right where it was clicked
  shownInPage()
  const res = await fetch(`/api/v1/pools/${action}`, { method: 'POST', body: JSON.stringify(body) }).catch(() => null)
  const out = await res?.json().catch(() => null)
  poolBusy.set(({ [id]: _, ...rest }) => rest)
  if (!res?.ok || !out) {
    toast.error(t`Something went wrong`, { desc: out?.error || t`Can't connect to the server`, duration: 8000 })
    return null
  }
  if (out.disks) disks.set(out)
  if (done) toast.ok(done)
  return out
}
