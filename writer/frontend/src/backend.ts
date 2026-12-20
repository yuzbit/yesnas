// The Go side, as bound by Wails. When the page runs in a plain browser during development (npm run dev),
// a simulated backend stands in so the screens can be tried without the app.
import * as Go from '../wailsjs/go/main/App'
import { EventsOn } from '../wailsjs/runtime/runtime'

export interface Latest { version: string; build: number; name: string; size: number }
export interface Source { name: string; size: number; official: boolean; version: string; download: boolean }
export interface Drive { id: string; name: string; size: number; bus: string; tooSmall: boolean }
export interface Update { version: string; url: string }
/** What is known about the newest image: the one known so far, whether it is being fetched, why the last fetch failed. */
export interface LatestState { latest: Latest | null; loading: boolean; error: string }
export interface Written { seconds: number; ejected: boolean }
export interface Progress { phase: 'check' | 'download' | 'hash' | 'write' | 'verify' | 'eject'; done: number; total: number; rate: number }

export interface Backend {
  latest(): Promise<LatestState>
  refreshLatest(): Promise<void>
  download(): Promise<Source>
  chooseFile(title: string): Promise<Source | null>
  clearSource(): Promise<void>
  drives(): Promise<Drive[]>
  write(id: string): Promise<Written>
  cancel(): Promise<void>
  checkUpdate(version: string, lang: string): Promise<Update | null>
  onLatest(f: (s: LatestState) => void): () => void
  onProgress(f: (p: Progress) => void): () => void
}

const real: Backend = {
  latest: () => Go.Latest() as Promise<LatestState>,
  refreshLatest: () => Go.RefreshLatest(),
  download: () => Go.Download() as Promise<Source>,
  chooseFile: (title) => Go.ChooseFile(title) as Promise<Source | null>,
  clearSource: () => Go.ClearSource(),
  drives: () => Go.Drives().then((d) => (d ?? []) as Drive[]),
  write: (id) => Go.Write(id) as Promise<Written>,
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
  const answer = () => onLatest?.(location.search.includes('offline') && tries++ < 1
    ? { latest: null, loading: false, error: 'offline' }
    : { latest: { version: '0.7.1', build: 7001, name: 'yesnas-ubuntu-amd64-usb.img', size }, loading: false, error: '' })
  return {
    // ?slow shows the loading state for 3 s, ?offline the failure
    latest: async () => ({ latest: null, loading: true, error: '' }),
    refreshLatest: async () => { setTimeout(answer, 1500) },
    download: async () => {
      await run('download', size, 120e6)
      return { name: 'yesnas-ubuntu-amd64-usb.img', size, official: true, version: '0.7.1', download: true }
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
    ],
    write: async () => {
      await new Promise((r) => setTimeout(r, 800))
      await run('write', size, 90e6)
      await run('verify', size, 200e6)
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
