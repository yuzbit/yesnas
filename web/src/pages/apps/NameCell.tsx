import type { ReactNode } from 'react'
import { Highlight } from '../../components/Highlight'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { cn } from '../../lib/cn'

/** First column of the images, volumes and networks tables: icon + name + one line of description */
export function NameCell({ icon, tone = 'bg-field text-ink-2', name, tag, project, sub, q = '' }: { icon: string; tone?: string; name: string; tag?: ReactNode; project?: string; sub: string; q?: string }) {
  return (
    <div className="flex min-w-0 items-center gap-3">
      <span className={cn('flex size-8 shrink-0 items-center justify-center rounded-md', tone)}>
        <Icon d={icon} size={16} stroke={1.7} />
      </span>
      <div className="min-w-0">
        <div className="flex items-center gap-2">
          <span className="truncate font-mono text-[13px]" title={name}>
            <Highlight text={name} q={q} />
          </span>
          {tag && <span className="shrink-0 rounded bg-tint/[0.06] px-1.5 py-px text-[10.5px] text-sub">{tag}</span>}
          {project && (
            <span className="hidden shrink-0 items-center gap-1 rounded bg-tint/[0.06] px-1.5 py-px text-[10.5px] text-sub sm:inline-flex">
              <Icon d={ICON.layers} size={10} stroke={2} />
              <Highlight text={project} q={q} />
            </span>
          )}
        </div>
        <div className="mt-0.5 truncate text-xs text-sub" title={sub}>
          <Highlight text={sub} q={q} />
        </div>
      </div>
    </div>
  )
}
