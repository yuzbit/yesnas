import { menuFor, usePageLevel } from '../../api/access'
import { attempt, request } from '../../lib/http'
import { toast } from '../../lib/toast'
import { confirm } from '../../lib/confirm'
import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react'
import { Place } from '../../api/place'
import { act, home, loadHome, poolFolder, type Home } from '../../api/files'
import { rescan, useSpace, type Dupe, type Growth, type Root } from '../../api/space'
import { leftText } from '../../api/tasks'
import { poolBusy } from '../../api/pools'
import { useStore } from '../../lib/store'
import type { Disk, Pool } from '../../api/types'
import { kindHex, kindName, partsOf, useKinds, withEmpty } from '../../api/usage'
import { Amount } from '../../components/Amount'
import { Columns, Donut, Ring } from '../../components/charts'
import { Segmented } from '../../components/form'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Menu, type MenuItem } from '../../components/overlay'
import { Button, Dot, Knock, Spinner } from '../../components/ui'
import { cn } from '../../lib/cn'
import { locale, t } from '../../lib/i18n'
import { copyText } from '../../lib/copy'
import { bytes, disk, diskUsed, mdhm } from '../../lib/format'
import { navigate, useQueryParam } from '../../lib/router'
import { DriveShape } from './DriveShape'
import { removeSpare } from './poolActions'
import { byBay, diskTone, fsName, isHot, levelDesc, modelOf, poolInfo, rateText, slotOf, slowSlot, TONE_TEXT } from './poolUtils'
import { Explorer, fileLink, folderLink, inside, ItemList, MOST, stale } from './SpaceParts'
import { Snapshots } from './Snapshots'

const LISTS = { files: t`Large files`, old: t`Unchanged for over a year`, dupes: t`Duplicate files`, installers: t`Old installers`, partial: t`Incomplete downloads`, junk: t`System junk` } as const
type List = keyof typeof LISTS
const GREY = 'var(--color-grey)'

/** Page for one pool: an at-a-glance overview and charts on top, usage breakdown, disks and status below. Address #/nas?tab=pools&pool=<id> */
export function PoolPage({ pool: p, pools, disks, items, onSpare, onReplace }: { pool: Pool; pools: Pool[]; disks: Disk[]; items: MenuItem[]; onSpare: () => void; onReplace: () => void }) {
  const { report: r, busy } = useSpace()
  useStore(home) // "Browse files" on the system disk needs to know the files folder
  useEffect(() => void (home.get() || loadHome()), [])
  const dir = useQueryParam('dir')
  const list = useQueryParam('list') as List | null
  const ds = disks.filter((d) => p.disks.includes(d.id)).sort(byBay)
  const { health, pct, sizes } = poolInfo(p, ds, p.doing)
  const roots = r?.roots ?? []
  const scanned = roots.find((x) => x.path === p.mount)
  // The space scan is kept until the next one, so its totals can be old (a pool that filled up since); take used and free from the live
  // pool, so the breakdown agrees with the cards above it, and what the scan hasn't seen yet shows as Other
  const root = scanned && { ...scanned, used: p.used, free: p.free }
  // Scan again when the pool has changed a lot since the last scan
  const asked = useRef('')
  useEffect(() => {
    if (!scanned || busy || asked.current === p.id) return
    if (Math.abs(p.used - scanned.used) > Math.max(2 ** 30, scanned.used * 0.05)) {
      asked.current = p.id
      void rescan()
    }
  }, [scanned, busy, p.id, p.used])
  const go = (more: Record<string, string> = {}, id = p.id) => navigate(`#/nas?${new URLSearchParams({ tab: 'pools', pool: id, ...more })}`)
  const local = pools.filter((x) => x.mount || x.id === p.id)
  // With many disks the disk card takes a full row with four columns; otherwise the space breakdown on the left gets stretched tall with empty space below
  const wide = ds.length > WIDE
  const hw = <HardwareCard pool={p} ds={ds} disks={disks} sizes={sizes} wide={wide} onSpare={onSpare} onReplace={onReplace} />
  // Common actions are buttons, the rest go in the menu; snapshots are further down this page, so no link is needed
  const named = (x: MenuItem): x is Extract<MenuItem, { label: string }> => 'label' in x
  const usable = menuFor(items, usePageLevel())
  const shown = usable.filter(named).filter((x) => SHOWN.includes(x.label))
  const rest = items.filter((x) => !named(x) || (!SHOWN.includes(x.label) && x.label !== t`Manage snapshots`))
  const meta = [t(p.level), levelDesc(p.level, p.width || p.disks.length), fsName(p), p.enc && t`Encrypted`].filter(Boolean).join(' · ')

  return (
    <>
      <div className="pt-1 md:pt-8">
        <a href="#/nas?tab=pools" className="-ml-1 inline-flex h-8 items-center gap-1 text-[13px] text-sub transition-colors hover:text-ink max-md:hidden">
          <Icon d={ICON.arrowLeft} size={14} stroke={1.8} />
          {t`Storage pools`}
        </a>
        <div className="mt-1 flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
          <div className="min-w-0">
            <h1 className="flex items-center gap-3 text-[28px] font-semibold tracking-tight">
              {p.name}
              <span className={cn('flex items-center gap-1.5 text-[13px] font-normal', TONE_TEXT[health.tone])}>
                <Dot tone={health.tone} />
                {health.text}
                {p.action && !p.doing && leftText(p) && <span className="tabular-nums">{`· ${leftText(p)}`}</span>}
              </span>
            </h1>
            <p className="mt-1 text-[13px] text-sub">{meta}</p>
          </div>
          <div className="flex items-center gap-2">
            {p.mount && (
              <Button size="sm" icon={ICON.folder} onClick={() => navigate(folderLink(poolFolder(p)))}>
                {t`Browse files`}
              </Button>
            )}
            {shown.map((x) => (
              <Button key={x.label} size="sm" icon={x.icon} disabled={x.disabled} title={x.hint || undefined} onClick={x.onSelect}>
                {x.label}
              </Button>
            ))}
            <Menu label={t`More actions for ${p.name}`} items={rest} />
          </div>
        </div>
        {/* A degraded array says plainly how to get back to safety, with the one button that does it */}
        {p.degraded && !p.action && p.array && (
          <div className="mt-6 flex flex-wrap items-center gap-x-6 gap-y-3 rounded-lg border border-red-500/25 bg-red-500/[0.07] px-5 py-4">
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium text-red-300">{t`Replace the failed drive`}</p>
              <ol className="mt-1.5 list-decimal space-y-0.5 pl-4 text-[13px] leading-5 text-sub">
                <li>{t`Plug in an empty drive of ${disk(p.need)} or larger.`}</li>
                <li>{t`Click Replace drive and choose it. Rebuilding starts on its own, and files stay available meanwhile.`}</li>
              </ol>
            </div>
            <Button size="sm" variant="danger" icon={ICON.disk} onClick={onReplace}>
              {t`Replace drive`}
            </Button>
          </div>
        )}
        {p.action && p.why && (
          <p className="mt-2 text-xs text-sub">
            {p.why}
            {p.doing && leftText(p) ? ` · ${leftText(p)}` : t`.`}
          </p>
        )}
      </div>

      {p.mount && (
        <div className="mt-8 grid grid-cols-2 gap-3 md:gap-4 md:grid-cols-3">
          <Kpi
            title={t`Used`}
            sub={t`${disk(p.used + p.free)} total`}
            side={
              <Ring pct={pct} color={pct >= 90 ? 'var(--color-orange-300)' : 'var(--color-accent)'} size={58}>
                <span className="text-sm tabular-nums">{Math.round(pct)}%</span>
              </Ring>
            }
          >
            <Amount text={diskUsed(p.used)} />
          </Kpi>
          <Kpi title={t`Free@space`} sub={full(root?.growth.find((g) => g.days === 30))}>
            <Amount text={disk(p.free)} />
          </Kpi>
          <GrowthKpi root={root} />
        </div>
      )}

      {p.mount && !root && (
        <div className="mt-6 flex items-center justify-center gap-3 rounded-xl border border-edge py-16 text-sm text-sub">
          <Spinner /> {t`Calculating space…`}
        </div>
      )}
      {root && r ? <Analysis root={root} roots={roots} report={r} busy={busy} dir={dir} list={list} go={go} hw={hw} wide={wide} /> : <div className="mt-4">{hw}</div>}

      {p.fs === 'btrfs' && !p.system && (
        <div className="mt-4">
          <Snapshots key={p.id} pools={local} only={p.id} />
        </div>
      )}
    </>
  )
}

const SHOWN = [t`Test speed`, t`Scrub`]

export const Card = ({ title, aside, className, children }: { title: string; aside?: ReactNode; className?: string; children: ReactNode }) => (
  <section className={cn('card card-pad min-w-0', className)}>
    <h3 className="mb-4 flex items-center justify-between gap-3 text-[13px] font-medium text-sub">
      {title}
      {aside && <span className="text-xs font-normal">{aside}</span>}
    </h3>
    {children}
  </section>
)

/** Titles, numbers and notes of the three cards line up: the title row is as tall as the toggle on the right, and the ring on the left matches the number plus note */
export const Kpi = ({ title, aside, side, sub, children, className }: { title: string; aside?: ReactNode; side?: ReactNode; sub: ReactNode; children: ReactNode; className?: string }) => (
  <section className={cn('card card-pad min-w-0', className)}>
    <h3 className="mb-2 flex h-5 items-center justify-between gap-2 text-xs whitespace-nowrap text-sub">
      {title}
      {aside}
    </h3>
    <div className="flex items-center gap-4">
      {side}
      <div className="min-w-0">
        <div className="text-[32px] leading-none font-light whitespace-nowrap tabular-nums">{children}</div>
        <div className="mt-2.5 truncate text-xs text-sub">{sub}</div>
      </div>
    </div>
  </section>
)

function avgTemp(ds: Disk[]) {
  const ts = ds.filter((d) => d.temp)
  return ts.length ? t`Avg ${Math.round(ts.reduce((a, d) => a + d.temp, 0) / ts.length)}°C` : ''
}

/** How long the space lasts at the recent rate */
function full(g?: Growth) {
  if (!g || !g.left || g.left >= 3650) return g && g.total > 0 ? t`Full in 10+ years` : t`Barely growing lately`
  return t`Full in ${g.left < 60 ? t`${g.left} days` : g.left < 730 ? t`about ${Math.round(g.left / 30)} months` : t`about ${Math.round(g.left / 365)} years`} at the 30-day rate`
}

function GrowthKpi({ root }: { root?: Root }) {
  const [days, setDays] = useState('30')
  const g = root?.growth.find((x) => String(x.days) === days)
  return (
    <Kpi
      title={t`Growth`}
      className="max-md:col-span-2"
      aside={
        root && root.growth.length > 1 && <Segmented size="sm" label={t`Period`} value={days} onChange={setDays} options={root.growth.map((x) => ({ id: String(x.days), name: t`${x.days} days` }))} />
      }
      sub={g ? story(g) : t`Calculating…`}
    >
      {g ? (
        <>
          {g.total > 0 ? '+' : g.total < 0 ? '−' : ''}
          <Amount text={disk(Math.abs(g.total))} />
        </>
      ) : (
        '—'
      )}
    </Kpi>
  )
}

/** One sentence saying where the growth is */
function story(g: Growth) {
  const [a, b] = g.sources
  if (g.total <= 0 || !a) return g.total < 0 ? t`Down this much in the last ${g.days} days` : t`Almost no change in the last ${g.days} days`
  const main = b && a.bytes < g.total * 0.6 ? t`${kindName(a.kind)} and ${kindName(b.kind)}` : kindName(a.kind)
  return g.exact ? t`Mostly ${main}` : t`Estimated, mostly ${main}`
}

type Report = NonNullable<ReturnType<typeof useSpace>['report']>

/** Space analysis: breakdown, monthly growth, age, then the usage details below */
function Analysis({
  root,
  roots,
  report: r,
  busy,
  dir,
  list,
  go,
  hw,
  wide,
}: {
  root: Root
  roots: Root[]
  report: Report
  busy: boolean
  dir: string | null
  list: List | null
  go: (more?: Record<string, string>) => void
  hw: ReactNode
  wide: boolean
}) {
  const [lit, setLit] = useState(-1) // Highlight the ring chart and legend together
  const others = roots.filter((x) => x !== root && inside(x.path, root.path)).map((x) => x.path)
  const mine = (p?: string) => !!p && inside(p, root.path) && !others.some((o) => inside(p, o) || p === o)
  const folders = (r.folders ?? []).filter((x) => mine(x.path))
  const files = (r.files ?? []).filter((x) => mine(x.path))
  const dupes = r.dupes.filter((d) => mine(d.paths[0]))
  const old = stale(folders, files)
  const groups = root.clean ?? []
  const open = (p: string) => go({ dir: p })
  // The suggested cleanup item that was opened is listed in the card instead of jumping to the usage details
  const peek = useQueryParam('clean') as List | null
  // Kept in the address: after opening a file in Files and coming back, the same level and scroll position are restored
  const setPeek = (k: List | null) => go({ ...(dir && { dir }), ...(list && { list }), ...(k && { clean: k }) })
  // The item being cleaned shows a spinner instead of its button
  const [cleaning, setCleaning] = useState('')
  const clean = async (label: string, act: (spin: () => void) => Promise<void>) => {
    try {
      await act(() => setCleaning(label))
    } finally {
      setCleaning('')
    }
  }

  // Breakdown: colors per type, tiny ones merged into Other
  const counted = useKinds()
  // with little stored, the main kinds still empty are listed at 0 so the legend keeps its shape; the ring skips them
  const counts = partsOf(counted?.[root.path], root.kinds, root.used).sort((a, b) => b.n - a.n)
  const slices = [...withEmpty(counts, 5).map((s) => ({ label: s.label, n: s.n, color: s.hex })), { label: t`Free@space`, n: root.free, color: FREE }]
  const cap = root.used + root.free
  // Monthly growth: the largest types drawn separately, the rest merged into Other
  const months = monthsOf(root)
  const kinds = topKinds(root, 4)
  const stacks = months.map(([m, k]) => ({
    label: new Date(+m.slice(0, 4), +m.slice(5) - 1).toLocaleString(locale, { month: 'short' }),
    parts: [
      ...kinds.map((x) => ({ label: kindName(x), n: k[x] ?? 0, color: kindHex(x) })),
      { label: t`Other`, n: Object.entries(k).reduce((a, [x, n]) => a + (kinds.includes(x) ? 0 : n), 0), color: GREY },
    ],
  }))
  const added = months.reduce((a, [, k]) => a + Object.values(k).reduce((x, n) => x + n, 0), 0)
  // Sizes are shown in GB; under 10 MB both the axis and the total read 0 GB, so treat it as no growth
  const grew = added >= 10 * 2 ** 20
  // Suggested cleanup: list every item, showing "—" for empty ones so it is clear what was checked; click to list the files
  // Empty trash: only delete what is in this pool and keep other pools' trash
  const emptyTrash = async (spin: () => void) => {
    if (!(await confirm({ title: t`Empty the Trash on ${root.name}?`, desc: t`Files in the Trash will be permanently deleted. This can't be undone.`, confirmText: t`Empty`, danger: true }))) return
    spin()
    const h = await request<Home>('/api/v1/files/home').catch(() => null)
    const ids = (h?.trash ?? []).filter((e) => e.id && e.at && mine(e.at)).map((e) => e.id!)
    if (!ids.length) {
      toast.ok(t`Trash is already empty`)
      void rescan()
      return
    }
    const done = await act<{ later: boolean }>('purge', { ids })
    if (done) {
      toast.ok(done.later ? t`Emptying Trash…` : t`Trash emptied`, { desc: t`${ids.length} items` })
      void rescan()
    }
  }
  const group = (k: (typeof groups)[number]['kind']) => groups.find((g) => g.kind === k)
  const tip = (k: string) => (root.system ? (r.tips.find((x) => x.kind === k)?.bytes ?? 0) : 0)
  const cleanable: { label: string; n: number; count?: number; list?: List; href?: string; act?: (spin: () => void) => Promise<void> }[] = [
    { label: LISTS.old, n: old.reduce((a, x) => a + x.bytes, 0), count: old.length, list: 'old' as const },
    { label: t`Trash`, n: root.kinds.trash ?? 0, act: emptyTrash },
    ...(['partial', 'installers', 'junk'] as const).map((k) => ({ label: LISTS[k], n: group(k)?.bytes ?? 0, count: group(k)?.count, list: k })),
    // Containers and logs are on the system disk
    ...(root.system
      ? [
          { label: t`Unused container images`, n: tip('images'), act: cleanImages },
          { label: t`Container build cache`, n: tip('builds'), act: cleanBuilds },
          { label: t`System log`, n: tip('logs'), act: cleanLogs },
        ]
      : []),
    ...(root.kinds.snaps ? [{ label: t`Snapshots`, n: root.kinds.snaps }] : []),
  ]
  const cleanTotal = cleanable.reduce((a, x) => a + x.n, 0)

  const main = () => {
    if (list && LISTS[list])
      return (
        <>
          <Back name={LISTS[list]} onBack={() => go()} />
          {list === 'dupes' ? (
            dupes.map((d) => <DupeRow key={d.paths[0]} {...d} />)
          ) : (
            <ItemList list={list === 'files' ? files : list === 'old' ? old : (groups.find((g) => g.kind === list)?.items ?? [])} total={root.used} onOpen={open} max={MOST} />
          )}
        </>
      )
    return <Explorer root={root} dir={dir && mine(dir) ? dir : root.path} folders={folders} files={files} onOpen={(x) => go(x === root.path ? {} : { dir: x })} />
  }

  return (
    <>
      <div className={cn('mt-4 grid gap-4', !wide && 'md:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]')}>
        {/* When the right side is taller, center the ring and legend in the remaining height */}
        <Card title={t`Space breakdown`} aside={busy && <Spinner />} className="@container flex flex-col">
          {/* Ring and legend side by side so the card is not much taller than the disk card next to it; the ring goes on top when narrow */}
          <div className="flex flex-1 flex-col items-center justify-center gap-6 @[22rem]:flex-row @[22rem]:gap-7">
            <Donut size={148} slices={slices} total={cap} active={lit} onActive={setLit} center={<span className="text-lg font-light tabular-nums">{disk(root.used)}</span>} sub={t`Used`} />
            <ul className={cn('w-full min-w-0 flex-1 space-y-2', wide && 'max-w-md')}>
              {slices.map((s, i) => (
                <li
                  key={s.label}
                  onMouseEnter={() => setLit(i)}
                  onMouseLeave={() => setLit(-1)}
                  className={cn('flex items-center gap-2.5 text-xs transition-opacity', s.color === FREE && 'border-t border-edge pt-2', lit >= 0 && lit !== i && 'opacity-45')}
                >
                  <span className={cn('size-2 shrink-0 rounded-full', s.color === FREE && 'ring-1 ring-dash')} style={{ background: s.color }} />
                  <span className="min-w-0 flex-1 truncate text-sub">{s.label}</span>
                  <span className={cn('tabular-nums', !s.n && 'text-sub')}>{!s.n ? '0 GB' : s.n < 1e9 ? bytes(Math.round(s.n)) : disk(s.n)}</span>
                  <span className="w-9 text-right text-mute tabular-nums">{cap ? Math.round((s.n / cap) * 100) : 0}%</span>
                </li>
              ))}
            </ul>
          </div>
        </Card>
        {hw}
      </div>

      <div className="mt-4 grid gap-4 md:grid-cols-[minmax(0,7fr)_minmax(0,5fr)]">
        <Card title={t`Added in the last 12 months`} aside={grew && <span className="tabular-nums">{t`${disk(added)} total`}</span>} className="flex flex-col">
          {/* The chart fills the remaining height so its bottom lines up with the card on the right */}
          {grew ? (
            <div className="mt-2 min-h-[200px] flex-1">
              <Columns data={stacks} format={(n) => disk(n)} fill />
            </div>
          ) : (
            <p className="py-16 text-center text-sm text-sub">{t`No new files in the past year`}</p>
          )}
          {grew && (
            <div className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-[11px] text-sub">
              {stacks[0].parts.map((x) => (
                <span key={x.label} className="flex items-center gap-1.5">
                  <span className="size-2 rounded-full" style={{ background: x.color }} />
                  {x.label}
                </span>
              ))}
            </div>
          )}
        </Card>
        {/* Clicking an item opens one level deeper in the card, like the usage details; clicking a file opens it */}
        <Card title={t`Suggested cleanup`} aside={cleanTotal > 0 && <span className="tabular-nums">{t`${bytes(cleanTotal)} total`}</span>} className="flex flex-col">
          {/* Height follows the list; one level down the list stays (hidden) to hold the height, so the layout stays still when switching and returning from a file */}
          <div className="relative">
            {peek && (
              <div className="absolute inset-0 flex flex-col">
                <Back name={LISTS[peek]} onBack={() => setPeek(null)} />
                <div data-keep="space-clean" className="-mr-3 min-h-0 flex-1 overflow-y-auto pr-3">
                  {peek === 'dupes' ? (
                    dupes.map((d) => <DupeRow key={d.paths[0]} {...d} />)
                  ) : (
                    <ItemList list={peek === 'old' ? old : (groups.find((g) => g.kind === peek)?.items ?? [])} total={root.used} onOpen={open} />
                  )}
                </div>
              </div>
            )}
            <ul className={cn('-mx-2', peek && 'invisible')}>
              {cleanable.map((x) => {
                const body = (
                  <>
                    <span className="min-w-0 flex-1 truncate text-sub">{x.label}</span>
                    {x.n > 0 && x.count != null && <span className="text-xs text-mute tabular-nums">{t`${x.count} items`}</span>}
                    <span className={cn('w-20 text-right tabular-nums', !x.n && 'text-mute')}>{x.n ? bytes(x.n) : '—'}</span>
                    {x.act && x.n > 0 ? (
                      cleaning === x.label ? (
                        <span className="flex w-9 shrink-0 justify-end">
                          <Spinner />
                        </span>
                      ) : (
                        <button
                          type="button"
                          disabled={!!cleaning}
                          onClick={() => void clean(x.label, x.act!)}
                          className="-my-1 w-9 shrink-0 text-right whitespace-nowrap text-xs text-accent hover:underline disabled:opacity-40"
                        >
                          {t`Clean`}
                        </button>
                      )
                    ) : (
                      <span className={cn('w-9 shrink-0 text-right text-mute', !((x.list || x.href) && x.n) && 'invisible')}>›</span>
                    )}
                  </>
                )
                const row = 'flex w-full items-center gap-3 rounded-md px-2 py-2 text-left text-[13px] transition-colors hover:bg-tint/[0.04]'
                return (
                  <li key={x.label}>
                    {x.n > 0 && x.list ? (
                      <button type="button" onClick={() => setPeek(x.list!)} className={row}>
                        {body}
                      </button>
                    ) : x.n > 0 && x.href ? (
                      <a href={x.href} className={row}>
                        {body}
                      </a>
                    ) : (
                      <div className="flex items-center gap-3 px-2 py-2 text-[13px]">{body}</div>
                    )}
                  </li>
                )
              })}
            </ul>
          </div>
        </Card>
      </div>

      <div className="mt-4 grid gap-4 md:grid-cols-[minmax(0,7fr)_minmax(0,5fr)]">
        <Card title={t`Usage details`} className={cn(!files.length && 'md:col-span-2')}>
          {main()}
        </Card>
        {files.length > 0 && (
          <Card title={t`Large files`} aside={<span className="tabular-nums">{t`${files.length} items`}</span>}>
            <div>
              <ItemList list={files} total={root.used} onOpen={open} max={MOST} />
            </div>
          </Card>
        )}
      </div>
    </>
  )
}

const FREE = 'var(--color-free)'

// Container build cache and system logs are not individual files, so clean them directly, then recount
async function cleanBuilds(spin: () => void) {
  if (
    !(await confirm({
      title: t`Clean up container build cache?`,
      desc: t`Intermediate layers left from image builds will be deleted, so the next build may be slower. Containers, images and data aren't affected.`,
      confirmText: t`Clean up`,
    }))
  )
    return
  spin()
  const r = await attempt(request<{ freed: number }>('/api/v1/docker/builds/prune', 'POST', {}), '')
  if (!r) return
  toast.ok(t`Cleanup complete`, { desc: r.freed ? t`Freed ${bytes(r.freed)}` : t`No cache to clean up` })
  void rescan()
}

async function cleanImages(spin: () => void) {
  if (
    !(await confirm({
      title: t`Clean up unused container images?`,
      desc: t`Images not used by any container will be deleted. You can pull them again when needed. Containers and data aren't affected.`,
      confirmText: t`Clean up`,
    }))
  )
    return
  spin()
  const r = await attempt(request<{ freed: number }>('/api/v1/images/prune', 'POST', {}), '')
  if (!r) return
  toast.ok(t`Cleanup complete`, { desc: r.freed ? t`Freed ${bytes(r.freed)}` : t`No images to clean up` })
  void rescan()
}

async function cleanLogs(spin: () => void) {
  if (!(await confirm({ title: t`Clean up system logs?`, desc: t`Only the latest 500 MB of system logs are kept. Older logs will be deleted and can't be viewed later.`, confirmText: t`Clean up` })))
    return
  spin()
  if ((await attempt(request('/api/v1/system/logs-clean', 'POST', {}), t`Cleanup complete`)) !== null) void rescan()
}
// With more disks than this, the disk card takes a full row
const WIDE = 8
/** The last 12 months, oldest first, including months with no growth */
function monthsOf(root: Root): [string, Record<string, number>][] {
  const out: [string, Record<string, number>][] = []
  const d = new Date()
  for (let i = 11; i >= 0; i--) {
    const x = new Date(d.getFullYear(), d.getMonth() - i, 1)
    const m = `${x.getFullYear()}-${String(x.getMonth() + 1).padStart(2, '0')}`
    out.push([m, root.months?.[m] ?? {}])
  }
  return out
}

function topKinds(root: Root, n: number) {
  const sum: Record<string, number> = {}
  for (const k of Object.values(root.months ?? {})) for (const [x, b] of Object.entries(k)) sum[x] = (sum[x] ?? 0) + b
  return Object.keys(sum)
    .filter((x) => x !== 'file')
    .sort((a, b) => sum[b] - sum[a])
    .slice(0, n)
}

/* —— Disks and status —— */

const speed = (n?: number) => (n ? `${Math.round(n)} MB/s` : '—')
const LINK = 'shrink-0 text-sub transition-colors hover:text-ink'

function HardwareCard({ pool: p, ds, disks, sizes, wide, onSpare, onReplace }: { pool: Pool; ds: Disk[]; disks: Disk[]; sizes: string; wide: boolean; onSpare: () => void; onReplace: () => void }) {
  const spare = disks.find((d) => d.id === p.spare)
  const weak = ds.filter((d) => d.smart?.warn)
  const slow = ds.filter(slowSlot)
  const healthy = ds.every((d) => d.smart) && !weak.length && !p.degraded
  // A degraded array says how many of its drives are gone, instead of looking whole
  const missing = p.degraded ? (p.width ? Math.max(0, p.width - ds.length) : 1) : 0
  // a place for each drive the array lost, so it's clear one is gone and what to do
  const gone = Array.from({ length: missing }, (_, i) => (
    <button
      key={`gone-${i}`}
      type="button"
      onClick={onReplace}
      disabled={!!p.action}
      className="flex min-w-0 items-center gap-3 rounded-lg border border-dashed border-red-500/40 bg-red-500/[0.05] px-3 py-2.5 text-left transition-colors hover:bg-red-500/[0.08] disabled:cursor-default"
    >
      <Icon d={ICON.alert} size={18} stroke={1.8} className="shrink-0 text-red-300" />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[13px] text-red-300">{t`Missing drive`}</span>
        <span className="block truncate text-xs text-sub">{p.action ? t`Rebuilding onto the new drive` : t`Failed or removed. Click to replace it`}</span>
      </span>
    </button>
  ))
  // With many disks the models do not fit in one row, so use a two-column list with one disk per row
  const rows = ds.length >= 4
  const scrub = p.info?.scrub
  // While testing speed the read and write cells show dots; when done, scroll here and flash the new numbers
  const doing = useStore(poolBusy)[p.id]
  const benching = doing === t`Testing speed…`
  const [flash, setFlash] = useState(false)
  const was = useRef(false)
  const speedRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (was.current && !benching && p.info?.read) {
      speedRef.current?.scrollIntoView({ behavior: 'smooth', block: 'center' })
      setFlash(true)
      const timer = setTimeout(() => setFlash(false), 1600)
      was.current = benching
      return () => clearTimeout(timer)
    }
    was.current = benching
  }, [benching, p.info?.read])
  const stats: { k: string; v: ReactNode; sub?: string; mono?: boolean; bad?: boolean; speed?: boolean }[] = [
    { k: t`Read`, v: benching ? <Knock /> : speed(p.info?.read), mono: true, speed: true },
    { k: t`Write`, v: benching ? <Knock /> : speed(p.info?.write), mono: true, speed: true },
    {
      k: t`Snapshots`,
      v:
        p.fs === 'btrfs' && !p.system ? (
          <button type="button" onClick={() => document.getElementById('pool-snaps')?.scrollIntoView({ behavior: 'smooth' })} className="text-accent hover:underline">
            {t`View`}
          </button>
        ) : (
          t`Not supported`
        ),
    },
    {
      k: t`Scrub`,
      v: p.info?.scrubbing ? t`In progress` : !scrub ? t`Never scrubbed` : p.info!.scrubOk ? t`No errors` : t`Errors found`,
      sub: scrub ? mdhm(scrub) : t`Monthly recommended`,
      bad: !!scrub && !p.info!.scrubOk && !p.info!.scrubbing,
    },
  ]
  return (
    <Card
      title={[t`Drives and status`, sizes, missing > 0 ? t`${missing} missing@drives` : p.degraded && t`Degraded`, avgTemp(ds), healthy && t`All healthy`].filter(Boolean).join(' · ')}
      aside={
        <a href={`#/nas?tab=disks&pool=${encodeURIComponent(p.id)}`} className="transition-colors hover:text-ink">
          {t`Manage ›`}
        </a>
      }
    >
      {rows ? (
        <div className={cn('grid gap-2 sm:grid-cols-2', wide && 'lg:grid-cols-4')}>
          {ds.map((d) => (
            <a
              key={d.id}
              href={`#/nas?tab=disks&disk=${d.id}`}
              title={`${modelOf(d)} · ${[slotOf(d), d.iface].filter(Boolean).join(' · ')}`}
              className="flex min-w-0 items-center gap-3 rounded-lg bg-tint/[0.03] px-3 py-2.5 transition-colors hover:bg-tint/[0.06]"
            >
              <DriveShape kind={d.kind} tone={diskTone(d)} id={d.id} className="size-5 shrink-0 text-sub" />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[13px] text-ink">{modelOf(d)}</span>
                <span className="block truncate text-xs text-sub">
                  {d.bay || slotOf(d)} · <span className="font-mono">{disk(d.size)}</span>
                </span>
              </span>
              <span className={cn('shrink-0 font-mono text-xs', isHot(d) ? 'text-orange-300' : 'text-sub')}>{d.temp ? `${d.temp}°C` : '—'}</span>
            </a>
          ))}
          {gone}
        </div>
      ) : (
        <div style={{ '--n': ds.length + missing } as CSSProperties} className="grid grid-cols-[repeat(var(--n),minmax(0,1fr))] gap-2">
          {ds.map((d) => (
            <a
              key={d.id}
              href={`#/nas?tab=disks&disk=${d.id}`}
              title={`${modelOf(d)} · ${[slotOf(d), d.iface].filter(Boolean).join(' · ')}`}
              className="min-w-0 rounded-lg bg-tint/[0.03] px-3 py-2.5 transition-colors hover:bg-tint/[0.06]"
            >
              <span className="flex items-center justify-between gap-2">
                <DriveShape kind={d.kind} tone={diskTone(d)} id={d.id} className="size-5 text-sub" />
                <span className={cn('font-mono text-xs', isHot(d) ? 'text-orange-300' : 'text-sub')}>{d.temp ? `${d.temp}°C` : '—'}</span>
              </span>
              <span className="mt-2 block truncate text-[13px] text-ink">{modelOf(d)}</span>
              <span className="block truncate text-xs text-sub">
                {d.bay || slotOf(d)} · <span className="font-mono">{disk(d.size)}</span>
              </span>
            </a>
          ))}
          {gone}
        </div>
      )}
      {weak.length > 0 && <p className="mt-2.5 text-xs text-orange-300">{weak.map((d) => t`${d.bay} health ${d.smart!.score}`).join(t`, @clause`)}</p>}
      {slow.length > 0 && (
        <p className="mt-2.5 text-xs text-orange-300">
          {t`Slot speed limited for ${slow.map((d) => d.bay).join(t`, `)} (${rateText(slow[0])})`}
          {ds.length > slow.length ? t`, slowing down the whole pool` : ''}
        </p>
      )}
      <dl className="mt-5 grid grid-cols-2 gap-x-6 gap-y-3 text-[13px] sm:grid-cols-3">
        {stats.map((x) => (
          <div key={x.k} ref={x.k === t`Read` ? speedRef : undefined} className={cn('min-w-0', x.speed && '-mx-1.5 rounded-md px-1.5', x.speed && flash && 'animate-[flash_1.6s_ease-out]')}>
            <dt className="text-xs text-sub">{x.k}</dt>
            {/* The note gets its own line so longer text does not push the value out */}
            <dd className={cn('mt-0.5 truncate', x.mono && 'font-mono text-xs', x.bad ? 'text-red-300' : 'text-ink')}>{x.v}</dd>
            {x.sub && (
              <dd title={x.sub} className="truncate text-[11px] text-mute">
                {x.sub}
              </dd>
            )}
          </div>
        ))}
        {!p.system && (
          <div className="min-w-0">
            <dt className="text-xs text-sub">{t`Hot spare`}</dt>
            <dd className="mt-0.5 flex min-w-0 items-baseline gap-2">
              {spare ? (
                <a href={`#/nas?tab=disks&disk=${spare.id}`} className="min-w-0 truncate hover:underline">
                  {slotOf(spare)}
                </a>
              ) : (
                <span className="text-mute">{p.array ? t`Not set up` : t`Not supported`}</span>
              )}
              {p.array && !p.action && (
                <button type="button" onClick={onSpare} className={LINK}>
                  {spare ? t`Change@replace` : t`Set up`}
                </button>
              )}
              {spare && !p.action && (
                <button type="button" onClick={() => removeSpare(p)} className={LINK}>
                  {t`Remove`}
                </button>
              )}
            </dd>
          </div>
        )}
        {p.mount && (
          <div className="min-w-0">
            <dt className="text-xs text-sub">{t`Mount point`}</dt>
            <dd className="mt-0.5">
              <button type="button" title={t`Click to copy`} onClick={() => copyText(p.mount, t`Path copied`)} className="text-left font-mono text-xs break-all transition-colors hover:text-accent">
                {p.mount}
              </button>
            </dd>
          </div>
        )}
      </dl>
    </Card>
  )
}

/* —— Cleanup —— */

const Back = ({ name, onBack }: { name: string; onBack: () => void }) => (
  <button type="button" onClick={onBack} className="-ml-1 flex h-9 items-center gap-1.5 text-[13px] text-sub transition-colors hover:text-ink">
    <Icon d={ICON.arrowLeft} size={14} stroke={1.8} />
    {name}
  </button>
)

const DupeRow = ({ size, paths }: Dupe) => (
  <section className="border-b border-tint/[0.06] py-4 last:border-0">
    <div className="flex items-baseline justify-between gap-4 text-sm">
      <span className="truncate">{paths[0].slice(paths[0].lastIndexOf('/') + 1)}</span>
      <span className="shrink-0 text-xs text-sub tabular-nums">
        {bytes(size)} × {paths.length}
      </span>
    </div>
    {paths.map((p) => (
      <a key={p} href={fileLink(p)} className="mt-1.5 block truncate text-xs text-mute transition-colors hover:text-ink">
        <Place path={p} />
      </a>
    ))}
  </section>
)
