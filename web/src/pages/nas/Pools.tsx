import { useEdit } from '../../api/access'
import { useState, type ReactNode } from 'react'
import { useSpace } from '../../api/space'
import { addParts, useKinds, withEmpty, type Part } from '../../api/usage'
import { volumes } from '../../api/live'
import { loadMounts, NET_KINDS, netMounts, type NetMount } from '../../api/mounts'
import { poolBusy } from '../../api/pools'
import type { Layout, Pool, Volume } from '../../api/types'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Menu, useContextMenu, type MenuItem } from '../../components/overlay'
import { Badge, Button, Dot } from '../../components/ui'
import { usePoll } from '../../lib/hooks'
import { cn } from '../../lib/cn'
import { t } from '../../lib/i18n'
import { copyText } from '../../lib/copy'
import { bytes, disk as size } from '../../lib/format'
import { navigate } from '../../lib/router'
import { useStore } from '../../lib/store'
import { AddMountDialog } from './AddMountDialog'
import { CreatePoolDialog } from './CreatePoolDialog'
import { mountItems, netStatus, netKind } from './mountUtils'
import { NetPage } from './NetPage'
import { PickDiskDialog } from './PickDiskDialog'
import { poolItems, ready } from './poolActions'
import { PoolPage } from './PoolPage'
import { bySize, capacity, localPools, onUsb, partLink, poolParts, share, spaceLink } from './localPools'
import { barTone, fsName, isFull, poolInfo, TONE_TEXT, type DiskPick } from './poolUtils'
import { UsageBar } from './UsageBar'

/** The three largest parts, with everything else as one; the details page has them all */
function largest(parts: Part[]): Part[] {
  const all = bySize(parts)
  if (all.length <= 4) return all
  const rest = all.slice(3)
  return [...all.slice(0, 3), { id: 'rest', label: t`${rest.length} more types`, n: rest.reduce((a, x) => a + x.n, 0), cls: 'bg-rest', hex: 'var(--color-rest)' }]
}

/** When page is given a storage pool id, the whole page shows that storage pool */
export function Pools({ layout, page }: { layout: Layout; page?: string }) {
  const { pools, disks } = layout
  const mounts = useStore(netMounts)
  usePoll(loadMounts, 20_000)
  const [mounting, setMounting] = useState<NetMount | 'new' | null>(null)
  // Not mounted here (such as written into the system by hand): display only
  const net = useStore(volumes)?.filter((v) => v.network && !mounts.some((m) => m.mount === v.id)) ?? []
  const busy = useStore(poolBusy)
  const kinds = useKinds()
  const { report } = useSpace()
  const [creating, setCreating] = useState(false)
  const [picking, setPicking] = useState<DiskPick>(null)
  const edit = useEdit()

  const doing = (p: Pool) => p.doing || busy[p.id]
  const opened = pools.find((p) => p.id === page)
  const hurt = pools.filter((p) => p.degraded).length
  const off = pools.filter((p) => !p.mount && !doing(p)).length
  const weak = disks.filter((d) => d.smart?.warn).length
  const itemsOf = (p: Pool): MenuItem[] => [...poolItems(p, !!(p.doing || busy[p.id]), setPicking)]
  const netItems = (v: Volume): MenuItem[] => [{ label: t`Copy mount path`, icon: ICON.copy, onSelect: () => copyText(v.id, t`Path copied`) }]

  const dialogs = (
    <>
      {creating && <CreatePoolDialog layout={layout} onClose={() => setCreating(false)} />}
      {picking && <PickDiskDialog state={picking} disks={disks} onClose={() => setPicking(null)} />}
    </>
  )
  const openMount = mounts.find((m) => m.id === page)
  const openNet = net.find((v) => v.id === page)
  const look = (id: string) => navigate(`#/nas?tab=pools&pool=${encodeURIComponent(id)}`)
  if (openMount || openNet) return <NetPage m={openMount} v={openNet} items={openNet ? netItems(openNet) : []} />
  if (opened)
    return (
      <>
        <PoolPage
          pool={{ ...opened, doing: doing(opened) }}
          pools={pools}
          disks={disks}
          items={itemsOf(opened)}
          onSpare={async () => (await ready()) && setPicking({ pool: opened, mode: 'spare' })}
          onReplace={async () => (await ready()) && setPicking({ pool: opened, mode: 'replace' })}
        />
        {dialogs}
      </>
    )

  const local = localPools(layout)
  const usb = pools.filter((p) => onUsb(p, disks))
  const cap = capacity(local)
  const each = local.map((p) => poolParts(p, kinds, report?.roots))
  const parts = largest(addParts(each))
  const open = (p: Pool) => look(p.id)
  const trouble = [hurt && t`${hurt} pools degraded`, off && t`${off} not mounted`, weak && t`${weak} drives need attention`].filter(Boolean).join(t`, @clause`)

  const poolRow = (p: Pool): Row => {
    const { health } = poolInfo(
      p,
      disks.filter((d) => p.disks.includes(d.id)),
      p.doing || busy[p.id],
    )
    return {
      id: p.id,
      name: p.name,
      tone: health.tone,
      status: health.text,
      // Only a green dot when normal; the reason is written only when abnormal
      note: health.tone === 'ok' ? undefined : <span className={TONE_TEXT[health.tone]}>{health.text}</span>,
      badge: (
        <>
          {p.enc && <Icon d={ICON.lock} size={12} stroke={1.9} className="shrink-0 text-mute" />}
          {p.kept && <Badge>{t`System`}</Badge>}
        </>
      ),
      type: fsName(p),
      used: p.mount ? p.used : null,
      total: p.mount ? p.used + p.free : p.size,
      items: itemsOf(p),
      open: () => open(p),
    }
  }
  const netRows: Row[] = [
    ...mounts.map((m): Row => {
      const st = netStatus(m)
      const known = m.status === 'on' && m.total > 0
      return {
        id: m.id,
        name: m.name,
        tone: st.tone,
        status: st.text,
        note: m.status === 'on' ? undefined : <span className={m.status === 'error' ? 'text-red-300' : undefined}>{st.text}</span>,
        type: NET_KINDS[m.kind].name,
        used: known ? m.used : null,
        total: known ? m.total : null,
        unit: m.kind,
        items: mountItems(m, () => setMounting(m)),
        open: () => look(m.id),
      }
    }),
    ...net.map((v): Row => ({
      id: v.id,
      name: v.name,
      tone: v.online ? 'ok' : 'bad',
      status: v.online ? t`Connected` : t`Offline`,
      note: v.online ? undefined : <span className="text-red-300">{t`Offline`}</span>,
      type: netKind(v),
      used: v.online ? v.used : null,
      total: v.online ? v.used + v.free : null,
      items: netItems(v),
      open: () => look(v.id),
    })),
  ]

  return (
    <div className="space-y-8">
      <section className="card card-pad">
        <div className="flex items-center justify-between gap-3">
          <h2 className="text-[13px] text-sub">{t`Local storage`}</h2>
          <a href={spaceLink('space')} className="-mr-1 inline-flex items-center gap-0.5 text-[13px] text-sub transition-colors hover:text-ink">
            {t`Details`}
            <Icon d={ICON.chevronRight} size={14} stroke={1.8} />
          </a>
        </div>
        <div className="mt-2 flex flex-wrap items-baseline justify-between gap-x-6 gap-y-1">
          <p className="text-[28px] leading-tight font-light tracking-tight tabular-nums">
            {size(cap.free)} <span className="text-[15px] font-normal tracking-normal text-sub">{t`free`}</span>
          </p>
          <p className="text-[13px] text-sub tabular-nums">{t`${size(cap.used)} used / ${size(cap.total)} total`}</p>
        </div>
        {trouble && <p className="mt-1 text-[13px] text-orange-300">{trouble}</p>}
        <div className="mt-4">
          <UsageBar thick segs={parts.length ? parts : cap.used ? [{ label: t`Used`, n: cap.used, cls: barTone(cap.used, cap.total) }] : []} cap={cap.total} />
        </div>
        {!kinds && cap.used > 0 && (
          // Keeps the room of the four parts until they are counted, so the page doesn't jump
          <div aria-hidden="true" className="mt-4 flex flex-wrap gap-x-6 gap-y-2 text-[13px]">
            {[0, 1, 2, 3].map((i) => (
              <span key={i} className="h-[1.5em] w-28" />
            ))}
          </div>
        )}
        {parts.length > 0 && (
          <ul className="mt-4 flex flex-wrap gap-x-6 gap-y-2 text-[13px]">
            {withEmpty(parts, 4).map((x) => {
              const href = x.id === 'rest' ? spaceLink('space') : partLink(x.id, local, each)
              const inner = (
                <>
                  <span className={cn('size-2 shrink-0 rounded-full', x.cls)} />
                  <span className="text-sub transition-colors group-hover:text-ink">{x.label}</span>
                  <span className={cn('tabular-nums', !x.n && 'text-sub')}>{!x.n ? '0 GB' : x.n < 1e9 ? bytes(Math.round(x.n)) : size(x.n)}</span>
                </>
              )
              const row = 'group flex items-center gap-2 whitespace-nowrap'
              return (
                <li key={x.id}>
                  {href ? (
                    <a href={href} className={row}>
                      {inner}
                    </a>
                  ) : (
                    <span className={row}>{inner}</span>
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </section>

      <Group title={t`Local storage pools`} action={edit && { name: t`Add`, run: async () => setCreating(await ready()) }}>
        <Cards rows={local.map(poolRow)} empty={t`No storage pools yet.`} />
      </Group>

      <Group title={t`Network storage`} action={edit && { name: t`Mount`, run: async () => (await ready()) && setMounting('new') }}>
        <Cards rows={netRows} empty={t`No network storage yet.`} />
      </Group>

      {/* Pools on USB drives in a group of their own: they come and go, and are ejected rather than deleted */}
      {usb.length > 0 && (
        <Group title={t`External storage`}>
          <Cards rows={usb.map(poolRow)} />
        </Group>
      )}

      <AddMountDialog open={!!mounting} edit={mounting === 'new' ? null : mounting} onClose={() => setMounting(null)} />
      {dialogs}
    </div>
  )
}

/** One storage; used and total are empty when not known, unit is the network storage type for sizes */
type Row = {
  id: string
  name: string
  tone: 'ok' | 'warn' | 'bad' | 'accent' | 'mute'
  status: string
  note?: ReactNode
  badge?: ReactNode
  type: string
  used: number | null
  total: number | null
  unit?: string
  items: MenuItem[]
  open: () => void
}

function Group({ title, action, children }: { title: string; action?: false | { name: string; run: () => void }; children: ReactNode }) {
  return (
    <section>
      <div className="mb-3 flex h-8 items-center justify-between gap-3">
        <h2 className="text-[15px] font-medium tracking-tight">{title}</h2>
        {action && (
          <Button size="sm" icon={ICON.plus} onClick={action.run}>
            {action.name}
          </Button>
        )}
      </div>
      {children}
    </section>
  )
}

/** One card per storage, as wide as a third of the page at most */
function Cards({ rows, empty }: { rows: Row[]; empty?: string }) {
  const { show, menu } = useContextMenu()
  if (!rows.length) return <p className="card px-5 py-10 text-center text-[13px] text-sub">{empty}</p>
  return (
    <ul className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3 lg:gap-4">
      {rows.map((r) => (
        <li
          key={r.id}
          tabIndex={0}
          onClick={r.open}
          onKeyDown={(e) => e.key === 'Enter' && e.target === e.currentTarget && r.open()}
          onContextMenu={(e) => show(e, r.items)}
          className="card card-pad flex min-w-0 cursor-pointer flex-col transition-colors hover:border-dash hover:bg-hover/40"
        >
          <StorageCard row={r} />
        </li>
      ))}
      {menu}
    </ul>
  )
}

function StorageCard({ row: r }: { row: Row }) {
  const known = r.used != null && !!r.total
  const full = known && isFull(r.used!, r.total!)
  return (
    <>
      <div className="flex items-start gap-2.5">
        <span className="flex h-5 shrink-0 items-center">
          <Dot tone={r.tone === 'ok' && full ? 'warn' : r.tone} />
          <span className="sr-only">{r.status}</span>
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm leading-5 font-medium">
            <span className="min-w-0 wrap-anywhere">{r.name}</span>
            {r.badge}
          </span>
          <span className="mt-0.5 block text-xs text-sub">{r.type}</span>
        </span>
        <span className="-my-1.5 -mr-2 shrink-0">
          <Menu label={t`More actions for ${r.name}`} items={r.items} />
        </span>
      </div>
      {r.note && <p className="mt-2 text-[13px] wrap-anywhere text-sub">{r.note}</p>}
      {known ? (
        <div className="mt-auto pt-3">
          <p className="mb-2 flex items-baseline justify-between gap-3 text-[13px] tabular-nums">
            <span>
              {size(r.used!, r.unit)} <span className="text-sub">/ {size(r.total!, r.unit)}</span>
            </span>
            <span className={full ? 'text-orange-300' : 'text-sub'}>{share(r.used!, r.total!)}</span>
          </p>
          <UsageBar segs={[{ label: t`Used`, n: r.used!, cls: barTone(r.used!, r.total!) }]} cap={r.total!} kind={r.unit} />
        </div>
      ) : (
        !!r.total && <p className="mt-2 text-[13px] text-sub tabular-nums">{t`${size(r.total, r.unit)} total`}</p>
      )}
    </>
  )
}
