import { useCallback, useEffect, useRef, useState } from 'react'
import { ICON } from '../components/icons'
import { appById, type AppId } from '../lib/apps'
import { dur } from '../lib/format'
import { useSelect, useStore } from '../lib/store'
import { request } from '../lib/http'
import { toast } from '../lib/toast'
import { appTasks, orderUpload } from './appUploads'
import { tasks } from './live'
import type { Task } from './types'
import { appHref, webApps } from './webapps'
import { t } from '../lib/i18n'

const APP: Record<string, AppId> = { Storage: 'nas', Containers: 'docker', Backup: 'backup', Upload: 'files', Files: 'files', 'Virtual machines': 'vm' }
/** Tasks of the system itself belong to a group in Settings */
const GROUP: Record<string, { name: string; icon: string; go: string }> = {
  'Smart recognition': { name: t`Smart recognition`, icon: ICON.wand, go: 'ai' },
  Security: { name: t`Protection`, icon: ICON.shield, go: 'protect' },
  System: { name: t`System update`, icon: ICON.refresh, go: 'update' },
}
/** Where a task comes from, and the page to manage it on; no address when that app isn't there */
export function appOf(task: Task): { name: string; icon: string; href?: string } {
  // Looking for faces is done by the Photos app, and an upload may run inside an embedded app
  const id = task.app ?? (task.ref === 'faces' ? 'photos' : task.source === 'Downloads' ? 'downloads' : '')
  const own = webApps.get().find((a) => a.id === id)
  if (id === 'downloads') return { name: own?.name ?? t`Downloads`, icon: ICON.download, href: own && appHref(id) }
  if (own) return { name: own.name, icon: task.app ? ICON.upload : ICON.image, href: appHref(id) }
  const group = GROUP[task.source]
  if (group) return { name: group.name, icon: group.icon, href: `#/nas?tab=system&go=${group.go}` }
  return appById(APP[task.source] ?? 'settings')
}

export const isRunning = (t: Task) => t.state === 'run'

/** When the page that starts an action shows its progress itself (a spinner on the button, a busy row), the task it
 * starts doesn't also fly into Background tasks; call this right before sending the request */
let inPageAt = 0
export const shownInPage = () => void (inPageAt = Date.now())
/** A task that starts within this long of shownInPage belongs to that action */
export const fliesIn = () => Date.now() - inPageAt > 15_000

const going = (l: Task[] | null) => l?.filter((t) => isRunning(t) && !t.paused).length ?? 0
/** Number in progress, paused ones excluded; re-render only when the count changes */
export function useRunning() {
  const here = useSelect(appTasks, going)
  return useSelect(tasks, going) + here
}

/** All tasks: the server's, and uploads running in embedded apps in this page. null until the server's have arrived */
export function useTasks() {
  const here = useStore(appTasks)
  const list = useStore(tasks)
  return here.length ? [...here, ...(list ?? [])] : list
}

type Ended = 'done' | 'fail'
type Page = { list: Task[]; done: number; fail: number }
const PAGE = 60

/** Finished or failed tasks, the last ended first, a page at a time: the live list only has the most recent ones */
export function useEnded(state: Ended, live: Task[]) {
  const [page, setPage] = useState<Page & { state: Ended }>()
  const [size, setSize] = useState({ state, n: PAGE })
  const [busy, setBusy] = useState(false)
  const n = size.state === state ? size.n : PAGE
  // changes when a task ends or a record is deleted
  const ended = live.filter((x) => x.state !== 'run' && x.id > 0)
  const mark = `${ended.length} ${Math.max(0, ...ended.map((x) => x.end))}`

  const now = useRef('')
  now.current = `${state} ${n}`
  const load = useCallback(async () => {
    const asked = `${state} ${n}`
    try {
      const next = await request<Page>(`/api/v1/tasks?state=${state}&limit=${n}`)
      if (asked === now.current) setPage({ ...next, state })
    } catch (e) {
      // the live ones stay on screen
      if (n > PAGE) toast.error(t`Couldn't load tasks`, { desc: (e as Error).message })
    }
    if (asked === now.current) setBusy(false)
  }, [state, n])
  useEffect(() => void load(), [load])
  // Many ending in a short time are read once
  const seen = useRef(mark)
  useEffect(() => {
    if (mark === seen.current) return
    const wait = setTimeout(() => {
      seen.current = mark
      void load()
    }, 400)
    return () => clearTimeout(wait)
  }, [mark, load])

  const count = (s: Ended) => page?.[s] ?? ended.filter((x) => x.state === s).length
  // until the page arrives, the live ones of this kind
  const rows = page?.state === state ? page.list : ended.filter((x) => x.state === state).sort((a, b) => b.end - a.end).slice(0, PAGE)
  return {
    rows,
    done: count('done'),
    fail: count('fail'),
    left: Math.max(0, count(state) - rows.length),
    busy,
    more: () => {
      setBusy(true)
      setSize({ state, n: n + PAGE })
    },
    reload: load,
  }
}

type Left = Pick<Task, 'left'>

/** Time remaining, e.g. 7h 28m left; empty when it can't be computed */
export const leftText = ({ left }: Left) => (left < 0 ? '' : t`${dur(left * 1000)} left`)

/** The same next to a number of items left, e.g. about 7h 28m */
export const aboutText = ({ left }: Left) => (left < 0 ? '' : t`About ${dur(left * 1000)}`)

/** The file an upload is sending now, e.g. 18/22 · IMG_2031.mov; empty for other tasks */
export const fileText = (task: Task) => (isRunning(task) && task.file ? `${task.nth}/${task.of} · ${task.file.split('/').pop()}` : '')

export const took = (task: Task) => dur(task.end - task.start)

/** Delete one record, or clear all completed and failed ones */
export async function removeTask(id: number | 'done' | 'fail') {
  const here = appTasks.get().filter((t) => t.state === 'fail' && (id === 'fail' || id === t.id))
  here.forEach((t) => orderUpload(t.app!, 'dismiss'))
  if (typeof id === 'number' && id < 0) return
  const res = await fetch(`/api/v1/tasks${typeof id === 'number' ? `/${id}` : `?state=${id}`}`, { method: 'DELETE' }).catch(() => null)
  if (!res?.ok) toast.error(t`Couldn't delete. Can't connect to the server`)
}
