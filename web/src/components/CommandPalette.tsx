import { hrefNeed, useCan } from '../api/access'
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Highlight } from './Highlight'
import { backups } from '../api/backups'
import { statusOf } from '../api/docker'
import { KIND_ICON, kindOf, thumbUrl } from '../api/files'
import { containers, disks } from '../api/live'
import { isCloud, netMounts } from '../api/mounts'
import { place, shortName } from '../api/place'
import { entryOf, findFiles, findLook, type Hit } from '../api/search'
import { sharing } from '../api/sharing'
import { loadVms, vms } from '../api/vms'
import { appHref, searchApps, webApps, type AppGroup, type WebApp } from '../api/webapps'
import { APPS, type AppId } from '../lib/apps'
import { CATALOG } from '../lib/catalog'
import { cn } from '../lib/cn'
import { isTouch, usePhone } from '../lib/device'
import { APP_WORDS, MENUS } from '../lib/menus'
import { has, matches } from '../lib/words'
import { paletteOpen } from '../lib/palette'
import { showPreview } from '../lib/previews'
import { navigate } from '../lib/router'
import { useStore } from '../lib/store'
import { Icon } from './Icon'
import { ICON } from './icons'
import { Spinner } from './ui'
import { t } from '../lib/i18n'
import { DRIVE_WORDS } from '../i18n/zh/keywords'

/** find is other words that find it; hit is a file; more expands the group; img is a picture from an app, plus a tile that opens the rest there */
type Item = { id: string; group: string; title: string; sub?: string; find?: string; icon: string; href?: string; hit?: Hit; tile?: boolean; more?: boolean; img?: string; plus?: number }

const FEW = 5
/** Group names that are compared against */
const RECENTLY = t`Recent`
const SETTINGS = t`Apps and settings`
const STORE = t`App Center`
/** Before typing, a few things recently opened from search are listed under the icons, kept in this browser */
const RECENT = 5
const SEARCHED = 'yesnas.searched'
const searched = (): Item[] => {
  try {
    const l = JSON.parse(localStorage.getItem(SEARCHED) ?? '[]')
    return Array.isArray(l) ? l : []
  } catch {
    return []
  }
}
const remember = (i: Item) => {
  const { id, title, sub, icon, href, hit, img } = i
  const l = [{ id, group: RECENTLY, title, sub, icon, href, img, hit: hit && { ...hit, text: undefined } }, ...searched().filter((x) => x.id !== id)]
  localStorage.setItem(SEARCHED, JSON.stringify(l.slice(0, RECENT)))
}
/** Apps shown before typing */
const FIRST: AppId[] = ['files', 'docker', 'vm', 'market', 'backup', 'tasks', 'term', 'logs', 'settings']
/** Before typing, a few example searches, a new set on each open; clicking one fills it in */
const TRY = [
  t`recent disk images`,
  t`photos from yesterday`,
  t`recent documents`,
  t`videos over 1GB`,
  '*.pdf',
  t`photos this month`,
  t`largest files`,
  t`archives this year`,
  t`recent spreadsheets`,
  t`videos last year`,
  t`documents past 3 days`,
  '*.mp4',
]
/** Example searches by what's in the picture */
const LOOK = [t`my driver's license`, t`birthday cake`, t`snow`, t`sunset at the beach`]
const some = (l: string[], n: number) => [...l].sort(() => Math.random() - 0.5).slice(0, n)
const pickTries = () => [...some(LOOK, 2), ...some(TRY, 3)]
/** On phones only a few lines of text */
const FIRST_PHONE: AppId[] = ['files', 'market', 'vm', 'backup']
const folder = (path: string) => `#/files?path=${encodeURIComponent(path).replaceAll('%2F', '/')}`
const parent = (path: string) => path.slice(0, path.lastIndexOf('/')) || '/'
/** What an app's group of results is called */
const KIND: Record<string, string> = { photos: t`Photos`, albums: t`Albums`, people: t`People` }
/** An app's results as items: tiles fill two rows, the last one opens the rest in the app */
const appItems = ({ app, group: g }: { app: WebApp; group: AppGroup }): Item[] => {
  const group = KIND[g.kind] ?? app.name
  const img = (p?: string) => p && `/apps/${app.id}${p}`
  const list: Item[] = g.items.slice(0, g.tile ? 11 : FEW).map((x) => ({
    id: `${app.id}-${g.kind}-${x.id}`,
    group,
    title: x.title || group,
    sub: x.count ? t`${x.count} photos` : app.name,
    icon: g.tile ? ICON.image : ICON.folder,
    href: appHref(app.id, x.path),
    img: img(x.thumb),
    tile: g.tile,
  }))
  const rest = (g.total ?? 0) - list.length
  if (g.more && rest > 0) list.push({ id: `${app.id}-${g.kind}-more`, group, title: t`${rest} more`, icon: ICON.more, href: appHref(app.id, g.more), tile: g.tile, plus: rest })
  return list
}

/** Thumbnail; an icon when it can't be made */
function Thumb({ hit, className }: { hit: Hit; className: string }) {
  const [bad, setBad] = useState(false)
  if (bad) return <Icon d={KIND_ICON[kindOf(hit)]} size={14} stroke={1.7} />
  return <img src={thumbUrl(hit.path)} alt="" loading="lazy" draggable={false} onError={() => setBad(true)} className={cn('object-cover', className)} />
}

/** ⌘K global search: pages, settings, apps, storage, file names, text in files and images */
export function CommandPalette() {
  const open = useStore(paletteOpen)
  const phone = usePhone()
  const ctList = useStore(containers)
  const layout = useStore(disks)
  const share = useStore(sharing)
  const [recent, setRecent] = useState<Item[]>([])
  const can = useCan()
  const nets = useStore(netMounts)
  const machines = useStore(vms)
  const jobs = useStore(backups)
  const [q, setQ] = useState('')
  const [active, setActive] = useState(0)
  const [leaving, setLeaving] = useState(false)
  const [found, setFound] = useState<{ q: string; names: Hit[]; texts: Hit[] }>({ q: '', names: [], texts: [] })
  const [looks, setLooks] = useState<{ q: string; items: Hit[]; waiting: boolean }>({ q: '', items: [], waiting: false })
  const [failed, setFailed] = useState(false)
  const apps = useStore(webApps)
  const [fromApps, setFromApps] = useState<{ q: string; items: Item[] }>({ q: '', items: [] })
  const [tries, setTries] = useState(pickTries)
  const [full, setFull] = useState<string[]>([]) // expanded groups
  const input = useRef<HTMLInputElement>(null)
  const list = useRef<HTMLDivElement>(null)
  // the icon we were on when leaving the icon row, to return to it
  const lastApp = useRef(0)
  const s = q.trim().toLowerCase()

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        paletteOpen.set(!paletteOpen.get())
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  // focus in the same moment as the click, or the iPhone won't show the keyboard
  useLayoutEffect(() => {
    if (!open) return
    setQ('')
    setActive(0)
    setLeaving(false)
    void loadVms()
    setRecent(searched())
    setTries(pickTries())
    // the picture search model is unloaded when idle and takes seconds to load again; start loading on open so it's likely ready once typing is done
    void findLook('photo').catch(() => {})
    input.current?.focus()
  }, [open])

  useEffect(() => {
    setActive(0)
    setFull([])
    setFailed(false)
    if (!open || !s) return
    let on = true
    const timers = [
      setTimeout(() => {
        findFiles(s).then(
          (r) => on && setFound({ q: s, ...r }),
          () => on && setFailed(true),
        )
      }, 120),
      // picture search needs the model, so wait until typing stops; ask again shortly while the model is loading
      setTimeout(() => {
        const ask = (left: number) =>
          findLook(s).then(
            (r) => {
              if (!on) return
              setLooks({ q: s, items: r.items, waiting: r.waiting && left > 0 })
              if (r.waiting && left > 0) timers.push(setTimeout(() => void ask(left - 1), 1500))
            },
            () => {},
          )
        void ask(30)
      }, 500),
    ]
    return () => {
      on = false
      timers.forEach(clearTimeout)
    }
  }, [s, open])

  // apps inside YesNAS search their own things, such as photos by what's in them
  useEffect(() => {
    if (!open || !s || !apps.some((a) => a.search)) return
    const stop = new AbortController()
    const timer = setTimeout(() => {
      void searchApps(apps, s, stop.signal).then((l) => !stop.signal.aborted && setFromApps({ q: s, items: l.flatMap(appItems) }))
    }, 300)
    return () => (clearTimeout(timer), stop.abort())
  }, [s, open, apps])

  const all = useMemo<Item[]>(
    () =>
      [
        ...APPS.map((a) => ({ id: `app-${a.id}`, group: SETTINGS, title: a.name, sub: a.meta, find: APP_WORDS[a.id], icon: a.icon, href: a.href })),
        ...MENUS.map((m) => ({ id: `menu-${m.href}-${m.title}`, group: SETTINGS, title: m.title, sub: m.at, find: m.more, icon: ICON.gear, href: m.href })),
        ...(ctList ?? []).map((c) => ({ id: c.id, group: t`Containers`, title: c.name, sub: statusOf(c).label, find: c.image, icon: ICON.box, href: `#/apps?tab=containers&id=${c.id}` })),
        ...(machines ?? []).map((v) => ({ id: `vm-${v.id}`, group: t`Virtual machines`, title: v.name, sub: v.os, icon: ICON.monitor, href: `#/vm?id=${v.id}` })),
        ...(layout?.pools ?? []).map((p) => ({
          id: p.id,
          group: t`Storage`,
          title: p.name,
          sub: t`Storage pools`,
          find: p.mount,
          icon: ICON.disk,
          href: p.mount && !p.system ? folder(p.mount) : '#/nas?tab=pools',
        })),
        ...nets.map((m) => ({
          id: `net-${m.id}`,
          group: t`Storage`,
          title: shortName(m),
          sub: t`Network storage`,
          find: `${m.name} ${m.kind}`,
          icon: ICON.cloud,
          href: m.status === 'on' ? folder(m.mount) : '#/nas?tab=pools',
        })),
        ...(layout?.disks ?? []).map((d) => ({
          id: d.id,
          group: t`Storage`,
          title: d.model,
          sub: d.serial,
          find: `drive disk ${DRIVE_WORDS}`,
          icon: ICON.disk,
          href: `#/nas?tab=disks&disk=${d.id}`,
        })),
        ...(share?.shares ?? []).map((x) => ({
          id: `share-${x.id}`,
          group: t`Sharing and users`,
          title: x.name,
          sub: t`Shared folders`,
          icon: ICON.folder,
          href: x.path && !x.gone ? folder(x.path) : '#/files?place=shared',
        })),
        ...(share?.users ?? []).map((u) => ({ id: `user-${u.id}`, group: t`Sharing and users`, title: u.name, sub: t`Users`, icon: ICON.user, href: '#/nas?tab=users' })),
        ...jobs.map((j) => ({ id: `job-${j.id}`, group: t`Backup`, title: j.name, sub: t`Backup job`, icon: ICON.clock, href: '#/files?place=backup' })),
        ...CATALOG.map((a) => ({ id: `store-${a.id}`, group: STORE, title: a.name, sub: a.desc, find: a.category, icon: ICON.download, href: `#/apps?tab=store&app=${a.id}` })),
      ].filter((i) => !i.href || can(hrefNeed(i.href))),
    [ctList, layout, share, nets, machines, jobs, can],
  )

  const results = useMemo(() => {
    if (!s) {
      const apps = (phone ? FIRST_PHONE : FIRST).map((id) => all.find((i) => i.id === `app-${id}`)).filter((i) => i != null)
      // access to settings and apps may have been lost since; check against the current list
      const last = phone ? [] : recent.filter((x) => x.hit || all.some((i) => i.id === x.id)).map((x) => ({ ...x, id: `searched-${x.id}`, group: RECENTLY }))
      return [...apps, ...last]
    }
    const words = s.split(/\s+/)
    // title matches first, then the description and other words
    const score = (i: Item) => {
      const t = i.title.toLowerCase()
      if (words.every((w) => has(t, w))) return t.startsWith(words[0]) ? 0 : 1
      const text = `${t} ${i.sub ?? ''} ${i.find ?? ''}`.toLowerCase()
      if (words.every((w) => has(text, w))) return i.group === SETTINGS ? 2 : 3
      // App Center descriptions are long; matching by meaning would bring up too many
      if (i.group === STORE) return 9
      return words.every((w) => matches(t, w)) ? 2 : words.every((w) => matches(text, w)) ? 4 : 9
    }
    const hits = all.map((i) => ({ i, n: score(i) })).filter((x) => x.n < 9)
    hits.sort((a, b) => a.n - b.n)
    const groups = new Map<string, Item[]>()
    const put = (i: Item) => groups.set(i.group, [...(groups.get(i.group) ?? []), i])
    // keep the previous files while typing so the list doesn't flicker
    const file =
      (group: string, tile = false) =>
      (h: Hit) =>
        put({ id: `${group}-${h.path}`, group, title: h.name, sub: place(parent(h.path)), icon: KIND_ICON[kindOf(h)], hit: h, tile })
    hits.filter((x) => x.i.group !== STORE).forEach((x) => put(x.i))
    found.names.forEach(file(t`Files`))
    found.texts.forEach(file(t`Text in files`))
    if (fromApps.q === s) fromApps.items.forEach(put)
    if (looks.q === s) looks.items.forEach(file(t`Images@photos`, true))
    hits.filter((x) => x.i.group === STORE).forEach((x) => put(x.i))
    return [...groups].flatMap(([g, l]) => {
      const few = l[0].tile ? 10 : FEW
      // an app's results already end with a tile that opens the rest there
      return l[0].img !== undefined || l.at(-1)?.plus || full.includes(g) || l.length <= few + 1 ? l : [...l.slice(0, few), { id: `more-${g}`, group: g, title: t`${l.length - few} more`, icon: ICON.more, more: true }]
    })
  }, [s, all, found, looks, fromApps, full, phone, recent])

  useEffect(() => {
    list.current?.querySelector(`[data-index="${active}"]`)?.scrollIntoView({ block: 'nearest' })
    if (!s && results[active] && results[active].group !== RECENTLY) lastApp.current = active
  }, [active, s, results])

  const close = () => {
    setLeaving(true)
    setTimeout(() => paletteOpen.set(false), 140)
  }
  const go = (i: Item, inFolder = false) => {
    if (i.more) return setFull((l) => [...l, i.group])
    if (s) remember(i)
    else if (i.id.startsWith('searched-')) remember({ ...i, id: i.id.slice('searched-'.length) })
    if (i.hit) {
      if (inFolder) navigate(`${folder(parent(i.hit.path))}&file=${encodeURIComponent(i.hit.name)}`)
      else if (i.hit.dir) navigate(folder(i.hit.path))
      else showPreview(entryOf(i.hit))
    } else navigate(i.href!)
    close()
  }

  if (!open) return null
  const words = s.split(/[\s*?]+/).filter(Boolean)
  const searching = !!s && found.q !== s && !failed
  // pictures on cloud drives must be downloaded to get a thumbnail
  const far = nets.filter((m) => isCloud(m.kind)).map((m) => `${m.mount}/`)
  const pictured = (h?: Hit) => !!h && /^(image|video)$/.test(kindOf(h)) && !far.some((p) => h.path.startsWith(p))

  // no keyboard selection on phones, so don't mark the current item
  const touch = isTouch()
  const on = (i: number) => i === active && !touch
  const line = (r: Item, i: number) => {
    const under = r.hit?.text ? <Highlight text={r.hit.text} q={words} /> : r.hit ? r.sub : ''
    return (
      <div
        key={r.id}
        role="option"
        aria-selected={i === active}
        data-index={i}
        onMouseMove={() => setActive(i)}
        onClick={() => go(r)}
        className={cn(
          'flex w-full cursor-pointer items-center gap-3.5 rounded-lg px-3 text-left active:bg-tint/[0.06]',
          r.more ? 'h-10' : r.hit?.text ? 'h-14' : r.hit ? 'h-14 md:h-11' : 'h-12 md:h-11',
          on(i) && 'bg-tint/[0.07]',
        )}
      >
        {r.more ? (
          <span className="pl-[42px] text-[13px] text-sub">{r.title}</span>
        ) : (
          <>
            <span className="flex size-7 shrink-0 items-center justify-center overflow-hidden rounded-md text-sub">
              {r.img ? <img src={r.img} alt="" loading="lazy" draggable={false} className="size-full object-cover" /> : pictured(r.hit) ? <Thumb hit={r.hit!} className="size-full" /> : <Icon d={r.icon} size={18} stroke={1.6} />}
            </span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-[15px] md:text-sm">{r.hit?.text ? r.title : <Highlight text={r.title} q={words} />}</span>
              {under && <span className={cn('mt-0.5 block truncate text-xs text-sub', !r.hit?.text && 'md:hidden')}>{under}</span>}
            </span>
            {r.hit ? (
              <button
                type="button"
                tabIndex={-1}
                aria-label={t`Show in folder`}
                title={t`Show in folder`}
                onClick={(e) => (e.stopPropagation(), go(r, true))}
                className="-mr-3 flex shrink-0 items-center gap-2 self-stretch px-4 text-xs text-mute hover:text-ink md:-mr-1 md:max-w-[40%] md:px-1"
              >
                <span className="hidden truncate md:block">{r.sub}</span>
                <Icon d={ICON.folder} size={15} stroke={1.6} className={cn('shrink-0', !on(i) && 'md:hidden')} />
              </button>
            ) : (
              r.sub && <span className="max-w-[45%] shrink-0 truncate text-[13px] text-mute md:text-xs">{r.sub}</span>
            )}
          </>
        )}
      </div>
    )
  }
  /** A row on phones: settings and apps are text only, files have an icon and location */
  const phoneLine = (r: Item, i: number) => {
    const under = r.hit?.text ? <Highlight text={r.hit.text} q={words} /> : r.hit && r.sub
    return (
      <div
        key={r.id}
        role="option"
        aria-selected={false}
        data-index={i}
        onClick={() => go(r)}
        className={cn('flex w-full cursor-pointer items-center gap-4 px-5 text-left active:bg-tint/[0.06]', r.more ? 'h-11' : r.hit ? 'h-16' : 'h-13')}
      >
        {r.more ? (
          <span className="text-[15px] text-sub">{r.title}</span>
        ) : !s ? (
          <>
            <span className="flex-1 text-[19px] font-medium text-ink/85">{r.title}</span>
            <Icon d={ICON.chevronRight} size={15} stroke={1.8} className="text-mute" />
          </>
        ) : (
          <>
            {r.hit && (
              <span className="flex size-9 shrink-0 items-center justify-center overflow-hidden rounded-md text-sub">
                {pictured(r.hit) ? <Thumb hit={r.hit} className="size-full" /> : <Icon d={r.icon} size={22} stroke={1.4} />}
              </span>
            )}
            <span className="min-w-0 flex-1">
              <span className="block truncate text-[17px]">{r.title}</span>
              {under && <span className="mt-0.5 block truncate text-[13px] text-mute">{under}</span>}
            </span>
            {r.hit ? (
              <button type="button" aria-label={t`Show in folder`} onClick={(e) => (e.stopPropagation(), go(r, true))} className="-mr-5 flex shrink-0 items-center self-stretch px-5 text-mute/70">
                <Icon d={ICON.folder} size={17} stroke={1.5} />
              </button>
            ) : (
              r.sub && <span className="max-w-[50%] shrink-0 truncate text-[15px] text-mute">{r.sub}</span>
            )}
          </>
        )}
      </div>
    )
  }
  /** Before typing, apps are laid out as a grid of icons */
  const app = (r: Item, i: number) => (
    <button
      key={r.id}
      type="button"
      role="option"
      tabIndex={-1}
      aria-selected={i === active}
      data-index={i}
      onMouseMove={() => setActive(i)}
      onClick={() => go(r)}
      className="group flex flex-col items-center gap-2 py-2.5 text-center"
    >
      <span
        className={cn('flex size-14 items-center justify-center rounded-2xl bg-tint/[0.05] text-ink-2 transition-colors group-active:bg-tint/[0.12] md:size-12', on(i) && 'bg-tint/[0.12] text-ink')}
      >
        <Icon d={r.icon} size={23} stroke={1.5} />
      </span>
      <span className={cn('w-full truncate text-xs', on(i) ? 'text-ink' : 'text-sub')}>{r.title}</span>
    </button>
  )
  /** Move by row and column among the icons, one by one elsewhere */
  const move = (e: React.KeyboardEvent, down: boolean) => {
    e.preventDefault()
    const grid = s ? null : list.current?.querySelector('[data-apps]')
    // icons are one row with recent files below: down from the icons goes to the first file, up from the first file back to the icons
    const apps = grid ? results.filter((r) => r.group !== RECENTLY).length : 0
    if (grid && apps < results.length) {
      return setActive((a) => (down ? (a < apps ? apps : Math.min(results.length - 1, a + 1)) : a <= apps ? (a === apps ? lastApp.current : a) : a - 1))
    }
    const step = grid ? getComputedStyle(grid).gridTemplateColumns.split(' ').length : 1
    setActive((a) => (down ? (a + step < results.length ? a + step : step === 1 ? a : results.length - 1) : a - step >= 0 ? a - step : step === 1 ? 0 : a))
  }
  const tile = (r: Item, i: number) => (
    <div
      key={r.id}
      role="option"
      aria-selected={i === active}
      aria-label={r.title}
      title={r.sub ? `${r.title}\n${r.sub}` : r.title}
      data-index={i}
      onMouseMove={() => setActive(i)}
      onClick={() => go(r)}
      className={cn('relative flex aspect-square cursor-pointer items-center justify-center overflow-hidden bg-field text-xs text-sub ring-ink/70 md:rounded-md', on(i) && 'ring-2')}
    >
      {r.more ? `+${r.title.match(/\d+/)?.[0] ?? ''}` : r.plus ? `+${r.plus}` : r.img ? <img src={r.img} alt="" loading="lazy" draggable={false} className="size-full object-cover" /> : pictured(r.hit) ? <Thumb hit={r.hit!} className="size-full" /> : <Icon d={r.icon} size={16} stroke={1.7} />}
      {i === active && r.hit && (
        <button
          type="button"
          tabIndex={-1}
          aria-label={t`Show in folder`}
          title={t`Show in folder`}
          onClick={(e) => (e.stopPropagation(), go(r, true))}
          className="absolute right-1 bottom-1 rounded-md bg-black/55 p-1.5 text-white/80 hover:text-white pointer-coarse:hidden"
        >
          <Icon d={ICON.folder} size={13} stroke={1.8} />
        </button>
      )}
    </div>
  )
  const groups: { name: string; from: number; items: Item[] }[] = []
  results.forEach((r, i) => {
    const last = groups.at(-1)
    if (last?.name === r.group) last.items.push(r)
    else groups.push({ name: r.group, from: i, items: [r] })
  })

  return createPortal(
    <div className={cn('fixed inset-0 z-[75] flex justify-center md:px-4 md:pt-[12vh]', leaving && 'pointer-events-none')}>
      <div aria-hidden="true" onClick={close} className={cn('absolute inset-0 hidden bg-black/60 backdrop-blur-sm md:block', leaving ? 'animate-fade-out' : 'animate-fade-in')} />
      {/* full screen on phones, a floating centered panel on computers */}
      <div
        role="dialog"
        aria-modal="true"
        aria-label={t`Search`}
        className={cn(
          'relative flex w-full flex-col overflow-hidden max-md:h-full max-md:bg-canvas max-md:pt-[env(safe-area-inset-top)] md:panel md:h-fit md:max-h-[min(640px,74vh)] md:max-w-[640px]',
          leaving ? 'animate-fade-out md:animate-pop-out' : 'animate-fade-in md:animate-pop-in',
        )}
      >
        <div className="flex shrink-0 items-center px-5 pt-1.5 md:gap-1 md:px-4 md:border-b md:border-edge md:py-0">
          <label className="flex h-16 min-w-0 flex-1 items-center gap-3 md:h-14">
            <Icon d={ICON.search} size={17} stroke={1.8} className="shrink-0 text-sub max-md:hidden" />
            <input
              ref={input}
              value={q}
              onChange={(e) => setQ(e.target.value)}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing) return // the input method is still composing
                if (e.key === 'Escape') close()
                else if (e.key === 'ArrowDown') move(e, true)
                else if (e.key === 'ArrowUp') move(e, false)
                else if (!q && e.key === 'ArrowRight') setActive((a) => (results[a]?.group === RECENTLY ? a : Math.min(results.filter((r) => r.group !== RECENTLY).length - 1, a + 1)))
                else if (!q && e.key === 'ArrowLeft') setActive((a) => (results[a]?.group === RECENTLY ? a : Math.max(0, a - 1)))
                else if (e.key === 'Enter' && touch) input.current?.blur()
                else if (e.key === 'Enter' && results[active]) go(results[active], e.metaKey || e.ctrlKey)
              }}
              aria-label={t`Search`}
              placeholder={phone ? t`Search` : t`Search files, images and settings`}
              enterKeyHint="search"
              autoComplete="off"
              autoCapitalize="off"
              autoCorrect="off"
              spellCheck={false}
              className="h-full min-w-0 flex-1 bg-transparent text-base outline-none placeholder:text-mute max-md:text-[30px]! max-md:font-semibold max-md:tracking-tight max-md:caret-accent max-md:placeholder:text-mute/60"
            />
            {(searching || (looks.q === s && looks.waiting)) && <Spinner size={14} />}
            {q && !phone && (
              <button
                type="button"
                tabIndex={-1}
                aria-label={t`Clear`}
                onClick={() => (setQ(''), input.current?.focus())}
                className="-mr-1.5 flex size-8 shrink-0 items-center justify-center text-sub hover:text-ink"
              >
                <Icon d={ICON.close} size={14} stroke={2} />
              </button>
            )}
          </label>
          {/* on phones, clears the text first, then closes */}
          <button
            type="button"
            aria-label={q ? t`Clear` : t`Close`}
            onClick={() => (q ? (setQ(''), input.current?.focus()) : close())}
            className="-mr-2.5 flex size-11 shrink-0 items-center justify-center text-ink active:opacity-50 md:hidden"
          >
            <Icon d={ICON.close} size={22} stroke={1.6} />
          </button>
        </div>
        {/* on phones, scrolling hides the keyboard */}
        <div
          ref={list}
          role="listbox"
          aria-label={t`Search results`}
          onTouchMove={() => input.current?.blur()}
          className="min-h-0 flex-1 overflow-y-auto overscroll-contain pb-[calc(5rem+env(safe-area-inset-bottom))] md:p-2"
        >
          {results.length === 0 && (
            <p className="px-5 py-4 text-[17px] text-sub md:px-3 md:py-10 md:text-center md:text-sm">
              {failed ? t`Search failed. Try again.` : searching || looks.q !== s || looks.waiting ? t`Searching…` : t`No results for "${q.trim()}"`}
            </p>
          )}
          {!s && !phone ? (
            <>
              {/* what you can search for: a few examples, clicking one fills it in */}
              <div className="flex flex-wrap gap-1.5 px-[18px] pt-2.5">
                {tries.map((x) => (
                  <button
                    key={x}
                    type="button"
                    tabIndex={-1}
                    onClick={() => (setQ(x), input.current?.focus())}
                    className="h-7 rounded-full bg-tint/[0.04] px-3 text-xs text-sub transition-colors hover:bg-tint/[0.09] hover:text-ink"
                  >
                    {x}
                  </button>
                ))}
              </div>
              <div data-apps className="grid grid-cols-9 px-1 pt-4 pb-2">
                {results.filter((r) => r.group !== RECENTLY).map(app)}
              </div>
              {results.some((r) => r.group === RECENTLY) && (
                <div role="group" aria-label={RECENTLY} className="mt-1 border-t border-edge pt-1">
                  <div className="px-3 pt-3 pb-1.5 text-xs font-medium text-mute">{RECENTLY}</div>
                  {results.map((r, i) => r.group === RECENTLY && line(r, i))}
                </div>
              )}
            </>
          ) : (
            groups.map((g) => (
              <div key={g.name} role="group" aria-label={g.name}>
                <div className="px-5 pt-5 pb-1.5 text-[13px] text-mute md:px-3 md:pt-3 md:text-xs md:font-medium">{s ? g.name : t`Go to`}</div>
                {g.items[0].tile ? (
                  <div className="grid grid-cols-3 gap-0.5 pb-2 md:grid-cols-6 md:gap-2 md:px-3">{g.items.map((r, i) => tile(r, g.from + i))}</div>
                ) : (
                  g.items.map((r, i) => (phone ? phoneLine : line)(r, g.from + i))
                )}
              </div>
            ))
          )}
        </div>
      </div>
    </div>,
    document.body,
  )
}
