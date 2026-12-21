import type { ReactNode } from 'react'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { cn } from '../../lib/cn'

/** List card, title and buttons on the first row, each item is an li */
export function Group({ title, action, children }: { title: string; action: ReactNode; children: ReactNode }) {
  return (
    <section className="card min-w-0 overflow-hidden rounded-2xl">
      <div className="card-pad flex items-center justify-between border-b border-edge">
        <h2 className="text-sm leading-5 font-medium">{title}</h2>
        <div className="-my-1.5 -mr-2">{action}</div>
      </div>
      <ul className="divide-y divide-edge">{children}</ul>
    </section>
  )
}

/** One row: icon, name and description, content on the right */
export function Item({ icon, name, sub, children, value, onClick, disabled }: { icon: string; name: string; sub: string; children?: ReactNode; value?: ReactNode; onClick?: () => void; disabled?: boolean }) {
  const body = (
    <>
      <Icon d={icon} size={18} stroke={1.5} className="shrink-0 text-sub" />
      <div className="min-w-0 flex-1">
        <div className="truncate text-sm">{name}</div>
        {sub && <div className="mt-0.5 text-xs break-all text-sub">{sub}</div>}
      </div>
    </>
  )
  // Clickable row: the whole row opens its settings, with the current value and an arrow on the right
  if (onClick)
    return (
      <li className={cn('flex min-h-14 items-center pr-3 transition-colors', !disabled && 'hover:bg-tint/[0.04]')}>
        <button type="button" disabled={disabled} onClick={onClick} className="flex min-w-0 flex-1 items-center gap-4 self-stretch py-2 pl-5 text-left disabled:cursor-default">
          {body}
          <span className="flex max-w-[55%] shrink-0 items-center gap-1 pl-2 text-[13px] text-sub tabular-nums">
            {value && <span className="truncate">{value}</span>}
            {!disabled && <Icon d={ICON.chevronRight} size={14} stroke={1.7} className="text-mute" />}
          </span>
        </button>
        {children && <div className="flex shrink-0 items-center gap-1 pl-1">{children}</div>}
      </li>
    )
  return (
    <li className="flex min-h-14 items-center gap-4 py-2 pr-3 pl-5">
      {body}
      {children && <div className="flex max-w-[55%] shrink-0 items-center gap-1 text-[13px] text-sub tabular-nums">{children}</div>}
    </li>
  )
}

/** Dropdown without background color or border */
export const PLAIN = 'max-w-full border-transparent! bg-transparent! px-2! text-sub! hover:bg-tint/[0.06]!'
