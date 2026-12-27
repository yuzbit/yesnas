import { Tidy, tidy } from '../api/place'
import { hrefNeed, useCan, useEdit } from '../api/access'
import { orderUpload } from '../api/appUploads'
import { useState } from 'react'
import { backups, srcLines } from '../api/backups'
import { loadSnaps, planText, snaps } from '../api/snaps'
import { disks } from '../api/live'
import { fileText, appOf, leftText, removeTask, took, useEnded, useTasks } from '../api/tasks'
import type { Task } from '../api/types'
import { cancelUpload, resumeUpload, uploading } from '../api/upload'
import { webApps } from '../api/webapps'
import { DataTable, type Column } from '../components/DataTable'
import { Segmented } from '../components/form'
import { Icon } from '../components/Icon'
import { ICON } from '../components/icons'
import { Sheet } from '../components/overlay'
import { pctText, TaskBar } from '../components/TaskBar'
import { isLook, pausedText, TaskDelete, TaskPause, TaskWhen } from '../components/TaskControls'
import { Button, Callout, Dot, EmptyState, IconButton, KeyValues, PageHead } from '../components/ui'
import { appById } from '../lib/apps'
import { SystemTabs } from '../components/SystemTabs'
import { usePhone } from '../lib/device'
import { confirm } from '../lib/confirm'
import { ago, soon } from '../lib/format'
import { useLast, useMinute, usePoll } from '../lib/hooks'
import { navigate, useHashTab } from '../lib/router'
import { useStore } from '../lib/store'
import { Timeline } from './tasks/Timeline'
import { locale, t } from '../lib/i18n'

const TABS = ['now', 'plan', 'done', 'fail'] as const
const STATE: Record<Task['state'], { name: string; tone: 'accent' | 'bad' | 'ok' }> = {
  run: { name: t`In progress`, tone: 'accent' },
  fail: { name: t`Failed`, tone: 'bad' },
  done: { name: t`Completed`, tone: 'ok' },
}
/** What the status and time columns mean in each tab; column widths stay fixed so switching does not jump */
const VIEW = {
  now: { name: t`Current`, state: t`Status`, time: t`Time`, empty: t`No tasks in progress` },
  plan: { name: t`Scheduled`, state: t`Repeats`, time: t`Next run`, empty: t`No scheduled tasks` },
  done: { name: t`Completed`, state: t`Duration`, time: t`Finished`, empty: t`No completed tasks` },
  fail: { name: t`Failed`, state: t`Duration`, time: t`Failed@time`, empty: t`No failed tasks` },
}
const removeLabel = (name: string) => t`Delete record: ${name}`
const speed = (n: number) => (n >= 1e9 ? `${(n / 1e9).toFixed(1)} GB/s` : `${Math.round(n / 1e6)} MB/s`)

/** Schedules: scheduled backups and automatic snapshots */
type Plan = { id: string; icon: string; name: string; desc: string; every: string; next: number; href: string }
const PLAN: Column<Plan>[] = [
  {
    key: 'name',
    header: t`Task`,
    width: 'minmax(0,1fr)',
    cell: (j) => (
      <div className="flex min-w-0 items-center gap-3.5">
        <Icon d={j.icon} size={17} stroke={1.6} className="shrink-0 text-sub" />
        <div className="min-w-0">
          <div className="truncate text-sm">{j.name}</div>
          <div className="mt-0.5 truncate text-xs text-mute">{j.desc}</div>
        </div>
      </div>
    ),
  },
  { key: 'state', header: VIEW.plan.state, width: 'clamp(96px,14vw,168px)', cell: (j) => <span className="truncate text-[13px] text-sub">{j.every}</span> },
  { key: 'time', header: VIEW.plan.time, width: '112px', show: 'sm', align: 'right', cell: (j) => <span className="text-[13px] whitespace-nowrap text-sub tabular-nums">{soon(j.next)}</span> },
  { key: 'act', header: '', width: '24px', cell: () => null },
]

/** Background tasks: running, scheduled, finished and failed */
export function Tasks() {
  const edit = useEdit()
  useMinute()
  const all = useTasks() ?? []
  const [tab, setTab] = useHashTab(TABS, 'now')
  const [selId, setSelId] = useState<number | null>(null)

  const running = all.filter((t) => t.state === 'run')
  const ended = useEnded(tab === 'fail' ? 'fail' : 'done', all)
  // uploads that failed in an embedded app are only known to this page
  const here = all.filter((t) => t.state === 'fail' && t.id < 0)
  const remove = (what: number | 'done' | 'fail') => void removeTask(what).then(ended.reload)
  usePoll(loadSnaps, 60_000)
  const pools = useStore(disks)?.pools
  const plans: Plan[] = [
    ...useStore(backups).map((j) => ({ id: j.id, icon: appById('backup').icon, name: j.name, desc: srcLines(j.srcs).join(t`, `), every: j.schedule, next: j.next, href: '#/nas?tab=backup' })),
    ...Object.entries(useStore(snaps)?.pools ?? {}).map(([id, p]) => {
      const [every, keep] = planText(p.policy).split(' · ')
      return { id, icon: ICON.camera, name: t`Automatic snapshots of ${pools?.find((x) => x.id === id)?.name ?? ''}`, desc: keep, every, next: p.next, href: '#/nas?tab=snaps' }
    }),
  ]
    .filter((p) => p.next)
    .sort((a, b) => a.next - b.next)
  const count = { now: running.length, plan: plans.length, done: ended.done, fail: ended.fail + here.length }
  const rows = tab === 'plan' ? [] : tab === 'now' ? running : tab === 'fail' ? [...here, ...ended.rows] : ended.rows
  const left = tab === 'done' || tab === 'fail' ? ended.left : 0
  const view = VIEW[tab]
  // The drawer updates when the task ends; it closes when the record is deleted, keeping content unchanged during the exit animation
  const sel = all.find((t) => t.id === selId) ?? ended.rows.find((t) => t.id === selId)
  const shown = useLast(sel)
  const up = useStore(uploading)
  const held = shown && pausedText(shown, up)

  const columns: Column<Task>[] = [
    {
      key: 'name',
      header: t`Task`,
      width: 'minmax(0,1fr)',
      cell: (t) => (
        <div className="flex min-w-0 items-center gap-3.5">
          <Icon d={appOf(t).icon} size={17} stroke={1.6} className="shrink-0 text-sub" />
          <div className="min-w-0">
            <div className="truncate text-sm">{t.name}</div>
            <div className="mt-0.5 truncate text-xs text-mute">
              {t.error && (
                <span className="text-red-300">
                  <Tidy text={t.error} /> ·{' '}
                </span>
              )}
              <Tidy text={[fileText(t), t.detail].filter(Boolean).join(' · ')} />
            </div>
          </div>
        </div>
      ),
    },
    {
      key: 'state',
      header: view.state,
      width: 'clamp(96px,14vw,168px)',
      cell: (t) => (t.state !== 'run' ? <span className="truncate text-[13px] text-sub tabular-nums">{took(t)}</span> : <Status task={t} />),
    },
    {
      key: 'time',
      header: view.time,
      width: '112px',
      show: 'sm',
      align: 'right',
      cell: (t) => <span className="text-[13px] whitespace-nowrap text-sub tabular-nums">{t.end ? ago(t.end) : leftText(t) || '—'}</span>,
    },
    {
      key: 'act',
      header: '',
      width: '56px',
      align: 'right',
      cell: (t) => (
        <span className="-mr-2 flex h-8 justify-end" onClick={(e) => e.stopPropagation()}>
          {!edit ? null : t.state === 'run' ? (
            <>
              <TaskPause task={t} />
              <TaskDelete task={t} />
            </>
          ) : (
            <IconButton size="sm" label={removeLabel(t.name)} d={ICON.close} onClick={() => remove(t.id)} />
          )}
        </span>
      ),
    },
  ]

  const phone = usePhone()
  return (
    <main className="page pb-16">
      <PageHead title={phone ? t`Background tasks` : t`System`} />
      <SystemTabs at="tasks" />

      <section aria-label={t`Summary`} className="card mt-6 hidden md:grid md:grid-cols-[200px_minmax(0,1fr)]">
        <div className="flex justify-between gap-x-6 border-edge px-5 py-5 max-md:items-end max-md:border-b md:flex-col md:border-r">
          <div>
            <div className="text-xs text-sub">{t`In progress`}</div>
            <div className="mt-1 font-mono text-[34px] leading-tight font-light">{running.filter((t) => !t.paused).length}</div>
          </div>
          <dl className="space-y-1.5 text-[13px] text-sub max-md:w-36">
            <div className="flex justify-between">
              <dt>{t`Completed`}</dt>
              <dd className="tabular-nums">{count.done}</dd>
            </div>
            <div className="flex justify-between">
              <dt>{t`Failed`}</dt>
              <dd className={count.fail ? 'text-red-300 tabular-nums' : 'tabular-nums'}>{count.fail}</dd>
            </div>
          </dl>
        </div>
        <div className="px-5 pt-5 pb-4">
          <Timeline tasks={all} onPick={setSelId} />
        </div>
      </section>

      <section className="card mt-4">
        <div className="flex min-h-[57px] items-center justify-between gap-3 border-b border-edge px-5 py-3 max-md:px-4">
          <div className="-my-1 min-w-0 overflow-x-auto py-1 [scrollbar-width:none]">
            <Segmented size="sm" label={t`Filter tasks`} value={tab} onChange={setTab} options={TABS.map((id) => ({ id, name: `${VIEW[id].name} ${count[id]}` }))} />
          </div>
          {(tab === 'done' || tab === 'fail') && rows.length > 0 && (
            <button type="button" onClick={() => remove(tab)} className="shrink-0 text-[13px] text-sub hover:text-ink">
              {t`Clear history`}
            </button>
          )}
        </div>
        {tab === 'plan' && plans.length ? (
          <DataTable columns={PLAN} rows={plans} rowKey={(j) => j.id} onRowClick={(j) => navigate(j.href)} gap="gap-x-4 lg:gap-x-8" />
        ) : rows.length ? (
          <DataTable columns={columns} rows={rows} rowKey={(t) => String(t.id)} selected={(t) => t.id === selId} onRowClick={(t) => setSelId(t.id)} gap="gap-x-4 lg:gap-x-8" />
        ) : (
          <EmptyState icon={ICON.okCircle} title={view.empty} />
        )}
        {left > 0 && (
          <div className="border-t border-edge px-5 py-3 text-center">
            <Button size="sm" variant="ghost" loading={ended.busy} onClick={ended.more}>
              {t`Load more (${left.toLocaleString(locale)} left)`}
            </Button>
          </div>
        )}
      </section>

      {shown && (
        <Sheet
          open={!!sel}
          onClose={() => setSelId(null)}
          width={440}
          title={shown.name}
          meta={
            <span className="flex items-center gap-2">
              <Dot tone={held ? 'warn' : STATE[shown.state].tone} />
              {held || STATE[shown.state].name}
            </span>
          }
        >
          <Detail task={shown} onRemove={() => remove(shown.id)} />
        </Sheet>
      )}
    </main>
  )
}

function Status({ task: t }: { task: Task }) {
  const held = pausedText(t, useStore(uploading))
  const { name, tone } = held ? { name: held, tone: 'warn' as const } : STATE[t.state]
  return (
    <div className="w-full text-[13px] whitespace-nowrap text-sub">
      <span className="flex items-center gap-2">
        <Dot tone={tone} />
        {name}
        {t.state === 'run' && <span className="ml-auto text-xs tabular-nums">{pctText(t)}</span>}
      </span>
      {t.state === 'run' && <TaskBar task={t} className="mt-2" />}
    </div>
  )
}

function UploadActions({ id, paused, folder }: { id: string; paused: boolean; folder: boolean }) {
  const what = folder ? 'folder' : 'file'
  const held = useStore(uploading)[id] // undefined: not being uploaded by this page
  const cancel = async () => {
    if (await confirm({ title: t`Cancel upload?`, desc: t`Unfinished files will be deleted. Files already uploaded will be kept.`, confirmText: t`Cancel upload`, danger: true })) void cancelUpload(id)
  }
  return (
    <>
      <div className="mt-4 flex gap-2 *:flex-1">
        {held === undefined && paused && (
          <Button variant="primary" onClick={() => resumeUpload(id, folder)}>
            {what === 'folder' ? t`Choose folder to resume` : t`Choose file to resume`}
          </Button>
        )}
        <Button onClick={() => void cancel()}>{t`Cancel upload`}</Button>
      </div>
      <p className="mt-3 text-xs leading-5 text-mute">
        {held !== undefined
          ? t`Uploading from this computer. You can switch pages, but keep this tab open. If the connection drops, it'll resume automatically.`
          : paused
            ? what === 'folder'
              ? t`The upload was interrupted and this tab no longer has the original files. Choose the same folder again to resume where it stopped. Unfinished uploads are kept for 7 days.`
              : t`The upload was interrupted and this tab no longer has the original file. Choose the same file again to resume where it stopped. Unfinished uploads are kept for 7 days.`
            : t`Uploading from another tab.`}
      </p>
    </>
  )
}

/** The same for an upload running in an embedded app */
function AppUploadActions({ app }: { app: string }) {
  const cancel = async () => {
    if (await confirm({ title: t`Cancel upload?`, desc: t`Unfinished files will be deleted. Files already uploaded will be kept.`, confirmText: t`Cancel upload`, danger: true }))
      orderUpload(app, 'cancel')
  }
  return (
    <>
      <div className="mt-4 flex *:flex-1">
        <Button onClick={() => void cancel()}>{t`Cancel upload`}</Button>
      </div>
      <p className="mt-3 text-xs leading-5 text-mute">{t`Uploading from this computer. You can switch pages, but keep this tab open. If the connection drops, it'll resume automatically.`}</p>
    </>
  )
}

/** Explain why there is no pause button; tasks that are unsafe to stop halfway cannot be paused */
const fixed = (task: Task) =>
  task.source === 'Backup'
    ? t`Can't be paused. You can stop it in Backup if needed.`
    : task.source === 'Downloads'
      ? t`You can pause or delete it in Downloads.`
      : t`Can't be paused. Closing this page won't affect it.`

/** Running task: progress and pause, the same for every task */
function Going({ task: t }: { task: Task }) {
  const look = isLook(t)
  return (
    <div className="px-6 py-6">
      {/* Errors always go at the top */}
      {t.error && (
        <div className="mb-5">
          <Callout tone="bad" title={t.error} />
        </div>
      )}
      {/* When the percentage is unknown, show no number, only a sliding progress bar */}
      {(t.pct >= 0 || t.can) && (
        <div className="mb-5 flex h-11 items-center justify-between">
          <span className="font-mono text-[40px] leading-none font-light tracking-tight">
            {t.pct >= 0 && (
              <>
                {Math.floor(t.pct)}
                <span className="ml-1 text-[15px] text-sub">%</span>
              </>
            )}
          </span>
          <TaskPause task={t} round />
        </div>
      )}
      <TaskBar task={t} thin={false} />
      <div className="mt-3 flex justify-between gap-4 text-xs text-sub tabular-nums">
        <span className="min-w-0 break-words">
          {fileText(t) && (
            <span className="mb-1 block text-ink" title={t.file}>
              {fileText(t)}
            </span>
          )}
          <Tidy text={t.detail} />
        </span>
        <span className="shrink-0">{leftText(t)}</span>
      </div>
      {t.app ? (
        <AppUploadActions app={t.app} />
      ) : t.ref && !look ? (
        <UploadActions id={t.ref} paused={!!t.paused} folder={!!t.folder} />
      ) : (
        !look && !t.can && <p className="mt-3 text-xs text-mute">{fixed(t)}</p>
      )}
      {!t.app && !(t.ref && !look) && t.del && (
        <div className="mt-4 flex *:flex-1">
          <TaskDelete task={t} button />
        </div>
      )}
    </div>
  )
}

function Detail({ task, onRemove }: { task: Task; onRemove: () => void }) {
  const edit = useEdit()
  const can = useCan()
  useStore(webApps) // appOf looks there
  const app = appOf(task)
  const going = task.state === 'run'
  const items: [React.ReactNode, React.ReactNode][] = going
    ? []
    : [
        [
          t`Details`,
          <span title={tidy(task.detail)}>
            <Tidy text={task.detail} />
          </span>,
        ],
      ]
  if (task.speed) items.push([t`Speed`, speed(task.speed)])
  items.push([t`Started@time`, ago(task.start)])
  if (task.end) items.push([t`Ended`, ago(task.end)], [t`Duration`, took(task)])
  items.push([
    t`App`,
    // Until installed, the container does not show it yet
    !app.href || !can(hrefNeed(app.href)) || (/^Install /.test(task.name) && task.state !== 'done') ? (
      app.name
    ) : (
      <a href={app.href} className="text-ink hover:underline">
        {app.name} ›
      </a>
    ),
  ])
  return (
    <div className="divide-y divide-edge">
      {going && <Going task={task} />}
      {going && <TaskWhen task={task} />}
      {!going && task.error && (
        <div className="px-6 py-5">
          <Callout tone="bad" title={task.error} />
        </div>
      )}
      {edit && task.state !== 'run' && (
        <div className="flex gap-2 px-6 py-5 *:flex-1">
          {task.app && task.retry && (
            <Button variant="primary" onClick={() => orderUpload(task.app!, 'resume')}>
              {t`Retry`}
            </Button>
          )}
          <Button onClick={onRemove}>{t`Delete record`}</Button>
        </div>
      )}
      <div className="px-6 py-2">
        <KeyValues items={items} />
      </div>
    </div>
  )
}
