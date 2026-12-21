import { useEffect, useRef, useState } from 'react'
import { Highlight } from '../../components/Highlight'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Popover } from '../../components/overlay'
import { cn } from '../../lib/cn'
import { attempt, request } from '../../lib/http'
import { t } from '../../lib/i18n'
import { createStore, useStore } from '../../lib/store'

/** Pinned commands, saved on the NAS */
const pins = createStore<string[]>([])
const PINS = '/api/v1/terminal/pins'
const loadPins = () => request<string[]>(PINS).then(pins.set, () => {})
const pin = async (cmd: string, on: boolean) => {
  const list = await attempt(request<string[]>(PINS, 'POST', { cmd, on }))
  if (list) pins.set(list)
}

/** Quick commands: click to fill the command line, ▶ runs directly */
const QUICK = [
  { cmd: 'df -h', desc: t`Disk space` },
  { cmd: 'free -h', desc: t`Memory usage` },
  { cmd: 'docker ps', desc: t`Running containers` },
  { cmd: 'top', desc: t`Running programs` },
  { cmd: 'ls -lh', desc: t`Current folder details` },
  { cmd: 'uptime', desc: t`Uptime and load` },
]

function HistoryPanel({ hist, onFill, onRun }: { hist: string[]; onFill: (cmd: string) => void; onRun: (cmd: string) => void }) {
  const [q, setQ] = useState('')
  const k = q.trim().toLowerCase()
  const kept = useStore(pins)
  useEffect(() => void loadPins(), [])
  const top = kept.filter((h) => h.toLowerCase().includes(k))
  const shown = hist.filter((h) => !kept.includes(h) && h.toLowerCase().includes(k))
  const quick = QUICK.filter((x) => !kept.includes(x.cmd) && (!k || x.cmd.includes(k) || x.desc.toLowerCase().includes(k)))
  const first = top[0] ?? shown[0]
  const item = (cmd: string, sub?: string) => (
    <div
      key={cmd}
      role="listitem"
      tabIndex={0}
      title={`${t`Click to fill in the command line`}${sub ? ` · ${sub}` : ''}`}
      onClick={() => onFill(cmd)}
      onKeyDown={(e) => e.key === 'Enter' && e.target === e.currentTarget && (e.metaKey ? onRun(cmd) : onFill(cmd))}
      className="group flex h-8 cursor-pointer items-center gap-2 rounded-md px-2 font-mono text-xs outline-none transition-colors hover:bg-tint/[0.04] focus-visible:bg-tint/[0.06]"
    >
      <span className="shrink-0 text-mute">$</span>
      <span className="min-w-0 flex-1 truncate text-ink-2">
        <Highlight text={cmd} q={q} />
      </span>
      {sub && <span className="shrink-0 font-sans text-[11px] text-mute group-hover:hidden"><Highlight text={sub} q={q} /></span>}
      <button
        type="button"
        title={kept.includes(cmd) ? t`Unpin` : t`Pin`}
        aria-label={kept.includes(cmd) ? t`Unpin ${cmd}` : t`Pin ${cmd}`}
        onClick={(e) => (e.stopPropagation(), void pin(cmd, !kept.includes(cmd)))}
        className={cn(
          'size-6 shrink-0 items-center justify-center rounded hover:bg-tint/[0.08] hover:text-ink',
          kept.includes(cmd) ? 'flex text-sub' : 'hidden text-mute group-hover:flex pointer-coarse:flex',
        )}
      >
        <Icon d={ICON.tack} size={12} stroke={2} />
      </button>
      <button
        type="button"
        title={t`Run now`}
        aria-label={t`Run ${cmd}`}
        onClick={(e) => (e.stopPropagation(), onRun(cmd))}
        className="hidden size-6 shrink-0 items-center justify-center rounded text-ok hover:bg-ok/15 group-hover:flex"
      >
        <Icon d={ICON.play} size={12} stroke={2} />
      </button>
    </div>
  )
  return (
    <div className="flex max-h-[min(460px,65vh)] flex-col">
      <div className="shrink-0 border-b border-edge p-2">
        <input
          autoFocus
          onKeyDown={(e) => e.key === 'Enter' && first && (e.metaKey ? onRun(first) : onFill(first))}
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder={t`Search command history`}
          aria-label={t`Search command history`}
          className="h-7 w-full rounded-md border border-edge bg-term px-2 text-xs outline-none placeholder:text-mute focus:border-accent/60"
        />
      </div>
      <div role="list" className="min-h-0 flex-1 overflow-y-auto p-1.5">
        {top.length > 0 && (
          <div className="mb-2 border-b border-edge pb-2">
            <div className="px-2 pt-1 pb-1.5 text-[11px] text-mute">{t`Pinned`}</div>
            {top.map((h) => item(h))}
          </div>
        )}
        <div className="px-2 pt-1 pb-1.5 text-[11px] text-mute">{t`Recent`}</div>
        {shown.length ? shown.slice(0, 100).map((h) => item(h)) : <p className="px-2 pb-2 text-xs text-mute">{q ? t`No matching commands` : t`No commands run yet`}</p>}
        {quick.length > 0 && <div className="mt-2 border-t border-edge px-2 pt-3 pb-1.5 text-[11px] text-mute">{t`Quick commands`}</div>}
        {quick.map((x) => item(x.cmd, x.desc))}
      </div>
      <div className="flex h-8 shrink-0 items-center border-t border-edge px-3 text-[11px] text-mute">{t`Click to fill in the command line · Hover and click ▶ to run`}</div>
    </div>
  )
}

/** "History" button on the tab bar: pops up the command list, click to fill the command line; ⌃R also opens it */
export function HistoryButton({ hist, open, setOpen, onFill, onRun }: { hist: string[]; open: boolean; setOpen: (v: boolean) => void; onFill: (cmd: string) => void; onRun: (cmd: string) => void }) {
  const anchor = useRef<HTMLButtonElement>(null)
  return (
    <>
      <button
        ref={anchor}
        type="button"
        title={t`Command history`}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className={cn('mb-1 flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 text-xs transition-colors', open ? 'bg-tint/[0.07] text-ink' : 'text-sub hover:bg-tint/[0.06] hover:text-ink')}
      >
        <Icon d={ICON.clock} size={14} stroke={1.9} />
        <span className="hidden md:inline">{t`History`}</span>
        {hist.length > 0 && <span className="hidden font-mono text-[10px] text-mute md:inline">{hist.length}</span>}
      </button>
      <Popover open={open} onClose={() => setOpen(false)} anchor={anchor} align="end" width={360} className="overflow-hidden p-0!">
        <HistoryPanel hist={hist} onFill={(c) => (setOpen(false), onFill(c))} onRun={(c) => (setOpen(false), onRun(c))} />
      </Popover>
    </>
  )
}
