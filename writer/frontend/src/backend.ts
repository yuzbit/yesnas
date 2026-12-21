import type { Preset } from './settings'
// The Go side, as bound by Wails. When the page runs in a plain browser during development (npm run dev),
// a simulated backend stands in so the screens can be tried without the app.
import * as Go from '../wailsjs/go/main/App'
import { BrowserOpenURL, EventsOn } from '../wailsjs/runtime/runtime'

export interface Latest { version: string; build: number; name: string; size: number; publishedAt?: string }
export interface Source { name: string; size: number; official: boolean; version: string; download: boolean }
export interface Drive { id: string; name: string; size: number; bus: string; tooSmall: boolean }
export interface Update { version: string; url: string }
/** What is known about the newest image: the one known so far, whether it is being fetched, why the last fetch failed. */
export interface LatestState { latest: Latest | null; loading: boolean; error: string }
export interface Written { seconds: number; ejected: boolean }
/** A Wi-Fi network the Mac can see, strongest first. */
/** What a look at the local network found for a fixed address; null when it couldn't be checked. */
export interface AddrCheck { onNetwork: boolean; mine: boolean; inUse: boolean; routerSilent: boolean }
export interface WifiNet { ssid: string; signal: number; secure: boolean; current: boolean }
export interface Progress { phase: 'check' | 'download' | 'hash' | 'write' | 'verify' | 'settings' | 'eject'; done: number; total: number; rate: number }

export interface Backend {
  latest(): Promise<LatestState>
  refreshLatest(): Promise<void>
  // version: one of olderReleases, or empty for the latest
  download(version: string): Promise<Source>
  chooseFile(title: string): Promise<Source | null>
  // quick: the networks the computer saw last, at once; otherwise a fresh scan, which takes a few seconds
  wifiNetworks(quick: boolean): Promise<WifiNet[]>
  checkAddress(address: string, router: string): Promise<AddrCheck | null>
  openLocationSettings(): void
  olderReleases(): Promise<Latest[]>
  clearSource(): Promise<void>
  drives(): Promise<Drive[]>
  // net goes into config.ini on the drive after verifying; null leaves it as released
  write(id: string, net: Preset | null): Promise<Written>
  cancel(): Promise<void>
  checkUpdate(version: string, lang: string): Promise<Update | null>
  onLatest(f: (s: LatestState) => void): () => void
  onProgress(f: (p: Progress) => void): () => void
}

const real: Backend = {
  latest: () => Go.Latest() as Promise<LatestState>,
  refreshLatest: () => Go.RefreshLatest(),
  download: (version) => Go.Download(version) as Promise<Source>,
  chooseFile: (title) => Go.ChooseFile(title) as Promise<Source | null>,
  // not listed by the Go side yet: the network name is typed in
  wifiNetworks: async (quick) => ((await Go.WifiNetworks(quick)) ?? []) as WifiNet[],
  checkAddress: async (a, r) => ((await Go.CheckAddress(a, r)) ?? null) as AddrCheck | null,
  openLocationSettings: () => Go.OpenLocationSettings(),
  olderReleases: async () => ((await Go.Releases()) ?? []) as Latest[],
  clearSource: () => Go.ClearSource(),
  drives: () => Go.Drives().then((d) => (d ?? []) as Drive[]),
  write: (id, net) => Go.Write(id, net as never) as Promise<Written>,
  cancel: () => Go.Cancel(),
  checkUpdate: (v, lang) => Go.CheckUpdate(v, lang).then((u) => (u ?? null) as Update | null),
  onLatest: (f) => EventsOn('latest', f),
  onProgress: (f) => EventsOn('progress', f),
}

function simulated(): Backend {
  const size = 1009778688
  let listeners: ((p: Progress) => void)[] = []
  let stop = false
  const emit = (p: Progress) => listeners.forEach((f) => f(p))
  const run = (phase: Progress['phase'], total: number, rate: number) =>
    new Promise<void>((ok, fail) => {
      let done = 0
      const id = setInterval(() => {
        if (stop) { clearInterval(id); stop = false; fail('cancelled'); return }
        done = Math.min(total, done + rate / 10)
        emit({ phase, done, total, rate })
        if (done >= total) { clearInterval(id); ok() }
      }, 100)
    })
  let onLatest: ((s: LatestState) => void) | null = null
  let tries = 0
  let dropped = 0
  const answer = () => onLatest?.(location.search.includes('offline') && tries++ < 1
    ? { latest: null, loading: false, error: 'offline' }
    : { latest: { version: '0.8.1', build: 8001, name: 'yesnas-ubuntu-amd64-usb.img', size, publishedAt: '2026-12-20T09:00:00Z' }, loading: false, error: '' })
  return {
    // ?slow shows the loading state for 3 s, ?offline the failure
    latest: async () => ({ latest: null, loading: true, error: '' }),
    refreshLatest: async () => { setTimeout(answer, 1500) },
    download: async (version) => {
      await run('download', size, 120e6)
      // ?dropped: the download fails the first time (after the app's own tries), as if the server can't be reached
      if (location.search.includes('dropped') && dropped++ < 1) throw new Error('offline')
      return { name: 'yesnas-ubuntu-amd64-usb.img', size, official: true, version: version || '0.8.1', download: true }
    },
    olderReleases: async () => [
      { version: '0.8.0', build: 8000, name: 'yesnas-ubuntu-amd64-usb.img', size: 1.0e9, publishedAt: '2026-12-16T09:00:00Z' },
      { version: '0.7.1', build: 7001, name: 'yesnas-ubuntu-amd64-usb.img', size: 0.98e9, publishedAt: '2026-12-11T09:00:00Z' },
      { version: '0.7.0', build: 7000, name: 'yesnas-ubuntu-amd64-usb.img', size: 0.97e9, publishedAt: '2026-12-08T09:00:00Z' },
      { version: '0.6.2', build: 6002, name: 'yesnas-ubuntu-amd64-usb.img', size: 0.95e9, publishedAt: '2026-12-03T09:00:00Z' },
      { version: '0.6.1', build: 6001, name: 'yesnas-ubuntu-amd64-usb.img', size: 0.95e9, publishedAt: '2026-11-28T09:00:00Z' },
    ],
    openLocationSettings: () => {},
    // pretend this Mac is 192.168.1.20 on 192.168.1.0/24, with the router at .1 and a printer at .30
    checkAddress: async (a, r) => {
      await new Promise((x) => setTimeout(x, 700))
      const ip = a.split('/')[0]
      const on = ip.startsWith('192.168.1.')
      return { onNetwork: on, mine: on && ip === '192.168.1.20', inUse: on && ['192.168.1.1', '192.168.1.30'].includes(ip), routerSilent: on && !!r && r !== '192.168.1.1' }
    },
    wifiNetworks: async (quick) => {
      if (location.search.includes('nolocation')) throw 'location'
      await new Promise((r) => setTimeout(r, quick ? 50 : 2500))
      return [
        { ssid: 'HomeNet', signal: 92, secure: true, current: true },
        { ssid: 'HomeNet-5G', signal: 80, secure: true, current: false },
        { ssid: 'ChinaNet-A3F2', signal: 54, secure: true, current: false },
        { ssid: 'Guest', signal: 41, secure: false, current: false },
        { ssid: 'TP-LINK_7C21', signal: 22, secure: true, current: false },
      ]
    },
    chooseFile: async () => {
      await run('hash', size, 600e6)
      return { name: 'yesnas-ubuntu-amd64-usb.img', size, official: true, version: '0.7.1', download: false }
    },
    clearSource: async () => {},
    drives: async () => [
      { id: 'disk7', name: 'SD Card', size: 512e6, bus: 'SD', tooSmall: true },
      { id: 'disk5', name: 'Kingston DataTraveler', size: 16e9, bus: 'USB', tooSmall: false },
      { id: 'disk4', name: 'SanDisk Ultra', size: 32e9, bus: 'USB', tooSmall: false },
      { id: 'disk6', name: 'CT2000X9PROSSD9', size: 2000e9, bus: 'USB', tooSmall: false },
    ],
    write: async () => {
      await new Promise((r) => setTimeout(r, 800))
      await run('write', size, 90e6)
      await run('verify', size, 200e6)
      emit({ phase: 'settings', done: 0, total: 1, rate: 0 })
      await new Promise((r) => setTimeout(r, 900))
      emit({ phase: 'eject', done: 0, total: 1, rate: 0 })
      await new Promise((r) => setTimeout(r, 500))
      return { seconds: 17, ejected: true }
    },
    cancel: async () => { stop = true },
    checkUpdate: async () => null,
    onLatest: (f) => { onLatest = f; setTimeout(answer, location.search.includes('slow') ? 3000 : 600); return () => { onLatest = null } },
    onProgress: (f) => {
      listeners.push(f)
      return () => { listeners = listeners.filter((x) => x !== f) }
    },
  }
}

const inApp = typeof window !== 'undefined' && 'go' in window
export const backend: Backend = inApp || !import.meta.env.DEV ? real : simulated()
