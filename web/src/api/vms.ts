import { createStore } from '../lib/store'
import { attempt, request } from '../lib/http'
import { t } from '../lib/i18n'

export type VmState = 'preparing' | 'failed' | 'stopped' | 'starting' | 'running' | 'paused' | 'stopping'
/** live: taken while powered on, including memory */
export type VmSnap = { id: string; name: string; t: number; live: boolean }
/** Passed-through hardware; ids starting with pci: need shutdown to add or remove */
export type VmDevice = { id: string; kind: 'disk' | 'net' | 'gpu' | 'audio' | 'usb' | 'other'; name: string }
/** When busy is non-empty it can't be selected, and it is the reason */
export type HostDevice = VmDevice & { busy: string }
/** Virtual drives other than the system drive, size in bytes; for own, removing deletes the file too */
export type VmDisk = { id: string; name: string; size: number; own: boolean }
/** NICs beyond the first; fixed is a manually set IP */
export type VmNic = { id: string; net: 'nat' | 'lan'; mac: string; fixed: string }
export type VmFolder = { id: string; path: string; tag: string; readonly: boolean }
/** ram is in MB, disk in GB, used is the bytes actually used on disk; pct is download or import progress */
export type Vm = {
  id: string
  name: string
  os: string
  kind: 'windows' | 'linux'
  state: VmState
  vcpu: number
  ram: number
  disk: number
  net: 'nat' | 'lan'
  /** MAC address of the first NIC */
  mac: string
  dir: string
  cpu: number
  ip: string
  /** IPs of the other NICs, by NIC id */
  ips: Record<string, string> | null
  startedAt: number
  used: number
  /** Memory actually used on the NAS, bytes */
  mem: number
  /** Memory the system inside says it uses, bytes; 0 when it doesn't say (no balloon driver) */
  guest: number
  /** Windows has reached its desktop since it started */
  desk: boolean
  pct: number
  error: string
  autostart: boolean
  snapshots: VmSnap[]
  devices: VmDevice[]
  /** Inserted disc */
  iso: string
  /** Manually set IP of the first NIC */
  fixed: string
  disks: VmDisk[]
  nics: VmNic[]
  folders: VmFolder[]
  /** The shared folder tools are already installed in Windows */
  tools: boolean
  toolsV: number
  inbox: boolean
  /** The file being imported; when empty the system is being downloaded */
  import: string
  cdFirst: boolean
  /** The text console is available */
  tty: boolean
  /** Has a sound card; older VMs get one the next time they start */
  sound: boolean
  /** Hardware changes need a restart to take effect */
  pending: boolean
}
/** A non-empty setup means not installed yet, and is the install command; memory is in MB; places are the default folders for storing VMs */
export type VmInfo = {
  vms: Vm[]
  setup: string
  cores: number
  memory: number
  /** Memory the NAS has available now, MB */
  free: number
  images: { id: string; name: string }[]
  places: string[]
  /** The places on a pool with a hard drive */
  slow: string[]
  /** Where a new VM goes */
  place: string
  defaults: VmDefaults
}
/** Set under Settings → Virtual machines; an empty place is picked automatically */
export type VmDefaults = { place: string; net: 'nat' | 'lan'; virtio: boolean }
export type Iso = { path: string; name: string; size: number }

/** Updated by the event stream */
export const vms = createStore<Vm[] | null>(null)
export const vmInfo = createStore<VmInfo | null>(null)

const took = (i: VmInfo) => {
  vmInfo.set(i)
  vms.set(i.vms)
}
export const loadVms = () => request<VmInfo>('/api/v1/vms').then(took, () => {})
export const saveVmDefaults = (d: VmDefaults) => attempt(request<VmInfo>('/api/v1/vms/defaults', 'PUT', d), t`Saved`).then((i) => i && took(i))
/** Last 3 minutes, one point per 3 seconds; speed is bytes per second. When net is false there is no network traffic */
export type VmPoint = { t: number; cpu: number; mem: number; read: number; write: number; down: number; up: number }
export type VmUsage = { net: boolean; points: VmPoint[] }
export const loadUsage = (id: string) => request<VmUsage>(`/api/v1/vms/${id}/usage`)
export const loadIsos = () => request<Iso[]>('/api/v1/vms/isos').catch(() => [] as Iso[])

/** VM files that can be imported */
export const loadImports = () => request<Iso[]>('/api/v1/vms/imports').catch(() => [] as Iso[])

export const loadDisks = () => request<Iso[]>('/api/v1/vms/disks').catch(() => [] as Iso[])

export const loadDevices = () => request<HostDevice[]>('/api/v1/vms/devices')

/** An empty path means create new, otherwise id/action */
/** done is the message after success, or what to do */
export async function vmCall(path: string, body: object = {}, done: string | (() => void) = '') {
  const now = await attempt(request<VmInfo>(`/api/v1/vms${path && `/${path}`}`, 'POST', body), typeof done === 'string' ? done : '')
  if (now && typeof done !== 'string') done()
  if (now) took(now)
  else void loadVms()
  return !!now
}
