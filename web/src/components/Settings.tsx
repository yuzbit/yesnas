import type { ReactNode } from 'react'
import { Checkbox } from './form'
import { CardTitle, Dot } from './ui'
import { Icon } from './Icon'
import { ICON } from './icons'
import { cn } from '../lib/cn'

/** Settings row: title and description on the left, control on the right; row height matches table rows (60px). Description wraps when it doesn't fit; on phones the control moves to the next line if too wide */
export function SettingRow({ id, title, desc, children }: { id?: string; title: ReactNode; desc?: ReactNode; children?: ReactNode }) {
  return (
    <div id={id} className="flex scroll-mt-24 min-h-[60px] flex-wrap items-center justify-between gap-x-5 gap-y-2 border-t border-edge px-5 py-3 first:border-t-0 sm:flex-nowrap">
      <div className="min-w-0 flex-1 basis-28 max-sm:basis-[62%]">
        <div className="wrap-anywhere text-sm font-medium sm:truncate">{title}</div>
        {desc && <div className="mt-0.5 wrap-anywhere text-xs text-sub">{desc}</div>}
      </div>
      {children && <div className="flex shrink-0 items-center gap-2">{children}</div>}
    </div>
  )
}

/** A group of settings rows in a dialog, with a border around it */
export function SettingGroup({ children }: { children: ReactNode }) {
  return <div className="overflow-hidden rounded-lg border border-edge bg-canvas/40">{children}</div>
}

/** Checkbox row: for multi-select (e.g. notification channels), clicking the whole row toggles it; buttons such as "Configure" can go on the right */
export function CheckRow({
  title,
  desc,
  checked,
  onChange,
  disabled,
  children,
}: {
  title: string
  desc?: ReactNode
  checked: boolean
  onChange?: (v: boolean) => void
  disabled?: boolean
  children?: ReactNode
}) {
  const flip = () => !disabled && onChange?.(!checked)
  return (
    <div className="flex min-h-[60px] items-center gap-3.5 border-t border-edge px-5 py-3 first:border-t-0">
      <span className={disabled ? 'pointer-events-none opacity-50' : undefined}>
        <Checkbox checked={checked} onChange={flip} label={title} />
      </span>
      <div className={disabled ? 'min-w-0 flex-1' : 'min-w-0 flex-1 cursor-pointer select-none'} onClick={flip}>
        <div className="wrap-anywhere text-sm font-medium sm:truncate">{title}</div>
        {desc && <div className="mt-0.5 wrap-anywhere text-xs text-sub sm:truncate">{desc}</div>}
      </div>
      {children && <div className="flex shrink-0 items-center gap-2">{children}</div>}
    </div>
  )
}

/** Settings card: title bar + several settings rows; equal height when side by side in a grid */
/** actions go on the right of the title, such as a button that acts on the whole group */
export function SettingsPanel({ id, title, actions, children }: { id?: string; title: string; actions?: ReactNode; children: ReactNode }) {
  return (
    <section id={id} className="card flex scroll-mt-20 flex-col">
      <CardTitle title={title}>{actions}</CardTitle>
      <div className="flex-1">{children}</div>
    </section>
  )
}

/** A row that opens a dialog: title and note on the left, the current value and an arrow on the right */
export function NavRow({
  id,
  title,
  desc,
  value,
  dot,
  onClick,
  disabled,
}: {
  id?: string
  title: ReactNode
  desc?: ReactNode
  value?: ReactNode
  dot?: 'ok' | 'warn' | 'bad' | 'mute'
  onClick?: () => void
  disabled?: boolean
}) {
  return (
    <button
      id={id}
      type="button"
      disabled={disabled || !onClick}
      onClick={onClick}
      className="flex min-h-[60px] w-full scroll-mt-24 items-center gap-4 border-t border-edge px-5 py-3 text-left transition-colors first:border-t-0 enabled:hover:bg-tint/[0.03] disabled:cursor-default"
    >
      <span className="min-w-0 flex-1">
        <span className="block wrap-anywhere text-sm font-medium sm:truncate">{title}</span>
        {desc && <span className="mt-0.5 block wrap-anywhere text-xs text-sub">{desc}</span>}
      </span>
      {value != null && (
        <span className="flex max-w-[55%] min-w-0 items-center gap-2 text-[13px] text-ink-2">
          {dot && <Dot tone={dot} />}
          <span className="min-w-0 truncate">{value}</span>
        </span>
      )}
      <Icon d={ICON.chevronRight} size={16} className={cn('-mr-1 shrink-0 text-sub', (disabled || !onClick) && 'invisible')} />
    </button>
  )
}

/** One line in a settings dialog: label (and a note or error) on the left, its control on the right; off greys it out */
export function DialogRow({ label, desc, error, off, children }: { label: ReactNode; desc?: ReactNode; error?: string | false; off?: boolean; children?: ReactNode }) {
  return (
    <div className={cn('flex min-h-[52px] items-center justify-between gap-4 border-b border-edge py-2.5 last:border-b-0', off && 'pointer-events-none opacity-45')}>
      <div className="min-w-0">
        <div className="text-sm">{label}</div>
        {error ? <div className="mt-0.5 text-xs text-red-300">{error}</div> : desc && <div className="mt-0.5 wrap-anywhere text-xs text-sub">{desc}</div>}
      </div>
      {children && <div className="flex shrink-0 items-center gap-2">{children}</div>}
    </div>
  )
}
