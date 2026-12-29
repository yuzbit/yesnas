import type { Account } from './auth'
import { account } from './auth'
import { createContext, useCallback, useContext } from 'react'
import { useStore } from '../lib/store'
import { webApps } from './webapps'
import { t } from '../lib/i18n'

export type Feature = 'home' | 'files' | 'photos' | 'downloads' | 'storage' | 'apps' | 'vm' | 'terminal' | 'system'
/** Feature permissions: the level for each feature (0 none, 1 view, 2 change, 3 also delete), whether SSH is allowed, and whether the web UI can be used from outside the network */
export type Folder = { path: string; write: boolean }
/** data is the folders that can be browsed in Files */
export type Access = { apps: Partial<Record<Feature, number>>; ssh: boolean; remote: boolean; data?: Folder[] }
/** A user's own settings: missing items follow the user's groups, set items override them */
export type Own = { apps?: Partial<Record<Feature, number>>; ssh?: boolean; remote?: boolean; data?: Folder[] }
/** Which feature is needed; admin means only administrators, e.g. managing users */
export type Need = Feature | 'admin'

export const FEATURES: { id: Feature; name: string; desc: string }[] = [
  { id: 'home', name: t`Overview`, desc: t`Status, apps, tasks and activity on the home page` },
  { id: 'files', name: t`Files`, desc: t`Browse, upload and share files` },
  { id: 'photos', name: t`Photos@app`, desc: t`Their own photos and albums` },
  { id: 'downloads', name: t`Downloads`, desc: t`Download files and torrents, each with their own list` },
  { id: 'storage', name: t`Storage`, desc: t`Storage pools, drives, shared folders and backups` },
  { id: 'apps', name: t`Apps`, desc: t`Containers and App Center` },
  { id: 'vm', name: t`Virtual machines`, desc: t`Run other operating systems` },
  { id: 'terminal', name: t`Terminal`, desc: t`Full access to the system, same as an admin` },
  { id: 'system', name: t`System`, desc: t`Background tasks, logs and settings` },
]

/** The embedded apps that are a feature too (see internal/webapps); they can only be used or not */
export const isApp = (f: string) => f === 'photos' || f === 'downloads'

/** The features there are on this NAS: an app counts once it is installed */
export function useFeatures() {
  const apps = useStore(webApps)
  return FEATURES.filter((f) => !isApp(f.id) || apps.some((a) => a.id === f.id))
}

// Only read-only and read-write; 2 is the old "Change" level and becomes read-write on save
export const LEVEL_NAME = [t`No access`, t`Read-only`, t`Read & write`, t`Read & write`]

export const NO_ACCESS: Access = { apps: {}, ssh: false, remote: false, data: [] }

/** Merge two permission sets, taking the higher value of each item */
export function merge(a: Access | undefined, b: Access | undefined): Access {
  const apps: Access['apps'] = { ...a?.apps }
  for (const [f, v] of Object.entries(b?.apps ?? {})) apps[f as Feature] = Math.max(apps[f as Feature] ?? 0, v ?? 0)
  const data = [...(a?.data ?? [])]
  for (const f of b?.data ?? []) {
    const i = data.findIndex((x) => x.path === f.path)
    if (i < 0) data.push(f)
    else data[i] = { path: f.path, write: data[i].write || f.write }
  }
  return { apps, ssh: !!a?.ssh || !!b?.ssh, remote: !!a?.remote || !!b?.remote, data }
}

/** A user's effective permissions: those of their groups, overridden by their own settings */
export function over(own: Own | undefined, group: Access): Access {
  const apps: Access['apps'] = { ...group.apps }
  for (const [f, v] of Object.entries(own?.apps ?? {})) apps[f as Feature] = v
  return { apps, ssh: own?.ssh ?? group.ssh, remote: own?.remote ?? group.remote, data: own?.data ?? group.data ?? [] }
}

/** Used when editing a group: fill in every item */
export const full = (o: Own): Access => ({ apps: o.apps ?? {}, ssh: !!o.ssh, remote: !!o.remote, data: o.data ?? [] })

export const usesWeb = (a: Access) => Object.values(a.apps).some((v) => (v ?? 0) > 0)

/** Whether the current user has this level; administrators always do */
/** Level for the current page's feature: 0 none, 1 view, 2 change, 3 delete; administrators and pages without a feature get 3 */
export const levelOf = (a: Account | null, need?: Need) => (!need || a?.admin ? 3 : need === 'admin' ? 0 : (a?.perm?.apps[need] ?? 0))
export const PageLevel = createContext(3)
export const usePageLevel = () => useContext(PageLevel)
/** Whether the current page allows changes (2) or deletes (3) */
export const useEdit = (level = 2) => useContext(PageLevel) >= level

/** View-only menu items, available to everyone */
// Menu labels may already be translated, so match both the English and the translated text
const VIEW_ONLY = ['Copy', 'View', 'Show', 'Open', 'Download', 'Search here', 'Select all', 'Insert path']
const viewOnly = (label: string) => VIEW_ONLY.some((w) => label.startsWith(w) || label.startsWith(t(w)))
/** Drop menu items the current page level does not allow: red ones need "Delete", other changes need "Change" */
export function menuFor<T extends { divider?: boolean; label?: string; danger?: boolean; safe?: boolean }>(items: T[], level: number): T[] {
  if (level >= 3) return items
  const kept = items.filter((it) => it.divider || it.safe || (it.danger ? level >= 3 : level >= 2 || viewOnly(it.label ?? '')))
  // Remove leading, trailing and repeated dividers
  return kept.filter((it, i) => !it.divider || (i > 0 && i < kept.length - 1 && !kept[i - 1].divider))
}

export const allowed = (a: Account | null, need?: Need, level = 1) => !need || !!a?.admin || (need !== 'admin' && (a?.perm?.apps[need] ?? 0) >= level)

export function useCan() {
  const a = useStore(account)
  return useCallback((need?: Need, level = 1) => allowed(a, need, level), [a])
}

const STORAGE_TABS = ['pools', 'disks', 'shares', 'backup', 'snaps']

/** Groups of the system settings only admins see */
const ADMIN_SETTINGS = ['ai', 'photos']

/** Which feature a page belongs to */
export function pageNeed(route: string, tab: string | null): Need | undefined {
  if (route === 'nas') return !tab || STORAGE_TABS.includes(tab) ? 'storage' : tab === 'users' ? 'admin' : 'system'
  return ({ home: 'home', files: 'files', apps: 'apps', vm: 'vm', terminal: 'terminal', tasks: 'system', logs: 'system' } as Record<string, Feature>)[route]
}

/** Which feature a link belongs to, e.g. #/nas?tab=disks */
export function hrefNeed(href: string) {
  const [path, query] = href.replace(/^#\/?/, '').split('?')
  const q = new URLSearchParams(query)
  const app = path.split('/')[1]
  if (path.startsWith('app/')) return isApp(app) ? (app as Feature) : undefined
  if (ADMIN_SETTINGS.includes(q.get('go') ?? '')) return 'admin'
  return pageNeed(path.split('/')[0] || 'home', q.get('tab'))
}

const SHORT = ['', '{0} read-only', '{0} read and write', '{0} read and write']

/** One-line permission summary, e.g. "Files read-write · Storage read-only · SSH" */
export function accessText(a: Access, admin: boolean) {
  const apps = admin ? [t`All features`] : FEATURES.filter((f) => (a.apps[f.id] ?? 0) > 0).map((f) => (isApp(f.id) ? f.name : t(SHORT[a.apps[f.id] ?? 0], f.name)))
  const n = admin ? 0 : (a.data?.length ?? 0)
  const parts = [...(apps.length ? apps : [t`Shared folders only`]), ...(n ? [t`${n} folders`] : []), ...(a.ssh ? ['SSH'] : []), ...(a.remote ? [t`Remote access`] : [])]
  return parts.join(' · ')
}
