import { account } from '../api/auth'
import { backups } from '../api/backups'
import { engine, space } from '../api/docker'
import { containers, containerUsage, disks, events, host, metrics, tasks, volumes } from '../api/live'
import { netMounts } from '../api/mounts'
import { sharing } from '../api/sharing'
import { space as scan } from '../api/space'
import { kinds } from '../api/usage'
import { webApps } from '../api/webapps'
import type { Store } from './store'

/**
 * On opening a page, first show the last content, then replace it in place with the server's latest state: no staring at a blank page, and cards don't jump when data arrives late.
 * Works in new tabs and after reopening the browser; not kept after sign-out, too-old ones aren't used. The data format may change after a system update, so a changed file name means the old one isn't used.
 */
const STORES = { account, backups, engine, space, containers, containerUsage, disks, events, host, live: metrics.live, tasks, volumes, netMounts, sharing, scan, kinds, webApps } as Record<string, Store<unknown>>
const KEY = 'nas.snapshot'
const VERSION = import.meta.url
/** Older than this isn't brought out, so a long-outdated state isn't shown first */
const MAX_AGE = 3 * 24 * 3600_000

function save() {
  try {
    if (!account.get()?.name) return localStorage.removeItem(KEY)
    localStorage.setItem(KEY, JSON.stringify({ v: VERSION, at: Date.now(), data: Object.fromEntries(Object.entries(STORES).map(([k, s]) => [k, s.get()])) }))
  } catch {
    // if it can't be stored, never mind, the next refresh is just a bit slower
  }
}

/** Restore the content from before leaving; returns whether it was restored */
export function restore() {
  window.addEventListener('pagehide', save)
  // pagehide may not fire in time when closing a tab, so also save when going to the background
  document.addEventListener('visibilitychange', () => document.hidden && save())
  sessionStorage.removeItem(KEY) // it used to be stored here
  account.subscribe(() => account.get()?.name || localStorage.removeItem(KEY))
  try {
    const old = JSON.parse(localStorage.getItem(KEY) ?? 'null')
    if (old?.v !== VERSION || !(Date.now() - old.at < MAX_AGE)) return false
    for (const [k, v] of Object.entries(old.data)) if (v != null) STORES[k]?.set(v)
    return true
  } catch {
    return false
  }
}
