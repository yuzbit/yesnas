import { useEdit } from '../../api/access'
import { Place, place } from '../../api/place'
import { useEffect, useRef, useState } from 'react'
import { aclSummary, change, loadUsage, usage, type Share, type ShareUsage, type Sharing } from '../../api/sharing'
import { DataTable, type Column } from '../../components/DataTable'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Menu, Popover, type MenuItem } from '../../components/overlay'
import { SearchInput } from '../../components/form'
import { Button, CardTitle, Dot, EmptyState } from '../../components/ui'
import { usePoll } from '../../lib/hooks'
import { cn } from '../../lib/cn'
import { bytes, rate } from '../../lib/format'
import { useStore } from '../../lib/store'
import { confirm } from '../../lib/confirm'
import { t } from '../../lib/i18n'
import { copyAddress, davAddress, nfsAddress, smbAddress } from './Access'
import { ShareDialog } from './ShareDialog'

/** Shares written by hand in smb.conf are listed too, view-only */
type Row = Share & { manual?: boolean }
const manualRow = (m: { name: string; path: string }): Row => ({ ...m, id: `manual-${m.name}`, manual: true, proto: ['SMB'], hosts: [], acl: [], recycle: false, size: 0, known: false, gone: false })

/** One access method; click to copy the address */
function Proto({ name, address, off }: { name: string; address: string; off: boolean }) {
  const box = 'inline-flex h-6 items-center rounded-md px-2 text-xs'
  if (off || !address)
    return (
      <span title={off ? t`${name} is turned off` : t`Storage pool not mounted`} className={cn(box, 'bg-field text-mute line-through')}>
        {name}
      </span>
    )
  return (
    <button
      type="button"
      title={t`Copy ${address}`}
      onClick={(e) => {
        e.stopPropagation()
        copyAddress(address)
      }}
      className={cn(box, 'bg-field text-ink-2 transition-colors hover:bg-track hover:text-ink')}
    >
      {name}
    </button>
  )
}

/** Online count; click to see who and where they connect from */
function Online({ u, users }: { u: ShareUsage; users: Sharing['users'] }) {
  const [open, setOpen] = useState(false)
  const anchor = useRef<HTMLSpanElement>(null)
  if (!u.people.length) return <span className="text-[13px] text-mute">{t`None`}</span>
  return (
    <span ref={anchor} className="inline-flex" onClick={(e) => e.stopPropagation()}>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="-mx-2 flex h-8 items-center gap-2 rounded-md px-2 text-[13px] whitespace-nowrap tabular-nums transition-colors hover:bg-tint/[0.06]"
      >
        <Dot tone="ok" />
        {t`${u.people.length} people`}
      </button>
      <Popover open={open} onClose={() => setOpen(false)} anchor={anchor} align="start" width={260}>
        <ul className="px-2.5 py-1">
          {u.people.map((p) => (
            <li key={p.name + p.ip} className="py-1.5">
              <div className="flex items-center justify-between gap-3 text-[13px]">
                <span className="truncate">{p.name ? (users.find((x) => x.name.toLowerCase() === p.name.toLowerCase())?.name ?? p.name) : t`A device`}</span>
                <span className="shrink-0 text-xs text-sub">{p.proto.join(t`, `)}</span>
              </div>
              <div className="mt-0.5 font-mono text-[11px] break-all text-mute">{p.ip.join('  ')}</div>
            </li>
          ))}
        </ul>
      </Popover>
    </span>
  )
}

const FLOW = 'grid w-full grid-cols-[14px_minmax(0,1fr)_72px] items-center gap-x-1'

function Flow({ u }: { u: ShareUsage }) {
  const line = (arrow: string, label: string, now: number, day: number) => (
    <div className={cn(FLOW, 'text-xs leading-5 tabular-nums')} title={t`${label} · ${bytes(day)} in the last 24 hours`}>
      <span aria-label={label} className={now >= 1000 ? 'text-accent' : 'text-mute'}>
        {arrow}
      </span>
      <span className={cn('truncate', now >= 1000 ? 'text-ink' : 'text-mute')}>{rate(now)}</span>
      <span className="text-right text-sub">{day ? bytes(day) : '—'}</span>
    </div>
  )
  return (
    <div className="w-full">
      {line('↑', t`Upload`, u.up, u.upDay)}
      {line('↓', t`Download`, u.down, u.downDay)}
    </div>
  )
}

/** Rows shown at first and added each time; hundreds of shares at once make the page slow */
const PAGE = 50

/**
 * The shared folders: a click opens the folder, its settings are in the menu.
 * open does it, or is undefined when this user can't open it; more is what else Files can do with the folder.
 */
export function Shares({ s: all, open, more }: { s: Sharing; open?: (path: string) => (() => void) | undefined; more?: (path: string) => MenuItem[] }) {
  const every: Row[] = [...all.shares, ...all.manual.map(manualRow)]
  const [q, setQ] = useState('')
  const list = every.filter((s) => s.name.toLowerCase().includes(q.trim().toLowerCase()))
  const svc = all.service
  const [editing, setEditing] = useState<Share | 'new' | null>(null)
  const [shown, setShown] = useState(PAGE)
  const edit = useEdit()

  const live = useStore(usage)
  usePoll(loadUsage, 2000)
  useEffect(() => {
    const first = setTimeout(loadUsage, 500) // The server starts checking only on the first ask
    return () => clearTimeout(first)
  }, [])
  /** Empty when only SMB is used and it cannot be found */
  const usageOf = (s: Row) => (live && (live.smb || s.proto.some((p) => p !== 'SMB')) ? live.shares[s.id] : undefined)
  const online = new Set(list.flatMap((s) => usageOf(s)?.people.map((p) => p.name.toLowerCase() || p.ip[0]) ?? [])).size

  const address = (s: Row) => smbAddress(all, s.name)
  const opens = (s: Row) => (s.path && !s.gone ? open?.(s.path) : undefined)
  const extra = (s: Row) => (opens(s) ? (more?.(s.path) ?? []) : [])
  const columns: Column<Row>[] = [
    {
      key: 'name',
      header: t`Name`,
      width: 'minmax(0,1.6fr)',
      cell: (s) => (
        <div className="flex min-w-0 items-center gap-3">
          <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-accent/10 text-accent">
            <Icon d={ICON.folder} size={16} stroke={1.7} />
          </span>
          <div className="min-w-0">
            <div className="truncate text-sm font-medium">{s.name}</div>
            {s.path && !s.gone ? (
              <div className="mt-0.5 truncate text-[11px] text-mute">
                <Place path={s.path} />
              </div>
            ) : (
              <div className="mt-0.5 truncate text-xs text-red-300">{s.gone ? t`Folder not found: ${place(s.path)}` : t`Storage pool not mounted`}</div>
            )}
          </div>
        </div>
      ),
    },
    {
      key: 'proto',
      header: t`Access@method`,
      width: '172px',
      show: 'md',
      cell: (s) => (
        <div className="flex flex-wrap gap-1.5">
          {s.proto.map((p) => (
            <Proto
              key={p}
              name={p}
              off={p !== 'WebDAV' && !svc[p === 'NFS' ? 'nfs' : 'smb']}
              address={p === 'SMB' ? address(s) : p === 'WebDAV' ? davAddress(all, s.name) : s.path && nfsAddress(all, s.path)}
            />
          ))}
        </div>
      ),
    },
    {
      key: 'access',
      header: t`Permissions`,
      width: 'minmax(0,1fr)',
      show: 'xl',
      cell: (s) => (
        <span className="truncate text-[13px] text-sub" title={s.manual ? t`Defined in smb.conf. Permissions and accounts are managed there` : undefined}>
          {s.manual ? t`Manual` : aclSummary(s.acl, all)}
        </span>
      ),
    },
    {
      key: 'online',
      header: t`Online`,
      width: '56px',
      cell: (s) => {
        const u = usageOf(s)
        return u ? <Online u={u} users={all.users} /> : <span className="text-[13px] text-mute">{s.manual && live?.smb ? t`None` : '—'}</span>
      },
    },
    {
      key: 'flow',
      header: (
        <span className={FLOW}>
          <span className="col-span-2">{t`Traffic`}</span>
          <span className="text-right">{t`24 hours`}</span>
        </span>
      ),
      width: '176px',
      show: 'sm',
      cell: (s) => {
        const u = usageOf(s)
        return u && !s.manual ? (
          <Flow u={u} />
        ) : (
          <span className="text-[13px] text-mute" title={s.manual ? t`No traffic stats for manually configured shares` : undefined}>
            —
          </span>
        )
      },
    },
    { key: 'size', header: t`Size`, width: '72px', align: 'right', show: 'sm', cell: (s) => <span className="font-mono text-xs text-sub">{s.known ? bytes(s.size) : '—'}</span> },
    {
      key: 'act',
      header: <span className="sr-only">{t`Actions`}</span>,
      width: '32px',
      align: 'right',
      cell: (s) => (
        <Menu
          label={t`More actions for ${s.name}`}
          items={[
            ...(opens(s) ? [{ label: t`Open`, icon: ICON.folder, safe: true, onSelect: opens(s)! }] : []),
            ...(s.manual ? [] : [{ label: t`Edit`, icon: ICON.edit, onSelect: () => setEditing(s) }]),
            {
              label: t`Copy address`,
              icon: ICON.copy,
              onSelect: () => copyAddress(s.proto.includes('SMB') ? address(s) : s.proto.includes('WebDAV') ? davAddress(all, s.name) : nfsAddress(all, s.path)),
            },
            ...(extra(s).length ? [{ divider: true as const }, ...extra(s)] : []),
            ...(s.manual
              ? []
              : [
                  { divider: true as const },
                  {
                    label: t`Stop sharing`,
                    icon: ICON.trash,
                    danger: true,
                    onSelect: async () => {
                      if (
                        await confirm({
                          title: t`Stop sharing "${s.name}"?`,
                          desc: t`This only stops network sharing. The data stays in the storage pool.`,
                          confirmText: t`Stop sharing`,
                          danger: true,
                        })
                      )
                        void change('DELETE', `shares/${s.id}`, undefined, t`Sharing stopped`, s.name)
                    },
                  },
                ]),
          ]}
        />
      ),
    },
  ]

  return (
    <div className="space-y-4">
      <section className="card">
        <CardTitle title={t`Shared folders`} meta={`${t`${list.length} items`}${online ? ` · ${t`${online} online`}` : ''}`}>
          {every.length > 8 && <SearchInput value={q} onChange={setQ} placeholder={t`Search here`} aria-label={t`Search here`} className="w-full sm:w-56" />}
          {edit && (
            <Button size="sm" icon={ICON.plus} onClick={() => setEditing('new')}>
              {t`New share`}
            </Button>
          )}
        </CardTitle>
        <DataTable
          columns={columns}
          rows={list.slice(0, shown)}
          rowKey={(s) => s.id}
          gap="gap-x-5 xl:gap-x-8"
          onRowClick={(s) => (opens(s) ? opens(s)!() : edit && !s.manual && setEditing(s))}
          rowClassName={(s) => (!opens(s) && (s.manual || !edit) ? 'cursor-default!' : '')}
          empty={q ? <EmptyState icon={ICON.search} title={t`No results for "${q}"`} desc={t`Try a different search.`} /> : <EmptyState icon={ICON.folder} title={t`No shared folders yet`} desc={t`Share folders from a storage pool with family or devices`} />}
        />
        {list.length > shown && (
          <div className="border-t border-edge px-5 py-3 text-center">
            <Button size="sm" variant="ghost" onClick={() => setShown((n) => n + PAGE)}>
              {t`Show more (${list.length - shown} left)@shares`}
            </Button>
          </div>
        )}
      </section>
      <ShareDialog s={all} share={editing} onClose={() => setEditing(null)} />
    </div>
  )
}
