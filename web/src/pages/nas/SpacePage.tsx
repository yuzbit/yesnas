import { useState } from 'react'
import { rescan, useSpace } from '../../api/space'
import { addParts, loadKinds, useKinds, withEmpty, type Part } from '../../api/usage'
import type { Layout, Pool } from '../../api/types'
import { Donut } from '../../components/charts'
import { DataTable, type Column } from '../../components/DataTable'
import { Select } from '../../components/form'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { EmptyState, IconButton, Spinner } from '../../components/ui'
import { bytes, disk, hm, mdhm } from '../../lib/format'
import { cn } from '../../lib/cn'
import { t } from '../../lib/i18n'
import { navigate, replaceHash, useQueryParam } from '../../lib/router'
import { bySize, capacity, localPools, partLink, poolParts, spaceLink } from './localPools'

/** Under 1 GB, write in MB or KB */
const size = (n: number) => (n < 1e9 ? bytes(Math.round(n)) : disk(n))

/** More pools than this don't fit as columns of their own */
const MOST = 4

/** With one decimal; a tiny share is written <0.1% */
const percent = (n: number, total: number) => (total && n / total >= 0.001 ? `${((n / total) * 100).toFixed(1)}%` : '<0.1%')

export function BackLink({ href, children }: { href: string; children: string }) {
  return (
    <a href={href} className="-ml-1 inline-flex h-8 items-center gap-1 text-[13px] text-sub transition-colors hover:text-ink max-md:hidden">
      <Icon d={ICON.arrowLeft} size={14} stroke={1.8} />
      {children}
    </a>
  )
}

/** Choose one local storage pool, or all of them; kept in the address */
export function PoolSelect({ view, pools, value }: { view: string; pools: Pool[]; value: string }) {
  if (pools.length < 2) return null
  return (
    <Select
      label={t`Storage pool`}
      value={value}
      onChange={(id) => replaceHash(spaceLink(view, id))}
      options={[{ id: '', name: t`All local pools` }, ...pools.map((p) => ({ id: p.id, name: p.name }))]}
      className="w-44"
    />
  )
}

/** The local pools shown on a page, and the one picked in the address */
export function usePicked(layout: Layout) {
  const asked = useQueryParam('in') ?? ''
  const pools = localPools(layout).filter((p) => p.mount)
  const one = pools.find((p) => p.id === asked)
  return { pools, picked: one?.id ?? '', shown: one ? [one] : pools }
}

/** Storage details: how full the local pools are, and what takes the space. Address #/nas?tab=pools&view=space */
export function SpacePage({ layout }: { layout: Layout }) {
  const { report, busy } = useSpace()
  const kinds = useKinds()
  const { pools, picked, shown } = usePicked(layout)
  const [lit, setLit] = useState(-1)
  const cap = capacity(shown)
  const each = shown.map((p) => poolParts(p, kinds, report?.roots))
  const parts = bySize(addParts(each))
  const slices = [...parts.map((x) => ({ label: x.label, n: x.n, color: x.hex })), { label: t`Free@space`, n: cap.free, color: 'var(--color-free)' }]
  const [down, setDown] = useState(true)
  // every kind is listed, the empty ones at 0 after the rest whichever way it is sorted, so it is clear what was counted
  const rows = withEmpty([...parts].sort((a, b) => (down ? b.n - a.n : a.n - b.n)))
  const linkOf = (x: Part) => (x.n ? partLink(x.id, shown, each, picked) : '')
  const columns: Column<Part>[] = [
    {
      key: 'kind',
      header: t`Type`,
      width: 'minmax(0,1.3fr)',
      cell: (x) => (
        <span className="flex min-w-0 items-center gap-3 text-sm">
          <span className="size-2.5 shrink-0 rounded-full" style={{ background: x.hex }} />
          <span className="truncate">{x.label}</span>
        </span>
      ),
    },
    {
      key: 'files',
      header: t`Files@count`,
      width: 'minmax(0,1fr)',
      align: 'right',
      show: 'sm',
      cell: (x) => <span className="text-[13px] text-sub tabular-nums">{x.n ? (x.files?.toLocaleString() ?? '—') : '—'}</span>,
    },
    ...(shown.length > 1 && shown.length <= MOST
      ? shown.map((p, i): Column<Part> => {
          const of = (id: string) => each[i].find((x) => x.id === id)?.n
          return {
            key: p.id,
            header: p.name,
            width: 'minmax(0,1fr)',
            align: 'right',
            show: 'md',
            cell: (x) => <span className="text-[13px] text-sub tabular-nums">{of(x.id) ? size(of(x.id)!) : '—'}</span>,
          }
        })
      : []),
    {
      key: 'sum',
      header: t`Total`,
      width: 'minmax(84px,1fr)',
      align: 'right',
      sort: { dir: down ? 'desc' : 'asc', onClick: () => setDown(!down) },
      cell: (x) => <span className={cn('text-sm tabular-nums', x.n ? 'font-medium' : 'text-sub')}>{x.n ? size(x.n) : '0 GB'}</span>,
    },
    { key: 'share', header: t`Share of used`, width: 'minmax(48px,1fr)', align: 'right', cell: (x) => <span className="text-[13px] text-sub tabular-nums">{x.n ? percent(x.n, cap.used) : '—'}</span> },
    { key: 'go', header: '', width: '14px', cell: (x) => linkOf(x) && <Icon d={ICON.chevronRight} size={14} stroke={1.8} className="text-mute" /> },
  ]
  const at = report && (Date.now() - report.at < 86_400_000 ? hm(report.at) : mdhm(report.at))
  return (
    <>
      <div className="pt-1 md:pt-8">
        <BackLink href="#/nas?tab=pools">{t`Storage`}</BackLink>
        <div className="mt-1 flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
          <h1 className="text-[28px] font-semibold tracking-tight">{t`Storage details`}</h1>
          <PoolSelect view="space" pools={pools} value={picked} />
        </div>
      </div>

      <section className="card card-pad mt-6 flex flex-col items-center gap-x-12 gap-y-5 sm:flex-row">
        <div className="flex shrink-0 flex-col items-center">
          <Donut
            size={128}
            slices={slices}
            total={cap.total}
            active={lit}
            onActive={setLit}
            center={<span className="text-[19px] leading-none font-light tabular-nums">{disk(cap.free)}</span>}
            sub={t`free`}
          />
          <p className="mt-2.5 text-xs whitespace-nowrap text-sub tabular-nums">{t`${disk(cap.used)} used / ${disk(cap.total)} total`}</p>
        </div>
        {parts.length ? (
          // the line above the first row is cut off; on a phone the table below is enough
          <div className="w-full flex-1 overflow-hidden max-sm:hidden">
            <ul className="-mt-px grid gap-x-10 sm:grid-cols-2 lg:grid-cols-3" onMouseLeave={() => setLit(-1)}>
              {withEmpty(parts, 6).map((x, i) => {
                const href = x.n ? partLink(x.id, shown, each, picked) : ''
                const inner = (
                  <>
                    <span className="size-2 shrink-0 rounded-full" style={{ background: x.hex }} />
                    <span className="truncate text-sub transition-colors group-hover:text-ink">{x.label}</span>
                    <span className={cn('ml-auto whitespace-nowrap tabular-nums', !x.n && 'text-sub')}>{x.n ? size(x.n) : '0 GB'}</span>
                  </>
                )
                const row = 'group flex h-11 items-center gap-2.5 text-sm'
                return (
                  <li key={x.id} className="min-w-0 border-t border-tint/[0.06]" onMouseEnter={() => setLit(i)}>
                    {href ? (
                      <a href={href} className={row}>
                        {inner}
                      </a>
                    ) : (
                      <div className={row}>{inner}</div>
                    )}
                  </li>
                )
              })}
            </ul>
          </div>
        ) : (
          <div className="flex flex-1 justify-center text-sub">{kinds ? <EmptyState title={t`No files yet`} /> : <Spinner />}</div>
        )}
      </section>

      {parts.length > 0 && (
        <section className="mt-8">
          <div className="mb-3 flex h-8 items-center justify-between gap-3">
            <h2 className="text-[15px] font-medium tracking-tight">{t`Space by type`}</h2>
            <div className="flex items-center gap-1.5 text-xs text-sub tabular-nums">
              {at && t`Updated ${at}`}
              {busy ? (
                <span className="flex size-8 items-center justify-center">
                  <Spinner />
                </span>
              ) : (
                <IconButton label={t`Refresh`} d={ICON.refresh} size="sm" onClick={() => (void rescan(), void loadKinds())} />
              )}
            </div>
          </div>
          <div className="card overflow-hidden">
            <DataTable columns={columns} rows={rows} rowKey={(x) => x.id} dense rowClassName={(x) => cn(!linkOf(x) && 'cursor-default')} onRowClick={(x) => linkOf(x) && navigate(linkOf(x))} />
          </div>
        </section>
      )}
    </>
  )
}
