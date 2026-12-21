import { useEffect, useMemo, useRef, useState } from 'react'
import { Highlight } from './Highlight'
import { cn } from '../lib/cn'
import { saveFile } from '../lib/save'
import { hms } from '../lib/format'
import { Segmented } from './form'
import { Icon } from './Icon'
import { ICON } from './icons'
import { IconButton } from './ui'
import { t } from '../lib/i18n'

export type LogLine = { t: number; s: string }
type Level = 'all' | 'warn' | 'error'

const levelOf = (s: string) => (/\b(ERROR|FATAL|PANIC)\b|\bfailed\b/i.test(s) ? 'error' : /\bWARN(ING)?\b/i.test(s) ? 'warn' : 'info')
const TONE = { error: 'text-red-300', warn: 'text-orange-300', info: 'text-ink-2' }

/**
 * Log viewer: keyword search + level filter + follow scroll + download.
 * Following pauses automatically when the user scrolls up, and resumes on returning to the bottom.
 */
export function LogView({ lines, live, name = 'logs', className, onClear }: { lines: LogLine[]; live?: boolean; name?: string; className?: string; onClear?: () => void }) {
  const [q, setQ] = useState('')
  const [level, setLevel] = useState<Level>('all')
  const [follow, setFollow] = useState(true)
  const box = useRef<HTMLDivElement>(null)
  const needle = q.trim().toLowerCase()

  const shown = useMemo(
    () => lines.filter((l) => (level === 'all' || (level === 'error' ? levelOf(l.s) === 'error' : levelOf(l.s) !== 'info')) && (!needle || l.s.toLowerCase().includes(needle))),
    [lines, level, needle],
  )

  useEffect(() => {
    if (follow) box.current?.scrollTo({ top: box.current.scrollHeight })
  }, [shown, follow])

  const onScroll = () => {
    const el = box.current
    if (!el) return
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 24
    if (atBottom !== follow) setFollow(atBottom)
  }

  const download = () => {
    const blob = new Blob([shown.map((l) => `${new Date(l.t).toISOString()} ${l.s}`).join('\n')], { type: 'text/plain' })
    saveFile(blob, `${name}-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '')}.log`)
  }

  return (
    <div className={cn('flex min-h-0 flex-col overflow-hidden rounded-lg border border-edge bg-canvas', className)}>
      <div className="flex shrink-0 items-center gap-2 border-b border-edge px-2 py-2">
        <div className="relative min-w-0 flex-1">
          <Icon d={ICON.search} size={13} stroke={2} className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-mute" />
          <input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            onKeyDown={(e) => e.key === 'Escape' && q && (e.stopPropagation(), setQ(''))}
            placeholder={t`Search logs`}
            aria-label={t`Search logs`}
            spellCheck={false}
            className="h-8 w-full rounded-md bg-transparent pr-16 pl-8 text-[13px] outline-none placeholder:text-mute focus:bg-tint/[0.04]"
          />
          {needle && <span className="absolute top-1/2 right-2 -translate-y-1/2 font-mono text-[11px] text-sub">{t`${shown.length} matches`}</span>}
        </div>
        <Segmented
          size="sm"
          label={t`Log level`}
          value={level}
          onChange={setLevel}
          options={[
            { id: 'all', name: t`All` },
            { id: 'warn', name: t`Warning` },
            { id: 'error', name: t`Error` },
          ]}
        />
        <IconButton size="sm" label={t`Download logs`} d={ICON.download} onClick={download} />
        {onClear && <IconButton size="sm" label={t`Clear`} d={ICON.trash} onClick={onClear} />}
      </div>

      <div ref={box} onScroll={onScroll} className="relative min-h-0 flex-1 overflow-y-auto px-3.5 py-2.5 font-mono text-[11.5px] leading-[1.7]">
        {shown.map((l, i) => (
          <div key={i} className="flex gap-3 whitespace-pre-wrap break-all">
            <span className="shrink-0 text-mute select-none">{hms(l.t)}</span>
            <span className={TONE[levelOf(l.s)]}>
              <Highlight text={l.s} q={needle} />
            </span>
          </div>
        ))}
        {!shown.length && <div className="py-8 text-center font-sans text-[13px] text-sub">{needle ? t`No logs containing "${q.trim()}"` : t`No logs yet`}</div>}
      </div>

      <div className="flex h-8 shrink-0 items-center justify-between border-t border-edge px-3 text-[11px] text-sub">
        <span className="flex items-center gap-1.5">
          <span className={cn('size-1.5 rounded-full', live && follow ? 'animate-pulse bg-ok' : 'bg-mute')} />
          {!live ? t`Stopped` : follow ? t`Following live` : t`Paused@logs`}
        </span>
        {!follow && (
          <button type="button" onClick={() => setFollow(true)} className="text-accent hover:underline">
            {t`Jump to latest`}
          </button>
        )}
        <span className="font-mono">{t`${lines.length} lines`}</span>
      </div>
    </div>
  )
}
