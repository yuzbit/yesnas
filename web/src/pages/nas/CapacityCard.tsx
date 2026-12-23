import type { ReactNode } from 'react'
import { withEmpty, type Part } from '../../api/usage'
import { cn } from '../../lib/cn'
import { bytes, disk as size } from '../../lib/format'
import { t } from '../../lib/i18n'
import { barTone } from './poolUtils'
import { UsageBar } from './UsageBar'

/** How full a storage is and what takes the space; the same card for all local pools together and for one pool. parts is null until the files are counted, least how many kinds the legend names */
export function CapacityCard({ title, aside, note, used, free, parts, least, linkOf }: { title: string; aside?: ReactNode; note?: ReactNode; used: number; free: number; parts: Part[] | null; least: number; linkOf: (id: string) => string }) {
  const total = used + free
  const segs = parts?.length ? parts : used ? [{ label: t`Used`, n: used, cls: barTone(used, total) }] : []
  const row = 'group flex items-center gap-2 whitespace-nowrap'
  return (
    <section className="card card-pad">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-[13px] text-sub">{title}</h2>
        {aside}
      </div>
      <div className="mt-2 flex flex-wrap items-baseline justify-between gap-x-6 gap-y-1">
        <p className="text-[28px] leading-tight font-light tracking-tight tabular-nums">
          {size(free)} <span className="text-[15px] font-normal tracking-normal text-sub">{t`free`}</span>
        </p>
        <p className="text-[13px] text-sub tabular-nums">{t`${size(used)} used / ${size(total)} total`}</p>
      </div>
      {note && <p className="mt-1 text-[13px] text-orange-300">{note}</p>}
      <div className="mt-4">
        <UsageBar thick segs={segs} cap={total} />
      </div>
      {!parts && used > 0 && (
        // Keeps the room of the parts until they are counted, so the page doesn't jump
        <div aria-hidden="true" className="mt-4 flex flex-wrap gap-x-6 gap-y-2 text-[13px]">
          {Array.from({ length: least + 1 }, (_, i) => (
            <span key={i} className="h-[1.5em] w-28" />
          ))}
        </div>
      )}
      {!!parts?.length && (
        <ul className="mt-4 flex flex-wrap gap-x-6 gap-y-2 text-[13px]">
          {withEmpty(parts, least).map((x) => {
            const href = linkOf(x.id)
            const inner = (
              <>
                <span className={cn('size-2 shrink-0 rounded-full', x.cls)} />
                <span className="text-sub transition-colors group-hover:text-ink">{x.label}</span>
                <span className={cn('tabular-nums', !x.n && 'text-sub')}>{!x.n ? '0 GB' : x.n < 1e9 ? bytes(Math.round(x.n)) : size(x.n)}</span>
              </>
            )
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
          {/* The rest of the bar */}
          <li className="flex items-center gap-2 whitespace-nowrap">
            <span className="size-2 shrink-0 rounded-full bg-track ring-1 ring-dash" />
            <span className="text-sub">{t`Free@space`}</span>
            <span className="tabular-nums">{size(free)}</span>
          </li>
        </ul>
      )}
    </section>
  )
}
