import { useEdit } from '../../api/access'
import { useEffect, useState, type ReactNode } from 'react'
import { manage, poolBusy } from '../../api/pools'
import type { Disk, Layout } from '../../api/types'
import { DataTable, type Column } from '../../components/DataTable'
import { Select } from '../../components/form'
import { ICON } from '../../components/icons'
import { Menu, Sheet, type MenuItem } from '../../components/overlay'
import { Bar, Button, CardTitle } from '../../components/ui'
import { cn } from '../../lib/cn'
import { t } from '../../lib/i18n'
import { usePhone } from '../../lib/device'
import { copyText } from '../../lib/copy'
import { disk as size } from '../../lib/format'
import { dropQuery, useQueryParam } from '../../lib/router'
import { useStore } from '../../lib/store'
import { CreatePoolDialog } from './CreatePoolDialog'
import { DiskDetail } from './DiskDetail'
import { DriveShape } from './DriveShape'
import { locateDisk, ready, testDisk, wipeDisk } from './poolActions'
import { byBay, diskTone, isHot, modelOf } from './poolUtils'
import { SmartDialog } from './SmartDialog'

const FREE = t`Unassigned`
const LEFT = t`Has leftover data`

export function Disks({ layout }: { layout: Layout }) {
  const { pools } = layout
  const disks = [...layout.disks].sort(byBay)
  const busy = useStore(poolBusy)
  const phone = usePhone()
  // Keep the last drive when closing so the content does not change during the exit animation
  const [sel, setSel] = useState('')
  const [open, setOpen] = useState(false)
  const [smart, setSmart] = useState(false)
  const [creating, setCreating] = useState(false)
  const show = (id: string) => (setSel(id), setOpen(true))

  // Coming from a storage pool: ?disk= opens this drive, ?pool= shows only this pool's drives
  const qdisk = useQueryParam('disk')
  const qpool = useQueryParam('pool')
  const [pick, setPick] = useState('all')
  const edit = useEdit()
  useEffect(() => {
    if (!qdisk) return
    show(qdisk)
    dropQuery('disk')
  }, [qdisk])
  useEffect(() => {
    if (!qpool) return
    setPick(qpool)
    dropQuery('pool')
  }, [qpool])

  const own = (d: Disk) => pools.filter((p) => p.disks.includes(d.id) || p.spare === d.id)
  // The light is off for unused drives; it still lights up during tests or when there is a problem
  const tone = (d: Disk) => {
    const x = diskTone(d)
    return x === 'ok' && !own(d).length && !d.system ? undefined : x
  }
  // how a drive's owner is drawn in the list: the pool's name, or a coloured note when it belongs to none
  const ownerTone = (d: Disk) => (own(d).length ? 'text-ink' : d.empty ? 'text-emerald-300/90' : d.system ? 'text-accent' : 'text-orange-300')
  const usedBy = (d: Disk) =>
    own(d)
      .map((p) => (p.spare === d.id ? t`${p.name} · Hot spare` : p.name))
      .join(t`, `) || (d.empty ? FREE : d.system ? t`System` : (d.old?.what ?? LEFT))
  const groups = [{ id: 'all', name: t`All` }, ...pools.map((p) => ({ id: p.id, name: p.name })), ...(disks.some((d) => !own(d).length) ? [{ id: 'free', name: FREE }] : [])]
  const group = groups.some((g) => g.id === pick) ? pick : 'all'
  const match = (d: Disk) => group === 'all' || (group === 'free' ? !own(d).length : own(d).some((p) => p.id === group))
  const list = disks.filter(match)
  const testing = disks.some((d) => d.smart?.testing != null || busy[d.id])

  const itemsOf = (d: Disk): MenuItem[] => {
    const off = !!busy[d.id] || d.smart?.testing != null
    return [
      { label: t`Quick test`, icon: ICON.shield, disabled: off, onSelect: () => testDisk(d) },
      { label: t`Full test`, icon: ICON.search, disabled: off, onSelect: () => testDisk(d, true) },
      { label: t`Locate`, icon: ICON.eye, onSelect: () => locateDisk(d) },
      { label: t`Copy serial number`, icon: ICON.copy, disabled: !d.serial, onSelect: () => copyText(d.serial, t`Serial number copied`) },
      ...(d.empty ? [{ label: t`New storage pool`, icon: ICON.plus, onSelect: async () => setCreating(await ready()) }] : []),
      ...(d.old ? [{ divider: true as const }, { label: t`Erase drive`, icon: ICON.trash, danger: true, disabled: off, onSelect: () => wipeDisk(d) }] : []),
    ]
  }
  const details = (d: Disk): MenuItem => ({ label: t`View details`, icon: ICON.info, onSelect: () => show(d.id) })

  const mono = (v: ReactNode, warn = false) => <span className={cn('truncate font-mono text-xs whitespace-nowrap', warn ? 'text-orange-300' : 'text-sub')}>{v}</span>
  const columns: Column<Disk>[] = [
    { key: 'bay', header: t`Bay`, width: '56px', cell: (d) => <span className="text-xs whitespace-nowrap text-sub tabular-nums">{d.bay}</span> },
    {
      key: 'model',
      header: t`Model`,
      width: 'minmax(0,2.4fr)',
      cell: (d) => (
        <span title={d.model} className="flex min-w-0 items-center gap-3">
          <DriveShape kind={d.kind} tone={tone(d)} id={d.id} className="size-5 shrink-0 text-sub" />
          <span className="truncate text-sm">{modelOf(d)}</span>
        </span>
      ),
    },
    {
      key: 'size',
      header: t`Capacity`,
      width: '88px',
      align: 'right',
      cell: (d) => {
        const [n, unit] = size(d.size).split(' ')
        return (
          <span className="whitespace-nowrap tabular-nums">
            <span className="text-[15px] font-medium text-ink">{n}</span>
            {unit && <span className="ml-1 text-xs text-sub">{unit}</span>}
          </span>
        )
      },
    },
    { key: 'serial', header: t`Serial number`, width: '132px', show: 'lg', cell: (d) => mono(d.serial || '—') },
    { key: 'pool', header: t`Used by@disk`, width: 'minmax(0,1fr)', show: 'sm', cell: (d) => <span className={cn('truncate text-sm', ownerTone(d))}>{usedBy(d)}</span> },
    { key: 'hours', header: t`Power-on`, width: '68px', align: 'right', show: 'md', cell: (d) => mono(d.smart ? `${d.smart.hours.toLocaleString()} h` : '—') },
    { key: 'cycles', header: t`Cycles`, width: '52px', align: 'right', show: 'md', cell: (d) => mono(d.smart?.cycles ?? '—') },
    { key: 'temp', header: t`Temp`, width: '48px', align: 'right', cell: (d) => mono(d.temp ? `${d.temp}°C` : '—', isHot(d)) },
    {
      key: 'score',
      header: t`Health`,
      width: '64px',
      align: 'right',
      cell: (d) =>
        d.smart?.testing != null ? (
          <Bar pct={d.smart.testing} tone="bg-accent" className="w-full" thin />
        ) : d.smart ? (
          <span className={cn('inline-flex items-center gap-1.5 text-sm tabular-nums', d.smart.warn ? 'text-orange-300' : 'text-ink')}>
            <span className={cn('size-1.5 rounded-full', d.smart.warn ? 'bg-orange-400' : 'bg-emerald-400')} />
            {d.smart.score}
          </span>
        ) : (
          mono('—')
        ),
    },
  ]

  // Drives without SMART (such as USB sticks) cannot self-test, otherwise each would pop up a failure
  const testAll = async () => (await ready()) && disks.filter((x) => x.smart).forEach((x) => manage('test', '', { disks: [x.id] }))
  const d = disks.find((x) => x.id === sel)

  return (
    <>
      {phone && (
        <section className="-mx-5">
          {list.map((x) => (
            <button key={x.id} type="button" onClick={() => show(x.id)} className="flex w-full items-center gap-4 px-5 py-3.5 text-left active:bg-hover">
              <DriveShape kind={x.kind} tone={tone(x)} id={x.id} className="size-7 shrink-0 text-sub" />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[17px]">{modelOf(x)}</span>
                <span className={cn('mt-0.5 block truncate text-[13px] tabular-nums', x.smart?.warn ? 'text-orange-300' : 'text-sub')}>
                  {[x.bay, size(x.size), x.smart?.testing != null ? t`Testing ${x.smart.testing}%` : x.smart ? t`Health ${x.smart.score}` : ''].filter(Boolean).join(' · ')}
                </span>
              </span>
              <span className={cn('shrink-0 text-xl font-light tabular-nums', isHot(x) ? 'text-orange-300' : 'text-ink')}>{x.temp ? `${x.temp}°` : '—'}</span>
            </button>
          ))}
          {edit && (
            <div className="px-5 pt-5">
              <Button className="h-12! w-full text-[15px]!" loading={testing} onClick={testAll}>
                {testing ? t`Testing…` : t`Test all`}
              </Button>
            </div>
          )}
        </section>
      )}
      <section className="card max-md:hidden">
        <CardTitle title={t`Drives`} meta={list.length}>
          {groups.length > 2 && <Select size="sm" label={t`Filter by pool`} value={group} onChange={setPick} options={groups} className="w-28 sm:w-32" />}
          {edit && (
            <Button size="sm" icon={ICON.shield} loading={testing} onClick={testAll}>
              {testing ? t`Testing…` : t`Test all`}
            </Button>
          )}
        </CardTitle>
        <div className="grid grid-cols-[repeat(auto-fit,minmax(6.5rem,1fr))] gap-1.5 border-b border-edge px-5 py-3">
          {disks.map((x) => {
            const on = open && x.id === sel
            return (
              <button
                key={x.id}
                type="button"
                onClick={() => show(x.id)}
                aria-pressed={on}
                title={`${x.bay} · ${x.model} ${size(x.size)}`}
                className={cn(
                  'flex h-11 items-center justify-center gap-1.5 rounded-md border whitespace-nowrap px-1.5 transition',
                  // Position stays; drives not in the selected storage pool are dimmed
                  !match(x) && 'opacity-30',
                  on ? 'border-ink bg-field' : 'border-edge bg-hover hover:bg-field',
                )}
              >
                <DriveShape kind={x.kind} tone={tone(x)} id={x.id} className={cn('size-5', on ? 'text-ink' : 'text-sub')} />
                <span className={cn('text-xs leading-none tracking-tight tabular-nums', on ? 'text-ink' : 'text-sub')}>{x.bay}</span>
              </button>
            )
          })}
        </div>
        <DataTable
          columns={columns}
          rows={list}
          rowKey={(x) => x.id}
          dense
          gap="gap-x-5"
          rowClassName={() => 'min-h-13! py-2!'}
          selected={(x) => open && x.id === sel}
          onRowClick={(x) => show(x.id)}
          rowMenu={(x) => [details(x), ...itemsOf(x)]}
        />
      </section>

      {creating && <CreatePoolDialog layout={layout} onClose={() => setCreating(false)} />}
      {d && (
        <Sheet
          open={open}
          onClose={() => setOpen(false)}
          width={400}
          title={<span className="block break-words whitespace-normal">{modelOf(d)}</span>}
          meta={[d.bay, size(d.size), usedBy(d)].join(' · ')}
          actions={<Menu label={t`More actions for ${d.model}`} items={itemsOf(d)} />}
        >
          <DiskDetail disk={d} busy={!!busy[d.id]} onSmart={() => setSmart(true)} />
          <SmartDialog disk={d} open={smart} onClose={() => setSmart(false)} />
        </Sheet>
      )}
    </>
  )
}
