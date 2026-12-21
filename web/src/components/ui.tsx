import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { cn } from '../lib/cn'
import { Icon } from './Icon'
import { ICON } from './icons'
import { t } from '../lib/i18n'

/** Progress bar (thin) */
export function Bar({ pct, tone = 'bg-ink', className = '', thin }: { pct: number; tone?: string; className?: string; thin?: boolean }) {
  return (
    <div className={`${thin ? 'h-[3px]' : 'h-1'} overflow-hidden rounded-sm bg-track ${className}`}>
      <div className={`h-full rounded-sm transition-[width] duration-700 ${tone}`} style={{ width: `${Math.min(100, pct)}%` }} />
    </div>
  )
}

export function IconButton({
  label,
  d,
  onClick,
  fill,
  size = 'md',
  danger,
  disabled,
  className = '',
}: {
  label: string
  d: string
  onClick?: () => void
  danger?: boolean
  disabled?: boolean
  fill?: boolean
  size?: 'sm' | 'md'
  className?: string
}) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={onClick}
      data-act
      className={cn(
        'flex shrink-0 items-center justify-center rounded-md text-sub transition hover:bg-tint/[0.07] disabled:pointer-events-none disabled:opacity-40',
        danger ? 'hover:text-red-300' : 'hover:text-ink',
        size === 'sm' ? 'size-8' : 'size-9',
        className,
      )}
    >
      <Icon d={d} size={size === 'sm' ? 13 : 15} stroke={2} fill={fill} />
    </button>
  )
}

const BTN = {
  primary: 'bg-ink text-canvas hover:bg-ink/85',
  secondary: 'btn-2 border border-edge bg-field text-ink hover:border-dash hover:bg-track',
  ghost: 'text-sub hover:bg-tint/[0.06] hover:text-ink',
  danger: 'bg-bad text-white hover:bg-[#e5372a]',
  accent: 'bg-accent text-white hover:bg-[#5d99ff]',
}

type ButtonProps = {
  children?: ReactNode
  onClick?: () => void
  variant?: keyof typeof BTN
  size?: 'sm' | 'md'
  icon?: string
  className?: string
  disabled?: boolean
  loading?: boolean
  title?: string
  type?: 'button' | 'submit'
  form?: string
  'data-autofocus'?: boolean
}

/** Button: primary main action (white) · secondary default · ghost text · danger destructive · accent blue */
export function Button({ children, onClick, variant = 'secondary', size = 'md', icon, className, disabled, loading, type = 'button', form, ...rest }: ButtonProps) {
  return (
    <button
      type={type}
      form={form}
      {...rest}
      onClick={onClick}
      disabled={disabled || loading}
      data-icon={(!!icon && !!children) || undefined}
      data-act
      className={cn(
        'inline-flex shrink-0 items-center justify-center gap-1.5 rounded-md font-medium whitespace-nowrap transition-colors active:scale-[0.98] disabled:pointer-events-none disabled:opacity-40',
        size === 'sm' ? 'h-8 px-3 text-[13px]' : 'h-9 px-3.5 text-[13px]',
        BTN[variant],
        className,
      )}
    >
      {loading ? <Spinner size={14} /> : icon && <Icon d={icon} size={14} stroke={2} />}
      {children}
    </button>
  )
}

/** When view-only: switches and selects inside become unclickable, buttons are hidden */
export function ReadOnly({ on, children }: { on: boolean; children: ReactNode }) {
  if (!on) return children
  return (
    <fieldset disabled className="contents [&_[data-act]]:hidden">
      {children}
    </fieldset>
  )
}

/** Round button to the right of the page title on mobile */
export function RoundButton({ icon, ...rest }: { icon: string; onClick: () => void; 'aria-label': string }) {
  return (
    <button type="button" {...rest} className="flex size-9 shrink-0 items-center justify-center rounded-full bg-field text-ink active:bg-track">
      <Icon d={icon} size={18} stroke={icon === ICON.more ? 2.6 : 1.8} />
    </button>
  )
}

/** Dialog footer: cancel + main button. With form, the main button submits that form */
/** Cancel and main button at the bottom of a dialog; when onClick returns a Promise, the main button shows loading until it completes and can't be clicked twice */
export function DialogActions({ onCancel, onClick, loading, ...main }: Omit<ButtonProps, 'type'> & { onCancel: () => void }) {
  const [busy, setBusy] = useState(false)
  const click =
    onClick &&
    (() => {
      const r: unknown = onClick()
      if (r instanceof Promise) {
        setBusy(true)
        void r.finally(() => setBusy(false))
      }
    })
  return (
    <>
      <Button onClick={onCancel}>{t`Cancel`}</Button>
      <Button variant="primary" type={main.form ? 'submit' : 'button'} {...main} loading={loading || busy} onClick={click} />
    </>
  )
}

/** Loading indicator */
export function Spinner({ size = 16, className }: { size?: number; className?: string }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" aria-hidden="true" className={cn('animate-spin', className)}>
      <circle cx="12" cy="12" r="9" stroke="currentColor" strokeOpacity="0.2" strokeWidth="2.5" />
      <path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" strokeWidth="2.5" strokeLinecap="round" />
    </svg>
  )
}

/** Keyboard key */
export function Kbd({ children }: { children: ReactNode }) {
  return <kbd className="inline-flex h-5 min-w-5 items-center justify-center rounded-sm border border-edge bg-field px-1 font-mono text-[11px] text-sub">{children}</kbd>
}

const CALLOUT = { info: { icon: ICON.info, ic: 'text-accent' }, ok: { icon: ICON.okCircle, ic: 'text-ok' }, warn: { icon: ICON.alert, ic: 'text-warn' }, bad: { icon: ICON.x, ic: 'text-red-400' } }

/** Notice bar: in-page notes, warnings, errors */
/** Notices and errors: icon, title, description, an action on the right. No background, so inside a card or dialog it doesn't make a box in a box */
export function Callout({ tone = 'info', title, children, action }: { tone?: keyof typeof CALLOUT; title: ReactNode; children?: ReactNode; action?: ReactNode }) {
  const t = CALLOUT[tone]
  return (
    <div role={tone === 'bad' ? 'alert' : undefined} className="flex items-start gap-3">
      <Icon d={t.icon} size={18} stroke={1.8} className={cn('mt-px shrink-0', t.ic)} />
      <div className="min-w-0 flex-1">
        <div className="text-sm font-medium">{title}</div>
        {children && <div className="mt-1 text-[13px] leading-5 text-sub">{children}</div>}
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </div>
  )
}

/** Empty state */
export function EmptyState({ icon = ICON.box, title, desc, action }: { icon?: string; title: ReactNode; desc?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center px-6 py-16 text-center">
      <div className="flex size-12 items-center justify-center rounded-lg border border-edge bg-field text-sub">
        <Icon d={icon} size={22} stroke={1.5} />
      </div>
      <div className="mt-4 text-[15px] font-medium">{title}</div>
      {desc && <p className="mt-1.5 max-w-sm text-[13px] leading-5 text-sub">{desc}</p>}
      {action && <div className="mt-5">{action}</div>}
    </div>
  )
}

/** Bordered list: a group of items in details or dialogs, each an li */
export function List({ children, className }: { children: ReactNode; className?: string }) {
  return <ul className={cn('divide-y divide-edge overflow-hidden rounded-lg border border-edge', className)}>{children}</ul>
}

/** One-line note when a list is empty */
export function Blank({ children }: { children: ReactNode }) {
  return <p className="rounded-lg border border-dashed border-edge px-4 py-5 text-center text-[13px] text-sub">{children}</p>
}

/** Key-value list (detail panel) */
export function KeyValues({ items }: { items: [ReactNode, ReactNode][] }) {
  return (
    <dl className="divide-y divide-edge">
      {items.map(([k, v], i) => (
        <div key={i} className="flex items-center justify-between gap-6 py-3 text-sm">
          <dt className="shrink-0 text-sub">{k}</dt>
          <dd className="min-w-0 truncate text-right">{v}</dd>
        </div>
      ))}
    </dl>
  )
}

export function Toggle({ on, onChange, label, disabled }: { on: boolean; onChange: (v: boolean) => void; label: string; disabled?: boolean }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={on}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!on)}
      className={`relative h-[22px] w-[38px] shrink-0 rounded-full transition-colors disabled:cursor-default disabled:opacity-40 ${on ? 'bg-accent' : 'bg-tint/[0.16]'}`}
    >
      <span className={`absolute top-[3px] size-4 rounded-full bg-white transition-all ${on ? 'left-[19px]' : 'left-[3px]'}`} />
    </button>
  )
}

const BADGE = { ok: 'bg-ok/12 text-ok', warn: 'bg-warn/15 text-orange-300', bad: 'bg-bad/15 text-red-300', info: 'bg-accent/15 text-blue-300', muted: 'bg-tint/[0.06] text-sub' }

export function Badge({ tone = 'muted', children }: { tone?: keyof typeof BADGE; children: ReactNode }) {
  return <span className={`inline-flex h-[22px] shrink-0 items-center rounded-md px-2 text-xs ${BADGE[tone]}`}>{children}</span>
}

export function Dot({ tone }: { tone: 'ok' | 'warn' | 'bad' | 'accent' | 'mute' }) {
  const c = { ok: 'bg-ok', warn: 'bg-warn', bad: 'bg-bad', accent: 'bg-accent', mute: 'bg-mute' }[tone]
  return <span aria-hidden="true" className={`size-[7px] shrink-0 rounded-full ${c}`} />
}

/** Secondary menu: text + count, the selected one has a white underline */
export function Tabs<T extends string>({ items, value, onChange, label }: { items: { id: T; name: string; count?: ReactNode }[]; value: T; onChange: (id: T) => void; label: string }) {
  return (
    <nav aria-label={label} className="flex gap-6 overflow-x-auto overflow-y-hidden [scrollbar-width:none] md:gap-7 md:shadow-[inset_0_-1px_0_var(--color-edge)]">
      {items.map((t) => {
        const on = t.id === value
        return (
          <button
            key={t.id}
            type="button"
            onClick={() => onChange(t.id)}
            aria-current={on ? 'page' : undefined}
            className={cn(
              'flex h-11 shrink-0 items-center gap-2 text-[15px] font-medium whitespace-nowrap transition-colors md:text-sm',
              on ? 'text-ink md:shadow-[inset_0_-2px_0_var(--color-ink)]' : 'text-mute hover:text-ink md:text-sub',
            )}
          >
            {t.name}
            {t.count != null && <span className={cn('font-mono text-[11px] font-normal text-mute max-md:hidden')}>{t.count}</span>}
          </button>
        )
      })}
    </nav>
  )
}

/** Page title */
export function PageHead({ title, meta, children }: { title: string; meta?: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-x-4 gap-y-3 pt-1 md:flex-wrap md:gap-x-6 md:pt-8">
      <div className="flex min-w-0 items-baseline gap-3">
        <h1 className="truncate text-[32px] leading-11 font-semibold tracking-tight md:text-[28px] md:leading-normal">{title}</h1>
        {meta && <span className="font-mono text-xs text-sub max-md:hidden">{meta}</span>}
      </div>
      {/* on mobile, buttons with an icon keep only the icon */}
      {children && (
        <div className="flex shrink-0 items-center gap-2 max-md:[&_[data-icon]]:size-9 max-md:[&_[data-icon]]:gap-0 max-md:[&_[data-icon]]:rounded-full max-md:[&_[data-icon]]:p-0 max-md:[&_[data-icon]]:text-[0px] max-md:[&_[data-icon]_svg]:size-4">
          {children}
        </div>
      )}
    </div>
  )
}

/** The small ↗ mark in the corner of a phone card that opens a page */
export function OpenMark() {
  return (
    <span aria-hidden="true" className="flex size-[26px] shrink-0 items-center justify-center rounded-lg border border-edge text-sub">
      <svg viewBox="0 0 12 12" className="size-3" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
        <path d="M3.5 8.5l5-5M4.5 3.5h4v4" />
      </svg>
    </span>
  )
}

/** A phone card: label and ↗ on top, a big number, a gray line under it, and anything else below */
export function PhoneCard({ href, label, value, unit, sub, wide, children }: { href: string; label: string; value: ReactNode; unit?: string; sub?: ReactNode; wide?: boolean; children?: ReactNode }) {
  return (
    <a href={href} className={cn('block min-w-0 rounded-lg bg-card p-4 active:opacity-70', wide && 'col-span-2')}>
      <div className="flex items-center justify-between gap-2 text-[13px] text-sub">
        <span className="truncate">{label}</span>
        <OpenMark />
      </div>
      <div className={cn('mt-1 truncate font-light tracking-tight tabular-nums', wide ? 'text-[38px] leading-[1.15]' : 'text-[30px] leading-[1.2]')}>
        {value}
        {unit && <span className="ml-1.5 text-[14px] font-normal tracking-normal text-sub">{unit}</span>}
      </div>
      {sub && <div className="mt-0.5 truncate text-[12px] text-mute">{sub}</div>}
      {children}
    </a>
  )
}

/** Section title outside cards */
export function SectionHead({ title, meta, children }: { title: string; meta?: ReactNode; children?: ReactNode }) {
  return (
    <div className="mb-3 flex min-h-[34px] items-center justify-between gap-3">
      <div className="flex min-w-0 items-baseline gap-2.5">
        <h2 className="text-[15px] font-medium">{title}</h2>
        {meta != null && <span className="truncate text-[13px] text-sub">{meta}</span>}
      </div>
      {children && <div className="flex shrink-0 items-center gap-4 text-[13px]">{children}</div>}
    </div>
  )
}

/** On mobile the page title already has the name, so the card inside doesn't repeat it; with no buttons the whole title bar is removed */
export const UNDER_TITLE = 'max-md:[&_[data-name]]:hidden max-md:[&_[data-head]:not(:has([data-acts]))]:hidden'

/** Applies UNDER_TITLE only while it holds a single card: with several cards each keeps its own title */
export function UnderTitle({ className, children }: { className?: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null)
  const [many, setMany] = useState(false)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const check = () => setMany(el.querySelectorAll('[data-head]').length > 1)
    check()
    const watch = new MutationObserver(check)
    watch.observe(el, { childList: true, subtree: true })
    return () => watch.disconnect()
  }, [])
  return (
    <div ref={ref} className={cn(className, !many && UNDER_TITLE)}>
      {children}
    </div>
  )
}

/** Card title bar: title + count/description, main button on the right; a divider line below */
export function CardTitle({ title, meta, children }: { title: string; meta?: ReactNode; children?: ReactNode }) {
  return (
    <div data-head className="card-pad flex flex-wrap items-center justify-between gap-3 border-b border-edge sm:flex-nowrap">
      <div className="flex min-w-0 items-baseline gap-2.5">
        <h2 data-name className="shrink-0 text-base font-medium">
          {title}
        </h2>
        {meta != null && <span className="truncate text-sm text-sub">{meta}</span>}
      </div>
      {children && (
        <div data-acts className="flex flex-wrap items-center gap-2 sm:-my-1.5 sm:shrink-0 sm:flex-nowrap">
          {children}
        </div>
      )}
    </div>
  )
}

/** Speed test running: three dots, the outer ones take turns hitting the middle one */
export function Knock({ className, label = t`Testing speed…` }: { className?: string; label?: string }) {
  const dot = 'size-[5px] rounded-full bg-current'
  return (
    <span role="status" aria-label={label} className={cn('inline-flex h-4 items-center gap-[2px] text-sub', className)}>
      <span className={cn(dot, 'animate-[knock-l_1.2s_ease-in-out_infinite]')} />
      <span className={dot} />
      <span className={cn(dot, 'animate-[knock-r_1.2s_ease-in-out_infinite]')} />
    </span>
  )
}
