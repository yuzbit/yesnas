import { useCan, type Need } from '../api/access'
import { Tidy } from '../api/place'
import { Fragment, useEffect, useRef, useState } from 'react'
import { account, signOut } from '../api/auth'
import { home } from '../api/files'
import { host, tasks } from '../api/live'
import type { Task } from '../api/types'
import { uploading } from '../api/upload'
import { fileText, aboutText, fliesIn, isRunning, useRunning, useTasks } from '../api/tasks'
import { appById, type AppId } from '../lib/apps'
import { cn } from '../lib/cn'
import { confirm } from '../lib/confirm'
import { openPalette } from '../lib/palette'
import { navigate, useQueryParam, type Route } from '../lib/router'
import { useSelect, useStore } from '../lib/store'
import { appHref, webApps } from '../api/webapps'
import { toast } from '../lib/toast'
import { Avatar } from './Avatar'
import { FeedbackDialog } from './FeedbackDialog'
import { Icon } from './Icon'
import { ICON } from './icons'
import { Popover, SideMenu } from './overlay'
import { FROSTED, PanelHead, Rule } from './PanelHead'
import { PrefRows } from './Prefs'
import { pctText, TaskBar } from './TaskBar'
import { pausedText, TaskDelete, TaskPause } from './TaskControls'
import { UsageChip } from './UsageChip'
import { t } from '../lib/i18n'
import { useOnline } from '../lib/report'

/** The three pages under Storage; other nas pages are each a top-level nav item */
const STORAGE = ['pools', 'disks', 'shares', 'backup', 'snaps']

/** Top bar primary nav; tab tells apart the items within one page */
type Link = { name: string; href: string; route: Route; tab?: string; icon: string; need?: Need; app?: string }
const LINKS: Link[] = [
  { name: t`Overview`, href: '#/', route: 'home', icon: 'M4 11l8-7 8 7v9h-5.5v-6h-5v6H4z', need: 'home' },
  { name: t`Storage`, href: '#/nas', route: 'nas', tab: 'storage', icon: appById('nas').icon, need: 'storage' },
  { name: t`Files`, href: '#/files', route: 'files', icon: appById('files').icon, need: 'files' },
  { name: t`Apps`, href: '#/apps', route: 'apps', icon: appById('docker').icon, need: 'apps' },
  { name: t`Virtual machines`, href: '#/vm', route: 'vm', icon: appById('vm').icon, need: 'vm' },
  { name: t`Terminal`, href: '#/terminal', route: 'terminal', icon: appById('term').icon, need: 'terminal' },
  { name: t`System`, href: '#/tasks', route: 'nas', tab: 'system', icon: appById('settings').icon, need: 'system' },
]

/** Picture frame, for apps embedded in YesNAS (Photos) */
const APP_ICON = 'M4 6a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2zM4 16l4.5-4.5 4 4 2.5-2.5L20 18M15.5 9.5h.01'

/** The nav items, with the embedded apps (internal/webapps) right after Files */
function useLinks(): Link[] {
  const apps = useStore(webApps)
  if (!apps.length) return LINKS
  const at = LINKS.findIndex((l) => l.route === 'files') + 1
  const extra = apps.map((a): Link => ({ name: a.name, href: appHref(a.id), route: 'app', icon: APP_ICON, app: a.id }))
  return [...LINKS.slice(0, at), ...extra, ...LINKS.slice(at)]
}

/** Which item is current */
function useCurrent(route: Route) {
  const tab = useQueryParam('tab')
  // going from one embedded app to another keeps the route, so follow the address to light the right one
  const [hash, setHash] = useState(window.location.hash)
  useEffect(() => {
    const on = () => setHash(window.location.hash)
    window.addEventListener('hashchange', on)
    return () => window.removeEventListener('hashchange', on)
  }, [])
  // Users, background tasks, logs and settings are all under "System"
  const inSystem = route === 'tasks' || route === 'logs'
  const at = inSystem ? 'nas' : route
  const group = inSystem ? 'system' : route !== 'nas' ? undefined : !tab || STORAGE.includes(tab) ? 'storage' : ['users', 'engine'].includes(tab) ? 'system' : tab
  if (route === 'app') {
    const id = hash.replace(/^#\/?app\//, '').split(/[/?]/)[0]
    return (l: Link) => l.app === id
  }
  return (l: Link) => l.route === at && l.tab === group
}

const TOOLS: { name: string; id: AppId }[] = [
  { name: t`Users`, id: 'users' },
  { name: t`Tasks`, id: 'tasks' },
  { name: t`Logs`, id: 'logs' },
]

const leave = async () => {
  if (await confirm({ title: t`Sign out?`, confirmText: t`Sign out` })) {
    if (!(await signOut())) toast.error(t`Couldn't sign out. Can't connect to the server`)
  }
}

/** Mobile menu: destinations on top, tools and account at the bottom within thumb reach */
function MobileMenu({ route, me, avatar, open, onClose, onFeedback }: { route: Route; me: string; avatar?: string; open: boolean; onClose: () => void; onFeedback: () => void }) {
  const current = useCurrent(route)
  const links = useLinks()
  const can = useCan()
  const h = useStore(host)
  const online = useOnline(open)
  const dot = can('system') && h?.update ? (h.required ? 'bg-orange-300' : 'bg-accent') : ''
  const link = 'flex h-10 items-center text-[15px] text-sub active:opacity-50'
  return (
    <SideMenu open={open} onClose={onClose}>
      <a href="#/me" onClick={onClose} className="flex shrink-0 items-center gap-3.5 border-b border-edge px-6 pt-[calc(1.5rem+env(safe-area-inset-top))] pb-5 active:opacity-60">
        <Avatar value={avatar} name={me} className="size-11 text-base" />
        <span className="min-w-0">
          <span className="block truncate text-[17px] font-semibold">{me}</span>
          <span className="mt-0.5 block text-[13px] text-sub">{t`View account`}</span>
        </span>
      </a>
      <nav aria-label={t`Main navigation`} className="px-3 py-3">
        {links.filter((l) => can(l.need)).map((l) => {
          const on = current(l)
          return (
            <a
              key={l.name}
              href={l.tab === 'system' ? '#/nas?tab=system' : l.href}
              onClick={onClose}
              aria-current={on ? 'page' : undefined}
              className={cn('flex h-12 items-center gap-4 rounded-[10px] px-3 text-base active:opacity-60', on ? 'bg-tint/[0.06] font-semibold text-ink' : 'text-ink/80')}
            >
              <Icon d={l.icon} size={21} stroke={1.5} className={cn('shrink-0', on ? 'text-accent' : 'text-sub')} />
              {l.name}
              {l.tab === 'system' && dot && <span role="img" aria-label={t`Update available`} className={cn('ml-auto size-2 rounded-full', dot)} />}
            </a>
          )
        })}
      </nav>
      <div className="mx-6 border-t border-edge" />
      <nav aria-label={t`Tools`} className="px-6 pt-2">
        {TOOLS.filter((l) => can(appById(l.id).need)).map((l) => (
          <a key={l.id} href={appById(l.id).href} onClick={onClose} className={link}>
            {l.name}
          </a>
        ))}
        {online && (
          <button type="button" className={cn(link, 'w-full')} onClick={() => (onClose(), onFeedback())}>
            {t`Send feedback`}
          </button>
        )}
        <button type="button" className={link} onClick={() => (onClose(), void leave())}>
          {t`Sign out`}
        </button>
      </nav>
      <div className="mt-auto px-6 pt-6 pb-[calc(1.25rem+env(safe-area-inset-bottom))]">
        <PrefRows className="-mx-2.5 [&>div]:h-11 [&>div]:text-[14px] [&>div]:text-sub" />
        {h?.version && <div className="mt-2 font-mono text-[11px] text-mute">YesNAS {h.version}</div>}
      </div>
    </SideMenu>
  )
}

/** Where the top-left back button goes on mobile: a folder goes up one level, settings and VMs go back to the list, everything else goes home */
function useBack(route: Route) {
  const tab = useQueryParam('tab')
  const id = useQueryParam('id')
  const path = useQueryParam('path')
  const place = useQueryParam('place')
  const go = useQueryParam('go')
  const h = useStore(home)
  const places = h?.places ?? []
  const shared = h?.shared ?? []
  if (route === 'nas' && tab && STORAGE.includes(tab)) return '#/nas'
  if (route === 'nas' && tab === 'system' && go) return '#/nas?tab=system'
  if (route === 'vm' && id) return '#/vm'
  if (route === 'files' && path) {
    const up = path.slice(0, path.lastIndexOf('/'))
    // The top of a storage pool goes back to the storage list, the top of a shared folder goes back to shared folders
    if (places.some((p) => p.path === path)) return '#/files?place=storage'
    if (shared.some((e) => e.path === path)) return '#/files?place=shared'
    return !up ? '#/files' : `#/files?path=${encodeURIComponent(up).replaceAll('%2F', '/')}`
  }
  if (route === 'files' && place) return '#/files'
  return '#/'
}

export function TopNav({ route }: { route: Route }) {
  const acc = useStore(account)
  const me = acc?.name ?? ''
  const back = useBack(route)
  const h = useStore(host)
  const version = h?.version
  const current = useCurrent(route)
  const links = useLinks()
  const can = useCan()
  const update = can('system') ? h?.update : '' // only tell those who can manage the system
  const [menu, setMenu] = useState(false)
  const [feedback, setFeedback] = useState(false)
  const deeper = route !== 'home' && back !== '#/'
  const dot = update ? (h?.required ? 'bg-orange-300' : 'bg-accent') : ''
  const pad = 'flex size-9 items-center justify-center rounded-[10px] bg-card active:opacity-60 md:hidden'
  return (
    <header className="sticky top-0 z-40 border-b border-nav-line bg-nav text-nav-fg max-md:border-transparent">
      <div className="page grid min-h-14 grid-cols-[auto_1fr_auto] items-center gap-6 md:gap-4 lg:gap-8">
        <div className="flex shrink-0 items-center justify-self-start">
          {deeper ? (
            <a href={back} aria-label={t`Back`} className={pad}>
              <Icon d="M15 5l-7 7 7 7" size={20} stroke={1.7} />
            </a>
          ) : (
            <button type="button" aria-label={t`Open menu`} aria-expanded={menu} onClick={() => setMenu(true)} className={cn(pad, 'relative')}>
              <Icon d="M5 9h14M5 15h9" size={20} stroke={1.7} />
              {dot && <span aria-hidden="true" className={cn('absolute top-1.5 right-1.5 size-2 rounded-full ring-2 ring-card', dot)} />}
            </button>
          )}
          <a href={update ? '#/nas?tab=system&go=update' : '#/'} aria-label={update ? t`YesNAS ${update} available` : 'YesNAS'} className="flex items-center gap-2.5 max-md:hidden">
            <img src="/brand/logo.svg" alt="" className="hidden size-7 md:block" />
            {/* keep only the icon in small windows to leave room for the nav */}
            <span className="flex flex-col leading-none md:max-[860px]:hidden">
              <span className="text-sm font-semibold tracking-wide">YesNAS</span>
              {version && (
                <span className="mt-1 font-mono text-[10px] text-nav-sub max-md:hidden">
                  {version}
                  {update && <span className={cn('font-sans', h?.required ? 'text-orange-300' : 'text-accent')}> · {h?.required ? t`Update required` : t`Update available`}</span>}
                </span>
              )}
            </span>
          </a>
        </div>

        <nav aria-label={t`Main navigation`} className="invisible flex min-w-0 items-center overflow-x-auto lg:gap-1 [scrollbar-width:none] md:visible">
          {links.filter((l) => can(l.need)).map((l) => {
            const on = current(l)
            return (
              <a
                key={l.name}
                href={l.href}
                aria-current={on ? 'page' : undefined}
                className={cn(
                  'flex h-8 items-center rounded-md px-2 text-[13px] lg:px-3 whitespace-nowrap transition-colors',
                  on ? 'bg-nav-chip font-medium text-nav-fg' : 'text-nav-sub hover:bg-tint/[0.04] hover:text-nav-fg',
                )}
              >
                {l.name}
              </a>
            )
          })}
        </nav>

        <div className="flex items-center gap-1 justify-self-end max-md:gap-2">
          <button
            type="button"
            onClick={openPalette}
            aria-label={t`Search (⌘K)`}
            title={t`Search (⌘K)`}
            className="group flex size-8 shrink-0 items-center justify-center rounded-md text-nav-sub transition-colors hover:bg-nav-chip hover:text-nav-fg max-md:size-9 max-md:rounded-[10px] max-md:bg-card max-md:text-nav-fg max-md:active:opacity-60"
          >
            <Icon d={ICON.search} size={16} stroke={1.8} className="max-md:size-[19px] max-md:[stroke-width:1.7]" />
          </button>
          <UsageChip />
          <TaskChip />
          <button type="button" aria-label={t`Open menu`} onClick={() => setMenu(true)} className="ml-2 rounded-full active:opacity-60 md:hidden">
            <Avatar value={acc?.avatar} name={me} className="size-9 text-sm" />
          </button>
          <MobileMenu route={route} me={me} avatar={acc?.avatar} open={menu} onClose={() => setMenu(false)} onFeedback={() => setFeedback(true)} />
          <span className="contents max-md:hidden">
            <AccountMenu me={me} avatar={acc?.avatar} onFeedback={() => setFeedback(true)} />
          </span>
          <FeedbackDialog open={feedback} onClose={() => setFeedback(false)} />
        </div>
      </div>
    </header>
  )
}

/** Top-right avatar menu: own pages, theme and language, feedback, sign out */
function AccountMenu({ me, avatar, onFeedback }: { me: string; avatar?: string; onFeedback: () => void }) {
  const [open, setOpen] = useState(false)
  const online = useOnline(open)
  const anchor = useRef<HTMLSpanElement>(null)
  const item = 'flex h-9 w-full items-center gap-2.5 rounded-md px-2.5 text-left text-[13px] text-ink transition-colors hover:bg-tint/[0.06]'
  return (
    <span ref={anchor} className="inline-flex">
      <button
        type="button"
        aria-label={t`Account and system menu`}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="ml-1.5 flex size-7 items-center justify-center rounded-full text-xs transition-shadow hover:ring-2 hover:ring-nav-btn aria-expanded:ring-2 aria-expanded:ring-nav-btn"
      >
        <Avatar value={avatar} name={me} className="size-7" />
      </button>
      <Popover open={open} onClose={() => setOpen(false)} anchor={anchor} align="end" width={232}>
        <div role="menu" aria-label={t`Account and system menu`}>
          <button type="button" role="menuitem" className={cn(item, 'h-11')} onClick={() => (setOpen(false), navigate('#/me'))}>
            <Avatar value={avatar} name={me} className="size-7 text-xs" />
            <span className="flex-1 truncate text-sm font-medium">{me}</span>
          </button>
          <div className="my-1 h-px bg-edge" />
          <PrefRows />
          <div className="my-1 h-px bg-edge" />
          {online && (
            <button type="button" role="menuitem" className={item} onClick={() => (setOpen(false), onFeedback())}>
              <Icon d={ICON.chat} size={15} stroke={1.7} className="text-sub" />
              <span className="flex-1 truncate">{t`Send feedback`}</span>
            </button>
          )}
          <button type="button" role="menuitem" className={item} onClick={() => (setOpen(false), void leave())}>
            <Icon d={ICON.logout} size={15} stroke={1.7} className="text-sub" />
            <span className="flex-1 truncate">{t`Sign out`}</span>
          </button>
        </div>
      </Popover>
    </span>
  )
}

// a ticked box above an empty one, each with its line
const CHECK = 'M3.5 7l1.8 1.8L9 5.2M4 14.5h4.5V19H4zM12.5 7h8M12.5 16.8h8'
/** What a task is about, by where it comes from */
const TASK_ICON: Record<string, string> = {
  Files: ICON.folder,
  Upload: ICON.upload,
  'Smart recognition': ICON.image,
  Containers: ICON.box,
  Storage: ICON.disk,
  Backup: ICON.clock,
  Downloads: ICON.download,
}

/** Where the last click or tap was, so a task it started can fly from there to the Background tasks icon */
let tap = { x: 0, y: 0, at: 0 }
if (typeof document !== 'undefined')
  document.addEventListener('pointerdown', (e) => void (tap = { x: e.clientX, y: e.clientY, at: Date.now() }), { capture: true, passive: true })

/** A dot flies from the last click to the icon along a slight curve, above any open dialog; false when it can't */
function fly(to: HTMLElement, done: () => void) {
  const end = to.getBoundingClientRect()
  if (Date.now() - tap.at > 5000 || !end.width || matchMedia('(prefers-reduced-motion: reduce)').matches) return false
  const dot = document.createElement('div')
  dot.setAttribute('aria-hidden', 'true')
  dot.className = 'pointer-events-none fixed top-0 left-0 z-[1000] -mt-1.5 -ml-1.5 size-3 rounded-full bg-accent shadow-md shadow-black/25'
  document.body.append(dot)
  const [x0, y0, x1, y1] = [tap.x, tap.y, end.left + end.width / 2, end.top + end.height / 2]
  const at = (x: number, y: number, s: number) => `translate(${x}px, ${y}px) scale(${s})`
  dot
    .animate(
      [
        { transform: at(x0, y0, 1), opacity: 1 },
        { transform: at(x0 + (x1 - x0) * 0.35, y0 + (y1 - y0) * 0.75, 0.9), opacity: 1, offset: 0.5 },
        { transform: at(x1, y1, 0.5), opacity: 0.7 },
      ],
      { duration: 650, easing: 'cubic-bezier(0.45, 0, 0.6, 1)' },
    )
    .finished.then(done, done)
    .finally(() => dot.remove())
  return true
}

/** Where a task comes from, shown with its full name when pointed at */
const TASK_FROM: Record<string, string> = {
  Files: t`Files`,
  Upload: t`Files`,
  'Smart recognition': t`Smart recognition@task`,
  Containers: t`Apps`,
  Storage: t`Storage`,
  Backup: t`Backup`,
  Downloads: t`Downloads`,
}

/** The running tasks' ids, as one string so the icon re-renders only when the set changes; null until they have arrived */
const runningIds = (l: Task[] | null) =>
  l &&
  l
    .filter(isRunning)
    .map((x) => x.id)
    .join(' ')

/** Background tasks: an icon with the number running + popover list */
function TaskChip() {
  const [open, setOpen] = useState(false)
  const anchor = useRef<HTMLButtonElement>(null)
  // the badge only needs the count; subscribe to the progress list only when it is open
  const going = useRunning()
  const can = useCan()
  // a task that just started (an install, a delete…) flies in from where it was clicked, then the badge pops;
  // not the ones already there when the page loads, and not one resumed from a pause
  const ids = useSelect(tasks, runningIds)
  const seen = useRef<Set<string> | null>(null)
  const [bump, setBump] = useState(0)
  useEffect(() => {
    if (ids === null) return
    const now = new Set(ids.split(' ').filter(Boolean))
    if (seen.current && [...now].some((id) => !seen.current!.has(id))) {
      const pop = () => setBump((b) => b + 1)
      if (!anchor.current || !fliesIn() || !fly(anchor.current, pop)) pop()
    }
    seen.current = new Set([...(seen.current ?? []), ...now])
  }, [ids])
  return (
    <>
      <button
        ref={anchor}
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-expanded={open}
        aria-label={t`${going} background tasks running`}
        className={cn('relative flex size-8 shrink-0 items-center justify-center rounded-md text-nav-sub transition-colors hover:bg-nav-chip hover:text-nav-fg max-md:size-9 max-md:rounded-[10px] max-md:bg-card max-md:text-nav-fg', open && 'bg-nav-chip text-nav-fg', !going && 'max-md:hidden')}
      >
        <Icon d={CHECK} size={18} stroke={1.6} className="max-md:size-[19px]" />
        {going > 0 && (
          <span
            key={bump}
            className="absolute -top-0.5 -right-0.5 flex h-4 min-w-4 animate-[badge-pop_0.45s_var(--ease-soft)] items-center justify-center rounded-full bg-accent px-1 font-mono text-[10px] leading-none text-white"
          >
            {going}
          </span>
        )}
      </button>
      <Popover open={open} onClose={() => setOpen(false)} anchor={anchor} width={340} grow className={FROSTED}>
        <PanelHead title={t`Background tasks`} href={can('system') ? '#/tasks' : undefined} label={t`View all`} onClose={() => setOpen(false)} />
        <Rule />
        <div className="max-h-[360px] overflow-y-auto [scrollbar-width:thin]">
          <TaskRows />
        </div>
      </Popover>
    </>
  )
}

function TaskRows() {
  const up = useStore(uploading)
  // Without system permission you only see your own tasks; only uploads running in this page can be paused
  const can = useCan()
  const rows = useTasks()?.filter(isRunning) ?? []
  if (!rows.length) return <p className="px-4 py-8 text-center text-sm text-sub">{t`No tasks in progress`}</p>
  return rows.map((task, i) => {
    const left = task.paused ? '' : aboutText(task)
    return (
      <Fragment key={task.id}>
      {i > 0 && <Rule />}
      <div className="flex gap-3 px-4 py-3" title={[TASK_FROM[task.source], task.name, isRunning(task) && task.file].filter(Boolean).join(' · ')}>
        <Icon d={task.ref === 'faces' ? ICON.user : (TASK_ICON[task.source] ?? ICON.gear)} size={19} stroke={1.5} className="mt-1.5 shrink-0 text-sub" />
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <div className="min-w-0 flex-1">
              <div className="flex items-center justify-between gap-3">
                {/* clipped with line-clamp, not truncate: Safari adds its own tooltip to text cut by text-overflow, next to the row tooltip */}
                <span className="line-clamp-1 text-[13px] wrap-anywhere">{task.name}</span>
                <span className="shrink-0 font-mono text-xs text-sub tabular-nums">{pctText(task)}</span>
              </div>
              {fileText(task) && <div className="line-clamp-1 text-[11px] wrap-anywhere text-sub tabular-nums">{fileText(task)}</div>}
              <div className="flex justify-between gap-3 text-[11px] text-mute tabular-nums">
                <span className="truncate">
                  <Tidy text={[pausedText(task, up), task.detail].filter(Boolean).join(' · ')} />
                </span>
                <span className="shrink-0">{left}</span>
              </div>
            </div>
            <span className="-mr-2 flex empty:hidden">
              {(can('system') || task.app || up[task.ref ?? '']) && (
                <>
                  <TaskPause task={task} />
                  <TaskDelete task={task} />
                </>
              )}
            </span>
          </div>
          <TaskBar task={task} className="mt-2" />
        </div>
      </div>
      </Fragment>
    )
  })
}
