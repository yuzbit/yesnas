import { useEffect, useState } from 'react'
import { confirm } from '../lib/confirm'
import { attempt, failed, request } from '../lib/http'
import { createStore, sleep } from '../lib/store'
import { toast } from '../lib/toast'
import { host, tasks } from './live'
import { t } from '../lib/i18n'

export type Iface = { id: string; speed: number; link: boolean; dhcp: boolean; ip: string; prefix: number; gateway: string; ipv6: boolean; addr6: string; wifi: boolean; ssid: string; saved: boolean }
/** When lock is other it is an unsupported encryption type; signal is in dBm */
export type Wifi = { ssid: string; signal: number; lock: 'open' | 'psk' | 'other' }
export type Package = { name: string; from: string; to: string; security: boolean }
export type System = {
  model: string
  serial: string
  /** The .local name actually used on the LAN, empty if unknown */
  mdns: string
  timezone: string
  ntp: boolean
  ntpServer: string
  ntpAt: number
  ifaces: Iface[]
  dns: string[]
  dnsAuto: boolean
  ssh: boolean
  sshPort: number
  /** SSH allows only key sign-in */
  sshKeys: boolean
  ftp: { installed: boolean; on: boolean; port: number; from: number; to: number; managed: boolean }
  updates: { packages: Package[]; checkedAt: number; auto: boolean; security: boolean; all: boolean; running: boolean; reboot: boolean }
  /** YesNAS's own version and online upgrade */
  release: Release
  web: { http: number; https: number; force: boolean; certEnds: number }
  loginGuard: boolean
  /** Command to install or update the root component, empty if fine */
  setup: string
}

const PATH = '/api/v1/system'

export const system = createStore<System | null>(null)

export const loadSystem = () => request<System>(PATH).then(system.set, () => {})

/** Change one setting; patch updates the UI first, and on failure it is reverted to the server's actual state */
export async function saveSystem(action: string, body: unknown, what: string, patch: Partial<System> = {}, desc?: string) {
  system.set((s) => s && { ...s, ...patch })
  const now = await attempt(request<System>(`${PATH}/${action}`, 'POST', body), what, desc)
  if (now) system.set(now)
  else void loadSystem()
  return !!now
}

export const probeIp = (ip: string) => request<{ mac: string }>(`${PATH}/probe?ip=${encodeURIComponent(ip)}`).then((r) => r.mac)

/* —— Network: kept only if the connection can be re-established after the change, otherwise the server reverts after 3 minutes —— */

const TRY = 180_000

/** Tell the server "I'm connected" until it confirms; keep trying until timeout if unreachable */
async function keep(ms: number) {
  const start = Date.now()
  while (Date.now() - start < ms) {
    const res = await fetch(`${PATH}/keep`, { method: 'POST', body: '{}', signal: AbortSignal.timeout(4000) }).catch(() => null)
    const out = res?.ok ? await res.json().catch(() => null) : null
    if (out && !out.pending) return true
    await sleep(3000)
  }
  return false
}

/** Called when the page opens: signing in from the new address counts as confirmation */
export const keepNetwork = () => void keep(20_000)

/** moved: the current page's address becomes this */
export async function saveNetwork(action: 'iface' | 'dns' | 'ipv6', body: unknown, moved = '') {
  try {
    await request(`${PATH}/${action}`, 'POST', body)
  } catch (e) {
    failed(e)
    void loadSystem()
    return
  }
  if (moved) {
    const url = `${location.protocol}//${moved}${location.port && `:${location.port}`}/${location.hash}`
    toast.warn(t`Open the new address and sign in`, {
      desc: t`${url.split('/#')[0]}. Reverts if you don't sign in within 3 minutes`,
      duration: TRY,
      action: { label: t`Open`, onClick: () => void location.assign(url) },
    })
    return
  }
  const p = toast.progress(t`Applying network settings…`, t`Reverts after 3 minutes if it can't connect`)
  const start = Date.now()
  const ok = await keep(TRY + 20_000)
  await loadSystem()
  if (ok && Date.now() - start < TRY - 5000) p.done(t`Network settings applied`)
  else p.fail(ok ? t`Couldn't connect with the new settings, so they were reverted` : t`Can't connect to the server`, ok ? undefined : t`The address may have changed. Check your router`)
}

export const scanWifi = (iface: string) => request<{ wifi: Wifi[] }>(`${PATH}/wifi-scan`, 'POST', { iface }).then((r) => r.wifi)

/** Connect to a wireless network; with empty ssid, disconnect and forget */
export async function joinWifi(iface: string, ssid: string, pass = '') {
  try {
    await request(`${PATH}/${ssid ? 'wifi' : 'wifi-off'}`, 'POST', { iface, ssid, pass })
  } catch (e) {
    failed(e)
    return
  }
  const p = toast.progress(ssid ? t`Connecting to ${ssid}…` : t`Disconnecting Wi-Fi…`, t`This takes about 30 seconds`)
  const start = Date.now()
  const ok = await keep(TRY + 20_000)
  if (!ok || Date.now() - start > TRY - 5000) {
    await loadSystem()
    return p.fail(ok ? t`Couldn't connect with the new settings, so they were reverted` : t`Can't connect to the server`)
  }
  const now = () => system.get()?.ifaces.find((f) => f.id === iface)
  for (let i = 0; i < 10; i++) {
    await loadSystem()
    if (!ssid || (now()?.ssid === ssid && now()?.ip)) return p.done(ssid ? t`Connected to ${ssid}` : t`Wi-Fi disconnected`)
    await sleep(3000)
  }
  p.fail(t`Couldn't connect to ${ssid}`, now()?.ssid === ssid ? t`The router didn't assign an address` : t`Check the password and signal, then try again`)
}

/* —— Power —— */

/** Full-page wait on restart or shutdown: up is still shutting down services, down has stopped and is starting, failed took too long to come back; off is shutting down, halted is powered off */
export const restarting = createStore<{ since: number; state: 'up' | 'down' | 'failed' | 'off' | 'halted' } | null>(null)

/** A USB drive the NAS can start from once, at the next restart */
export type Stick = { disk: string; name: string; size: number }

/** USB drives to restart from, read again every few seconds so a drive shows up soon after it's plugged in */
export function useSticks() {
  const [list, setList] = useState<Stick[]>([])
  useEffect(() => {
    let on = true
    const read = () => void request<Stick[] | null>(`${PATH}/sticks`).then((l) => on && setList(l ?? []), () => {})
    read()
    const id = setInterval(read, 5000)
    return () => {
      on = false
      clearInterval(id)
    }
  }, [])
  return list
}

/** With a stick, restarts from that USB drive once; the start after that is from the NAS's own drive again */
export async function power(kind: 'reboot' | 'shutdown', stick?: Stick) {
  const restart = kind === 'reboot'
  const running = tasks
    .get()
    ?.filter((t) => t.state === 'run')
    .map((t) => t.name)
  const ok = await confirm({
    title: stick ? t`Restart from the USB drive?` : restart ? t`Restart the NAS?` : t`Shut down the NAS?`,
    desc:
      (stick
        ? t`The NAS will start from ${stick.name || stick.disk} this one time. All services will be down. To start from the NAS's own drive again, remove the USB drive and restart.`
        : restart
          ? t`All services will be down for a few minutes.` : t`After it shuts down, you'll need to press its power button to turn it back on.`) +
      (running?.length ? t` In progress: ${running.join(t`, `)}.` : ''),
    confirmText: restart ? t`Restart` : t`Shut down`,
    danger: true,
    requireText: restart ? undefined : host.get()?.name,
  })
  if (!ok) return
  try {
    await request(`${PATH}/${stick ? 'usb-boot' : kind}`, 'POST', stick ? { value: stick.disk } : {})
  } catch (e) {
    return failed(e)
  }
  const since = Date.now()
  if (!restart) {
    restarting.set({ since, state: 'off' })
    for (let i = 0; i < 100; i++) {
      await sleep(3000)
      if (!(await request('/api/v1/host').catch(() => null))) return restarting.set({ since, state: 'halted' })
    }
    return
  }
  restarting.set({ since, state: 'up' })
  const before = host.get()?.bootAt ?? 0
  for (let i = 0; i < 200; i++) {
    await sleep(3000)
    const now = await request<{ bootAt: number }>('/api/v1/host').catch(() => null)
    if (!now) restarting.set({ since, state: 'down' })
    else if (Math.abs(now.bootAt - before) > 10_000) return location.reload()
  }
  restarting.set({ since, state: 'failed' })
}

/* —— YesNAS online upgrade —— */

export type Release = {
  version: string
  build: number
  beta: boolean
  /** Installs new versions by itself */
  auto: boolean
  /** This device can upgrade online; when it can't, why gives the reason (dev build, not run from the system directory) */
  can: boolean
  why: string
  latest: { version: string; build: number; notes: string; publishedAt: string; size: number; required: boolean } | null
  checkedAt: number
  error: string
  installing: boolean
  /** Whether it is still the new version after update and reboot; false when running from memory with no boot drive to save to */
  keeps: boolean
}

const setRelease = (release: Release) => system.set((s) => s && { ...s, release })

export const checkRelease = () => request<Release>(`${PATH}/release/check`, 'POST', {}).then(setRelease, () => void loadSystem())

export async function setBeta(on: boolean) {
  system.set((s) => s && { ...s, release: { ...s.release, beta: on } })
  const r = await attempt(request<Release>(`${PATH}/release/beta`, 'POST', { on }), on ? t`Beta versions turned on` : t`Beta versions turned off`)
  if (r) setRelease(r)
  else void loadSystem()
}

export async function setAutoUpdate(on: boolean) {
  const r = await attempt(request<Release>(`${PATH}/release/auto`, 'POST', { on }))
  if (r) setRelease(r)
  return !!r
}

/** Download and install the new version; on success the service restarts, and the whole page refreshes once the new version responds. Returns false on failure */
export async function installRelease(build: number) {
  const out = await attempt(request<{ version: string; lasting: boolean }>(`${PATH}/release/install`, 'POST', {}))
  if (!out) return false
  if (out.lasting) toast.ok(t`YesNAS ${out.version} installed`, { desc: t`Restarting; this page refreshes shortly` })
  else toast.warn(t`YesNAS ${out.version} installed`, { desc: t`Running from memory; restarting goes back to the version on the USB drive` })
  const start = Date.now()
  await sleep(3000)
  while (Date.now() - start < 180_000) {
    const res = await fetch('/healthz', { signal: AbortSignal.timeout(3000) }).catch(() => null)
    const now = res?.ok ? await res.json().catch(() => null) : null
    if (now && String(now.build) !== String(build)) break
    await sleep(2000)
  }
  location.reload()
  return true
}
