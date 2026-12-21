import type { ReactNode } from 'react'

/** The larger cards in the lower part of the home page; they hold their own title. Same padding as the resource tiles above, so titles line up */
export const PANEL = 'card flex min-w-0 flex-col rounded-2xl card-pad'

/** Title inside such a card, with a link to the full page on the right */
export function CardHead({ title, meta, href, link }: { title: string; meta?: ReactNode; href: string; link: string }) {
  return (
    <div className="mb-3 flex items-center justify-between gap-3">
      <div className="flex min-w-0 items-baseline gap-2.5">
        <h2 className="text-[15px] font-medium">{title}</h2>
        {meta != null && <span className="truncate text-[13px] text-sub">{meta}</span>}
      </div>
      <a href={href} className="shrink-0 text-[13px] text-sub hover:text-ink">
        {link} ›
      </a>
    </div>
  )
}

/** A row's state on the right: a short text in a rounded label */
export const PILL = 'flex shrink-0 items-center gap-1.5 rounded-full bg-tint/[0.06] px-2.5 py-1 text-xs whitespace-nowrap text-ink-2 tabular-nums'
/** A row's icon on the left */
export const ICON_BOX = 'grid size-9 shrink-0 place-items-center rounded-[10px] bg-field'
