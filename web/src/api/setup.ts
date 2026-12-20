import { request } from '../lib/http'
import { createStore } from '../lib/store'
import { account } from './auth'
import type { Disk, Pool } from './types'

/** Setup wizard of the USB stick system */
export type Mode = 'disk' | 'memory' | 'usb'
/** install means the system can be installed on this drive, used means it has content and must be erased before use; spare is unused space on the boot USB stick */
export type SetupInfo = {
  disks: (Disk & { install: boolean; used: boolean; yesnas: boolean; room: boolean; why?: string })[]
  pools: Pool[]
  parts: Disk[]
  usb: boolean
  spare: number
  mem: number
  found: Saved[]
  /** The system was saved on a pool but didn't start from it */
  lost?: Lost
  version: string
}
/** Why the saved system didn't start: its pool isn't connected (here false), or the pool is connected but the system in it is gone; others counts other drives with YesNAS installed */
export type Lost = { pool: string; name?: string; here: boolean; others: number }
/** Restart after checking the drives, before any account exists */
export const restartWizard = () => request('/api/v1/auth/wizard/restart', 'POST', {})
/** A system saved earlier on a pool, found by a new USB stick at boot; used is in Unix seconds */
export type Saved = { pool: string; name: string; used: number }
/** fresh: erase the systems saved earlier first */
export type Choice = { mode: Mode; disk?: string; where?: 'stick' | 'pool' | 'new'; pool?: string; name?: string; level?: string; disks?: string[]; fresh?: boolean }
export type SetupJob = { mode: Mode; steps: string[]; step: number; pct: number; done: boolean; error?: string }

/** The wizard is open: after creating the admin the user is already signed in but should stay in the wizard; closed means chose to try it first */
export const wizard = createStore<'' | 'open' | 'closed'>('')

/** Once accounts exist, only an admin can view */
export const setupInfo = () => request<SetupInfo>(account.get()?.name ? '/api/v1/setup/info' : '/api/v1/auth/wizard')
export const startSetup = (c: Choice) => request('/api/v1/setup', 'POST', c)
/** An app offered on first run, as the release center lists it; name and desc are by language, art is SVG paths on a 48×48 grid */
export type FirstApp = { id: string; name: Record<string, string>; desc: Record<string, string>; size: string; art: string[] }
export const firstApps = () => request<FirstApp[]>('/api/v1/setup/apps')
/** Installed in the background once the system runs from where it is set up to */
export const pickApps = (apps: string[], lang: string) => request('/api/v1/setup/apps', 'POST', { apps, lang })
export const setupJob = () => request<SetupJob>('/api/v1/setup')
/** Start from a saved system that was found; the server restarts right away */
export const adoptSaved = (pool: string) => request('/api/v1/auth/wizard/use', 'POST', { pool })
/** Put this USB stick's system on a drive that already has YesNAS installed, keeping its files and settings, then restart */
export const updateDrive = (disk: string) => request(account.get()?.name ? '/api/v1/setup/update' : '/api/v1/auth/wizard/update', 'POST', { disk })
/** How the USB system runs now and from the next restart; empty when it isn't the USB system */
export type RunMode = { now: '' | Mode; next: '' | Mode; kept: boolean }
export const runMode = () => request<RunMode>('/api/v1/setup/runmode')
/** Install the running USB system on an internal drive so it starts without the stick; rest makes a storage pool in the space left */
export const toDrive = (disk: string, name: string, rest: boolean) => request('/api/v1/setup/drive', 'POST', { disk, name, rest })
export const driveJob = () => request<SetupJob>('/api/v1/setup/drive')
export const rebootNow = () => request('/api/v1/system/reboot', 'POST', {})

/** Set the time zone to match the computer in use, before the system saves it; if it fails, ignore it, it can be changed later in settings */
export const sameZone = () => request('/api/v1/system/timezone', 'POST', { value: Intl.DateTimeFormat().resolvedOptions().timeZone }).catch(() => {})
