import type { ReactNode } from 'react'
import { cn } from '../lib/cn'

/** Overview number cards at the top: split into equal cells, digits of equal width; hidden on phones so content comes first */
export function Stats({ items }: { items: { label: string; value: ReactNode; unit?: ReactNode; tone?: string }[] }) {
  return (
    <section className={cn('card grid grid-cols-2 max-md:hidden', items.length >= 4 ? 'md:grid-cols-4' : 'md:grid-cols-3')}>
      {items.map((f, i) => (
        <div key={f.label} className={cn('card-pad min-w-0 border-edge', i % 2 === 1 && 'border-l', i >= 2 && 'max-md:border-t', i > 0 && 'md:border-l')}>
          <div className="text-xs text-sub">{f.label}</div>
          <div className={cn('mt-0.5 truncate font-mono text-[22px] md:mt-2 md:text-[28px] leading-tight font-light', f.tone)}>
            {f.value}
            {f.unit && <span className="ml-1.5 font-sans text-[13px] font-normal text-sub">{f.unit}</span>}
          </div>
        </div>
      ))}
    </section>
  )
}
