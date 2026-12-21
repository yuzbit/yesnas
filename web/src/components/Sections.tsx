import type { ButtonHTMLAttributes, ReactNode } from 'react'
import { cn } from '../lib/cn'
import { Icon } from './Icon'
import { ICON } from './icons'

/** Part of a settings page without cards: what it is about on the left, its rows on the right; on phones the rows go below */
export function Section({ title, desc, children }: { title: string; desc?: ReactNode; children: ReactNode }) {
  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-x-10 gap-y-3 border-t border-edge py-7 md:grid-cols-[minmax(0,236px)_minmax(0,1fr)] md:py-9">
      <div>
        <h2 className="text-xl leading-7 font-semibold tracking-tight">{title}</h2>
        {desc && <p className="mt-1.5 text-[13px] text-sub">{desc}</p>}
      </div>
      <div className="min-w-0 md:-mt-3">{children}</div>
    </section>
  )
}

/** A row with an icon in front; children go on the right, and below goes under the text */
export function SectionRow({ icon, title, desc, below, children, last }: { icon?: string; title: ReactNode; desc?: ReactNode; below?: ReactNode; children?: ReactNode; last?: boolean }) {
  return (
    <div className={cn('flex items-center gap-x-4 border-b border-edge py-4', last && 'border-b-0')}>
      {icon && <Icon d={icon} size={19} stroke={1.6} className="shrink-0 text-sub" />}
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <div className="min-w-0 flex-1 basis-40">
            <div className="wrap-anywhere text-[15px] font-medium">{title}</div>
            {desc && <div className="mt-1 wrap-anywhere text-[13px] text-sub">{desc}</div>}
          </div>
          {children && <div className="flex shrink-0 items-center gap-2">{children}</div>}
        </div>
        {below}
      </div>
    </div>
  )
}

/** What a row leads to, as quiet text with a chevron; dot shows a state in front (green on, gray off) */
export function RowLink({ dot, children, ...rest }: { dot?: boolean } & ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <button type="button" {...rest} className="inline-flex items-center gap-1.5 text-sm font-medium transition-colors hover:text-accent disabled:opacity-50">
      {dot !== undefined && <span className={cn('mr-1 size-2 rounded-full', dot ? 'bg-ok' : 'bg-mute')} />}
      {children}
      <Icon d={ICON.chevronRight} size={14} stroke={2} className="text-sub" />
    </button>
  )
}

/** Lines things up with the text of the rows, such as a button under them */
export const RowIndent = ({ children }: { children: ReactNode }) => <div className="pt-3 sm:pl-[35px]">{children}</div>
