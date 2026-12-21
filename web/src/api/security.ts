import { attempt, request } from '../lib/http'
import { createStore } from '../lib/store'
import { t } from '../lib/i18n'

export type Check = { id: string; level: 'ok' | 'warn' | 'bad'; title: string; text?: string; fix?: string; go?: string }
export type Ban = { ip: string; why: string; at: number; until: number }
export type Alert = {
  id: string
  kind: 'file' | 'account' | 'port' | 'proc' | 'login'
  key: string
  level: 'info' | 'warn' | 'bad'
  title: string
  /** Which account or file it is about */ subject?: string
  text: string
  at: number
  /** Whether the file was added, changed or deleted */ how?: 'new' | 'changed' | 'gone'
  port?: number
  /** Reported as not done by the user; time when it was handled */ done?: number
}
export type Infected = { id: string; path: string; sig: string; at: number; held: string; restored?: boolean }
export type Virus = {
  on: boolean
  /** Scan only these locations; empty means all */
  paths: string[] | null
  every: 'week' | 'day' | 'manual'
  updated: number
  version: string
  last?: { start: number; end: number; files: number; found: number; error?: string; stopped?: boolean }
  found: Infected[]
  phase: string
  files: number
  next?: number
}
export type Incident = {
  id: string
  at: number
  found: number
  ip: string
  user: string
  share: string
  why: string
  count: number
  banned: boolean
  snapped: number
  restored?: string
  done: boolean
}
export type Security = {
  ransom: boolean
  guard: boolean
  bans: Ban[]
  incidents: Incident[]
  check: { at: number; score: number; items: Check[] } | null
  watching: boolean
  problem?: string
  open: number[]
  /** of open, the ports the router also passes UDP to */
  udp: number[]
  /** of open, the ports the router passes only UDP to */
  noTcp: number[]
  /** HTTPS port of the admin page, reachable from the internet unless adminOn is off */
  admin: number
  /** The admin page is reachable from the internet */
  adminOn: boolean
  monitor: boolean
  alerts: Alert[]
  virus: Virus
  /** Blocked ports */ shut: number[]
}

const PATH = '/api/v1/security'
export const security = createStore<Security | null>(null)
export const loadSecurity = () => request<Security>(PATH).then(security.set, () => {})

const send = async (path: string, method: string, done: string, body?: unknown) => {
  const r = await attempt(request<Security>(`${PATH}${path}`, method, body), done)
  if (r) security.set(r)
  return !!r
}

export const setRansom = (on: boolean) => send('/ransom', 'PUT', on ? t`Ransomware protection turned on` : t`Ransomware protection turned off`, { on })
export const runCheck = () => send('/check', 'POST', '')
export const fixCheck = (id: string) => send(`/fix/${id}`, 'POST', t`Resolved`)
export const unban = (ip: string) => send(`/bans/${encodeURIComponent(ip)}`, 'DELETE', t`Unblocked ${ip}`)
export const restoreIncident = (id: string) => send(`/incidents/${id}/restore`, 'POST', t`Restoring files`, {})
export const setOutside = (ports: number[], admin?: boolean, udp: number[] = [], noTcp: number[] = []) => send('/outside', 'PUT', t`Saved`, { ports, admin, udp, noTcp })

/** Choices offered directly when adding a port reachable from the internet: admin page, sharing services, websites, containers */
export type PortChoice = { port: number; name: string; group: string; admin?: boolean; tcp: boolean; udp: boolean }
export const portChoices = () => request<PortChoice[]>(`${PATH}/ports`).catch(() => [] as PortChoice[])
export const setMonitor = (on: boolean) => send('/monitor', 'PUT', on ? t`Intrusion detection turned on` : t`Intrusion detection turned off`, { on })
export const acceptAlert = (id: string) => send(`/alerts/${id}/accept`, 'POST', '', {})
/** Not done by the user: stop the damage first, can be undone */
export const refuseAlert = (id: string) => send(`/alerts/${id}/refuse`, 'POST', t`Resolved`, {})
export const undoAlert = (id: string) => send(`/alerts/${id}/undo`, 'POST', t`Undone`, {})
export const endAlert = (id: string) => send(`/alerts/${id}/end`, 'POST', t`Program ended`, {})
/** Where the key file was changed, empty if it can't be determined */
export const alertDiff = (id: string) =>
  request<{ text: string }>(`${PATH}/alerts/${id}/diff`).then(
    (x) => x.text,
    () => '',
  )
export const unshut = (port: number) => send(`/ports/${port}`, 'DELETE', t`Unblocked port ${port}`)
export const setVirus = (on: boolean, every: Virus['every']) => send('/virus', 'PUT', '', { on, every })
export const setScanPaths = (paths: string[]) => send('/virus/paths', 'PUT', t`Scan locations saved`, { paths })
export const scanVirus = () => send('/virus/scan', 'POST', '', {})
export const stopVirus = () => send('/virus/stop', 'POST', '', {})
export const releaseFile = (id: string) => send(`/virus/${id}`, 'POST', t`Moved back`, {})
export const dismissIncident = (id: string) => send(`/incidents/${id}/dismiss`, 'POST', '', {})
