import { addDays, dayStart, local, real, zone } from '../lib/clock'
import { useEdit } from '../api/access'
import { tidy } from '../api/place'
import { useCallback, useEffect, useRef, useState } from 'react'
import { events } from '../api/live'
import { request } from '../lib/http'
import type { SysEvent } from '../api/types'
import { MultiSegmented, SearchInput, Segmented, Select } from '../components/form'
import { Icon } from '../components/Icon'
import { ICON } from '../components/icons'
import { Highlight } from '../components/Highlight'
import { Button, CardTitle, EmptyState, PageHead, Toggle } from '../components/ui'
import { cn } from '../lib/cn'
import { confirm } from '../lib/confirm'
import { hm, md, mdhm, MIN } from '../lib/format'
import { SystemTabs } from '../components/SystemTabs'
import { usePhone } from '../lib/device'
import { useStore } from '../lib/store'
import { toast } from '../lib/toast'
import { isEn, locale, t } from '../lib/i18n'

type Level = SysEvent['level']
type Counts = Record<Level, number>
type Stats = { days: (Counts & { day: number })[]; recent: (Counts & { t: number })[]; sources: string[]; actors: string[] }
type Span = { from: number; to: number; label: string }
/** total is counted on the first page only, up to a limit; capped means there are at least that many */
type Page = { list: SysEvent[]; total: number; capped?: boolean }

const LEVEL: Record<Level, { label: string; cls: string; dot: string }> = {
  info: { label: t`Info`, cls: 'text-sub', dot: 'bg-mute' },
  ok: { label: t`Success`, cls: 'text-ok', dot: 'bg-ok' },
  warn: { label: t`Warning`, cls: 'text-orange-300', dot: 'bg-warn' },
  error: { label: t`Error`, cls: 'text-red-300', dot: 'bg-bad' },
}
const PATH = '/api/v1/events'
const PAGE = 60

/** Logs: activity chart + filterable event list; filtering and counting are done on the server */
export function Logs() {
  const edit = useEdit()
  const del = useEdit(3)
  const newest = useStore(events)?.[0]?.id ?? 0
  const [q, setQ] = useState('')
  const [text, setText] = useState('')
  // Empty means every level; opened from Overview with ?level=warn,error
  const [level, setLevel] = useState<Level[]>(() => (new URLSearchParams(location.hash.split('?')[1] ?? '').get('level') ?? '').split(',').filter((x): x is Level => x in LEVEL))
  const [source, setSource] = useState('all')
  const [actor, setActor] = useState(() => new URLSearchParams(location.hash.split('?')[1] ?? '').get('actor') ?? 'all')
  const [live, setLive] = useState(true)
  const [span, setSpan] = useState<Span | null>(null)
  const [page, setPage] = useState<Page | null>(null)
  const [stats, setStats] = useState<Stats>({ days: [], recent: [], sources: [], actors: [] })
  const [busy, setBusy] = useState(false)
  const [mutes, setMutes] = useState<Mute[]>([])
  const [showMutes, setShowMutes] = useState(false)
  useEffect(() => void request<Mute[]>(`${PATH}/mutes`).then(setMutes, () => {}), [])

  // Search once typing stops
  useEffect(() => {
    const t = setTimeout(() => setText(q.trim()), 250)
    return () => clearTimeout(t)
  }, [q])

  const query = new URLSearchParams({
    ...(text && { q: text }),
    ...(level.length > 0 && { level: level.join(',') }),
    ...(source !== 'all' && { source }),
    ...(actor !== 'all' && { actor }),
    ...(span && { from: String(span.from), to: String(span.to) }),
  }).toString()
  const current = useRef(query)
  current.current = query

  const loadStats = useCallback(
    () =>
      request<Omit<Stats, 'days'> & { days: (Counts & { day: string })[] }>(`${PATH}/stats?tz=${encodeURIComponent(zone.get())}`).then(
        (r) => setStats({ ...r, days: r.days.map((d) => ({ ...d, day: real(Date.parse(`${d.day}T00:00Z`)) })) }),
        () => {},
      ),
    [],
  )
  /** Reload the newest page; older records already loaded are appended, or dropped if they do not connect */
  const refresh = useCallback(async (q: string, keep: boolean) => {
    try {
      const next = await request<Page>(`${PATH}?limit=${PAGE}&${q}`)
      if (q !== current.current) return
      setPage((p) => {
        const last = next.list.at(-1)?.id
        const joins = keep && p && last != null && p.list.some((e) => e.id >= last)
        return joins ? { ...next, list: [...next.list, ...p.list.filter((e) => e.id < last)] } : next
      })
    } catch (e) {
      if (!keep) toast.error(t`Couldn't load logs`, { desc: (e as Error).message })
    }
  }, [])

  useEffect(() => void refresh(query, false), [query, refresh])
  useEffect(() => void loadStats(), [loadStats])
  // Update on new events; many in a short time trigger only one read
  const seen = useRef(0)
  useEffect(() => {
    if (!live || newest === seen.current) return
    const t = setTimeout(() => {
      seen.current = newest
      void refresh(current.current, true)
      void loadStats()
    }, 400)
    return () => clearTimeout(t)
  }, [live, newest, refresh, loadStats])

  const more = async () => {
    setBusy(true)
    try {
      const next = await request<Page>(`${PATH}?limit=${PAGE}&before=${page?.list.at(-1)?.id ?? 0}&${query}`)
      if (query === current.current) setPage((p) => p && { ...p, list: [...p.list, ...next.list.filter((e) => e.id < (p.list.at(-1)?.id ?? Infinity))] })
    } catch (e) {
      toast.error(t`Couldn't load logs`, { desc: (e as Error).message })
    }
    setBusy(false)
  }
  // Mute a kind: entries differing only in numbers count as the same kind, e.g. changing IPs; existing ones are deleted too
  const mute = async (e: SysEvent) => {
    const like = blur(e.msg.replace(/[0-9]+/g, '#'))
    if (
      !(await confirm({
        title: t`Mute logs like this?`,
        desc: t`Logs like "${like}" will no longer be recorded, and existing ones will be deleted. You can unmute them in Muted.`,
        confirmText: t`Mute`,
      }))
    )
      return
    try {
      setMutes(await request<Mute[]>(`${PATH}/mutes`, 'POST', { source: e.source, msg: e.msg }))
      toast.ok(t`Muted`)
      void refresh(current.current, false)
      void loadStats()
    } catch (err) {
      toast.error(t`Couldn't mute`, { desc: (err as Error).message })
    }
  }
  const unmute = async (m: Mute) => {
    try {
      const list = await request<Mute[]>(`${PATH}/mutes`, 'DELETE', m)
      setMutes(list)
      if (!list.length) setShowMutes(false)
    } catch (err) {
      toast.error(t`Couldn't restore`, { desc: (err as Error).message })
    }
  }
  const clear = async () => {
    if (!(await confirm({ title: t`Clear all logs?`, desc: t`All events and the stats above will be deleted. This can't be undone.`, confirmText: t`Clear`, danger: true }))) return
    try {
      await request(PATH, 'DELETE')
      toast.ok(t`Logs cleared`)
      void refresh(current.current, false)
      void loadStats()
    } catch (e) {
      toast.error(t`Couldn't clear logs`, { desc: (e as Error).message })
    }
  }

  const filtered = q || level.length > 0 || source !== 'all' || actor !== 'all' || !!span
  const all = stats.days.reduce((a, d) => a + d.info + d.ok + d.warn + d.error, 0)
  const rows = page?.list ?? []
  const total = page?.total ?? 0
  /** Counts show a + when the log has more than was counted */
  const plus = page?.capped ? '+' : ''

  const phone = usePhone()
  return (
    <main className="page pb-16">
      <PageHead title={phone ? t`Logs` : t`System`} meta={phone ? t`Kept for 1 year · ${all.toLocaleString(locale)} entries` : undefined}>
        <Button icon={ICON.download} disabled={!total} onClick={() => (location.href = `${PATH}/export?tz=${encodeURIComponent(zone.get())}&${query}`)}>
          {t`Export`}
        </Button>
        {del && (
          <Button icon={ICON.trash} disabled={!all} onClick={() => void clear()}>
            {t`Clear`}
          </Button>
        )}
      </PageHead>
      <SystemTabs at="logs" />

      <Activity stats={stats} span={span} onPick={(s, l) => (setSpan(s), setLevel(l === 'all' ? [] : [l]))} />

      <section className="card mt-8">
        <CardTitle title={t`Events`} meta={filtered ? t`${total.toLocaleString(locale) + plus} matching` : undefined}>
          <label className="flex items-center gap-2.5 text-[13px] text-sub">
            {t`Live`}
            <Toggle on={live} onChange={setLive} label={t`Live updates`} />
          </label>
        </CardTitle>
        <div className="flex flex-wrap items-center gap-2.5 border-b border-edge px-5 py-3">
          <SearchInput value={q} onChange={setQ} placeholder={t`Search`} className="min-w-[200px] flex-1 sm:max-w-xs" />
          <MultiSegmented
            size="sm"
            label={t`Level`}
            value={level}
            onChange={setLevel}
            all={t`All`}
            options={[
              { id: 'info', name: t`Info` },
              { id: 'ok', name: t`Success` },
              { id: 'warn', name: t`Warning` },
              { id: 'error', name: t`Error` },
            ]}
          />
          <Select size="sm" label={t`Source`} value={source} onChange={setSource} className="w-32" options={[{ id: 'all', name: t`All sources` }, ...stats.sources]} />
          {stats.actors.length > 0 && (
            <Select
              size="sm"
              label={t`User@actor`}
              value={actor}
              onChange={setActor}
              className="w-32"
              options={[{ id: 'all', name: t`All users@actor` }, ...stats.actors, { id: '-', name: t`System` }]}
            />
          )}
          {mutes.length > 0 && (
            <Button size="sm" aria-pressed={showMutes} className={cn(showMutes && 'border-accent/40 bg-accent/10 text-accent')} onClick={() => setShowMutes(!showMutes)}>
              {t`Muted ${mutes.length}`}
            </Button>
          )}
          {span && (
            <span className="flex h-8 items-center gap-1 rounded-md bg-accent/10 pr-1 pl-2.5 text-[13px] text-accent">
              {span.label}
              <button type="button" aria-label={t`Clear time filter`} onClick={() => setSpan(null)} className="flex size-6 items-center justify-center rounded hover:bg-accent/15">
                <Icon d={ICON.x} size={12} stroke={2.4} />
              </button>
            </span>
          )}
          {filtered && (
            <Button size="sm" variant="ghost" onClick={() => (setQ(''), setLevel([]), setSource('all'), setActor('all'), setSpan(null))}>
              {t`Clear filters`}
            </Button>
          )}
        </div>

        {showMutes ? (
          <ol className="text-[13px]">
            {mutes.map((m) => (
              <li
                key={m.source + m.shape}
                className="grid items-center gap-x-5 border-t border-edge px-5 py-2.5 first:border-t-0 hover:bg-hover sm:grid-cols-[minmax(0,104px)_64px_minmax(0,1fr)_auto] grid-cols-[minmax(0,1fr)_auto]"
              >
                <span className="hidden text-xs text-mute sm:block">{t`Muted`}</span>
                <span className="hidden text-xs text-sub sm:block">{m.source}</span>
                <span className="min-w-0 break-words text-ink-2">{blur(m.shape)}</span>
                {edit && (
                  <Button size="sm" variant="ghost" onClick={() => void unmute(m)}>
                    {t`Unmute`}
                  </Button>
                )}
              </li>
            ))}
          </ol>
        ) : !page ? null : rows.length === 0 ? (
          <EmptyState icon={ICON.log} title={filtered ? t`No matching events` : t`No logs yet`} desc={filtered ? t`Try adjusting the filters.` : t`New system events appear here in real time.`} />
        ) : (
          <ol className="font-mono text-[12.5px]">
            {rows.map((e) => (
              <Row key={e.id} e={e} q={text} onMute={() => void mute(e)} />
            ))}
          </ol>
        )}
        {!showMutes && total > rows.length && rows.length > 0 && (
          <div className="border-t border-edge px-5 py-3 text-center">
            <Button size="sm" variant="ghost" loading={busy} onClick={() => void more()}>
              {t`Load more (${(total - rows.length).toLocaleString(locale) + plus} left)`}
            </Button>
          </div>
        )}
      </section>
    </main>
  )
}

type Mute = { source: string; shape: string }

/** Numbers in mute rules show as …, with runs like IPs and times shown as one */
const blur = (shape: string) => tidy(shape).replace(/#(?:[.:\-/]#)*/g, '…')

/* —— Activity chart: one row each for normal, warning and error, sharing one time axis —— */

const WEEKDAY = [t`Sun`, t`Mon`, t`Tue`, t`Wed`, t`Thu`, t`Fri`, t`Sat`]
const SLOT = 30 * MIN
const SIDE = 60 // Width of the labels and numbers on each side of the bars
const LANES = [
  { id: 'all', name: t`Normal`, color: 'bg-accent', height: 'h-9', count: (c: Counts) => c.info + c.ok },
  { id: 'warn', name: t`Warning`, color: 'bg-warn', height: 'h-6', count: (c: Counts) => c.warn },
  { id: 'error', name: t`Error`, color: 'bg-bad', height: 'h-6', count: (c: Counts) => c.error },
] as const
type Range = 'day' | 'month' | 'year'
const RANGE: Record<Range, string> = { day: t`24 hours`, month: t`30 days`, year: t`1 year` }
const RECENT: Record<Range, string> = { day: t`Past 24 hours`, month: t`Past 30 days`, year: t`Past year` }

/** A time span; tick is the axis label, minor ones are hidden on phones */
type Bucket = Span & { counts: Counts; tick?: string; minor?: boolean }

const plus = (a: Counts, b?: Counts): Counts => (b ? { info: a.info + b.info, ok: a.ok + b.ok, warn: a.warn + b.warn, error: a.error + b.error } : a)
const NONE: Counts = { info: 0, ok: 0, warn: 0, error: 0 }

function buckets(range: Range, { days, recent }: Stats): Bucket[] {
  if (range === 'day') {
    const by = new Map(recent.map((x) => [x.t, x]))
    const last = Math.floor(Date.now() / SLOT) * SLOT
    return Array.from({ length: 48 }, (_, i) => {
      const from = last - (47 - i) * SLOT
      const at = hm(from)
      return {
        from,
        to: from + SLOT,
        label: `${md(from)} ${at}–${hm(from + SLOT)}`,
        counts: plus(NONE, by.get(from)),
        tick: local(from).getUTCHours() % 4 === 0 && at.endsWith(':00') ? at : undefined,
        minor: local(from).getUTCHours() % 8 !== 0,
      }
    })
  }
  const by = new Map(days.map((d) => [d.day, d]))
  const today = dayStart(Date.now())
  if (range === 'month')
    return Array.from({ length: 30 }, (_, i) => {
      const from = addDays(today, i - 29)
      return { from, to: addDays(from, 1), label: `${md(from)} ${WEEKDAY[local(from).getUTCDay()]}`, counts: plus(NONE, by.get(from)), tick: i % 7 === 1 ? md(from) : undefined, minor: i % 14 === 1 }
    })
  const monday = addDays(today, -((local(today).getUTCDay() + 6) % 7))
  return Array.from({ length: 53 }, (_, i) => {
    const from = addDays(monday, (i - 52) * 7)
    const month = local(from).getUTCMonth()
    let counts = NONE
    for (let d = 0; d < 7; d++) counts = plus(counts, by.get(addDays(from, d)))
    return {
      from,
      to: addDays(from, 7),
      label: `${md(from)}–${md(addDays(from, 6))}`,
      counts,
      tick: month !== local(addDays(from, -7)).getUTCMonth() ? t`${month + 1}@month` : undefined,
      minor: month % 3 !== 2,
    }
  })
}

function Activity({ stats, span, onPick }: { stats: Stats; span: Span | null; onPick: (s: Span | null, level: 'all' | Level) => void }) {
  const [range, setRange] = useState<Range>('day')
  const [hover, setHover] = useState<number | null>(null)
  const list = buckets(range, stats)
  const picked = span ? list.findIndex((b) => b.from === span.from && b.to === span.to) : -1
  const focus = list[hover ?? picked]
  const pin = (((hover ?? 0) + 0.5) / list.length) * 100
  const shown = focus?.counts ?? list.reduce((a, b) => plus(a, b.counts), NONE)

  return (
    <section className="card mt-6">
      <CardTitle title={t`Activity`} meta={list[picked]?.label ?? RECENT[range]}>
        <Segmented size="sm" label={t`Time range`} value={range} onChange={(v) => (setRange(v), setHover(null))} options={(Object.keys(RANGE) as Range[]).map((id) => ({ id, name: RANGE[id] }))} />
      </CardTitle>
      <div className="px-5 pt-2 pb-2">
        <div
          className="relative"
          onPointerMove={(e) => {
            const box = e.currentTarget.getBoundingClientRect()
            const at = (e.clientX - box.left - SIDE) / (box.width - 2 * SIDE)
            setHover(at >= 0 && at < 1 ? Math.floor(at * list.length) : null)
          }}
          onPointerLeave={() => setHover(null)}
        >
          {LANES.map((lane) => {
            const most = Math.max(1, ...list.map((b) => lane.count(b.counts)))
            const total = lane.count(shown)
            return (
              <div key={lane.id} className="flex items-stretch gap-3 border-b border-edge">
                <span className={cn('flex shrink-0 items-center gap-2 text-xs text-sub', isEn ? 'w-18' : 'w-12')}>
                  <span className={cn('size-1.5 rounded-full', lane.color)} />
                  {lane.name}
                </span>
                <div className={cn('flex min-w-0 flex-1', lane.height)}>
                  {list.map((b, i) => {
                    const n = lane.count(b.counts)
                    return (
                      <button
                        key={b.from}
                        type="button"
                        disabled={!n}
                        aria-label={t`${b.label}: ${lane.name} ${n}`}
                        aria-pressed={picked === i}
                        onClick={() => (picked === i ? onPick(null, 'all') : onPick(b, lane.id))}
                        className={cn('flex min-w-0 flex-1 items-end px-px pt-1 transition-opacity disabled:pointer-events-none', picked >= 0 && picked !== i && i !== hover && 'opacity-35')}
                      >
                        {n > 0 && <span className={cn('mx-auto w-full max-w-5 rounded-t-[2px]', lane.color)} style={{ height: `max(3px, ${(n / most) * 100}%)` }} />}
                      </button>
                    )
                  })}
                </div>
                <span className={cn('flex w-12 shrink-0 items-center justify-end text-[13px] tabular-nums', total ? 'text-ink' : 'text-mute')}>{total.toLocaleString(locale)}</span>
              </div>
            )
          })}
          {/* Cursor line: aligned to the span under the mouse, crossing all three rows, with the time shown below */}
          {hover != null && focus && (
            <div className="pointer-events-none absolute inset-y-0 z-10" style={{ left: SIDE, right: SIDE }}>
              <span className="absolute inset-y-0 w-px -translate-x-1/2 bg-ink/70" style={{ left: `${pin}%` }} />
              <span
                className="absolute top-full mt-0.5 -translate-x-1/2 rounded bg-ink px-1.5 text-[11px] leading-[18px] font-medium whitespace-nowrap text-canvas"
                style={{ left: `clamp(4px, ${pin}%, calc(100% - 4px))` }}
              >
                {focus.label}
              </span>
            </div>
          )}
        </div>
        <div className="relative mx-15 h-5 text-[11px] text-mute">
          {list.map(
            (b, i) =>
              b.tick &&
              i / list.length < 0.96 && (
                <span key={b.from} className={cn('absolute top-1 whitespace-nowrap', b.minor && 'max-sm:hidden')} style={{ left: `${(i / list.length) * 100}%` }}>
                  {b.tick}
                </span>
              ),
          )}
        </div>
      </div>
    </section>
  )
}

function Row({ e, q, onMute }: { e: SysEvent; q: string; onMute: () => void }) {
  const lv = LEVEL[e.level]
  const fresh = Date.now() - e.t < 3000
  return (
    <li
      className={cn(
        'group grid items-baseline gap-x-5 gap-y-1 border-t border-edge px-5 py-2.5 first:border-t-0 hover:bg-hover sm:grid-cols-[104px_64px_64px_64px_minmax(0,1fr)_auto]',
        fresh && 'animate-fade-in bg-accent/[0.04]',
      )}
    >
      <span className="text-mute max-sm:order-last max-sm:text-[11px]">{mdhm(e.t)}</span>
      <span className={cn('hidden items-center gap-2 font-sans text-xs sm:flex', lv.cls)}>
        <span className={cn('size-1.5 rounded-full', lv.dot)} />
        {lv.label}
      </span>
      <span className="hidden font-sans text-xs text-sub sm:block">{e.source}</span>
      <span className="hidden truncate font-sans text-xs text-sub sm:block" title={e.actor ? t`User@actor` : undefined}>
        {e.actor}
      </span>
      <span className={cn('min-w-0 font-sans text-[13px] break-words', e.level === 'error' ? 'text-red-300' : e.level === 'warn' ? 'text-orange-300' : 'text-ink-2')}>
        <Highlight text={tidy(e.msg)} q={q} />
        {e.hint && <span className="mt-0.5 block text-xs leading-5 whitespace-pre-line text-sub">{e.hint}</span>}
      </span>
      <button type="button" onClick={onMute} className="hidden font-sans text-xs text-mute opacity-0 transition-opacity group-hover:opacity-100 hover:text-ink focus-visible:opacity-100 sm:block">
        {t`Mute`}
      </button>
    </li>
  )
}
