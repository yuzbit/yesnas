import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Highlight } from '../components/Highlight'
import { levelOf, PageLevel, useCan, useEdit } from '../api/access'
import { account } from '../api/auth'
import { loadSharing, sharing } from '../api/sharing'
import { DataTable, type Column } from '../components/DataTable'
import { Checkbox, Field, Input, SearchInput, Select } from '../components/form'
import { FileThumb } from '../components/FileIcon'
import { Icon } from '../components/Icon'
import { ICON } from '../components/icons'
import { Dialog, Menu, useContextMenu, type MenuItem } from '../components/overlay'
import { DialogActions, Button, EmptyState, IconButton, PageHead, RoundButton, Spinner } from '../components/ui'
import { act, clipboard, dirSize, download, home, paste, KIND_ICON, kindOf, listDir, loadHome, shareLink, stopLink, type Entry, type Kind, type Listing, working } from '../api/files'
import { dropped, pick, upload } from '../api/upload'
import { disks } from '../api/live'
import { useRunning } from '../api/tasks'
import { showPreview } from '../lib/previews'
import { cn } from '../lib/cn'
import { isTouch, useNarrow, usePhone } from '../lib/device'
import { useMore } from '../lib/hooks'
import { confirm } from '../lib/confirm'
import { ago, bytes, disk } from '../lib/format'
import { useStore } from '../lib/store'
import { toast } from '../lib/toast'
import { useLast } from '../lib/hooks'
import { dropQuery, navigate, useQueryParam } from '../lib/router'
import { canExtract, extract } from './files/Extract'
import { Storages } from './files/Storages'
import { Backups } from './nas/Backups'
import { Setup } from './nas/Setup'
import { Shares } from './nas/Shares'
import { appById } from '../lib/apps'
import { t } from '../lib/i18n'
import { failed } from '../lib/http'

const KIND_NAME: Record<Kind, string> = { folder: t`Folder`, image: t`Image`, video: t`Video`, audio: t`Audio`, doc: t`Document`, zip: t`Archive`, disc: t`Disk image`, file: t`Files` }
const typeOf = (e: Entry) => KIND_NAME[kindOf(e)]
type Place = 'mine' | 'storage' | 'shared' | 'recent' | 'starred' | 'trash'
/** Places whose folders, once opened, keep the place in the sidebar and path */
const TRAIL: Place[] = ['shared', 'starred', 'recent']
const PLACES: { id: Place; name: string; icon: string; narrow?: boolean }[] = [
  { id: 'mine', name: t`My Files`, icon: ICON.folder },
  // on desktop the sidebar lists the storages below; on narrow screens that part doesn't fit, so enter from here
  { id: 'storage', name: t`Storage`, icon: ICON.disk, narrow: true },
  { id: 'shared', name: t`Shared folders`, icon: ICON.share },
  { id: 'recent', name: t`Recents`, icon: ICON.clock },
  { id: 'starred', name: t`Favorites`, icon: ICON.star },
  { id: 'trash', name: t`Trash`, icon: ICON.trash },
]

type Sort = 'name' | 'modified' | 'kind' | 'size'
/** Direction on the first click: time and size go from large to small */
const DOWN: Record<Sort, boolean> = { name: false, modified: true, kind: false, size: true }
type Naming = { mode: 'new'; file?: boolean } | { mode: 'rename'; entry: Entry } | null

const idOf = (e: Entry) => e.id ?? e.path
const parentOf = (p: string) => p.slice(0, p.lastIndexOf('/')) || '/'

/** Two joined buttons: the left uploads files, the icon on the right uploads a folder */
function UploadButtons({ dir, disabled }: { dir: string; disabled?: boolean }) {
  const go = (folder: boolean) => pick(folder, (p) => void upload(dir, p))
  return (
    <span className="inline-flex">
      <Button icon={ICON.upload} className="rounded-r-none!" disabled={disabled} onClick={() => go(false)}>
        {t`Upload`}
      </Button>
      <Button
        icon={ICON.folder}
        className="rounded-l-none! border-l-[0.5px]! border-l-white/10! px-2.5!"
        disabled={disabled}
        onClick={() => go(true)}
        aria-label={t`Upload folder`}
        title={t`Upload folder`}
      />
    </span>
  )
}

/** Names of the storage kinds */
const STORE: Record<string, string> = {
  pool: t`Storage pools`,
  system: t`System drive`,
  snap: t`Snapshot`,
  smb: 'SMB',
  nfs: 'NFS',
  webdav: 'WebDAV',
  ftp: 'FTP',
  sftp: 'SFTP',
  s3: 'S3',
  drive: t`Cloud drive`,
  onedrive: t`Cloud drive`,
  dropbox: t`Cloud drive`,
}

const Busy = () => (
  <span className="flex size-full items-center justify-center text-sub">
    <Spinner size={16} />
  </span>
)

export function Files() {
  const h = useStore(home)
  const doing = useStore(working)
  const layout = useStore(disks)
  const clip = useStore(clipboard)
  const { show, menu } = useContextMenu()
  const edit = useEdit()
  const del = useEdit(3)
  const can = useCan()
  // the location is kept in the address bar: after refresh it is still the same folder, and browser back goes to the previous folder
  const at = useQueryParam('place')
  const path = useQueryParam('path')
  /** the item to locate when coming from search */
  const aim = useQueryParam('file')
  const toPlace = PLACES.find((p) => p.id === at)?.id ?? 'mine'
  /** Backup tasks are shown here in place of the file list */
  const backup = at === 'backup' && can('storage')
  /** Those who manage storage get the shared folders with their settings, in place of the plain list */
  const manage = at === 'shared' && can('storage')
  const files = useStore(sharing)
  const me = useStore(account)
  const storage = can('storage')
  useEffect(() => void (storage && loadSharing()), [storage, at])
  /** your own personal folder; "My files" opens it */
  const mine = h?.mine ?? ''
  const to = (toPlace === 'mine' && (path || mine)) || ''
  // A folder opened from Shared folders, Starred or Recent stays under that place: the sidebar keeps it lit and the path starts from it
  const fromAt = useQueryParam('from')
  const base = useQueryParam('base') ?? ''
  const trail = TRAIL.find((x) => x === fromAt && !!base && (to === base || to.startsWith(`${base}/`)))
  const [dir, setDir] = useState<Listing | null>(null)
  const [fail, setFail] = useState({ path: '', why: '' })
  // until the new folder has been read, the view stays where it was instead of clearing first
  const last = useRef<{ place: Place; cwd: string } | null>(null)
  const wait = !!to && dir?.path !== to && fail.path !== to
  /** cwd is the current folder in My files; empty is the top level, listing the storages */
  const { place, cwd } = (wait && last.current) || { place: toPlace, cwd: to }
  const gone = fail.path === cwd ? fail.why : ''
  // don't record while it's unknown where "My files" is, to avoid flashing the top level first after a refresh
  useEffect(() => void (h && (last.current = { place, cwd })), [place, cwd, h])
  const [view, setView] = useState<'list' | 'grid'>(() => (localStorage.getItem('files.view') === 'grid' ? 'grid' : 'list'))
  /** Also list hidden files and the folders the system keeps */
  const [hid, setHid] = useState(() => localStorage.getItem('files.hidden') === '1')
  const showHidden = (on: boolean) => (localStorage.setItem('files.hidden', on ? '1' : '0'), setHid(on))
  const [q, setQ] = useState('')
  const [sort, setSort] = useState<{ by: Sort; down: boolean } | null>(null)
  const [sel, setSel] = useState<Set<string>>(new Set())
  // folder where "Calculate size" was clicked: null means still calculating
  const [counted, setCounted] = useState<{ at: string; map: Record<string, number | null> }>({ at: '', map: {} })
  const sizes = counted.at === cwd ? counted.map : {}
  const setSize = (path: string, v?: number | null) =>
    setCounted((c) => {
      const map = c.at === cwd ? { ...c.map } : {}
      if (v === undefined) delete map[path]
      else map[path] = v
      return { at: cwd, map }
    })
  const phone = usePhone()
  const narrow = useNarrow()
  /** on mobile the checkboxes aren't shown normally; enter selection from the menu */
  const [choosing, setChoosing] = useState(false)
  /** search box on mobile, opened from the menu */
  const [seek, setSeek] = useState(false)
  const [spot, setSpot] = useState('')
  const [naming, setNaming] = useState<Naming>(null)
  const [drag, setDrag] = useState(false)

  // files appear after a background copy finishes
  const running = useRunning()
  useEffect(() => void loadHome(), [running])
  const want = useRef(to)
  want.current = to
  const load = useCallback(
    async (path: string) => {
      if (path)
        await listDir(path, hid).then(
          (d) => path === want.current && (setDir(d), setFail({ path: '', why: '' })),
          (e: Error) => path === want.current && (setDir(null), setFail({ path, why: e.message })),
        )
    },
    [hid],
  )
  // after any change home is updated, and the current folder re-reads with it
  useEffect(() => void load(to), [to, h, load])
  // while something is being copied in the background, show the files as they arrive
  useEffect(() => {
    if (!running) return
    let timer = 0
    let over = false
    const again = () => {
      timer = window.setTimeout(async () => {
        if (!document.hidden) await load(want.current)
        if (!over) again()
      }, 3000)
    }
    again()
    return () => ((over = true), clearTimeout(timer))
  }, [running, load])
  const [fresh, setFresh] = useState(false)
  const refresh = async () => {
    if (fresh) return
    setFresh(true)
    // spin even when the read is very fast, so you can tell it refreshed
    await Promise.all([loadHome(), load(want.current), new Promise((ok) => setTimeout(ok, 600))])
    setFresh(false)
  }

  const inside = place === 'mine' && !!cwd
  const here = dir?.path === cwd ? dir : null
  // after waiting a long time, disable upload for now, so files don't go to the old folder
  const [slow, setSlow] = useState(false)
  useEffect(() => {
    if (!wait) return
    const t = setTimeout(() => setSlow(true), 250)
    return () => (clearTimeout(t), setSlow(false))
  }, [wait])
  const canWrite = inside && !!here?.write && !slow
  // members' shared folders aren't under "Folders", but their names must still be findable
  const root = [...(h?.places ?? []), ...(h?.shared ?? []).map((e) => ({ name: e.name, path: e.path, free: 0, kind: 'folder' }))]
    .filter((p) => cwd === p.path || cwd.startsWith(`${p.path}/`))
    .sort((a, b) => b.path.length - a.path.length)[0]
  const loading = inside ? !here && !gone : !h

  const entries = useMemo(() => {
    const list =
      place === 'storage'
        ? (h?.places ?? []).map((p): Entry => ({ path: p.path, name: p.name, dir: true, size: 0, items: -1, modified: 0, shared: false, starred: false }))
        : place !== 'mine'
          ? (h?.[place] ?? [])
          : cwd
            ? (here?.entries ?? [])
            : (h?.places ?? []).map((p): Entry => ({ path: p.path, name: p.name, dir: true, size: 0, items: -1, modified: 0, shared: false, starred: false }))
    const term = q.trim().toLowerCase()
    // with * or ?, match the whole name, e.g. *.img
    const wild =
      /[*?]/.test(term) &&
      new RegExp(
        `^${term
          .replace(/[.+^${}()|[\]\\]/g, '\\$&')
          .replaceAll('*', '.*')
          .replaceAll('?', '.')}$`,
        'i',
      )
    const filtered = !term ? list : list.filter((e) => (wild ? wild.test(e.name) : e.name.toLowerCase().includes(term)))
    // the top level and recents already have an order
    if ((place === 'mine' && !cwd) || place === 'storage' || (place === 'recent' && !sort)) return filtered
    const { by, down } = sort ?? { by: 'name', down: false }
    return [...filtered].sort((a, b) => {
      if (a.dir !== b.dir) return a.dir ? -1 : 1
      const name = a.name.localeCompare(b.name, 'zh', { numeric: true })
      const n =
        by === 'size'
          ? a.dir
            ? a.items - b.items
            : a.size - b.size
          : by === 'modified'
            ? (a.deleted ?? a.modified) - (b.deleted ?? b.modified)
            : by === 'kind'
              ? typeOf(a).localeCompare(typeOf(b), 'zh')
              : name
      return (down ? -n : n) || name
    })
  }, [h, here, place, cwd, q, sort])
  const atTop = place === 'storage' || (place === 'mine' && !cwd)

  // clear selection and search when the location or directory changes
  const been = useRef(`${place}:${cwd}`)
  useLayoutEffect(() => {
    if (been.current === `${place}:${cwd}`) return
    been.current = `${place}:${cwd}`
    setSel(new Set())
    setChoosing(false)
    setSeek(false)
    setQ('')
    window.scrollTo(0, 0)
  }, [place, cwd])
  const picked = entries.filter((e) => sel.has(idOf(e)))
  const ids = picked.map(idOf)
  // a storage, a shared folder or one that holds them can't be moved, renamed or deleted; the server refuses too
  const fixed = (e: Entry) => e.shared || [...(h?.places ?? []), ...(h?.shared ?? [])].some((x) => x.path === e.path || x.path.startsWith(`${e.path}/`))
  const stuck = picked.some(fixed)
  const clear = () => (setSel(new Set()), setChoosing(false))
  const take = (list: Entry[], move: boolean) => (clipboard.set({ paths: list.map((e) => e.path), move }), clear())

  // ⌘C copy, ⌘X cut, ⌘V paste, ⌘A select all; ignored while typing, with text selected or a dialog open
  const keys = useRef<(e: KeyboardEvent) => void>(() => {})
  keys.current = (e) => {
    if (backup || manage || !(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey || document.querySelector('[role=dialog]') || (e.target as HTMLElement).closest?.('input, textarea, select')) return
    const k = e.key.toLowerCase()
    if ((k === 'c' || (k === 'x' && !stuck)) && picked.length && place !== 'trash' && !getSelection()?.toString()) take(picked, k === 'x')
    else if (k === 'v' && clip && canWrite) void paste(cwd)
    else if (k === 'a' && !atTop && entries.length) setSel(new Set(entries.map(idOf)))
    else return
    e.preventDefault()
  }
  useEffect(() => {
    const on = (e: KeyboardEvent) => keys.current(e)
    window.addEventListener('keydown', on)
    return () => window.removeEventListener('keydown', on)
  }, [])

  const go = (p: Place) => (navigate(p === 'mine' ? '#/files' : `#/files?place=${p}`), setQ(''))
  const enc = (x: string) => encodeURIComponent(x).replaceAll('%2F', '/')
  const enter = (to: string, keep = trail, at = base) =>
    navigate(!to ? '#/files' : keep && (to === at || to.startsWith(`${at}/`)) ? `#/files?path=${enc(to)}&from=${keep}&base=${enc(at)}` : `#/files?path=${enc(to)}`)
  const open = (e: Entry) => {
    if (place === 'trash') return
    const list = TRAIL.find((x) => x === place)
    // from Shared folders, Starred or Recent the folder becomes the start of the path; deeper folders keep it
    if (!e.dir) showPreview(e)
    else if (list) enter(e.path, list, e.path)
    else enter(e.path)
  }
  /** Click an item: on mobile open directly, or keep selecting once some are selected; on desktop a click selects, and a click on a folder in the list opens it */
  const press = (e: Entry, opens: boolean) => (place !== 'trash' && (isTouch() ? !ids.length && !choosing : opens) ? open(e) : toggle(idOf(e)))
  const listKey = `${place}${cwd}?${q}${sort?.by}${sort?.down}`
  const [limit, end, reach] = useMore(entries.length, 200, listKey)
  // when locating a very late item, don't draw the tens of thousands of rows before it; add them when scrolling up, keeping the view in place
  const [skip, setSkip] = useState({ key: '', n: 0 })
  const from = skip.key === listKey ? Math.min(skip.n, entries.length) : 0
  const top = useRef<HTMLDivElement>(null)
  const tall = useRef(0)
  useEffect(() => {
    if (!from || !top.current) return
    const o = new IntersectionObserver(
      (e) => {
        if (!e[0].isIntersecting) return
        tall.current = document.documentElement.scrollHeight
        setSkip({ key: listKey, n: Math.max(0, from - 240) })
      },
      { rootMargin: '1200px' },
    )
    o.observe(top.current)
    return () => o.disconnect()
  }, [from, listKey])
  useLayoutEffect(() => {
    if (tall.current) window.scrollBy({ top: document.documentElement.scrollHeight - tall.current, behavior: 'instant' })
    tall.current = 0
  }, [from])
  const rows = entries.slice(from, limit)

  // locate: scroll to the item and highlight it; clicking elsewhere removes the highlight
  useLayoutEffect(() => {
    if (!aim || (to && (!here || cwd !== to) && !gone)) return
    if (q) return setQ('')
    const i = entries.findIndex((e) => e.name === aim)
    if (i >= limit || (i >= 0 && i < from)) {
      reach(i + 50)
      return setSkip({ key: listKey, n: Math.max(0, Math.floor((i - 100) / 120) * 120) })
    }
    if (i >= 0) {
      setSel(new Set())
      setSpot(entries[i].path)
      document.querySelector(`[data-key="${CSS.escape(idOf(entries[i]))}"]`)?.scrollIntoView({ block: 'center' })
    }
    dropQuery('file')
  })
  useEffect(() => {
    if (!spot) return
    const off = () => setSpot('')
    window.addEventListener('click', off)
    return () => window.removeEventListener('click', off)
  }, [spot])
  const toggle = (id: string) => setSel((s) => (s.has(id) ? (s.delete(id), new Set(s)) : new Set(s).add(id)))
  const allOn = entries.length > 0 && entries.every((e) => sel.has(idOf(e)))
  // in the personal folder start from "My files"; in a storage pool start from the pool's name, no longer under "My files"
  const admin = can('admin')
  const inMine = !!mine && (cwd === mine || cwd.startsWith(`${mine}/`))
  const crumbs: { name: string; path: string; place?: Place }[] = trail
    ? [{ name: PLACES.find((p) => p.id === trail)!.name, path: '', place: trail }]
    : !cwd || inMine || place !== 'mine'
      ? [{ name: PLACES.find((p) => p.id === place)!.name, path: '' }]
      : []
  if (cwd && trail) {
    let at = base
    crumbs.push({ name: base.split('/').pop() || base, path: base })
    for (const x of cwd.slice(base.length).split('/').filter(Boolean)) crumbs.push({ name: x, path: (at += `/${x}`) })
  } else if (cwd) {
    // the system drive opens the data folder by default; an admin can go back to the whole system root from the leading "/"
    if (!inMine && root?.kind === 'system' && admin && root.path !== '/') crumbs.push({ name: '/', path: '/' })
    if (!inMine) crumbs.push({ name: root?.name ?? '/', path: root?.path ?? '/' })
    let at = inMine ? mine : (root?.path ?? '')
    for (const x of cwd.slice(at.length).split('/').filter(Boolean)) crumbs.push({ name: x, path: (at += `/${x}`) })
  }

  /** while working, those items spin; when done, remove them from the list at once without waiting for a re-read */
  const during = async <T extends { later?: boolean }>(keys: string[], work: () => Promise<T | null>) => {
    working.set((w) => new Set([...w, ...keys]))
    const r = await work()
    if (r && !r.later) {
      const rest = (l: Entry[]) => l.filter((e) => !keys.includes(idOf(e)))
      setDir((d) => d && { ...d, entries: rest(d.entries) })
      home.set((x) => x && { ...x, trash: rest(x.trash), recent: rest(x.recent), starred: rest(x.starred) })
    } else load(want.current)
    working.set((w) => new Set([...w].filter((k) => !keys.includes(k))))
    if (r?.later) toast(t`Still in progress`, { desc: t`Continuing in the background. You can check on it in Tasks.` })
    return r && !r.later ? r : null
  }
  const restore = async (list: string[], silent = false) => {
    if ((await during(list, () => act<{ later: boolean }>('restore', { ids: list }))) && !silent) toast.ok(t`Restored ${list.length} items`)
    load(want.current)
  }
  const trash = async (list: Entry[]) => {
    clear()
    const paths = list.map((e) => e.path)
    const r = await during(paths, () => act<{ ids: string[]; later: boolean }>('trash', { paths }))
    if (r) toast(t`Moved to Trash`, { desc: t`${list.length} items · Deleted automatically after 30 days`, action: { label: t`Undo`, onClick: () => void restore(r.ids, true) } })
  }
  const star = async (list: Entry[], on: boolean) => {
    if (await act('star', { paths: list.map((e) => e.path), on })) toast(on ? t`Added ${list.length} items to Favorites` : t`Removed ${list.length} items from Favorites`)
  }
  const purge = async (list: Entry[]) => {
    if (
      await confirm({
        title: t`Permanently delete ${list.length} items?`,
        desc: list.length === 1 ? t`"${list[0].name}" will be deleted. This can't be undone.` : t`This can't be undone.`,
        confirmText: t`Delete permanently`,
        danger: true,
      })
    ) {
      clear()
      const ids = list.map(idOf)
      if (await during(ids, () => act<{ later: boolean }>('purge', { ids }))) toast(t`Permanently deleted ${list.length} items`)
    }
  }

  const countSize = async (e: Entry) => {
    setSize(e.path, null)
    try {
      const r = await dirSize(e.path)
      setSize(e.path, r.size)
    } catch (err) {
      setSize(e.path)
      failed(err, t`Couldn't calculate size`)
    }
  }

  const rowMenu = (e: Entry): MenuItem[] =>
    place === 'trash'
      ? [
          { label: t`Restore`, icon: ICON.restore, onSelect: () => void restore([idOf(e)]) },
          { divider: true },
          { label: t`Delete permanently`, icon: ICON.trash, danger: true, onSelect: () => purge([e]) },
        ]
      : [
          { label: t`Open`, icon: KIND_ICON[kindOf(e)], onSelect: () => open(e) },
          { label: t`Copy`, icon: ICON.copy, onSelect: () => take(sel.has(idOf(e)) ? picked : [e], false) },
          ...((sel.has(idOf(e)) ? stuck : fixed(e)) ? [] : [{ label: t`Move`, icon: ICON.external, onSelect: () => take(sel.has(idOf(e)) ? picked : [e], true) }]),
          { label: t`Download`, icon: ICON.download, onSelect: () => download([e]) },
          ...(canExtract(e) ? [{ label: t`Extract`, icon: ICON.zip, onSelect: () => void extract(e) }] : []),
          ...(e.dir && !atTop ? [{ label: t`Calculate size`, icon: ICON.disk, safe: true, onSelect: () => void countSize(e) }] : []),
          { label: t`Copy share link`, icon: ICON.link, onSelect: () => void shareLink(e) },
          ...(e.link ? [{ label: t`Stop sharing@link`, icon: ICON.link, onSelect: () => void stopLink({ path: e.path }) }] : []),
          ...(fixed(e) ? [] : [{ label: t`Rename`, icon: ICON.edit, onSelect: () => setNaming({ mode: 'rename', entry: e }) }]),
          { label: e.starred ? t`Remove from Favorites` : t`Favorites`, icon: ICON.star, safe: true, onSelect: () => void star([e], !e.starred) },
          ...(fixed(e) ? [] : [{ divider: true } as const, { label: t`Move to Trash`, icon: ICON.trash, danger: true, onSelect: () => void trash([e]) }]),
        ]

  const newMenu: MenuItem[] = [
    { label: t`Folder`, icon: ICON.folder, onSelect: () => setNaming({ mode: 'new' }) },
    { label: t`Text file`, icon: ICON.doc, onSelect: () => setNaming({ mode: 'new', file: true }) },
  ]
  /** Context menu on blank space */
  const blankMenu: MenuItem[] = canWrite
    ? [
        { label: t`New folder`, icon: ICON.folder, onSelect: () => setNaming({ mode: 'new' }) },
        { label: t`New text file`, icon: ICON.doc, onSelect: () => setNaming({ mode: 'new', file: true }) },
        { label: t`Paste`, icon: ICON.copy, disabled: !clip, onSelect: () => void paste(cwd) },
      ]
    : []

  const left = (path: string) => {
    const p = h?.places.find((x) => x.path === path)
    return t`${disk(p?.free ?? 0, p?.kind)} free`
  }
  const meta = (e: Entry) =>
    atTop ? left(e.path) : e.dir ? (sizes[e.path] != null ? bytes(sizes[e.path]!) : e.items < 0 ? '' : e.items > 10000 ? t`10000+ items` : t`${e.items} items`) : bytes(e.size)

  const storeType = (path: string) => {
    const kind = h?.places.find((p) => p.path === path)?.kind ?? ''
    const pool = kind === 'pool' && layout?.pools.find((p) => p.mount === path)
    if (pool && pool.disks.some((id) => layout?.disks.find((d) => d.id === id)?.kind === 'USB')) return t`External storage`
    return STORE[kind] ?? t`Folder`
  }

  const shown = sort ?? (place === 'recent' ? null : { by: 'name' as Sort, down: false })
  const by = (k: Sort) =>
    atTop ? undefined : { dir: shown?.by === k ? (shown.down ? ('desc' as const) : ('asc' as const)) : null, onClick: () => setSort({ by: k, down: shown?.by === k ? !shown.down : DOWN[k] }) }
  const allColumns: Column<Entry>[] = [
    {
      key: 'check',
      header: <Checkbox checked={allOn} indeterminate={!allOn && ids.length > 0} onChange={() => setSel(allOn ? new Set() : new Set(entries.map(idOf)))} label={t`Select all`} />,
      width: '18px',
      cell: (e) => <Checkbox checked={sel.has(idOf(e))} onChange={() => toggle(idOf(e))} label={t`Select ${e.name}`} />,
    },
    {
      key: 'name',
      header: t`Name`,
      sort: by('name'),
      width: 'minmax(0,1fr)',
      cell: (e) => (
        <div className="flex min-w-0 items-center gap-3">
          <span className={cn('size-8 shrink-0', e.hidden && 'opacity-50')}>{doing.has(idOf(e)) ? <Busy /> : <FileThumb key={e.path} e={e} live={place !== 'trash'} small />}</span>
          <span className="min-w-0" data-tip={e.name}>
            <span className={cn('pointer-events-none block truncate text-sm max-md:text-[17px]', e.hidden && 'text-sub')}><Highlight text={e.name} q={q} /></span>
            <span className="mt-0.5 block truncate text-xs max-md:text-[13px] text-sub sm:hidden">
              {[meta(e), !atTop && ago(place === 'trash' ? (e.deleted ?? e.modified) : e.modified)].filter(Boolean).join(' · ')}
            </span>
          </span>
          {e.shared && <Icon d={ICON.share} size={12} stroke={1.8} className="shrink-0 text-mute" />}
          {e.starred && <Icon d={ICON.star} size={12} fill className="shrink-0 text-amber-300" />}
        </div>
      ),
    },
    {
      key: 'mod',
      header: place === 'trash' ? t`Deleted` : t`Modified`,
      sort: by('modified'),
      width: '128px',
      show: 'md',
      resizable: true,
      cell: (e) => <span className="text-[13px] text-sub">{!atTop && ago(place === 'trash' ? (e.deleted ?? e.modified) : e.modified)}</span>,
    },
    {
      key: 'kind',
      header: t`Type`,
      sort: by('kind'),
      width: atTop ? '96px' : '64px',
      show: 'sm',
      resizable: true,
      cell: (e) => <span className="text-[13px] whitespace-nowrap text-sub">{atTop ? storeType(e.path) : typeOf(e)}</span>,
    },
    {
      key: 'size',
      header: t`Size`,
      sort: by('size'),
      width: '104px',
      align: 'right',
      show: 'sm',
      resizable: true,
      cell: (e) => (sizes[e.path] === null ? <Spinner size={14} className="ml-auto text-sub" /> : <span className="font-mono text-xs whitespace-nowrap text-sub">{meta(e)}</span>),
    },
    { key: 'act', header: <span className="sr-only">{t`Actions`}</span>, width: '32px', align: 'right', cell: (e) => <Menu label={t`More actions for ${e.name}`} items={rowMenu(e)} /> },
  ]
  // the top level is the storages, which can't be selected or renamed
  const columns = allColumns.filter((c) => (!atTop || !['check', 'act', 'mod'].includes(c.key)) && (c.key !== 'check' || !phone || choosing || ids.length > 0))
  const sorts: { id: Sort; name: string }[] = [
    { id: 'name', name: t`By name` },
    { id: 'modified', name: t`By date modified` },
    { id: 'kind', name: t`By type` },
    { id: 'size', name: t`By size` },
  ]
  const setLook = (v: 'list' | 'grid') => (localStorage.setItem('files.view', v), setView(v))
  const phoneMenu: MenuItem[] = [
    ...(atTop
      ? []
      : [
          { label: t`Select`, icon: ICON.okCircle, safe: true, disabled: !entries.length, onSelect: () => setChoosing(true) },
          { label: t`Select all`, icon: ICON.check, disabled: !entries.length, onSelect: () => setSel(new Set(entries.map(idOf))) },
          { label: t`Search here`, icon: ICON.search, onSelect: () => setSeek(true) },
          { divider: true as const },
        ]),
    { label: t`Refresh`, icon: ICON.refresh, safe: true, onSelect: () => void refresh() },
    { label: view === 'list' ? t`Grid` : t`List`, icon: view === 'list' ? ICON.grid : ICON.list, safe: true, onSelect: () => setLook(view === 'list' ? 'grid' : 'list') },
    { label: t`Show hidden files`, icon: ICON.eye, safe: true, hint: hid ? '✓' : undefined, onSelect: () => showHidden(!hid) },
    ...(atTop
      ? []
      : [{ divider: true as const }, ...sorts.map((o) => ({ label: o.name, safe: true, hint: shown?.by === o.id ? '✓' : undefined, onSelect: () => setSort({ by: o.id, down: DOWN[o.id] }) }))]),
  ]

  return (
    <main className="page pb-24">
      <PageHead title={phone && backup ? t`Backup` : phone && cwd ? crumbs.at(-1)!.name : t`Files`} meta={h && atTop && !backup && !manage ? t`${h.places.length} locations` : undefined}>
        {backup || manage ? null : phone ? (
          <>
            {canWrite && (
              <Menu
                label={t`Add`}
                width={180}
                trigger={(t) => <RoundButton icon={ICON.plus} {...t} />}
                items={[
                  { label: t`Upload files`, icon: ICON.upload, onSelect: () => pick(false, (p) => void upload(cwd, p)) },
                  { label: t`Upload folder`, icon: ICON.upload, onSelect: () => pick(true, (p) => void upload(cwd, p)) },
                  { divider: true },
                  { label: t`New folder`, icon: ICON.folder, onSelect: newMenu[0].divider ? () => {} : newMenu[0].onSelect },
                  { label: t`New text file`, icon: ICON.doc, onSelect: newMenu[1].divider ? () => {} : newMenu[1].onSelect },
                ]}
              />
            )}
            <Menu label={t`View and select`} width={180} trigger={(t) => <RoundButton icon={ICON.more} {...t} />} items={phoneMenu} />
          </>
        ) : (
          <>
            {edit && (
              <Menu
                label={t`New`}
                width={160}
                trigger={(p) => (
                  <Button icon={ICON.plus} disabled={!canWrite} {...p}>
                    {t`New`}
                  </Button>
                )}
                items={newMenu}
              />
            )}
            {edit && <UploadButtons dir={cwd} disabled={!canWrite} />}
          </>
        )}
      </PageHead>

      <div className="mt-2 md:mt-6 flex flex-col gap-4 lg:flex-row lg:items-start">
        {/* Sidebar */}
        <aside className={cn('group/side shrink-0 lg:sticky lg:top-[72px] lg:w-[220px]', cwd && cwd !== mine && 'max-md:hidden')}>
          <nav aria-label={t`Locations`} className="flex gap-1 overflow-x-auto max-md:justify-between max-md:gap-2 lg:flex-col [scrollbar-width:none]">
            {PLACES.map((p) => {
              // inside a storage pool on narrow screens highlight "Storage", not "My files"
              const pool = toPlace === 'mine' && !!to && !inMine && !trail
              const on = !backup && (trail ? p.id === trail : p.id === 'storage' ? toPlace === 'storage' || pool : p.id === toPlace && !(p.id === 'mine' && pool && narrow))
              const count = p.id === 'shared' && storage && files ? files.shares.length + files.manual.length : p.id === 'trash' || p.id === 'shared' ? (h?.[p.id].length ?? 0) : 0
              return (
                <button
                  key={p.id}
                  type="button"
                  onClick={() => go(p.id)}
                  aria-current={on ? 'page' : undefined}
                  className={cn(
                    p.narrow && 'lg:hidden',
                    'flex h-9 shrink-0 items-center gap-2.5 rounded-md px-3 text-sm transition-colors max-md:h-11 max-md:bg-transparent! max-md:px-0 max-md:font-medium',
                    !on && 'max-md:text-mute', // when a storage below is selected, this is no longer lit; on mobile those below don't exist
                    on
                      ? 'bg-tint/[0.06] text-ink lg:group-has-[section_[aria-current]]/side:bg-transparent lg:group-has-[section_[aria-current]]/side:text-sub lg:group-has-[section_[aria-current]]/side:hover:text-ink'
                      : 'text-sub hover:bg-tint/[0.04] hover:text-ink',
                  )}
                >
                  <Icon d={p.icon} size={16} stroke={1.7} className="max-md:hidden" />
                  <span className="flex-1 text-left whitespace-nowrap">{p.name}</span>
                  {count > 0 && <span className="font-mono text-[11px] text-mute max-md:hidden">{count}</span>}
                </button>
              )
            })}
            {can('storage') && (
              <button
                type="button"
                onClick={() => (navigate('#/files?place=backup'), setQ(''))}
                aria-current={backup ? 'page' : undefined}
                className={cn(
                  'flex h-9 shrink-0 items-center gap-2.5 rounded-md px-3 text-sm transition-colors max-md:h-11 max-md:bg-transparent! max-md:px-0 max-md:font-medium',
                  backup ? 'bg-tint/[0.06] text-ink' : 'text-sub hover:bg-tint/[0.04] hover:text-ink max-md:text-mute',
                )}
              >
                <Icon d={appById('backup').icon} size={16} stroke={1.7} className="max-md:hidden" />
                <span className="flex-1 text-left whitespace-nowrap">{t`Backup`}</span>
              </button>
            )}
          </nav>
          <Storages at={inMine || backup || trail ? '' : to} onOpen={(x) => enter(x, undefined)} />
        </aside>

        {backup && (
          <div className="min-w-0 flex-1">
            <Backups />
          </div>
        )}
        {manage && (
          <PageLevel.Provider value={levelOf(me, 'storage')}>
            <div className="min-w-0 flex-1 space-y-4">
              {files ? (
                <>
                  <Setup command={files.setup} />
                  <Shares
                    s={files}
                    open={(path) => (h?.shared.some((e) => e.path === path) ? () => enter(path, 'shared', path) : undefined)}
                    more={(path) => {
                      const e = h?.shared.find((x) => x.path === path)
                      // opening is there already, and it has a size column of its own
                      return e ? rowMenu(e).filter((x) => 'label' in x && ![t`Open`, t`Calculate size`].includes(x.label ?? '')) : []
                    }}
                  />
                </>
              ) : (
                <div className="flex justify-center py-24 text-sub">
                  <Spinner />
                </div>
              )}
            </div>
          </PageLevel.Provider>
        )}

        {/* Main area: supports drag and drop upload */}
        <section
          hidden={backup || manage}
          className="md:card relative min-w-0 flex-1 overflow-hidden max-md:-mx-5 lg:min-h-[60vh]"
          onContextMenu={(e) => e.defaultPrevented || (e.target as HTMLElement).closest('input') || show(e, blankMenu)}
          onDragOver={(e) => {
            if (!canWrite || !e.dataTransfer.types.includes('Files')) return
            e.preventDefault()
            setDrag(true)
          }}
          onDragLeave={(e) => e.currentTarget.contains(e.relatedTarget as Node) || setDrag(false)}
          onDrop={(e) => {
            e.preventDefault()
            setDrag(false)
            if (canWrite) void upload(cwd, dropped(e.dataTransfer))
          }}
        >
          {seek && phone && <SearchInput value={q} onChange={setQ} placeholder={t`Search here`} aria-label={t`Search files`} className="mx-5 mb-2" />}
          <div className="flex flex-wrap items-center gap-3 border-b border-edge px-4 py-3 max-md:hidden">
            <nav aria-label={t`Path`} className="flex min-w-0 flex-1 items-center gap-1 text-sm">
              {/* deep paths keep the first place and the last two folders; the ones between are in a menu, so every folder stays reachable */}
              {(crumbs.length > 4 ? [crumbs[0], null, ...crumbs.slice(-2)] : crumbs).map((c, i, shown) => {
                const last = i === shown.length - 1
                return (
                  <span key={i} className={cn('flex items-center gap-1', last ? 'min-w-0 shrink' : 'min-w-[3.5rem] shrink-[4]', !c && 'min-w-fit shrink-0')}>
                    {i > 0 && <Icon d={ICON.chevronRight} size={13} stroke={2} className="shrink-0 text-mute" />}
                    {c ? (
                      <button
                        type="button"
                        disabled={last}
                        title={c.name}
                        onClick={() => (c.place ? go(c.place) : enter(c.path))}
                        className={cn('min-w-0 rounded-md px-1.5 py-1', last ? 'cursor-default font-medium text-ink' : 'max-w-48 text-sub hover:bg-tint/[0.05] hover:text-ink')}
                      >
                        <span className="pointer-events-none block truncate">{c.name}</span>
                      </button>
                    ) : (
                      <Menu
                        label={t`Folders in between`}
                        align="start"
                        width={260}
                        trigger={(m) => (
                          <button type="button" {...m} className="rounded-md px-1.5 py-1 text-sub hover:bg-tint/[0.05] hover:text-ink">
                            …
                          </button>
                        )}
                        items={crumbs.slice(1, -2).map((x) => ({ label: x.name, icon: ICON.folder, onSelect: () => enter(x.path) }))}
                      />
                    )}
                  </span>
                )
              })}
            </nav>
            <SearchInput value={q} onChange={setQ} placeholder={t`Search here`} aria-label={t`Search files`} className="w-full sm:w-56" />
            {!atTop && (
              // in the list, clicking the header sorts; the grid and mobile don't have those columns
              <Select<Sort | ''>
                size="sm"
                label={t`Sort`}
                value={shown?.by ?? ''}
                onChange={(k) => k && setSort({ by: k, down: DOWN[k] })}
                className={cn('w-32', view === 'list' && 'md:hidden')}
                options={[...(shown ? [] : [{ id: '' as const, name: t`Recents` }]), ...sorts]}
              />
            )}
            <button
              type="button"
              title={t`Refresh`}
              aria-label={t`Refresh`}
              aria-busy={fresh}
              onClick={() => void refresh()}
              className="flex size-[34px] items-center justify-center rounded-md border border-edge bg-field text-sub transition-colors hover:text-ink"
            >
              <Icon d={ICON.refresh} size={14} stroke={1.8} className={cn(fresh && 'animate-spin')} />
            </button>
            <button
              type="button"
              title={t`Show hidden files`}
              aria-label={t`Show hidden files`}
              aria-pressed={hid}
              onClick={() => showHidden(!hid)}
              className={cn('flex size-[34px] items-center justify-center rounded-md border border-edge transition-colors', hid ? 'bg-track text-ink' : 'bg-field text-sub hover:text-ink')}
            >
              <Icon d={ICON.eye} size={14} stroke={1.8} />
            </button>
            <div className="flex rounded-md border border-edge bg-field p-0.5">
              {(['list', 'grid'] as const).map((v) => (
                <button
                  key={v}
                  type="button"
                  aria-label={v === 'list' ? t`List view` : t`Grid view`}
                  aria-pressed={view === v}
                  onClick={() => setLook(v)}
                  className={cn('flex h-7 w-8 items-center justify-center rounded-[4px] transition-colors', view === v ? 'bg-track text-ink' : 'text-sub hover:text-ink')}
                >
                  <Icon d={v === 'list' ? ICON.list : ICON.grid} size={14} stroke={1.8} />
                </button>
              ))}
            </div>
          </div>

          {place === 'trash' && !!h?.trash.length && (
            <div className="flex items-center justify-between gap-4 border-b border-edge bg-canvas/40 px-5 py-2 text-[13px] text-sub">
              {t`Items in the Trash are deleted automatically after 30 days.`}
              {del && (
                <Button size="sm" variant="ghost" onClick={() => purge(h.trash)}>
                  {t`Empty Trash`}
                </Button>
              )}
            </div>
          )}

          <div className="relative [overflow-anchor:none]">
            <div ref={top} />
            {(wait || loading) && (
              // don't show when quick
              <div
                role="status"
                aria-label={t`Loading…`}
                className="pointer-events-none absolute inset-x-0 top-0 z-10 flex h-40 animate-fade-in items-center justify-center text-sub"
                style={{ animationDelay: '250ms', animationFillMode: 'both' }}
              >
                <Spinner size={20} />
              </div>
            )}
            <div className={cn('transition-opacity', wait && !loading && 'pointer-events-none opacity-25 delay-250 duration-300')}>
              {loading ? (
                <div className="h-40" />
              ) : entries.length === 0 ? (
                <EmptyState
                  icon={place === 'trash' ? ICON.trash : q ? ICON.search : ICON.folder}
                  title={
                    gone && inside
                      ? gone
                      : q
                        ? t`No results for "${q}"`
                        : place === 'trash'
                          ? t`Trash is empty`
                          : place === 'starred'
                            ? t`No favorites yet`
                            : place === 'recent'
                              ? t`No recent files`
                              : place === 'shared'
                                ? t`No shared folders yet`
                                : t`This folder is empty`
                  }
                  desc={q ? t`Try a different search.` : canWrite ? t`Drag files or folders here, or click Upload.` : undefined}
                  action={canWrite && !q && <UploadButtons dir={cwd} />}
                />
              ) : view === 'list' ? (
                <DataTable
                  columns={columns}
                  rows={rows}
                  rowKey={idOf}
                  resize="files"
                  rowClassName={(e) => cn('max-md:border-t-0 max-md:min-h-16', doing.has(idOf(e)) && 'pointer-events-none text-mute')}
                  dense
                  rowMenu={atTop ? undefined : rowMenu}
                  selected={(e) => sel.has(idOf(e)) || e.path === spot}
                  onRowClick={(e) => press(e, e.dir)}
                  onRowOpen={open}
                />
              ) : (
                <div className="grid grid-cols-2 gap-3 p-4 sm:grid-cols-[repeat(auto-fill,minmax(150px,1fr))]">
                  {rows.map((e) => {
                    const id = idOf(e)
                    const on = sel.has(id)
                    return (
                      <div
                        key={id}
                        data-key={id}
                        onContextMenu={(x) => atTop || show(x, rowMenu(e))}
                        className={cn(
                          'group relative rounded-lg border p-3 transition-colors',
                          doing.has(id) && 'pointer-events-none text-mute',
                          on || e.path === spot ? 'border-accent/60 bg-accent/[0.07]' : 'border-edge hover:bg-hover',
                        )}
                      >
                        <button type="button" onClick={() => press(e, atTop)} onDoubleClick={() => open(e)} aria-pressed={on} className="block w-full text-left">
                          <span className="flex aspect-[4/3] w-full items-center justify-center overflow-hidden rounded-md bg-tint/[0.03]">
                            {doing.has(idOf(e)) ? <Busy /> : <FileThumb key={e.path} e={e} live={place !== 'trash'} />}
                          </span>
                          <span className={cn('mt-2.5 block truncate text-[13px]', e.hidden && 'text-sub')}><Highlight text={e.name} q={q} /></span>
                          <span className="mt-0.5 block font-mono text-[11px] text-mute">{meta(e)}</span>
                        </button>
                        {!atTop && (
                          <>
                            <div
                              className={cn(
                                'absolute top-5 left-5 transition-opacity',
                                on || ids.length || choosing ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 pointer-coarse:opacity-100 max-md:hidden',
                              )}
                            >
                              <Checkbox onImage checked={on} onChange={() => toggle(id)} label={t`Select ${e.name}`} />
                            </div>
                            <div className="absolute top-4 right-4 rounded-md bg-black/45 opacity-0 [&_button]:text-white transition-opacity group-hover:opacity-100 pointer-coarse:opacity-100 has-[[aria-expanded=true]]:opacity-100">
                              <Menu label={t`More actions for ${e.name}`} items={rowMenu(e)} />
                            </div>
                          </>
                        )}
                      </div>
                    )
                  })}
                </div>
              )}
            </div>
          </div>

          <div ref={end} className="flex items-center justify-between border-t border-edge px-4 py-2.5 text-xs text-sub max-md:border-t-0 max-md:px-5 max-md:text-mute">
            <span className={cn(atTop && 'max-md:hidden')}>{t`${entries.length} items`}</span>
            {inside && root && here && (
              <span className="font-mono">
                {root.name} · {t`${disk(here.free, root.kind)} free`}
              </span>
            )}
          </div>

          {drag && (
            <div className="pointer-events-none absolute inset-0 z-10 flex animate-fade-in items-center justify-center rounded-lg border-2 border-dashed border-accent bg-accent/[0.08] backdrop-blur-[2px]">
              <div className="text-center">
                <Icon d={ICON.upload} size={28} stroke={1.6} className="mx-auto text-accent" />
                <div className="mt-2 text-sm font-medium">{t`Drop to upload to "${crumbs.at(-1)!.name}"`}</div>
              </div>
            </div>
          )}
        </section>
      </div>

      {/* Selection action bar */}
      {ids.length > 0 && (
        <div className="fixed inset-x-0 bottom-[calc(1.5rem+var(--dock,0px))] z-30 flex justify-center px-4">
          <div className="panel flex max-w-full animate-toast-in items-center gap-1 overflow-x-auto py-1.5 pr-1.5 pl-4 [scrollbar-width:none] [&>*]:shrink-0">
            <span className="mr-2 text-[13px] whitespace-nowrap">{t`${ids.length} selected`}</span>
            {place === 'trash' ? (
              <>
                {edit && (
                  <Button size="sm" variant="ghost" icon={ICON.restore} onClick={() => (void restore(ids), clear())}>
                    {t`Restore`}
                  </Button>
                )}
                {del && (
                  <Button size="sm" variant="ghost" icon={ICON.trash} className="text-red-300 hover:bg-bad/15 hover:text-red-300" onClick={() => purge(picked)}>
                    {t`Delete permanently`}
                  </Button>
                )}
              </>
            ) : (
              <>
                {edit && (
                  <>
                    <Button size="sm" variant="ghost" icon={ICON.copy} onClick={() => take(picked, false)}>
                      {t`Copy`}
                    </Button>
                    {!stuck && (
                      <Button size="sm" variant="ghost" icon={ICON.external} onClick={() => take(picked, true)}>
                        {t`Move`}
                      </Button>
                    )}
                  </>
                )}
                <Button size="sm" variant="ghost" icon={ICON.download} onClick={() => download(picked)}>
                  {t`Download`}
                </Button>
                <Button size="sm" variant="ghost" icon={ICON.link} disabled={ids.length !== 1} onClick={() => void shareLink(picked[0])}>
                  {t`Share`}
                </Button>
                <Button size="sm" variant="ghost" icon={ICON.star} onClick={() => void star(picked, !picked.every((e) => e.starred))}>
                  {picked.every((e) => e.starred) ? t`Remove from Favorites` : t`Favorites`}
                </Button>
                {del && !stuck && (
                  <Button size="sm" variant="ghost" icon={ICON.trash} className="text-red-300 hover:bg-bad/15 hover:text-red-300" onClick={() => void trash(picked)}>
                    {t`Delete`}
                  </Button>
                )}
              </>
            )}
            <IconButton label={t`Deselect`} d={ICON.close} size="sm" onClick={clear} />
          </div>
        </div>
      )}

      {/* After copy or move: open the target folder and paste */}
      {!ids.length && clip && (
        <div className="fixed inset-x-0 bottom-[calc(1.5rem+var(--dock,0px))] z-30 flex justify-center px-4">
          <div className="panel flex animate-toast-in items-center gap-1 py-1.5 pr-1.5 pl-4">
            <span className="mr-2 text-[13px] whitespace-nowrap">{clip.move ? t`${clip.paths.length} items to move` : t`${clip.paths.length} items to copy`}</span>
            <Button size="sm" variant="primary" disabled={!canWrite} onClick={() => void paste(cwd)}>
              {canWrite ? t`Paste here` : t`Open the destination folder`}
            </Button>
            <IconButton label={t`Cancel`} d={ICON.close} size="sm" onClick={() => clipboard.set(null)} />
          </div>
        </div>
      )}
      {menu}

      <NameDialog
        state={naming}
        parent={cwd}
        siblings={naming?.mode === 'rename' && parentOf(naming.entry.path) !== cwd ? [] : (here?.entries ?? [])}
        onClose={() => setNaming(null)}
        onNew={(e) => (e.dir ? enter(e.path) : showPreview(e))}
      />
    </main>
  )
}

function NameDialog({
  state,
  parent,
  siblings,
  onClose,
  onNew,
}: {
  state: Naming
  parent: string
  siblings: Entry[]
  onClose: () => void
  /** open a newly created one directly */ onNew: (e: Entry) => void
}) {
  const [name, setName] = useState('')
  const [tried, setTried] = useState(false)
  const s = useLast(state)
  const target = s?.mode === 'rename' ? s.entry : null
  const file = s?.mode === 'new' && !!s.file
  const input = useRef<HTMLInputElement>(null)
  /** select the file name without the extension */
  const mark = (el: HTMLInputElement) => {
    const dot = el.value.lastIndexOf('.')
    el.setSelectionRange(0, dot > 0 && (file || (!!target && !target.dir)) ? dot : el.value.length)
  }
  const near = useRef(siblings)
  near.current = siblings

  useEffect(() => {
    if (!state) return
    const free = (base: string, ext: string) => {
      let n = base + ext
      for (let i = 2; near.current.some((e) => e.name === n); i++) n = `${base} ${i}${ext}`
      return n
    }
    setName(state.mode === 'rename' ? state.entry.name : state.file ? free(t`Untitled`, '.txt') : free(t`New folder`, ''))
    setTried(false)
    // select after the default name is filled in, so typing replaces it
    const timer = setTimeout(() => input.current && !isTouch() && mark(input.current), 60)
    return () => clearTimeout(timer)
  }, [state])

  const n = name.trim()
  const error = !n
    ? t`Name can't be empty`
    : /[\\/:*?"<>|]/.test(n)
      ? t`Can't contain ${'\\'} / : * ? " < > |`
      : n.length > 120
        ? t`Name is too long`
        : siblings.some((e) => e.name === n && e.path !== target?.path)
          ? t`An item with this name already exists here`
          : ''
  const submit = async () => {
    setTried(true)
    if (error) return
    const ok = await act<{ path: string }>(target ? 'rename' : file ? 'blank' : 'mkdir', { path: target?.path ?? parent, name: n })
    if (!ok) return
    onClose()
    if (!target) onNew({ path: ok.path, name: n, dir: !file, size: 0, items: 0, modified: Date.now(), shared: false, starred: false })
    else toast.ok(t`Renamed`, { desc: n })
  }
  return (
    <Dialog
      open={!!state}
      onClose={onClose}
      size="sm"
      title={target ? t`Rename` : file ? t`New text file` : t`New folder`}
      footer={
        <DialogActions onCancel={onClose} form="name-form">
          {target ? t`Save` : t`Create`}
        </DialogActions>
      }
    >
      <form
        id="name-form"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <Field label={t`Name`} error={tried && error}>
          {(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} invalid={tried && !!error} autoComplete="off" onFocus={(e) => mark(e.target)} ref={input} />}
        </Field>
      </form>
    </Dialog>
  )
}
