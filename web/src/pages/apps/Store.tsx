import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Highlight } from '../../components/Highlight'
import { useEdit } from '../../api/access'
import { Checkbox, Field, Input, SearchInput } from '../../components/form'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Dialog } from '../../components/overlay'
import { PathInput } from '../../components/PathPicker'
import { YamlView } from '../../components/Yaml'
import { Button, Callout, Dot, EmptyState, List, Spinner } from '../../components/ui'
import { checkYaml, deploy, installApp, openWeb, projectStatus, SELF, webPort } from '../../api/docker'
import { uninstall } from './menus'
import { containers, deploys } from '../../api/live'
import { sharing } from '../../api/sharing'
import type { Container, Deploy, Engine } from '../../api/types'
import { appFor, CATALOG, CATEGORIES, composeFor, initialEnv, ownIcons, projectIcon, repoOf, type CatalogApp } from '../../lib/catalog'
import { cn } from '../../lib/cn'
import { request } from '../../lib/http'
import { Place } from '../../api/place'
import { dropQuery, navigate, useQueryParam } from '../../lib/router'
import { useStore } from '../../lib/store'
import { toast } from '../../lib/toast'
import { isEn, t } from '../../lib/i18n'
import { AppIcon } from './AppIcon'
import { useLast } from '../../lib/hooks'
import { addFirstApp, firstApps, useOwnIcons, type FirstApp } from '../../api/setup'
import { appHref, loadWebApps, webApps } from '../../api/webapps'

type State = { deploy?: Deploy; installed?: Container }

/** The port the container actually maps for the app's web page */
const portOf = (a: CatalogApp, c: Container) => c.ports.find((p) => p.container === (a.containerPort ?? a.port))?.host ?? webPort(c)

/** Open the web page */
const open = (a: CatalogApp, c: Container) => {
  const port = portOf(a, c)
  if (port) openWeb(port, a.path)
}

/** Ports whose web page has answered: once it has, the app counts as ready */
const readyPorts = new Set<number>()

/** Whether the app's web page answers yet. An app runs a while before its page does, so the server is asked every two seconds until it answers */
function useReady(a: CatalogApp, c?: Container) {
  const port = c?.state === 'running' ? (portOf(a, c) ?? 0) : 0
  const [ok, setOk] = useState(() => readyPorts.has(port))
  useEffect(() => {
    if (!port || readyPorts.has(port)) return setOk(!!port)
    setOk(false)
    let gone = false
    let id = 0
    const ask = () =>
      request<{ ready: boolean }>(`/api/v1/containers/ready?port=${port}`)
        .then(
          (r) => r.ready,
          () => false,
        )
        .then((r) => {
          if (gone) return
          if (r) {
            readyPorts.add(port)
            setOk(true)
          } else id = window.setTimeout(ask, 2000)
        })
    void ask()
    return () => {
      gone = true
      clearTimeout(id)
    }
  }, [port])
  return ok
}

/** Open, or Starting… until the web page answers */
function OpenPill({ a, c }: { a: CatalogApp; c: Container }) {
  return useReady(a, c) ? (
    <Pill tone="open" onClick={() => open(a, c)}>
      {t`Open`}
    </Pill>
  ) : (
    <Starting />
  )
}
function Starting() {
  return (
    <span className="flex h-7 items-center gap-1.5 px-1 text-xs text-mute">
      <Spinner size={12} />
      {t`Starting…`}
    </span>
  )
}
function OpenButton({ a, c }: { a: CatalogApp; c: Container }) {
  const ok = useReady(a, c)
  return (
    <Button variant="primary" icon={ok ? ICON.external : undefined} disabled={!ok} onClick={() => open(a, c)}>
      {ok || c.state !== 'running' ? t`Open` : t`Starting…`}
    </Button>
  )
}

/** How long to wait for a just-installed app's page before giving up on announcing it */
const READY_WAIT = 5 * 60_000

/** Asks the server every two seconds whether the port's page answers, until it does or time runs out */
async function untilReady(port: number, until: number) {
  while (Date.now() < until) {
    const ok = await request<{ ready: boolean }>(`/api/v1/containers/ready?port=${port}`).then(
      (r) => r.ready,
      () => false,
    )
    if (ok) return true
    await new Promise((r) => setTimeout(r, 2000))
  }
  return false
}

/** Installs being followed, by name. Progress is in Background tasks; a notice at the bottom right only says how it ended:
 * the error, or an Open button once the app's page answers. Kept outside the page, so it goes on after leaving it */
const notices = new Map<string, string>()
let watching = false
function follow(name: string, app: string) {
  if (notices.has(name)) return
  notices.set(name, app)
  if (watching) return
  watching = true
  const tick = () => {
    const deps = deploys.get()
    for (const [n, app] of notices) {
      const d = deps[n]
      if (!d?.done) continue
      notices.delete(n)
      if (d.error) toast(t`Couldn't install ${n}`, { desc: d.error, tone: 'bad', duration: 10_000 })
      else void announce(n, app)
    }
  }
  deploys.subscribe(tick)
  tick()
}

/** The install finished: wait for the app's page, then offer to open it */
async function announce(name: string, appId: string) {
  const a = CATALOG.find((x) => x.id === appId)
  const until = Date.now() + READY_WAIT
  let c: Container | undefined
  while (a && Date.now() < until && !(c = containers.get()?.find((x) => x.name === name && x.state === 'running')))
    await new Promise((r) => setTimeout(r, 1000))
  const port = a && c ? portOf(a, c) : undefined
  if (!a || !c || !port || !(await untilReady(port, until))) {
    toast(t`Installed ${name}`, { tone: 'ok', duration: 5000 })
    return
  }
  readyPorts.add(port)
  const ct = c
  toast(t`${a.name} is ready`, {
    desc: t`Its web page is up`,
    tone: 'ok',
    duration: 0,
    action: { label: t`Open`, onClick: () => open(a, ct) },
  })
}

export function Store({ docker, cts, onCompose }: { docker: Engine; cts: Container[]; onCompose: () => void }) {
  const edit = useEdit()
  const apps = CATALOG
  const deps = useStore(deploys)
  // Apps installed since this page was opened: name → app, used to show progress
  const [started, setStarted] = useState<Record<string, string>>({})
  useEffect(() => {
    const ended = Object.keys(started).filter((n) => deps[n]?.done)
    if (!ended.length) return
    // the notice says how it ended and when the app is ready (see follow)
    setStarted((m) => Object.fromEntries(Object.entries(m).filter(([n]) => !ended.includes(n))))
  }, [deps, started])
  useEffect(() => Object.keys(started).forEach((n) => !deps[n]?.done && follow(n, started[n])), [deps, started])
  // An install already running on the server, started before this page was opened (another page, a refresh, another browser):
  // found by its name, which is the app's id or the id with a number
  useEffect(() => {
    const found = Object.keys(deps).flatMap((n) => {
      if (deps[n].done || started[n]) return []
      const a = apps.find((a) => n === a.id || (n.startsWith(`${a.id}-`) && /^\d+$/.test(n.slice(a.id.length + 1))))
      return a && !cts.some((c) => repoOf(c.image) === a.image) ? [[n, a.id]] : []
    })
    if (found.length) setStarted((m) => ({ ...m, ...Object.fromEntries(found) }))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [deps])
  const stateOf = (a: CatalogApp): State => {
    const name = Object.keys(started).find((n) => started[n] === a.id && deps[n] && !deps[n].done)
    return { deploy: name ? deps[name] : undefined, installed: cts.find((c) => repoOf(c.image) === a.image) }
  }
  const [q, setQ] = useState('')
  const [cat, setCat] = useState(t`Featured`)
  // A link from elsewhere can open an app directly
  const linked = useQueryParam('app')
  const [detail, setDetail] = useState<string | null>(linked || null)
  const cats = [t`Featured`, t`All`, t`Installed`, ...CATEGORIES]
  const needle = q.trim().toLowerCase()
  // No categories while searching
  const list = apps.filter((a) =>
    needle ? `${a.name} ${a.desc} ${a.category} ${a.image} ${a.dev}`.toLowerCase().includes(needle) : cat === t`Featured` ? a.featured : cat === t`All` || a.category === cat,
  )
  const mine = !needle && cat === t`Installed`
  const ours = useFirstApps()
  const ourList = ours.filter((a) => (needle ? `${text(a.name)} ${text(a.desc)}`.toLowerCase().includes(needle) : cat === t`Featured` || cat === t`All`))

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-3 md:flex-row md:items-center">
        <SearchInput size="md" value={q} onChange={setQ} placeholder={t`Search ${apps.length} apps`} aria-label={t`Search apps`} className="md:w-80" />
        <div className="flex gap-1.5 overflow-x-auto [scrollbar-width:none]">
          {cats.map((c) => (
            <button
              key={c}
              type="button"
              onClick={() => (setCat(c), setQ(''))}
              className={cn('h-8 shrink-0 rounded-md px-3 text-[13px] transition-colors', c === cat && !needle ? 'bg-ink font-medium text-canvas' : 'bg-field text-sub hover:text-ink')}
            >
              {c}
            </button>
          ))}
        </div>
      </div>

      {mine ? (
        <Installed cts={cts} />
      ) : list.length || ourList.length ? (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
          {ourList.map((a) => (
            <OurCard key={a.id} a={a} deploy={deps[a.id]?.done ? undefined : deps[a.id]} q={q} />
          ))}
          {list.map((a) => (
            <AppCard key={a.id} a={a} state={stateOf(a)} q={q} onOpen={() => setDetail(a.id)} />
          ))}
        </div>
      ) : (
        <div className="card">
          <EmptyState
            icon={ICON.search}
            title={needle ? t`No results for "${q.trim()}"` : t`No apps in this category yet`}
            desc={t`Try other keywords, or deploy any image with Compose.`}
            action={
              <div className="flex gap-2">
                {needle && <Button onClick={() => setQ('')}>{t`Clear search`}</Button>}
                {edit && (
                  <Button icon={ICON.layers} onClick={onCompose}>
                    {t`Use Compose`}
                  </Button>
                )}
              </div>
            }
          />
        </div>
      )}

      <AppDialog
        app={apps.find((a) => a.id === detail) ?? null}
        stateOf={stateOf}
        docker={docker}
        cts={cts}
        onStart={(name, id) => setStarted((m) => ({ ...m, [name]: id }))}
        onClose={() => (setDetail(null), linked && dropQuery('app'))}
      />
    </div>
  )
}

/** All apps on the server: Compose projects and standalone containers, not only those installed from the store */
function Installed({ cts }: { cts: Container[] }) {
  const groups = Object.entries(
    Object.groupBy(
      cts.filter((c) => c.project !== SELF),
      (c) => c.project ?? c.name,
    ),
  ).sort(([a], [b]) => a.localeCompare(b))
  if (!groups.length)
    return (
      <div className="card">
        <EmptyState icon={ICON.box} title={t`No apps installed yet`} desc={t`Pick one from Featured to get started.`} />
      </div>
    )
  return (
    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">
      {groups.map(([name, list]) => {
        const cs = list!
        const st = projectStatus(cs)
        const app = CATALOG.find((a) => cs.some((c) => repoOf(c.image) === a.image))
        const main = app && cs.find((c) => repoOf(c.image) === app.image && c.state === 'running')
        const port = cs.map(webPort).find(Boolean)
        const view = () => navigate(`#/apps?tab=containers&${cs[0].project ? `stack=${encodeURIComponent(name)}` : `id=${cs[0].id}`}`)
        return (
          <article key={name} className="card card-pad group flex cursor-pointer items-center gap-3.5 transition-colors hover:border-dash hover:bg-hover/40" onClick={view}>
            <AppIcon slug={projectIcon(cs)} name={name} size={48} />
            <div className="min-w-0 flex-1">
              <h3 className="truncate text-[15px] leading-6 font-semibold">{name}</h3>
              <div className="flex items-center gap-1.5 text-xs text-sub">
                <Dot tone={st.dot} />
                <span className="truncate">
                  {st.label}
                  {cs.length > 1 && ` · ${t`${cs.length} containers`}`}
                </span>
              </div>
            </div>
            <div className="shrink-0" onClick={(e) => e.stopPropagation()}>
              {port ? <Pill onClick={() => (app && main ? open(app, main) : openWeb(port))}>{t`Open`}</Pill> : <Pill onClick={view}>{t`View`}</Pill>}
            </div>
          </article>
        )
      })}
    </div>
  )
}

function AppCard({ a, state, q, onOpen }: { a: CatalogApp; state: State; q: string; onOpen: () => void }) {
  const running = state.installed?.state === 'running'
  return (
    <article className="card card-pad group flex cursor-pointer items-start gap-3.5 transition-colors hover:border-dash hover:bg-hover/40" onClick={onOpen}>
      <AppIcon slug={a.icon} name={a.name} size={48} className="transition-transform duration-300 group-hover:scale-[1.04]" />
      <div className="min-w-0 flex-1">
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            <h3 className="truncate text-[15px] leading-6 font-semibold">
              <Highlight text={a.name} q={q} />
            </h3>
            <div className="truncate text-xs text-sub">
              {a.category} · {a.dev}
            </div>
          </div>
          <div className="mt-0.5 shrink-0" onClick={(e) => e.stopPropagation()}>
            {state.deploy ? (
              <span className="flex h-7 items-center gap-1.5 px-1 font-mono text-[11px] text-accent">
                <Ring pct={state.deploy.pct} />
                {state.deploy.pct}%
              </span>
            ) : state.installed ? (
              running ? (
                <OpenPill a={a} c={state.installed} />
              ) : (
                <span className="flex h-7 items-center text-xs text-mute">{t`Installed`}</span>
              )
            ) : (
              <Pill onClick={onOpen}>{t`Install`}</Pill>
            )}
          </div>
        </div>
        <p className="mt-2 line-clamp-2 text-[13px] leading-5 text-sub">
          <Highlight text={a.desc} q={q} />
        </p>
      </div>
    </article>
  )
}

/** Lightweight action button on a card (App Store style pill) */
const text = (v: Record<string, string>) => (isEn ? v.en : v.zh || v.en) ?? ''

/** YesNAS's own apps, the ones offered in setup, as the release center lists them; checked again while one is installing */
function useFirstApps() {
  const [apps, setApps] = useState<FirstApp[]>([])
  const was = useRef<Record<string, string | undefined>>({})
  useEffect(() => {
    let stop = false
    let timer = 0
    const load = () =>
      firstApps().then(
        (list) => {
          if (stop) return
          for (const a of list) {
            if (was.current[a.id] === 'installing' && a.state === 'installed') {
              void loadWebApps()
              toast(t`Installed ${text(a.name)}`, { tone: 'ok', duration: 5000 })
            }
            was.current[a.id] = a.state
          }
          setApps(list)
          if (list.some((a) => a.state === 'installing')) timer = window.setTimeout(load, 3000)
        },
        () => {},
      )
    load()
    const again = () => (clearTimeout(timer), load())
    window.addEventListener('yesnas:first-app', again)
    return () => {
      stop = true
      clearTimeout(timer)
      window.removeEventListener('yesnas:first-app', again)
    }
  }, [])
  return apps
}

/** One of YesNAS's own apps: Install, its progress, then Open, which shows it inside YesNAS */
function OurCard({ a, deploy, q }: { a: FirstApp; deploy?: Deploy; q: string }) {
  useOwnIcons()
  const web = useStore(webApps).some((w) => w.id === a.id)
  const [asked, setAsked] = useState(false)
  const name = text(a.name)
  // shown inside YesNAS counts too, whatever its project is called
  const installed = a.state === 'installed' || (web && a.state !== 'installing')
  const open = () => navigate(appHref(a.id))
  const install = () => {
    setAsked(true)
    addFirstApp(a.id).then(
      () => window.dispatchEvent(new Event('yesnas:first-app')),
      (e: Error) => (setAsked(false), toast(e.message, { tone: 'bad' })),
    )
  }
  const busy = a.state === 'installing' || (asked && !installed)
  return (
    <article
      className={cn(
        'card card-pad group flex items-start gap-3.5 transition-colors',
        installed && web && 'cursor-pointer hover:border-dash hover:bg-hover/40',
        // not installed yet: YesNAS's own apps stand out from the rest of the store
        !installed && 'border-accent/40 bg-accent/[0.05]',
      )}
      onClick={installed && web ? open : undefined}
    >
      <AppIcon slug={ownIcons[a.id]} name={name} size={48} className="transition-transform duration-300 group-hover:scale-[1.04]" />
      <div className="min-w-0 flex-1">
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            <h3 className="truncate text-[15px] leading-6 font-semibold">
              <Highlight text={name} q={q} />
            </h3>
            <div className="truncate text-xs text-sub">YesNAS</div>
          </div>
          <div className="mt-0.5 shrink-0" onClick={(e) => e.stopPropagation()}>
            {busy ? (
              <span className="flex h-7 items-center gap-1.5 px-1 font-mono text-[11px] text-accent">
                <Ring pct={deploy?.pct ?? 0} />
                {deploy ? `${deploy.pct}%` : t`Waiting`}
              </span>
            ) : installed ? (
              web ? (
                <Pill tone="open" onClick={open}>
                  {t`Open`}
                </Pill>
              ) : (
                <span className="flex h-7 items-center text-xs text-mute">{t`Installed`}</span>
              )
            ) : (
              <Pill tone="solid" onClick={install}>
                {t`Install`}
              </Pill>
            )}
          </div>
        </div>
        <p className="mt-2 line-clamp-2 text-[13px] leading-5 text-sub">
          <Highlight text={text(a.desc)} q={q} />
        </p>
      </div>
    </article>
  )
}

/** Install is soft blue, Open is plain gray, so the two read apart without shouting. The card under it doesn't open as well */
function Pill({ children, onClick, tone = 'install' }: { children: ReactNode; onClick: () => void; tone?: 'install' | 'open' | 'solid' }) {
  return (
    <button
      type="button"
      onClick={(e) => (e.stopPropagation(), onClick())}
      className={cn(
        'h-7 rounded-full px-3.5 text-xs font-semibold transition-colors',
        tone === 'install'
          ? 'bg-accent/10 text-accent hover:bg-accent/15 active:bg-accent/20'
          : tone === 'solid'
            ? 'bg-accent text-white hover:bg-accent/90 active:bg-accent/80'
            : 'bg-tint/[0.07] text-ink hover:bg-tint/[0.12] active:bg-tint/[0.16]',
      )}
    >
      {children}
    </button>
  )
}

function Ring({ pct }: { pct: number }) {
  const r = 7
  const c = 2 * Math.PI * r
  return (
    <svg width="18" height="18" viewBox="0 0 18 18" className="-rotate-90">
      <circle cx="9" cy="9" r={r} fill="none" stroke="currentColor" strokeOpacity=".2" strokeWidth="2" />
      <circle
        cx="9"
        cy="9"
        r={r}
        fill="none"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
        strokeDasharray={c}
        strokeDashoffset={c * (1 - pct / 100)}
        className="transition-[stroke-dashoffset] duration-300"
      />
    </svg>
  )
}

/** App details → install config (switched within the same dialog) */
function AppDialog({
  app,
  stateOf,
  docker,
  cts,
  onStart,
  onClose,
}: {
  app: CatalogApp | null
  stateOf: (a: CatalogApp) => State
  docker: Engine
  cts: Container[]
  onStart: (name: string, id: string) => void
  onClose: () => void
}) {
  const edit = useEdit()
  const a = useLast(app)
  const files = useStore(sharing)
  const vols = files?.volumes ?? []
  const [step, setStep] = useState<'detail' | 'config'>('detail')
  const [cfg, setCfg] = useState({
    name: '',
    port: '',
    host: false,
    mounts: [] as { label: string; target: string; host: string; fixed: boolean }[],
    env: [] as { key: string; label: string; value: string }[],
  })
  const [tried, setTried] = useState(false)
  const [preview, setPreview] = useState(false)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  // data left in this name's folder by an app deleted earlier with its data kept, and whether to delete it first
  const [left, setLeft] = useState('')
  const [wipe, setWipe] = useState(false)

  useEffect(() => {
    if (!app) return
    // an app not yet installed opens straight to the install form, which also describes it; details are for installed apps
    setStep(edit && !stateOf(app).installed && !stateOf(app).deploy ? 'config' : 'detail')
    setTried(false)
    setPreview(false)
    setBusy(false)
    setProblem('')
    let name = app.id
    for (let i = 2; cts.some((c) => c.name === name) || docker.projects.some((p) => p.name === name); i++) name = `${app.id}-${i}`
    // The app's own data goes in the configured storage directory and its files in the same storage pool; if the directory is not in a storage pool, use the first one
    const home = `${docker.root}/${name}`
    let port = app.port
    while (cts.some((c) => c.ports.some((p) => p.host === port))) port++
    const pool = (vols.find((v) => v.path.startsWith('/mnt/') && docker.root.startsWith(`${v.path}/`)) ?? vols.find((v) => v.pool))?.path ?? home
    setCfg({
      name,
      port: String(port),
      host: !!app.host && !app.more,
      mounts: app.mounts.map((m) => ({ label: m.label, target: m.target, host: m.dir.startsWith('/') ? m.dir : `${m.lib ? pool : home}/${m.dir}`, fixed: m.dir.startsWith('/') })),
      env: initialEnv(app),
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [app]) // Fill in only on open

  const dir = `${docker.root}/${cfg.name}`
  const yaml = useMemo(() => (a?.more ? composeFor(a, { ...cfg, dir }) : ''), [a, cfg, dir])
  useEffect(() => setProblem(''), [cfg])
  useEffect(() => {
    setLeft('')
    setWipe(false)
    if (step !== 'config' || !/^[a-z0-9][a-z0-9_-]{1,62}$/.test(cfg.name)) return
    const name = cfg.name
    const timer = setTimeout(
      () =>
        void request<{ dir: string }>(`/api/v1/docker/kept/${encodeURIComponent(name)}`).then(
          (r) => setLeft(r.dir),
          () => {},
        ),
      300,
    )
    return () => clearTimeout(timer)
  }, [step, cfg.name])

  if (!a) return null
  const st = stateOf(a)

  const own = a.containerPort ?? a.port // on the host network the app listens on its own port
  const errors = {
    name: !/^[a-z0-9][a-z0-9_-]{1,62}$/.test(cfg.name)
      ? t`Lowercase letters, numbers, - and _ only, 2–63 characters`
      : docker.projects.some((p) => p.name === cfg.name) || cts.some((c) => c.name === cfg.name)
        ? t`The name ${cfg.name} is already taken`
        : '',
    port: cfg.host
      ? cts.some((c) => c.ports.some((p) => p.host === own))
        ? t`Port ${own} is already in use`
        : ''
      : !(+cfg.port >= 1 && +cfg.port <= 65535)
        ? t`Port must be 1–65535`
        : '',
    mounts: cfg.mounts.map((m) => (!m.host ? t`Choose a folder` : !m.host.startsWith('/') || m.host.includes(':') ? t`Use an absolute path without colons` : '')),
  }

  const install = async () => {
    setTried(true)
    if (errors.name || errors.port || errors.mounts.some(Boolean)) return
    setBusy(true)
    if (left && wipe) {
      const failed = await request(`/api/v1/docker/kept/${encodeURIComponent(cfg.name)}`, 'DELETE').then(
        () => '',
        (e: Error) => e.message,
      )
      if (failed) {
        setProblem(failed)
        setBusy(false)
        return
      }
    }
    const said = (e: Error) => e.message
    const bad = a.more ? await checkYaml(cfg.name, yaml).then((r) => r.error, said) : await installApp(appFor(a, cfg)).then(() => '', said)
    setProblem(bad)
    const ok = !bad && (!a.more || (await deploy(cfg.name, yaml)))
    setBusy(false)
    if (!ok) return
    onStart(cfg.name, a.id)
    onClose() // stays in the store: progress is in Background tasks
  }

  const setMount = (i: number, host: string) => setCfg((c) => ({ ...c, mounts: c.mounts.map((m, j) => (j === i ? { ...m, host } : m)) }))

  return (
    <Dialog
      open={!!app}
      onClose={onClose}
      size="md"
      title={
        <span className="flex items-center gap-4">
          <AppIcon slug={a.icon} name={a.name} size={52} />
          <span className="min-w-0">
            <span className="block truncate">{step === 'config' ? t`Install ${a.name}` : a.name}</span>
            <span className="mt-0.5 block truncate text-[13px] font-normal text-sub">
              {a.dev} · {a.tag} · {a.category}
            </span>
          </span>
        </span>
      }
      footer={
        step === 'detail' ? (
          <>
            {st.installed ? (
              <>
                <Button
                  variant="ghost"
                  icon={ICON.trash}
                  className="mr-auto text-bad hover:text-bad"
                  disabled={st.installed.project === SELF}
                  onClick={async () => (await uninstall(st.installed!)) && onClose()}
                >
                  {t`Uninstall`}
                </Button>
                <Button icon={ICON.box} onClick={() => (onClose(), navigate(`#/apps?tab=containers&id=${st.installed!.id}`))}>
                  {t`View container`}
                </Button>
                <OpenButton a={a} c={st.installed} />
              </>
            ) : (
              <>
                <Button onClick={onClose}>{t`Close`}</Button>
                {edit && (
                  <Button variant="primary" loading={!!st.deploy} onClick={() => setStep('config')}>
                    {st.deploy ? t`Installing…` : t`Install`}
                  </Button>
                )}
              </>
            )}
          </>
        ) : (
          <>
            <Button onClick={onClose}>{t`Cancel`}</Button>
            <Button variant="primary" type="submit" form="install-form" loading={busy}>
              {t`Install`}
            </Button>
          </>
        )
      }
    >
      {step === 'detail' ? (
        <div className="space-y-5">
          <p className="text-sm leading-7 text-ink-2">{a.about}</p>
          <div className="grid grid-cols-3 divide-x divide-edge rounded-lg border border-edge">
            {[
              [t`Default port`, String(a.port)],
              [t`Data folders`, t`${a.mounts.length}@count`],
              [t`Images`, a.image.split('/').pop()!],
            ].map(([k, v]) => (
              <div key={k} className="min-w-0 px-4 py-3">
                <div className="text-xs text-sub">{k}</div>
                <div className="mt-1 truncate font-mono text-[13px]">{v}</div>
              </div>
            ))}
          </div>
          {a.mounts.length > 0 && (
            <div>
              <div className="mb-2 text-xs text-sub">{t`Folders to mount`}</div>
              <List>
                {a.mounts.map((m) => (
                  <li key={m.target} className="flex items-center gap-3 px-3.5 py-2.5 text-[13px]">
                    <Icon d={ICON.folder} size={14} stroke={1.8} className="text-accent/80" />
                    <span className="flex-1">{m.label}</span>
                    <span className="font-mono text-xs text-mute">{m.target}</span>
                  </li>
                ))}
              </List>
            </div>
          )}
          {a.note && <p className="text-[13px] leading-6 text-sub">{a.note}</p>}
          {st.installed && (
            <Callout tone="ok" title={t`Installed`}>
              {t`Container ${st.installed.name}`} · {st.installed.state === 'running' ? t`Running` : t`Stopped`}
            </Callout>
          )}
        </div>
      ) : (
        <form
          id="install-form"
          onSubmit={(e) => {
            e.preventDefault()
            void install()
          }}
          className="space-y-5"
        >
          <p className="border-b border-edge pb-5 text-sm leading-7 text-ink-2">{a.about}</p>
          {problem && (
            <Callout tone="bad" title={t`Can't install`}>
              {problem}
            </Callout>
          )}
          <div className="grid gap-5 sm:grid-cols-[1fr_160px]">
            <Field label={t`Name`} error={tried && errors.name}>
              {(id) => (
                <Input
                  id={id}
                  value={cfg.name}
                  onChange={(e) => {
                    const name = e.target.value.toLowerCase()
                    // The default data directory follows the name
                    setCfg((c) => ({
                      ...c,
                      name,
                      mounts: c.mounts.map((m) =>
                        m.host.startsWith(`${docker.root}/${c.name}/`) ? { ...m, host: `${docker.root}/${name}/${m.host.slice(docker.root.length + c.name.length + 2)}` } : m,
                      ),
                    }))
                  }}
                  className="font-mono"
                  invalid={tried && !!errors.name}
                  autoComplete="off"
                />
              )}
            </Field>
            <Field
              label={
                // like the folders below: the NAS's port on the left, the one inside the container on the right
                <span className="flex items-center justify-between gap-2">
                  {t`Port`}
                  <span className="font-mono text-[11px] font-normal text-mute">→ {cfg.host ? own : a.portEnv ? cfg.port || own : own}</span>
                </span>
              }
              error={tried && errors.port}
            >
              {(id) => (
                <Input
                  id={id}
                  value={cfg.host ? String(own) : cfg.port}
                  disabled={cfg.host}
                  inputMode="numeric"
                  onChange={(e) => setCfg((c) => ({ ...c, port: e.target.value.replace(/\D/g, '') }))}
                  className="font-mono"
                  invalid={tried && !!errors.port}
                />
              )}
            </Field>
          </div>

          {left && (
            <Checkbox checked={wipe} onChange={setWipe}>
              <span className="text-[13px]">{t`Overwrite the data from an earlier install`}</span>
              <span className="block text-xs text-sub">
                {t`Found in`} <Place path={left} />
                {t`. Unticked, the app keeps using it, with the passwords it had.`}
              </span>
            </Checkbox>
          )}

          {a.host && !a.more && (
            <Checkbox checked={cfg.host} onChange={(host) => setCfg((c) => ({ ...c, host }))}>
              <span className="text-[13px]">{t`Use the host network`}</span>
              <span className="block text-xs text-sub">{a.host}</span>
            </Checkbox>
          )}

          {cfg.mounts.length > 0 && (
            <div className="space-y-4 border-t border-edge pt-5">
              <div className="text-[13px] font-medium">{t`Storage folders`}</div>
              {cfg.mounts.map((m, i) => (
                <Field
                  key={m.target}
                  label={
                    <span className="flex items-center justify-between gap-2 font-normal">
                      <span className="text-ink">{m.label}</span>
                      <span className="font-mono text-[11px] text-mute">→ {m.target}</span>
                    </span>
                  }
                  error={tried && errors.mounts[i]}
                >
                  {(id) =>
                    m.fixed ? (
                      <Input id={id} value={m.host} disabled className="font-mono text-[13px]" />
                    ) : (
                      <PathInput id={id} vols={vols} value={m.host} onChange={(v) => setMount(i, v)} invalid={tried && !!errors.mounts[i]} title={t`Choose folder for "${m.label}"`} />
                    )
                  }
                </Field>
              ))}
            </div>
          )}

          {cfg.env.length > 0 && (
            <div className="space-y-3 border-t border-edge pt-5">
              <div className="text-[13px] font-medium">{t`Environment variables`}</div>
              {cfg.env.map((e, i) => (
                <div key={e.key} className="grid grid-cols-[1fr_1fr] items-center gap-3">
                  <span className="truncate font-mono text-xs text-sub">
                    {e.key} <span className="font-sans text-mute">· {e.label}</span>
                  </span>
                  <Input
                    value={e.value}
                    onChange={(ev) => setCfg((c) => ({ ...c, env: c.env.map((x, j) => (j === i ? { ...x, value: ev.target.value } : x)) }))}
                    className="h-8 font-mono text-xs"
                    aria-label={e.key}
                  />
                </div>
              ))}
            </div>
          )}

          {a.more && (
            <div className="rounded-lg border border-edge">
              <button type="button" onClick={() => setPreview((p) => !p)} className="flex w-full items-center justify-between px-3.5 py-2.5 text-[13px] text-sub transition-colors hover:text-ink">
                <span className="flex items-center gap-2">
                  <Icon d={ICON.layers} size={13} stroke={2} />
                  {t`compose.yaml to be generated`}
                </span>
                <Icon d={ICON.chevron} size={13} stroke={2} className={cn('transition-transform', preview && 'rotate-180')} />
              </button>
              {preview && <YamlView code={yaml} className="max-h-56 rounded-none border-0 border-t" />}
            </div>
          )}
          {a.note && <p className="text-[13px] leading-6 text-sub">{a.note}</p>}
        </form>
      )}
    </Dialog>
  )
}
