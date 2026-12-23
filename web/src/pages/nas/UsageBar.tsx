import { cn } from '../../lib/cn'
import { diskUsed } from '../../lib/format'
import type { Seg } from './poolUtils'

/** Below this share of the capacity a part is too small to see; drawn at its smallest width it would look like data on an empty pool.
 * With a few GB on a large pool nothing reaches it, so then the largest part alone is drawn */
const SPECK = 0.003

export function UsageBar({ segs, cap, kind, thick }: { segs: Seg[]; cap: number; kind?: string; thick?: boolean }) {
  const seen = cap ? segs.filter((x) => x.n / cap >= SPECK) : []
  const most = segs.reduce<Seg | undefined>((a, x) => (a && a.n >= x.n ? a : x), undefined)
  const shown = seen.length || !cap || !most || most.n < 1e9 ? seen : [most]
  return (
    <div className={cn('flex w-full overflow-hidden rounded-full bg-track', thick ? 'h-2' : 'h-1.5')}>
      {shown.map((x) => (
        <span
          key={x.label}
          title={`${x.label} ${diskUsed(x.n, kind)}`}
          style={{ width: `${cap ? (x.n / cap) * 100 : 0}%` }}
          className={cn('h-full min-w-1 border-r border-card transition-[width] duration-700', x.cls)}
        />
      ))}
    </div>
  )
}
