import { useEffect, useRef, useState } from 'react'
import { levelOf } from '../../api/access'
import { account } from '../../api/auth'
import { act, download, home, loadHome, poolFolder, type Entry } from '../../api/files'
import { lengthOf, listKind, type Filter, type Found, type FoundPage, type Sort } from '../../api/kindFiles'
import { sharing } from '../../api/sharing'
import { kindName, type Listed } from '../../api/usage'
import type { Layout } from '../../api/types'
import { DataTable, type Column } from '../../components/DataTable'
import { FileThumb } from '../../components/FileIcon'
import { Checkbox } from '../../components/form'
import { ICON } from '../../components/icons'
import { Menu, Popover, type MenuItem } from '../../components/overlay'
import { PathPicker } from '../../components/PathPicker'
import { Button, EmptyState, IconButton, Spinner } from '../../components/ui'
import { cn } from '../../lib/cn'
import { isTouch } from '../../lib/device'
import { bytes, ymdhm } from '../../lib/format'
import { t } from '../../lib/i18n'
import { navigate } from '../../lib/router'
import { showPreview } from '../../lib/previews'
import { useStore } from '../../lib/store'
import { toast } from '../../lib/toast'
import { spaceLink } from './localPools'
import { BackLink, PoolSelect, usePicked } from './SpacePage'
import { fileLink, folderLink, parentOf } from './SpaceParts'

const FUNNEL = 'M4 5h16l-6.2 7.4V19l-3.6-2v-4.6z'
const NONE: Filter = { exts: [], min: 0, age: '' }
const BIG = [100e6, 1e9, 10e9]
const SMALL = [1e6, 10e6, 100e6]
const AGES = [
  { id: '', name: t`Any time` },
  { id: 'week', name: t`Last 7 days` },
  { id: 'month', name: t`Last 30 days` },
  { id: 'year', name: t`Last year` },
  { id: 'old', name: t`Over a year ago` },
] as const

const entry = (f: Found): Entry => ({ path: f.path, name: f.name, dir: false, size: f.size, items: 0, modified: f.modified, shared: false, starred: false })
const extOf = (name: string) => (name.includes('.') ? name.split('.').pop()!.toUpperCase() : '—')

/** 0:42, 12:05, 1:03:20 */
const clock = (ms: number) => {
  const s = Math.round(ms / 1000)
  const two = (n: number) => String(n).padStart(2, '0')
  return s >= 3600 ? `${Math.floor(s / 3600)}:${two(Math.floor(s / 60) % 60)}:${two(s % 60)}` : `${Math.floor(s / 60)}:${two(s % 60)}`
}

function Length({ f, className, empty }: { f: Found; className?: string; empty?: string }) {
  const [ms, setMs] = useState(0)
  useEffect(() => {
    let live = true
    lengthOf(f).then(
      (n) => live && setMs(n),
      () => {},
    )
    return () => void (live = false)
  }, [f])
  return ms ? <span className={className}>{clock(ms)}</span> : empty ? <span className="text-[13px] text-mute">{empty}</span> : null
}

function Chips<T extends string | number>({ title, options, on, onPick }: { title: string; options: { id: T; name: string }[]; on: (id: T) => boolean; onPick: (id: T) => void }) {
  return (
    <div>
      <div className="mb-2 text-xs text-sub">{title}</div>
      <div className="flex flex-wrap gap-1.5">
        {options.map((o) => (
          <button
            key={o.id}
            type="button"
            aria-pressed={on(o.id)}
            onClick={() => onPick(o.id)}
            className={cn('h-7 rounded-md border px-2.5 text-xs transition-colors', on(o.id) ? 'border-accent/55 bg-accent/10 text-ink' : 'border-edge text-sub hover:border-dash hover:text-ink')}
          >
            {o.name}
          </button>
        ))}
      </div>
    </div>
  )
}

/** Page numbers with the first, the last and those around the current one; 0 stands for a gap */
function around(page: number, last: number) {
  const list = [...new Set([1, page - 1, page, page + 1, last])].filter((n) => n >= 1 && n <= last).sort((a, b) => a - b)
  return list.flatMap((n, i) => (i && n - list[i - 1] > 1 ? [0, n] : [n]))
}

/** All files of one kind on the local pools. Address #/nas?tab=pools&view=video */
export function KindPage({ layout, kind }: { layout: Layout; kind: Listed }) {
  const { pools, picked, shown } = usePicked(layout)
  const level = levelOf(useStore(account), 'files')
  const vols = useStore(sharing)?.volumes ?? []
  useStore(home) // where the files on the system drive start
  useEffect(() => void (home.get() || loadHome()), [])
  const [filter, setFilter] = useState(NONE)
  const [sort, setSort] = useState<{ by: Sort; desc: boolean }>({ by: 'size', desc: true })
  const [page, setPage] = useState(0)
  const [data, setData] = useState<FoundPage | null>(null)
  const [failed, setFailed] = useState('')
  const [tick, setTick] = useState(0)
  const [sel, setSel] = useState<Map<string, Found>>(new Map())
  const [moving, setMoving] = useState<Found[] | null>(null)
  const [open, setOpen] = useState(false)
  const funnel = useRef<HTMLSpanElement>(null)
  const top = useRef<HTMLDivElement>(null)
  const roots = shown.map((p) => p.mount)
  const key = roots.join('|')

  // a different list starts on its first page with nothing selected
  const restart = () => (setPage(0), setSel(new Map()))
  const was = useRef(`${kind}${key}`)
  if (was.current !== `${kind}${key}`) {
    was.current = `${kind}${key}`
    restart()
  }
  useEffect(() => setFilter(NONE), [kind])
  useEffect(() => {
    if (!key) return
    let live = true
    listKind(kind, key.split('|'), filter, sort.by, sort.desc, page).then(
      (d) => live && (setData(d), setFailed(''), page > 0 && page * d.per >= d.total && setPage(Math.max(0, Math.ceil(d.total / d.per) - 1))),
      (e: Error) => live && setFailed(e.message),
    )
    return () => void (live = false)
  }, [kind, key, filter, sort, page, tick])
  // the list of files follows changes after a few seconds
  const later = useRef(0)
  useEffect(() => () => clearTimeout(later.current), [])
  const soon = () => {
    clearTimeout(later.current)
    later.current = window.setTimeout(() => setTick((n) => n + 1), 7000)
  }

  const gone = (list: Found[]) => {
    const paths = new Set(list.map((f) => f.path))
    const size = list.reduce((a, f) => a + f.size, 0)
    setData((d) => d && { ...d, total: d.total - list.length, bytes: d.bytes - size, items: d.items.filter((f) => !paths.has(f.path)) })
    setSel(new Map())
    soon()
  }
  const move = async (list: Found[], to: string) => {
    const r = await act<{ later: boolean }>('move', { paths: list.map((f) => f.path), path: to })
    if (!r) return
    if (r.later) toast(t`Moving…`, { desc: t`Running in the background. See progress in Tasks` })
    else toast.ok(t`Moved ${list.length} items`)
    setSel(new Map())
    soon()
  }
  const remove = async (list: Found[]) => {
    const r = await act<{ ids: string[]; later: boolean }>('trash', { paths: list.map((f) => f.path) })
    if (!r) return
    if (r.later) toast(t`Still in progress`, { desc: t`Continuing in the background. You can check on it in Tasks.` })
    else
      toast(t`Moved to Trash`, {
        desc: t`${list.length} items · Deleted automatically after 30 days`,
        action: { label: t`Undo`, onClick: () => void act('restore', { ids: r.ids }).then(soon) },
      })
    gone(list)
  }

  const items = data?.items ?? []
  const toggle = (f: Found) =>
    setSel((s) => {
      const n = new Map(s)
      if (!n.delete(f.path)) n.set(f.path, f)
      return n
    })
  const all = items.length > 0 && items.every((f) => sel.has(f.path))
  const some = items.some((f) => sel.has(f.path))
  const picks = [...sel.values()]
  const poolOf = (path: string) => [...pools].sort((a, b) => b.mount.length - a.mount.length).find((p) => path.startsWith(p.mount === '/' ? '/' : `${p.mount}/`))
  const where = (f: Found) => {
    const p = poolOf(f.path)
    const dir = parentOf(f.path)
    const base = p ? poolFolder(p) : ''
    return { pool: p?.name ?? '', dir: (base !== '/' && (dir === base || dir.startsWith(`${base}/`)) ? dir.slice(base.length) : dir).replace(/^\//, '') }
  }
  const by = (id: Sort) => ({ dir: sort.by === id ? (sort.desc ? ('desc' as const) : ('asc' as const)) : null, onClick: () => (setSort({ by: id, desc: sort.by === id ? !sort.desc : id !== 'name' }), setPage(0)) })
  const menu = (f: Found): MenuItem[] => [
    { label: t`Open`, icon: ICON.eye, safe: true, onSelect: () => showPreview(entry(f)) },
    { label: t`Show in folder`, icon: ICON.folder, safe: true, onSelect: () => navigate(fileLink(f.path)) },
    { label: t`Download`, icon: ICON.download, safe: true, onSelect: () => download([entry(f)]) },
    ...(level >= 2 ? [{ label: t`Move`, icon: ICON.external, onSelect: () => setMoving([f]) }] : []),
    ...(level >= 3 ? [{ divider: true as const }, { label: t`Move to Trash`, icon: ICON.trash, danger: true, onSelect: () => void remove([f]) }] : []),
  ]

  const seen = kind === 'video' || kind === 'image'
  const columns: Column<Found>[] = [
    {
      key: 'pick',
      header: <Checkbox label={t`Select all`} checked={all} indeterminate={some && !all} onChange={() => setSel((s) => (all ? new Map([...s].filter(([p]) => !items.some((f) => f.path === p))) : new Map([...s, ...items.map((f) => [f.path, f] as const)])))} />,
      width: '20px',
      cell: (f) => <Checkbox label={t`Select ${f.name}`} checked={sel.has(f.path)} onChange={() => toggle(f)} />,
    },
    {
      key: 'name',
      header: t`Name`,
      width: 'minmax(0,2fr)',
      sort: by('name'),
      cell: (f) => (
        <span className="flex min-w-0 items-center gap-3.5">
          <span className={cn('relative shrink-0 overflow-hidden rounded-md', kind === 'video' ? 'h-12 w-[84px] bg-tint/[0.05]' : seen ? 'size-12 bg-tint/[0.05]' : 'size-8')}>
            <FileThumb key={f.path} e={entry(f)} live small />
            {kind === 'video' && <Length f={f} className="absolute right-1 bottom-1 rounded bg-black/65 px-1 text-[10px] leading-4 text-white tabular-nums" />}
          </span>
          <span className="min-w-0">
            <span className="block truncate text-sm" title={f.name}>
              {f.name}
            </span>
            <span className="mt-0.5 block truncate text-xs text-mute sm:hidden">{[bytes(f.size), where(f).pool].filter(Boolean).join(' · ')}</span>
          </span>
        </span>
      ),
    },
    ...(kind === 'audio' ? [{ key: 'length', header: t`Length`, width: '72px', align: 'right' as const, show: 'md' as const, cell: (f: Found) => <Length f={f} empty="—" className="text-[13px] text-sub tabular-nums" /> }] : []),
    ...(kind === 'doc' || kind === 'zip' || kind === 'disc' ? [{ key: 'ext', header: t`Format@file`, width: '72px', show: 'md' as const, cell: (f: Found) => <span className="text-[13px] text-sub">{extOf(f.name)}</span> }] : []),
    {
      key: 'where',
      header: t`Location@storage`,
      width: 'minmax(0,1.3fr)',
      show: 'sm',
      cell: (f) => {
        const w = where(f)
        return (
          <a href={folderLink(parentOf(f.path))} title={t`Open folder`} onClick={(e) => e.stopPropagation()} className="group/dir min-w-0">
            <span className="block truncate text-[13px] group-hover/dir:underline">{w.pool}</span>
            {w.dir && <span className="mt-0.5 block truncate text-xs text-mute">{w.dir}</span>}
          </a>
        )
      },
    },
    { key: 'date', header: t`Modified`, width: '128px', show: 'lg', sort: by('date'), cell: (f) => <span className="text-[13px] whitespace-nowrap text-sub tabular-nums">{ymdhm(f.modified)}</span> },
    { key: 'size', header: t`Size`, width: '76px', align: 'right', show: 'sm', sort: by('size'), cell: (f) => <span className="text-[13px] whitespace-nowrap tabular-nums">{bytes(f.size)}</span> },
    { key: 'more', header: '', width: '32px', align: 'right', show: 'sm', cell: (f) => <Menu label={t`More actions for ${f.name}`} items={menu(f)} /> },
  ]

  const change = (f: Partial<Filter>) => (setFilter((x) => ({ ...x, ...f })), restart())
  const filtered = !!(filter.exts.length || filter.min || filter.age)
  const last = data ? Math.max(1, Math.ceil(data.total / data.per)) : 1
  const turn = (n: number) => {
    setPage(n)
    top.current?.scrollIntoView({ block: 'start' })
  }
  return (
    <>
      <div ref={top} className="scroll-mt-16 pt-1 md:pt-8">
        <BackLink href={spaceLink('space', picked)}>{t`Storage details`}</BackLink>
        <div className="mt-1 flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
          <div>
            <h1 className="text-[28px] font-semibold tracking-tight">{kindName(kind)}</h1>
            <p className="mt-0.5 h-5 text-[13px] text-sub tabular-nums">{data && t`${data.total.toLocaleString()} files · ${bytes(data.bytes)}`}</p>
          </div>
          <div className="flex items-center gap-2">
            <PoolSelect view={kind} pools={pools} value={picked} />
            <span ref={funnel} className="relative">
              <IconButton label={t`Filter`} d={FUNNEL} onClick={() => setOpen(!open)} className="border border-edge" />
              {filtered && <span className="pointer-events-none absolute -top-0.5 -right-0.5 size-2 rounded-full bg-accent" />}
            </span>
            <Popover open={open} onClose={() => setOpen(false)} anchor={funnel} width={320}>
              <div className="space-y-4 p-3">
                <Chips
                  title={t`Format@file`}
                  options={(data?.formats ?? []).slice(0, 12).map((f) => ({ id: f.ext, name: `${f.ext.toUpperCase() || '—'} ${f.files.toLocaleString()}` }))}
                  on={(x) => filter.exts.includes(x)}
                  onPick={(x) => change({ exts: filter.exts.includes(x) ? filter.exts.filter((e) => e !== x) : [...filter.exts, x] })}
                />
                <Chips
                  title={t`Size`}
                  options={[{ id: 0, name: t`Any size` }, ...(kind === 'video' || kind === 'zip' || kind === 'disc' ? BIG : SMALL).map((n) => ({ id: n, name: t`Over ${bytes(n)}` }))]}
                  on={(x) => filter.min === x}
                  onPick={(min) => change({ min })}
                />
                <Chips title={t`Modified`} options={[...AGES]} on={(x) => filter.age === x} onPick={(age) => change({ age })} />
                {filtered && (
                  <Button size="sm" className="w-full" onClick={() => change(NONE)}>
                    {t`Clear filters`}
                  </Button>
                )}
              </div>
            </Popover>
          </div>
        </div>
      </div>

      <section className="card mt-5 overflow-hidden">
        {data ? (
          <DataTable
            columns={columns}
            rows={items}
            rowKey={(f) => f.path}
            onRowClick={(f) => (isTouch() && sel.size ? toggle(f) : showPreview(entry(f)))}
            rowMenu={menu}
            selected={(f) => sel.has(f.path)}
            gap="gap-x-4 lg:gap-x-6"
            empty={<EmptyState title={filtered ? t`No files match` : t`No files yet`} />}
          />
        ) : (
          <div className="flex justify-center py-24 text-sm text-sub">{failed || <Spinner />}</div>
        )}
        {data && data.total > 0 && (
          <div className="flex h-14 items-center justify-between gap-3 border-t border-edge px-5 text-[13px] text-sub tabular-nums">
            <span>{`${(page * data.per + 1).toLocaleString()}–${Math.min(data.total, (page + 1) * data.per).toLocaleString()} / ${data.total.toLocaleString()}`}</span>
            {last > 1 && (
              <nav aria-label={t`Pages`} className="flex items-center gap-0.5">
                <IconButton label={t`Previous page`} d={ICON.arrowLeft} size="sm" disabled={page === 0} onClick={() => turn(page - 1)} />
                {around(page + 1, last).map((n, i) =>
                  n ? (
                    <button
                      key={n}
                      type="button"
                      aria-current={n === page + 1 ? 'page' : undefined}
                      onClick={() => turn(n - 1)}
                      className={cn('h-8 min-w-8 rounded-md px-2 transition-colors', n === page + 1 ? 'bg-tint/[0.08] text-ink' : 'hover:bg-tint/[0.05] hover:text-ink max-sm:hidden')}
                    >
                      {n}
                    </button>
                  ) : (
                    <span key={`gap${i}`} className="w-5 text-center max-sm:hidden">
                      …
                    </span>
                  ),
                )}
                <IconButton label={t`Next page`} d={ICON.chevronRight} size="sm" disabled={page + 1 >= last} onClick={() => turn(page + 1)} />
              </nav>
            )}
          </div>
        )}
      </section>

      {picks.length > 0 && (
        <div className="fixed inset-x-0 bottom-[calc(1.5rem+var(--dock,0px))] z-30 flex justify-center px-4">
          <div className="panel flex max-w-full animate-toast-in items-center gap-1 overflow-x-auto py-1.5 pr-1.5 pl-4 [scrollbar-width:none] [&>*]:shrink-0">
            <span className="mr-2 text-[13px] whitespace-nowrap tabular-nums">{t`${picks.length} selected · ${bytes(picks.reduce((a, f) => a + f.size, 0))}`}</span>
            {level >= 2 && (
              <Button size="sm" variant="ghost" icon={ICON.external} onClick={() => setMoving(picks)}>
                {t`Move`}
              </Button>
            )}
            <Button size="sm" variant="ghost" icon={ICON.download} onClick={() => download(picks.map(entry))}>
              {t`Download`}
            </Button>
            {level >= 3 && (
              <Button size="sm" variant="ghost" icon={ICON.trash} className="text-red-300 hover:bg-bad/15 hover:text-red-300" onClick={() => void remove(picks)}>
                {t`Delete`}
              </Button>
            )}
            <IconButton label={t`Deselect`} d={ICON.close} size="sm" onClick={() => setSel(new Map())} />
          </div>
        </div>
      )}
      <PathPicker vols={vols} open={!!moving} title={t`Move to`} value={moving?.[0] && parentOf(moving[0].path)} onClose={() => setMoving(null)} onPick={(to) => moving && void move(moving, to)} />
    </>
  )
}
