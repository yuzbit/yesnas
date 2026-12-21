import { useCallback, useEffect, useId, useRef, useState, type ComponentProps, type InputHTMLAttributes, type KeyboardEvent, type ReactNode } from 'react'
import { Highlight } from './Highlight'
import { cn } from '../lib/cn'
import { Icon } from './Icon'
import { ICON } from './icons'
import { Popover } from './overlay'
import { t } from '../lib/i18n'
import { checkBox } from '../lib/checkbox'

/** Form item: label + control + hint/error */
export function Field({ label, hint, error, children, className }: { label: ReactNode; hint?: ReactNode; error?: string | false; children: (id: string) => ReactNode; className?: string }) {
  const id = useId()
  return (
    <div className={cn('flex min-w-0 flex-col gap-1.5', className)}>
      <label htmlFor={id} className="text-[13px] font-medium text-ink">
        {label}
      </label>
      {children(id)}
      {error ? (
        <p role="alert" className="flex items-center gap-1.5 text-xs text-red-300">
          <Icon d={ICON.alert} size={12} stroke={2} />
          {error}
        </p>
      ) : (
        hint && <p className="text-xs leading-5 text-sub">{hint}</p>
      )}
    </div>
  )
}

export function Input({ className, invalid, suffix, ...rest }: ComponentProps<'input'> & { invalid?: boolean; suffix?: ReactNode }) {
  if (suffix)
    return (
      <div className={cn('field flex items-center gap-2 px-0 focus-within:border-accent', invalid && 'border-red-300/60', className)}>
        <input {...rest} className="h-full min-w-0 flex-1 bg-transparent px-3 outline-none placeholder:text-mute" />
        <span className="pr-3 font-mono text-xs text-sub">{suffix}</span>
      </div>
    )
  return <input {...rest} aria-invalid={invalid || undefined} className={cn('field', invalid && 'border-red-300/60', className)} />
}

/** Search box: when it has content, a button on the right clears it in one click; Esc works too */
export function SearchInput({
  value,
  onChange,
  className,
  size = 'sm',
  ...rest
}: Omit<InputHTMLAttributes<HTMLInputElement>, 'value' | 'onChange' | 'size'> & { value: string; onChange: (v: string) => void; size?: 'sm' | 'md' }) {
  return (
    <div className={cn('relative', className)}>
      <Icon d={ICON.search} size={14} stroke={2} className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-mute" />
      <Input
        aria-label={rest.placeholder}
        autoComplete="off"
        spellCheck={false}
        {...rest}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => e.key === 'Escape' && value && (e.stopPropagation(), onChange(''))}
        className={cn('pr-8 pl-8', size === 'sm' && 'h-8')}
      />
      {value && (
        <button type="button" aria-label={t`Clear search`} onClick={() => onChange('')} className="absolute inset-y-0 right-0 flex w-8 items-center justify-center text-mute hover:text-ink">
          <Icon d={ICON.close} size={12} stroke={2.2} />
        </button>
      )}
    </div>
  )
}

/** Segmented control: a few mutually exclusive options */
export function Segmented<T extends string>({
  value,
  onChange,
  options,
  label,
  size = 'md',
  full,
}: {
  value: T
  onChange: (v: T) => void
  options: { id: T; name: ReactNode }[]
  label: string
  size?: 'sm' | 'md'
  /** fill the whole row, items of equal width */ full?: boolean
}) {
  return (
    <div role="radiogroup" aria-label={label} className={cn('rounded-md border border-edge bg-seg-bg p-0.5', full ? 'flex w-full' : 'inline-flex', size === 'sm' ? 'h-8' : 'h-9')}>
      {options.map((o) => {
        const on = o.id === value
        return (
          <button
            key={o.id}
            type="button"
            role="radio"
            aria-checked={on}
            onClick={() => onChange(o.id)}
            className={cn(
              'flex items-center gap-1.5 rounded-[4px] text-[13px] whitespace-nowrap transition-colors',
              full ? 'min-w-0 flex-1 justify-center px-1' : 'px-3',
              on ? 'bg-seg font-medium text-ink shadow-sm' : 'text-sub hover:text-ink',
            )}
          >
            {o.name}
          </button>
        )
      })}
    </div>
  )
}

/** Like Segmented but several can be on; none on means All, and picking All clears the rest */
export function MultiSegmented<T extends string>({ value, onChange, options, all, label, size = 'md' }: { value: T[]; onChange: (v: T[]) => void; options: { id: T; name: ReactNode }[]; all: ReactNode; label: string; size?: 'sm' | 'md' }) {
  const item = (on: boolean, name: ReactNode, click: () => void, key: string) => (
    <button
      key={key}
      type="button"
      role="checkbox"
      aria-checked={on}
      onClick={click}
      className={cn('flex items-center gap-1.5 rounded-[4px] px-3 text-[13px] whitespace-nowrap transition-colors', on ? 'bg-seg font-medium text-ink shadow-sm' : 'text-sub hover:text-ink')}
    >
      {name}
    </button>
  )
  return (
    <div role="group" aria-label={label} className={cn('inline-flex rounded-md border border-edge bg-seg-bg p-0.5', size === 'sm' ? 'h-8' : 'h-9')}>
      {item(value.length === 0, all, () => onChange([]), '')}
      {options.map((o) =>
        item(
          value.includes(o.id),
          o.name,
          () => {
            const next = value.includes(o.id) ? value.filter((x) => x !== o.id) : [...value, o.id]
            // Everything picked is the same as none picked
            onChange(next.length === options.length ? [] : next)
          },
          o.id,
        ),
      )}
    </div>
  )
}

/** Checkbox */
export function Checkbox({
  checked,
  onChange,
  label,
  indeterminate,
  disabled,
  onImage,
  children,
}: {
  checked: boolean
  onChange: (v: boolean) => void
  label?: string
  indeterminate?: boolean
  disabled?: boolean
  /** for use on images, readable on any background */ onImage?: boolean
  children?: ReactNode
}) {
  const box = (
    <button
      type="button"
      role="checkbox"
      aria-checked={indeterminate ? 'mixed' : checked}
      aria-label={children ? undefined : label}
      disabled={disabled}
      onClick={(e) => {
        e.stopPropagation()
        // Safari: when the click lands on the checkmark, the checkmark is removed after the toggle, so the outer label thinks the text was clicked and forwarding another click would check it again
        e.preventDefault()
        onChange(!checked)
      }}
      className={cn(checkBox(checked || !!indeterminate, onImage), 'outline-none focus-visible:ring-2 focus-visible:ring-accent/40 disabled:opacity-50')}
    >
      {indeterminate ? <span className="h-0.5 w-2 rounded-full bg-white" /> : checked && <Icon d={ICON.check} size={12} stroke={3} />}
    </button>
  )
  if (!children) return box
  return (
    // Clicking the text makes the browser forward the click to the inner button; don't toggle here as well, or it toggles twice and nothing changes
    <label className={cn('flex items-start gap-2.5 text-sm', disabled ? 'cursor-default' : 'cursor-pointer')}>
      <span className="mt-px" onClick={(e) => e.stopPropagation()}>
        {box}
      </span>
      <span className="min-w-0">{children}</span>
    </label>
  )
}

type SelectOption<T extends string = string> = { id: T; name: string; sub?: string; hint?: string; group?: string; keywords?: string }

/**
 * Dropdown select (unified style, replaces native select).
 * options can be plain strings; with more than 10 options it has search by default. Supports arrow keys, Enter and Esc.
 */
export function Select<T extends string>({
  value,
  onChange,
  options,
  label,
  id,
  disabled,
  size = 'md',
  searchable,
  placeholder = t`Search`,
  width,
  mono,
  className,
}: {
  value: T
  onChange: (v: T) => void
  options: readonly (SelectOption<T> | T)[]
  /** accessible name; provided by the label inside Field, so it can be omitted */
  label?: string
  id?: string
  disabled?: boolean
  size?: 'sm' | 'md'
  searchable?: boolean
  placeholder?: string
  /** fixed popover width; by default it fits the content, no narrower than the trigger button (at least 240px with search) */
  width?: number
  /** use a monospace font for options (times, version numbers, etc.) */
  mono?: boolean
  className?: string
}) {
  const opts: SelectOption<T>[] = options.map((o) => (typeof o === 'string' ? { id: o, name: o } : o))
  const search = searchable ?? opts.length > 10
  const [open, setOpen] = useState(false)
  const [q, setQ] = useState('')
  const [active, setActive] = useState(0)
  const [w, setW] = useState(200)
  const anchor = useRef<HTMLButtonElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const center = useRef(false)
  const listId = useId()
  const cur = opts.find((o) => o.id === value)
  const words = q.trim().toLowerCase().split(/\s+/).filter(Boolean)
  const shown = words.length ? opts.filter((o) => words.every((x) => `${o.name} ${o.sub ?? ''} ${o.hint ?? ''} ${o.keywords ?? ''}`.toLowerCase().includes(x))) : opts

  const show = () => {
    if (disabled) return
    center.current = true
    setQ('')
    setActive(
      Math.max(
        0,
        opts.findIndex((o) => o.id === value),
      ),
    )
    // by default fit the options' content, no narrower than the trigger button; at least 240px with search so the search box fits
    setW(Math.max(search ? 240 : 0, anchor.current?.offsetWidth ?? 0))
    setOpen(true)
  }
  const close = useCallback(() => setOpen(false), [])
  const pick = (o: SelectOption<T>) => {
    setOpen(false)
    anchor.current?.focus()
    if (o.id !== value) onChange(o.id)
  }

  // after opening, focus the search box (or the list). The popover is measured off-screen on its first frame, so do this on the next frame
  useEffect(() => {
    if (!open) return
    const raf = requestAnimationFrame(() => (search ? input.current : list.current)?.focus({ preventScroll: true }))
    return () => cancelAnimationFrame(raf)
  }, [open, search])
  // on open, scroll the current item to the middle and keep the highlight visible when it moves; scroll only the list itself, since scrollIntoView also scrolls the page and closes the popover
  useEffect(() => {
    const box = list.current
    const el = box?.querySelector<HTMLElement>(`[data-i="${active}"]`)
    if (!open || !box || !el) return
    const top = el.offsetTop
    if (center.current) ((center.current = false), (box.scrollTop = top - box.clientHeight / 2 + el.offsetHeight / 2))
    else if (top < box.scrollTop) box.scrollTop = top - 6
    else if (top + el.offsetHeight > box.scrollTop + box.clientHeight) box.scrollTop = top + el.offsetHeight - box.clientHeight + 6
  }, [open, active])

  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      setActive((a) => Math.max(0, Math.min(shown.length - 1, a + (e.key === 'ArrowDown' ? 1 : -1))))
    } else if (e.key === 'Enter' && shown[active]) {
      e.preventDefault()
      pick(shown[active])
    }
  }

  return (
    <>
      <button
        ref={anchor}
        id={id}
        type="button"
        disabled={disabled}
        aria-label={label}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => (open ? close() : show())}
        onKeyDown={(e) => (e.key === 'ArrowDown' || e.key === 'ArrowUp') && !open && (e.preventDefault(), show())}
        className={cn(
          'field flex items-center gap-2 pr-2.5 text-left disabled:cursor-not-allowed disabled:opacity-50',
          size === 'sm' && 'h-8 text-[13px]',
          // remove the outer glow when open so the button and dropdown edges line up
          open && 'border-accent/70 ring-0 focus:ring-0',
          className,
        )}
      >
        <span className={cn('min-w-0 flex-1 truncate', mono && 'font-mono text-[13px]')}>{cur?.name ?? t`Choose…`}</span>
        {cur?.hint && <span className="shrink-0 font-mono text-xs text-sub">{cur.hint}</span>}
        <Icon d={ICON.chevron} size={14} stroke={2} className={cn('shrink-0 text-sub transition-transform', open && 'rotate-180')} />
      </button>
      <Popover open={open} onClose={close} anchor={anchor} align="start" width={width} minWidth={w} className="!p-0">
        {search && (
          <div className="relative border-b border-edge p-1.5">
            <Icon d={ICON.search} size={14} stroke={2} className="pointer-events-none absolute top-1/2 left-4 -translate-y-1/2 text-mute" />
            <input
              ref={input}
              value={q}
              onChange={(e) => (setQ(e.target.value), setActive(0))}
              onKeyDown={onKey}
              placeholder={placeholder}
              aria-label={placeholder}
              aria-controls={listId}
              aria-activedescendant={shown[active] ? `${listId}-${active}` : undefined}
              className="h-9 w-full rounded-md bg-transparent pr-2 pl-8 text-sm text-ink outline-none placeholder:text-mute"
            />
          </div>
        )}
        <div
          ref={list}
          id={listId}
          role="listbox"
          aria-label={label}
          tabIndex={search ? -1 : 0}
          onKeyDown={search ? undefined : onKey}
          className="relative max-h-[320px] overflow-y-auto overscroll-contain p-1.5 outline-none"
        >
          {shown.length === 0 && <div className="px-2.5 py-6 text-center text-[13px] text-sub">{t`No results for "${q.trim()}"`}</div>}
          {shown.map((o, i) => {
            const head = o.group && o.group !== shown[i - 1]?.group
            const on = o.id === value
            return (
              <div key={o.id}>
                {head && <div className={cn('px-2.5 pb-1 text-[11px] font-medium text-mute', i > 0 ? 'mt-1 border-t border-edge pt-2.5' : 'pt-2')}>{o.group}</div>}
                <div
                  id={`${listId}-${i}`}
                  data-i={i}
                  role="option"
                  aria-selected={on}
                  title={o.name}
                  onMouseMove={() => active !== i && setActive(i)}
                  onClick={() => pick(o)}
                  className={cn('flex h-9 cursor-pointer items-center gap-2.5 rounded-md px-2.5 text-[13px] text-ink', i === active && 'bg-tint/[0.06]')}
                >
                  <span className="flex size-3.5 shrink-0 items-center justify-center text-accent">{on && <Icon d={ICON.check} size={13} stroke={2.6} />}</span>
                  <span className={cn('min-w-0 truncate', on && 'font-medium', mono && 'font-mono')}>
                    <Highlight text={o.name} q={words} />
                  </span>
                  <span className="min-w-0 flex-1 truncate text-xs text-sub">{o.sub && <Highlight text={o.sub} q={words} />}</span>
                  {o.hint && <span className="shrink-0 font-mono text-[11px] text-mute">{o.hint}</span>}
                </div>
              </div>
            )
          })}
        </div>
      </Popover>
    </>
  )
}

/** Multi-select tile: icon on top, name below, blue outline + top-right checkmark when selected. Use in a grid */
export function Tile({
  on,
  onChange,
  icon,
  label,
  sub,
  disabled,
  dim,
  title,
}: {
  on: boolean
  onChange?: (v: boolean) => void
  icon: ReactNode
  label: string
  sub?: string
  disabled?: boolean
  dim?: boolean
  title?: string
}) {
  return (
    <button
      type="button"
      role="checkbox"
      aria-checked={on}
      disabled={disabled}
      title={title}
      onClick={() => onChange?.(!on)}
      className={cn(
        'group relative flex min-w-0 flex-col items-center gap-1.5 rounded-lg border px-1.5 pt-3 pb-2.5 text-center transition-colors disabled:cursor-default',
        on ? 'border-accent/55 bg-accent/[0.07]' : 'border-dash/50 bg-field/20 enabled:hover:border-dash enabled:hover:bg-field/50',
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          'absolute top-1.5 right-1.5 flex size-3.5 items-center justify-center rounded-full transition-colors',
          on ? 'bg-accent text-white' : 'border border-dash/80 opacity-0 group-enabled:group-hover:opacity-100',
        )}
      >
        {on && <Icon d={ICON.check} size={9} stroke={3} />}
      </span>
      <span className={cn('transition-opacity', dim && 'opacity-45')}>{icon}</span>
      <span className="w-full">
        <span className={cn('block truncate text-[13px] leading-4', on ? 'text-ink' : 'text-sub', dim && 'text-mute')}>{label}</span>
        {sub && <span className="mt-0.5 block truncate text-[11px] leading-3.5 text-mute">{sub}</span>}
      </span>
    </button>
  )
}

/** "More options": things with defaults that rarely need changing go here */
/** bare: don't collapse, show the contents directly. label: instead of "More options" */
export function More({ open, onChange, bare, label, children }: { open: boolean; onChange: (v: boolean) => void; bare?: boolean; label?: string; children: ReactNode }) {
  if (bare) return <div className="space-y-5">{children}</div>
  return (
    <div>
      <button type="button" aria-expanded={open} onClick={() => onChange(!open)} className="flex items-center gap-1.5 text-[13px] text-sub transition-colors hover:text-ink">
        <Icon d={ICON.chevronRight} size={13} stroke={2} className={cn('transition-transform', open && 'rotate-90')} />
        {label ?? t`More options`}
      </button>
      {open && <div className="mt-4 space-y-5">{children}</div>}
    </div>
  )
}
