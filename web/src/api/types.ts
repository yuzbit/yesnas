/** Backend API data structures, matching the modules under internal/ one to one; all times are milliseconds */
export type Host = { name: string; os: string; kernel: string; cpu: string; cores: number; memTotal: number; ip: string; bootAt: number; /** Time zone, e.g. Asia/Shanghai */ zone: string; version: string; /** YesNAS version it can be updated to, empty if already latest */ update: string; /** The current version is too old and must be updated */ required: boolean }
export type Port = { host: number; container: number; proto: string; local: boolean }
export type Mount = { type: string; source: string; target: string; ro: boolean }
export type Container = {
  id: string
  name: string
  image: string
  imageId: string
  state: 'running' | 'paused' | 'restarting' | 'exited' | 'created' | 'removing' | 'dead'
  health?: 'healthy' | 'unhealthy' | 'starting'
  exitCode: number
  project?: string
  dir?: string
  restart: string
  memLimit: number
  createdAt: number
  startedAt: number
  ports: Port[]
  mounts: Mount[]
  networks: { network: string; ip: string }[]
  /** Names only; values may be passwords, which the backend doesn't provide */
  env: string[]
  /** Its service in the Compose project */
  service?: string
  /** The version its image gives, if any */
  version?: string
  /** When its image was built */
  built?: number
  /** The registry has a newer image for its tag */
  newer?: boolean
}
/** Usage of running containers, indexed by container id; cpu is % of the whole machine, rx / tx are download and upload, bytes per second */
export type Usage = Record<string, { cpu: number; mem: number; rx: number; tx: number }>
export type Image = { id: string; tags: string[]; size: number; createdAt: number }
export type DockerVolume = { name: string; driver: string; path: string; createdAt: number; project: string }
/** parent and ipRange exist only for macvlan */
export type Network = { id: string; name: string; driver: string; subnet: string; gateway: string; internal: boolean; project: string; parent: string; ipRange: string }
/** reason is why it can't be edited, empty if it can; keeper is the container holding the files, from which it can be adopted */
export type Project = { name: string; dir: string; file: string; reason: string; keeper?: string; updated: number }
/** root is the directory where new projects are stored */
export type Engine = {
  version: string
  compose: string
  root: string
  projects: Project[]
  ifaces: { name: string; subnet: string; gateway: string }[]
  images: Image[]
  volumes: DockerVolume[]
  networks: Network[]
  /** Auto-updated: container:name or project:name */
  auto: string[]
}
/** Process of the most recent deployment */
export type Deploy = { lines: { t: number; s: string; tone?: 'ok' | 'err' | 'dim' }[]; pct: number; done: boolean; error?: string; back?: boolean; fixes?: Fix[] }
/** Environment variables to rename */
export type Fix = { from: string; to: string }
export type Volume = { id: string; name: string; fs: string; source: string; network: boolean; online: boolean; total: number; used: number; free: number }
/** A physical drive; temp of 0 means unreadable */
/** cur / min of -1 means the item is absent */
export type SmartAttr = { id: number; name: string; cur: number; min: number; raw: string; warn: boolean }
/** result is the outcome of the last test, empty if never tested; full means a full test */
export type Smart = { result: '' | 'ok' | 'failed' | 'stopped'; full: boolean; score: number; warn: string; failed: boolean; hours: number; cycles: number; life: number; written: number; realloc: number; fw: string; iface: string; testing: number | null; lastTest: number; attrs: SmartAttr[] }
/** bay is the slot; empty smart means unreadable */
/** Content left from elsewhere, can be cleared when non-empty; with is the other drives in the same group */
export type Old = { what: string; with: string[] }
export type Disk = { id: string; model: string; serial: string; size: number; kind: 'NVMe' | 'SSD' | 'HDD' | 'USB'; temp: number; empty: boolean; system: boolean; bay: string; iface: string; rate?: number; full?: string; smart: Smart | null; old: Old | null }
/** Speed test (MB/s) and data verification */
export type PoolInfo = { read: number; write: number; scrub: number; scrubOk: boolean; scrubbing: boolean; pct: number }
/** A filesystem on a local drive; empty mount means not mounted */
export type Pool = {
  id: string
  /** Number of members the array should have; during a drive swap both old and new are in disks */
  width?: number
  name: string
  fs: string
  disks: string[]
  system: boolean
  /** The USB stick system is stored here; cannot be unmounted, formatted or deleted */
  kept: boolean
  mount: string
  size: number
  used: number
  free: number
  level: string
  enc: boolean
  /** Redundant array: drives can be swapped and hot spares set */
  array: boolean
  spare: string
  degraded: boolean
  /** What the array is doing and its progress */
  action: '' | 'resync' | 'recover' | 'reshape' | 'check' | 'repair'
  pct: number
  why: string
  left: number
  need: number
  info: PoolInfo | null
  /** Being created, formatted or deleted; view only for now */
  doing: string
}
/** A non-empty setup means the storage management component isn't running; the content is the install command */
export type Layout = { disks: Disk[]; pools: Pool[]; setup: string }
export type SysEvent = { id: number; t: number; level: 'info' | 'ok' | 'warn' | 'error'; source: string; msg: string; /** Cause and how to deal with it */ hint?: string; /** Who did it; empty if the system did it itself */ actor?: string }
/** Background task; pct and left (seconds) of -1 mean unknown, end of 0 means not finished */
/** When to run, empty means anytime; at: followed by milliseconds means start at that time */
export type When = '' | 'night' | 'idle' | `at:${number}`
export type Task = { id: number; source: string; name: string; detail: string; state: 'run' | 'done' | 'fail'; error: string; start: number; end: number; pct: number; left: number; speed: number; paused?: boolean; /** Status while paused, e.g. waiting for night */ wait?: string; /** Upload ID; for image recognition it is look, for faces faces */ ref?: string; /** Unfinished ones are in the folder */ folder?: boolean; /** Upload of several: the file being sent now, number nth out of of */ file?: string; nth?: number; of?: number; /** Can be paused */ can?: boolean; /** Can be deleted while running */ del?: boolean; /** The user clicked pause; waiting for the time doesn't count */ off?: boolean; when?: When; /** Uploaded by this embedded app in this page, see api/appUploads.ts */ app?: string; /** Failed, and can be tried again */ retry?: boolean }
export type Sample = { t: number; cpu: number; mem: number; down: number; up: number; read: number; write: number; temp: number; /** % busy; absent without a usable graphics processor */ gpu?: number }
export type Range = 'live' | 'hour' | 'day'

/** Fraction used, 0–1, consistent with df's calculation */
export const usage = (v: Volume) => (v.used + v.free ? v.used / (v.used + v.free) : 0)
