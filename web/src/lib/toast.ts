import { createStore, uid } from './store'

export type ToastTone = 'ok' | 'info' | 'warn' | 'bad'
type Toast = {
  id: string
  tone: ToastTone
  title: string
  desc?: string
  /** 0–100; when set, shows a progress bar and doesn't auto-dismiss. Below 0: only the spinner, for work with no known progress */
  progress?: number
  action?: { label: string; onClick: () => void }
  duration: number
  leaving?: boolean
}

export const toasts = createStore<Toast[]>([])

const timers = new Map<string, ReturnType<typeof setTimeout>>()
/** when each toast is due to close, so a pause can carry on with the time left */
const due = new Map<string, number>()
/** toasts under the mouse: they wait until it leaves */
const held = new Set<string>()
/** errors stay at least this long, to leave time to read them */
const ERROR_MS = 10_000

function schedule(id: string, ms: number) {
  clearTimeout(timers.get(id))
  timers.delete(id)
  due.delete(id)
  if (ms <= 0) return
  due.set(id, Date.now() + ms)
  if (!held.has(id))
    timers.set(
      id,
      setTimeout(() => dismiss(id), ms),
    )
}

/** The mouse is on the toast: stop the clock */
function hold(id: string) {
  held.add(id)
  clearTimeout(timers.get(id))
  timers.delete(id)
}

/** The mouse left: go on with the time that was left, at least 2 seconds */
function resume(id: string) {
  held.delete(id)
  const at = due.get(id)
  if (at != null) schedule(id, Math.max(2000, at - Date.now()))
}

function dismiss(id: string) {
  clearTimeout(timers.get(id))
  timers.delete(id)
  due.delete(id)
  held.delete(id)
  toasts.set((ts) => ts.map((t) => (t.id === id ? { ...t, leaving: true } : t)))
  setTimeout(() => toasts.set((ts) => ts.filter((t) => t.id !== id)), 180)
}

type Opts = Partial<Omit<Toast, 'id' | 'title' | 'leaving'>>

function show(title: string, opts: Opts = {}) {
  const id = uid('toast')
  const t: Toast = { id, tone: 'info', duration: opts.progress != null ? 0 : 3600, ...opts, title }
  toasts.set((ts) => [...ts.slice(-3), t])
  schedule(id, t.duration)
  return id
}

function update(id: string, patch: Opts & { title?: string }) {
  toasts.set((ts) => ts.map((t) => (t.id === id ? { ...t, ...patch } : t)))
  if (patch.duration != null) schedule(id, patch.duration)
}

/** Global toast: call from anywhere, no hook needed */
export const toast = Object.assign(show, {
  ok: (title: string, opts?: Opts) => show(title, { ...opts, tone: 'ok' }),
  info: (title: string, opts?: Opts) => show(title, { ...opts, tone: 'info' }),
  warn: (title: string, opts?: Opts) => show(title, { ...opts, tone: 'warn' }),
  error: (title: string, opts?: Opts) => show(title, { ...opts, duration: Math.max(ERROR_MS, opts?.duration ?? 0), tone: 'bad' }),
  update,
  dismiss,
  hold,
  resume,
  /** Toast for a task with progress: returns an advance function, automatically becomes a success toast when done */
  progress(title: string, desc?: string) {
    const id = show(title, { desc, progress: 0 })
    return {
      set: (pct: number) => update(id, { progress: Math.min(100, pct) }),
      done: (doneTitle: string, doneDesc?: string) => update(id, { title: doneTitle, desc: doneDesc, progress: undefined, tone: 'ok', duration: 3200 }),
      fail: (failTitle: string, failDesc?: string) => update(id, { title: failTitle, desc: failDesc, progress: undefined, tone: 'bad', duration: ERROR_MS }),
    }
  },
})
