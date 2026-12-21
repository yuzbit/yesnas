import { useCan } from '../api/access'
import { orderUpload } from '../api/appUploads'
import { saveAi } from '../api/search'
import type { Task, When } from '../api/types'
import { cancelUpload, setUpload, uploading, type Uploading } from '../api/upload'
import { removeTask } from '../api/tasks'
import { confirm } from '../lib/confirm'
import { cn } from '../lib/cn'
import { attempt, request } from '../lib/http'
import { clock, dayOf, real } from '../lib/clock'
import { DAY, HOUR, hm, MIN, soon } from '../lib/format'
import { useMinute } from '../lib/hooks'
import { useStore } from '../lib/store'
import { Select } from './form'
import { Icon } from './Icon'
import { ICON } from './icons'
import { Button, IconButton } from './ui'
import { t } from '../lib/i18n'

export const WHEN: { id: When; name: string; desc: string; icon: string }[] = [
  { id: '', name: t`Anytime`, desc: t`Any time of day`, icon: ICON.clock },
  { id: 'night', name: t`At night`, desc: t`23:00 to 07:00`, icon: 'M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5z' },
  {
    id: 'idle',
    name: t`When idle`,
    desc: t`Pauses automatically while other programs are busy, a video is playing or files are downloading`,
    icon: 'M5 9h11v6a4 4 0 0 1-4 4H9a4 4 0 0 1-4-4zM16 10.5h1.5a2.5 2.5 0 0 1 0 5H16M8.5 3v2.5M12.5 3v2.5',
  },
]

const CUSTOM = 'M4 6.5h16v13.5H4zM4 10.5h16M8.5 3.5v4M15.5 3.5v4'
/** Custom start time, 0 when not custom */
export const whenAt = (w: When) => (w.startsWith('at:') ? +w.slice(3) : 0)

export const whenText = (w: When) => {
  const at = whenAt(w)
  const now = t` · Server time ${hm(Date.now())}`
  if (!at) return `${WHEN.find((x) => x.id === w)?.desc ?? ''}${w === 'night' ? now : ''}`
  // If the time has passed, run as usual, no need to say anything
  return at > Date.now() ? t`Starts ${soon(at)}` + now : ''
}

const two = (n: number) => String(n).padStart(2, '0')
const count = (n: number, step = 1) => Array.from({ length: n }, (_, i) => ({ id: String(i * step), name: two(i * step) }))
const HOURS = count(24)
const MINUTES = count(12, 5)

/** Choose which day and hour to start, within a week */
function StartAt({ at, onChange }: { at: number; onChange: (at: number) => void }) {
  const c = clock(at)
  const first = dayOf(clock(Date.now()))
  const days = Array.from({ length: 7 }, (_, i) => ({ id: String(first + i * DAY), name: soon(real(first + i * DAY + 12 * HOUR)).split(' ')[0] }))
  const day = Math.max(first, dayOf(c))
  const h = new Date(c).getUTCHours()
  const m = new Date(c).getUTCMinutes()
  // A time already past today counts as tomorrow, so it doesn't start midway through editing
  const set = (day: number, h: number, m: number) => {
    const c = day + h * HOUR + m * MIN
    onChange(real(c > clock(Date.now()) ? c : c + DAY))
  }
  return (
    <div className="mt-3 flex items-center gap-2 text-[13px] text-sub">
      <Select size="sm" label={t`Start day`} value={String(day)} onChange={(x) => set(+x, h, m)} options={days} className="flex-1" />
      <Select size="sm" searchable={false} label={t`Hour`} value={String(h)} onChange={(x) => set(day, +x, m)} options={HOURS} className="w-20" />
      :
      <Select size="sm" searchable={false} label={t`Minute`} value={String(m)} onChange={(x) => set(day, h, +x)} options={MINUTES} className="w-20" />
    </div>
  )
}

/** Why it's stopped, e.g. paused or waiting for night; empty when not stopped */
export const pausedText = (task: Task, up: Record<string, Uploading>) => {
  const u = up[task.ref ?? '']
  return u?.off ? t`Paused` : u?.wait || (task.paused ? task.wait || t`Paused` : '')
}

/** Image recognition, by YesNAS or by the Photos app looking for faces: paused in the recognition settings */
export const isLook = (t: Task) => t.ref === 'look' || t.ref === 'faces'

/** Current settings of a pausable task; null when it can't be paused, or not by this user: recognition is for admins */
function useControl(t: Task) {
  const u = useStore(uploading)[t.ref ?? ''] // None: this page isn't the one uploading
  const admin = useCan()('admin')
  const look = isLook(t)
  const { app } = t
  if (app && t.state === 'run') return { off: !!t.paused, when: '' as When, save: (to: { off?: boolean; when?: When }) => orderUpload(app, to.off ? 'pause' : 'resume') }
  if (t.state !== 'run' || !(look ? admin : t.can || u)) return null
  const save = (to: { off?: boolean; when?: When }) => {
    if (t.ref === 'faces') void saveAi({ when: to.when, faces: to.off === undefined ? undefined : !to.off })
    else if (look) void saveAi(to)
    else if (u) setUpload(t.ref!, to)
    else void attempt(request(`/api/v1/tasks/${t.id}`, 'POST', to))
  }
  return { off: !!(u ?? t).off, when: (u ?? t).when ?? '', save }
}

/** Pause or resume; shows nothing for tasks that can't be paused. round is the large round button in the details */
export function TaskPause({ task, round }: { task: Task; round?: boolean }) {
  const c = useControl(task)
  if (!c) return null
  return (
    <IconButton
      size={round ? 'md' : 'sm'}
      fill
      label={c.off ? t`Resume ${task.name}` : t`Pause ${task.name}`}
      d={c.off ? ICON.play : ICON.pause}
      onClick={() => c.save({ off: !c.off })}
      className={round ? 'size-11! rounded-full! bg-track text-ink!' : ''}
    />
  )
}

/** Stop a running task and delete it, with what it hasn't finished; shows nothing for tasks that can't be stopped halfway */
export function TaskDelete({ task, button }: { task: Task; button?: boolean }) {
  const upload = task.source === 'Upload' && !!task.ref
  if (task.state !== 'run' || !(task.del || task.app || upload)) return null
  const go = async () => {
    const ok = await confirm({
      title: t`Delete ${task.name}?`,
      desc: upload || task.app ? t`It stops now. Unfinished files are deleted; files already uploaded are kept.` : t`It stops now. What hasn't finished is deleted; what is already done is kept.`,
      confirmText: t`Delete`,
      danger: true,
    })
    if (!ok) return
    if (task.app) orderUpload(task.app, 'cancel')
    else if (upload) void cancelUpload(task.ref!)
    else void removeTask(task.id)
  }
  return button ? (
    <Button onClick={() => void go()}>{t`Delete task`}</Button>
  ) : (
    <IconButton size="sm" label={t`Stop and delete ${task.name}`} d={ICON.trash} onClick={() => void go()} />
  )
}

/** Run time, selectable for any pausable task. Describes only the selected one */
export function TaskWhen({ task }: { task: Task }) {
  useMinute()
  const c = useControl(task)
  if (!c || task.app) return null
  const at = whenAt(c.when)
  // Choosing a time means it should run then, so also cancel the pause
  const pick = (when: When) => c.save({ when, off: false })
  const custom = () => pick(at > Date.now() ? c.when : `at:${(Math.floor(Date.now() / HOUR) + 1) * HOUR}`)
  const items = [...WHEN.map((w) => ({ ...w, on: c.when === w.id, pick: () => pick(w.id) })), { id: 'at', name: t`Custom`, icon: CUSTOM, on: !!at, pick: custom }]
  return (
    <div className="px-6 pt-5 pb-4">
      <div className="mb-3 text-xs text-sub">{t`Schedule`}</div>
      <div role="radiogroup" aria-label={t`Schedule`} className="grid grid-cols-4 gap-1.5">
        {items.map((w) => (
          <button
            key={w.id}
            type="button"
            role="radio"
            aria-checked={w.on}
            onClick={w.pick}
            className={cn(
              'flex h-9 items-center justify-center gap-1.5 rounded-md text-[13px] whitespace-nowrap transition-colors',
              w.on ? 'bg-track font-medium text-ink' : 'bg-tint/[0.025] text-sub hover:bg-tint/[0.05] hover:text-ink',
            )}
          >
            <Icon d={w.icon} size={13} stroke={1.7} className={w.on ? 'shrink-0 text-accent' : 'shrink-0'} />
            {w.name}
          </button>
        ))}
      </div>
      {!!at && <StartAt at={at} onChange={(v) => pick(`at:${v}`)} />}
      <p className="mt-3 min-h-5 text-xs leading-5 text-sub">{c.off ? t`Paused and won't start on its own. Resume it, or choose a new time` : whenText(c.when)}</p>
    </div>
  )
}
