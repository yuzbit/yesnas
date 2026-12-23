import { Tidy } from '../../api/place'
import { uploading } from '../../api/upload'
import { fileText, appOf, isRunning, leftText, took, useTasks } from '../../api/tasks'
import type { Task } from '../../api/types'
import { Icon } from '../../components/Icon'
import { pctText, TaskBar } from '../../components/TaskBar'
import { pausedText } from '../../components/TaskControls'
import { Dot } from '../../components/ui'
import { cn } from '../../lib/cn'
import { ago } from '../../lib/format'
import { useStore } from '../../lib/store'
import { t } from '../../lib/i18n'
import { CardHead, ICON_BOX, PANEL, PILL } from './CardHead'

const LIMIT = 7
/** Recent tasks: running ones first, the rest by end time */
export function TaskList() {
  const list = useTasks()
  const rows = [...(list ?? [])].sort((a, b) => +isRunning(b) - +isRunning(a) || b.end - a.end || b.start - a.start).slice(0, LIMIT)
  return (
    <section aria-label={t`Recent tasks`} className={cn(PANEL, '@min-[820px]:col-span-3')}>
      <CardHead title={t`Recent tasks`} href="#/tasks" link={t`View all`} />
      {rows.length ? (
        <ul>
          {rows.map((x) => (
            <Row key={x.id} task={x} />
          ))}
        </ul>
      ) : (
        <p className="border-t border-edge py-5 text-[13px] text-sub">{list && t`No tasks yet`}&nbsp;</p>
      )}
    </section>
  )
}

function Row({ task }: { task: Task }) {
  const up = useStore(uploading)
  const running = isRunning(task)
  const left = running ? leftText(task) : ''
  const state = pausedText(task, up) || (left || t`In progress`)
  return (
    <li title={task.state === 'done' ? t`Took ${took(task)}` : undefined} className="flex h-15 items-center gap-3 border-t border-edge">
      <span className={cn(ICON_BOX, running ? 'text-accent' : 'text-sub')}>
        <Icon d={appOf(task).icon} size={17} stroke={1.6} />
      </span>
      <div className="min-w-0 flex-1">
        <div className="truncate text-sm">{task.name}</div>
        {(task.error || task.detail) && (
          <div className={cn('mt-0.5 truncate text-xs', task.error ? 'text-red-300' : 'text-sub')}>
            <Tidy text={task.error || fileText(task) || task.detail} />
          </div>
        )}
      </div>
      {running ? (
        <>
          <TaskBar task={task} thin={false} className="w-16 shrink-0 sm:w-28 @min-[1100px]:w-40" />
          <span className="w-8 shrink-0 text-right text-xs text-sub tabular-nums">{pctText(task)}</span>
          <span className={PILL}>{state}</span>
        </>
      ) : (
        <>
          <span className="shrink-0 text-xs text-sub tabular-nums max-sm:hidden">{ago(task.end)}</span>
          <span className={PILL}>
            <Dot tone={task.state === 'fail' ? 'bad' : 'ok'} />
            {task.state === 'fail' ? t`Failed` : t`Completed`}
          </span>
        </>
      )}
    </li>
  )
}
