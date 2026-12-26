import { createStore } from '../lib/store'
import { containers, deploys } from './live'
import { attempt, failed, request } from '../lib/http'
import type { Container, Deploy, Engine, Fix } from './types'
import { t } from '../lib/i18n'
import { toast } from '../lib/toast'

export type Action = 'start' | 'stop' | 'restart'
/** Operation target: one container, or a whole Compose project */
export type Target = { kind: 'containers' | 'projects'; id: string; name: string }

const DOING: Record<Action, string> = { start: t`Starting…`, stop: t`Stopping…`, restart: t`Restarting…` }
const FAILED: Record<Action, (name: string) => string> = { start: (n) => t`Couldn't start ${n}`, stop: (n) => t`Couldn't stop ${n}`, restart: (n) => t`Couldn't restart ${n}` }

/** Version, images, volumes and networks; undefined means not read yet, null means Docker is not responding */
export const engine = createStore<Engine | null | undefined>(undefined)
/** Operations in progress, keyed by container id or project name */
export const pending = createStore<Record<string, Action>>({})

export const loadEngine = () => request<Engine>('/api/v1/docker').then(engine.set, () => engine.set(null))

/** Start or stop a container or project; the list is up to date when it finishes */
export async function act(target: Target, action: Action) {
  if (pending.get()[target.id]) return
  pending.set((p) => ({ ...p, [target.id]: action }))
  await request<Container[]>(`/api/v1/${target.kind}/${encodeURIComponent(target.id)}/${action}`, 'POST').then(containers.set, (e) => failed(e, FAILED[action](target.name)))
  pending.set(({ [target.id]: _, ...rest }) => rest)
}

export const pendingOf = (p: Record<string, Action>, c: Container): Action | undefined => p[c.id] ?? (c.project ? p[c.project] : undefined)

type Status = { label: string; tone: 'ok' | 'muted' | 'info' | 'bad' | 'warn'; dot: 'ok' | 'mute' | 'accent' | 'bad' | 'warn' }
const busy = (label: string): Status => ({ label, tone: 'info', dot: 'accent' })
const STOPPED: Status = { label: t`Stopped`, tone: 'muted', dot: 'mute' }

/** Ended by a stop signal (SIGINT 130, SIGKILL 137, SIGTERM 143) is not counted as abnormal */
const CLEAN = [0, 130, 137, 143]

export function statusOf(c: Container, doing?: Action): Status {
  if (doing) return busy(DOING[doing])
  switch (c.state) {
    case 'running':
      if (c.health === 'unhealthy') return { label: t`Unhealthy`, tone: 'bad', dot: 'bad' }
      return c.health === 'starting' ? busy(t`Starting…`) : { label: t`Running`, tone: 'ok', dot: 'ok' }
    case 'paused':
      return { label: t`Paused`, tone: 'warn', dot: 'warn' }
    case 'restarting':
      return { label: t`Restart loop`, tone: 'bad', dot: 'bad' }
    case 'created':
      return { ...STOPPED, label: t`Not started` }
    default:
      return CLEAN.includes(c.exitCode) ? STOPPED : { label: t`Exited with error`, tone: 'bad', dot: 'bad' }
  }
}

export function projectStatus(list: Container[], doing?: Action, deploy?: Deploy): Status {
  if (deploy && !deploy.done) return busy(t`Deploying ${deploy.pct}%`)
  if (doing) return busy(DOING[doing])
  const up = list.filter((c) => c.state === 'running').length
  const bad = list.map((c) => statusOf(c)).find((s) => s.tone === 'bad')
  return bad && (!up || list.length === 1)
    ? bad
    : !up
      ? STOPPED
      : up < list.length
        ? { label: t`${up}/${list.length} running`, tone: 'warn', dot: 'warn' }
        : { label: t`Running`, tone: 'ok', dot: 'ok' }
}

/** Anything still holding a process can be stopped, including paused and repeatedly restarting ones */
export const isUp = (c: Container) => ['running', 'paused', 'restarting'].includes(c.state)

/** Common non-web services: SSH, DNS, MQTT, databases, the Ollama API, etc. */
const NOT_WEB = [22, 53, 1883, 3306, 5432, 6379, 11434, 27017]

/** Ports on the LAN that can be opened in a browser */
export const webPort = (c: Container) => (c.state === 'running' ? c.ports.find((p) => p.proto === 'tcp' && !p.local && !NOT_WEB.includes(p.container))?.host : undefined)

export const openWeb = (port: number, path = '') => window.open(`http://${location.hostname}:${port}${path}`, '_blank', 'noopener')

/* —— Changes —— */

export type Form = {
  name: string
  image: string
  ports: { host: number; container: number; proto: string; ip: string }[]
  mounts: { source: string; target: string; ro: boolean }[]
  env: string[]
  restart: string
  /** Bytes, 0 means unlimited */
  memory: number
  network: string
  ip: string
  start: boolean
}
export type Checked = { error: string; line?: number; services: string[]; digest: string }

/** Run a change; returns the result on success, shows the reason and returns null on failure */
export async function change<T = object>(method: 'POST' | 'PUT' | 'DELETE', path: string, body: unknown, done: string, desc?: string): Promise<T | null> {
  const out = await attempt(request<T>(`/api/v1/${path}`, method, body), done, desc)
  void loadEngine()
  // a deleted project takes the page YesNAS set up for it out of the navigation
  if (out && method === 'DELETE' && path.startsWith('projects/')) void import('./webapps').then((w) => w.loadWebApps())
  return out
}

const id = encodeURIComponent
export const loadForm = (c: Container) => request<Form>(`/api/v1/containers/${c.id}/config`)
export const loadYaml = (name: string) => request<{ yaml: string }>(`/api/v1/projects/${id(name)}/file`).then((r) => r.yaml)
export const checkYaml = (name: string, yaml: string) => request<Checked>('/api/v1/compose/check', 'POST', { name, yaml })
/** An empty yaml means redeploy with the existing file */
export const deploy = (name: string, yaml = '', pull = false) => change('PUT', `projects/${id(name)}`, { yaml, pull }, '')
export const updateContainer = (c: Container) => change('POST', `containers/${c.id}/update`, {}, '')
/** Asks the registry first: true when nothing newer is out, which it says instead of updating */
async function latest(path: string) {
  const r = await request<{ newer: boolean; known: boolean }>(`/api/v1/${path}/newer`, 'POST').catch(() => null)
  if (!r?.known || r.newer) return false
  toast.ok(t`Already the latest version`)
  return true
}
/** Updates being checked or started, as container:name or the project's name; each runs once at a time */
export const upgrading = createStore<Record<string, true>>({})
/** Whether an update of this container or project is under way: being checked, started, or deploying */
export const updating = (key: string) => !!upgrading.get()[key] || (!!deploys.get()[key] && !deploys.get()[key].done)
async function once(key: string, run: () => Promise<unknown>) {
  if (updating(key)) return null
  upgrading.set((u) => ({ ...u, [key]: true }))
  try {
    return await run()
  } finally {
    upgrading.set(({ [key]: _, ...rest }) => rest)
  }
}
export const upgradeContainer = (c: Container) => once(`container:${c.name}`, async () => ((await latest(`containers/${c.id}`)) ? null : updateContainer(c)))
export const upgradeProject = (name: string) => once(name, async () => ((await latest(`projects/${id(name)}`)) ? null : deploy(name, '', true)))
/** Only looks: says whether a newer version is out, and offers to update when it is, or when the registry can't say (images built here, databases without a fixed major version) */
async function check(key: string, path: string, name: string, update: () => unknown) {
  let r: { newer: boolean; known: boolean } | null = null
  await once(key, async () => {
    r = await request<{ newer: boolean; known: boolean }>(`/api/v1/${path}/newer`, 'POST').catch(() => null)
  })
  const got = r as { newer: boolean; known: boolean } | null
  if (got?.known && !got.newer) return void toast.ok(t`Already the latest version`)
  const action = { label: t`Update@upgrade`, onClick: () => void update() }
  if (got?.newer) toast.ok(t`${name} has a new version`, { action })
  else toast.warn(t`Can't tell if there's a new version`, { desc: t`You can still download the image again and update`, action })
}
export const checkContainer = (c: Container, update: () => unknown) => check(`container:${c.name}`, `containers/${c.id}`, c.name, update)
export const checkProject = (name: string) => check(name, `projects/${id(name)}`, name, () => upgradeProject(name))
/** The image's version: what it says, else its tag unless that only says latest */
export function versionOf(c: Container) {
  const tag = /:([^/:@]+)$/.exec(c.image)?.[1] ?? ''
  return c.version || (/^(latest|stable|main|master|release)$/.test(tag) ? '' : tag)
}
/** Install a single container from the store; progress is in deploys, same as deployments */
export type App = Form & { user: string; shm: number; cmd: string[] }
export const installApp = (a: App) => request<object>('/api/v1/apps', 'POST', a)
/** Auto-update: path is containers/id or projects/name */
export async function setAuto(key: string, path: string, on: boolean) {
  engine.set((e) => e && { ...e, auto: on ? [...e.auto, key] : e.auto.filter((k) => k !== key) })
  await change('PUT', `${path}/auto`, { on }, '')
}
/** Databases without a fixed major version are not auto-updated by the backend */
export const isRisky = (image: string) => /postgres|mariadb|mysql|mongo/.test(image) && !/:[^/]*\d[^/]*$/.test(image)
/** Space used by mounts, by source; missing if unreadable */
export type Sizes = { total: number; each: Record<string, number> }
export const loadSizes = (c: Container) => request<Sizes>(`/api/v1/containers/${c.id}/sizes`)
/** Host directories mounted by all containers */
export const loadBinds = () => request<Sizes>('/api/v1/docker/binds')
/** Adopt projects created by other tools */
export const adopt = (name: string) => change('POST', `projects/${id(name)}/adopt`, {}, t`Taking over…`, t`Redeploying with the same settings`)
/** Data, networks and images no one else uses after deletion */
export type Leftovers = { volumes: string[]; dirs: string[]; networks: string[]; images: string[] }
export const loadLeftovers = (path: string) => request<Leftovers>(`/api/v1/${path}/leftovers`)
/** Why a container won't start */
export type Trouble = { reason: string; lines: string[]; fixes: Fix[]; /** Folders with wrong ownership that can be fixed */ dirs: string[] }
export const loadTrouble = (c: Container) => request<Trouble>(`/api/v1/containers/${c.id}/trouble`)
export const fixContainer = (c: Container, fixes: Fix[]) => change('POST', `containers/${c.id}/fix`, { fixes }, t`Settings fixed`, c.project ? t`Redeploying…` : undefined)
export const fixPerms = (c: Container, dirs: string[]) => change('POST', `containers/${c.id}/perms`, { dirs }, t`Permissions fixed`, t`Restarting ${c.name}…`)
export const fixProject = (name: string) => change('POST', `projects/${id(name)}/fix`, {}, t`Settings fixed`, t`Upgrading…`)
/** Images found on Docker Hub */
export type Found = { name: string; desc: string; stars: number; official: boolean }
export const searchHub = (q: string) => request<Found[]>(`/api/v1/images/search?q=${encodeURIComponent(q)}`)
/** Ports the image ships with (e.g. 80/tcp) and data directories */
export const imageDefaults = (ref: string) => request<{ apps: string; ports: string[]; volumes: string[] }>(`/api/v1/images/defaults?ref=${encodeURIComponent(ref)}`)
export const pullImage = (ref: string) => change('POST', 'images/pull', { ref }, t`Pulling image…`, t`${ref}. Progress is in Background tasks`)

/** Space used (bytes); stats are slow, so read only when needed */
export type Space = { images: number; containers: number; volumes: Record<string, number> }
export const space = createStore<Space | null>(null)
export const loadSpace = () => request<Space>('/api/v1/docker/space').then(space.set, () => {})

/** The project holding the system's own database; cannot be modified */
export const SELF = 'yesnas'
