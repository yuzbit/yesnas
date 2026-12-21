import { useCallback, useEffect, useLayoutEffect, useRef, useState, type MouseEvent as ReactMouseEvent, type ReactNode, type RefObject } from 'react'
import { menuFor, usePageLevel } from '../api/access'
import { createPortal } from 'react-dom'
import { cn } from '../lib/cn'
import { isTouch } from '../lib/device'
import { Icon } from './Icon'
import { ICON } from './icons'
import { t } from '../lib/i18n'

/** Enter/exit: mounted synchronously on open (so the node exists when focusing), on close the exit animation plays before unmounting */
function usePresence(open: boolean, ms = 180) {
  const [mounted, setMounted] = useState(open)
  if (open && !mounted) setMounted(true)
  useEffect(() => {
    if (open || !mounted) return
    const t = setTimeout(() => setMounted(false), ms)
    return () => clearTimeout(t)
  }, [open, mounted, ms])
  return { mounted, leaving: mounted && !open }
}

/**
 * During the close animation the content stays as it was before closing: after saving the data is already updated and the edited object cleared,
 * so recomputing with the new data would flash hints such as "already exists".
 * Recorded after 50 ms, so updates happening together with the close don't count.
 */
function useFrozen<T>(open: boolean, now: T): T {
  const shown = useRef<T | null>(null)
  useEffect(() => {
    if (!open) return
    const t = setTimeout(() => (shown.current = now), 50)
    return () => clearTimeout(t)
  })
  useEffect(() => {
    if (open) return () => void setTimeout(() => (shown.current = null), 200)
  }, [open])
  return open ? now : (shown.current ?? now)
}

/** Open modal layers (latest on top): with stacked dialogs, Esc closes only the top one */
const modalStack: object[] = []
/** Page overflow before the first layer opened; layers close in no fixed order, so restore only after all are closed */
let pageOverflow = ''
let locks = 0

/** Lock page scrolling; locked before painting so the page doesn't shift */
function useScrollLock(on: boolean) {
  useLayoutEffect(() => {
    if (!on) return
    const root = document.documentElement
    if (!locks++) pageOverflow = root.style.overflow
    root.style.overflow = 'hidden'
    return () => {
      if (!--locks) root.style.overflow = pageOverflow
    }
  }, [on])
}

/** When a popover opens: lock page scrolling, close on Esc, focus the first input */
function useModalBehavior(open: boolean, onClose: () => void, ref: RefObject<HTMLElement | null>, locked = open) {
  useScrollLock(locked)
  const close = useRef(onClose)
  close.current = onClose
  useEffect(() => {
    if (!open) return
    const token = {}
    modalStack.push(token)
    const prev = document.activeElement as HTMLElement | null
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || modalStack[modalStack.length - 1] !== token) return
      e.stopImmediatePropagation()
      close.current()
    }
    window.addEventListener('keydown', onKey)
    requestAnimationFrame(() => {
      // prefer focusing an input; with none, focus the panel itself to avoid a focus ring on a button
      // don't auto-focus an input on touch screens: you probably don't want to edit it, and it pops up the keyboard
      const el = ref.current?.querySelector<HTMLElement>(isTouch() ? 'button[data-autofocus]' : 'input:not([type=hidden]), select, textarea, [data-autofocus]')
      ;(el ?? ref.current)?.focus()
    })
    return () => {
      modalStack.splice(modalStack.indexOf(token), 1)
      window.removeEventListener('keydown', onKey)
      prev?.focus?.({ preventScroll: true })
    }
  }, [open, ref])
}

/** Close when the top-level route (the #/xxx part) changes; a ?query change on the same page doesn't trigger it */
function useCloseOnRouteChange(open: boolean, onClose: () => void) {
  const close = useRef(onClose)
  close.current = onClose
  useEffect(() => {
    if (!open) return
    const path = () => window.location.hash.split('?')[0]
    const start = path()
    const on = () => path() !== start && close.current()
    window.addEventListener('hashchange', on)
    return () => window.removeEventListener('hashchange', on)
  }, [open])
}

function CloseButton({ onClick }: { onClick: () => void }) {
  return (
    <button
      type="button"
      data-close
      aria-label={t`Close`}
      onClick={onClick}
      className="flex size-8 shrink-0 items-center justify-center rounded-md text-sub transition-colors hover:bg-tint/[0.07] hover:text-ink"
    >
      <Icon d={ICON.close} size={14} stroke={2} />
    </button>
  )
}

/**
 * A dialog with only a window, no title bar or footer; the content lays itself out.
 * When from finds a small window on the page, it grows out of it and shrinks back on close; the two windows cross-fade at the small end so they look like one.
 */
export function Floating({
  open,
  keep,
  onClose,
  onShown,
  from,
  label,
  className,
  children,
}: {
  open: boolean
  /** after collapsing, the content stays but is not visible */ keep?: boolean
  onClose: () => void
  onShown?: () => void
  from: () => HTMLElement | null
  label: string
  className?: string
  children: ReactNode
}) {
  const { mounted, leaving } = usePresence(open, 360)
  const ref = useRef<HTMLDivElement>(null)
  const live = useRef({ from, onShown })
  live.current = { from, onShown }
  useModalBehavior(open, onClose, ref)
  useLayoutEffect(() => {
    const win = ref.current
    if (!mounted || !win) return
    const still = matchMedia('(prefers-reduced-motion: reduce)').matches
    const small = still ? null : live.current.from()
    // don't leave the animation state after opening: it makes fixed content in the window no longer position relative to the screen, so it can't fill it
    const time: KeyframeAnimationOptions & { duration: number } = { duration: !small ? 180 : open ? 480 : 340, fill: open ? 'backwards' : 'both' }
    const run = (el: Element, from: Keyframe, to: Keyframe, more: KeyframeAnimationOptions) => el.animate(open ? [from, to] : [to, from], { ...time, ...more })
    const all: Animation[] = []
    if (small) {
      const a = small.getBoundingClientRect()
      const b = win.getBoundingClientRect()
      win.style.transformOrigin = '0 0'
      const move = `translate(${a.x - b.x}px, ${a.y - b.y}px) scale(${a.width / b.width}, ${a.height / b.height})`
      const swap = { duration: 160, delay: open ? 0 : time.duration - 160 }
      all.push(
        run(win, { transform: move }, { transform: 'none' }, { easing: 'cubic-bezier(0.32, 0.72, 0, 1)' }),
        run(win, { opacity: 0 }, { opacity: 1 }, swap),
        run(small, { opacity: 1 }, { opacity: 0 }, { ...swap, fill: 'both' }),
      )
    } else {
      win.style.transformOrigin = ''
      all.push(run(win, { opacity: 0, transform: still ? 'none' : 'scale(0.98)' }, { opacity: 1, transform: 'none' }, { easing: 'ease-out' }))
    }
    if (open)
      all[0].finished.then(
        () => live.current.onShown?.(),
        () => {},
      )
    return () => all.forEach((a) => a.cancel())
  }, [open, mounted])
  if (!mounted && !keep) return null
  return createPortal(
    <div className={cn('fixed inset-0 z-[60] justify-center overflow-clip', mounted ? 'flex' : 'hidden', leaving && 'pointer-events-none')}>
      <div aria-hidden="true" onClick={onClose} className={cn('absolute inset-0 bg-black/50', leaving ? 'animate-fade-out' : 'animate-fade-in')} style={{ animationDuration: '320ms' }} />
      <div ref={ref} role={mounted ? 'dialog' : undefined} aria-modal={mounted || undefined} aria-label={label} tabIndex={-1} className={cn('relative outline-none', className)}>
        {children}
      </div>
    </div>,
    document.body,
  )
}

/** Centered dialog: title + description + content + footer actions */
export function Dialog({
  open,
  onClose,
  size = 'md',
  ...content
}: {
  open: boolean
  onClose: () => void
  title: ReactNode
  desc?: ReactNode
  children?: ReactNode
  footer?: ReactNode
  size?: 'sm' | 'md' | 'lg' | 'xl'
}) {
  const { mounted, leaving } = usePresence(open)
  const { title, desc, children, footer } = useFrozen(open, content)
  const ref = useRef<HTMLDivElement>(null)
  useModalBehavior(open, onClose, ref)
  if (!mounted) return null
  const width = { sm: 'max-w-[420px]', md: 'max-w-[520px]', lg: 'max-w-[680px]', xl: 'max-w-[960px]' }[size]
  // don't intercept clicks during the exit animation, or a click on the page right after closing gets swallowed
  return createPortal(
    // React events bubble up the component tree through the Portal: stop submit at the overlay boundary so a nested dialog doesn't trigger the outer form
    <div onSubmit={(e) => e.stopPropagation()} className={cn('fixed inset-0 z-[60] flex items-center justify-center p-4', leaving && 'pointer-events-none')}>
      <div aria-hidden="true" onClick={onClose} className={cn('absolute inset-0 bg-black/60 backdrop-blur-sm', leaving ? 'animate-fade-out' : 'animate-fade-in')} />
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        className={cn('panel relative outline-none flex max-h-[calc(100dvh-32px)] sm:max-h-[calc(100dvh-48px)] w-full flex-col overflow-hidden', width, leaving ? 'animate-pop-out' : 'animate-pop-in')}
      >
        <div className="flex items-start justify-between gap-4 px-6 pt-5">
          <div className="min-w-0">
            <h2 className="text-lg font-semibold tracking-tight">{title}</h2>
            {desc && <p className="mt-1.5 text-sm leading-6 [overflow-wrap:anywhere] whitespace-pre-line text-sub">{desc}</p>}
          </div>
          <CloseButton onClick={onClose} />
        </div>
        {children && <div className="min-h-0 flex-1 overflow-y-auto px-6 pt-5 pb-6">{children}</div>}
        {!children && <div className="h-5" />}
        {footer && <div className="flex flex-wrap items-center justify-end gap-2 border-t border-edge px-6 py-3.5">{footer}</div>}
      </div>
    </div>,
    document.body,
  )
}

/** Right drawer: view details */
export function Sheet({
  open,
  onClose,
  title,
  meta,
  actions,
  children,
  width = 520,
}: {
  open: boolean
  onClose: () => void
  title: ReactNode
  meta?: ReactNode
  actions?: ReactNode
  children: ReactNode
  width?: number
}) {
  const { mounted, leaving } = usePresence(open, 200)
  const ref = useRef<HTMLDivElement>(null)
  // give the space reserved for the scrollbar to the drawer and hold the page with equal padding; restore only after the drawer is fully retracted, otherwise it jumps left first
  useLayoutEffect(() => {
    if (!mounted) return
    const root = document.documentElement
    const wide = Math.round(window.innerWidth - root.getBoundingClientRect().width)
    if (!wide) return
    root.style.scrollbarGutter = 'auto'
    document.body.style.paddingRight = `${wide}px`
    return () => {
      root.style.scrollbarGutter = ''
      document.body.style.paddingRight = ''
    }
  }, [mounted])
  useModalBehavior(open, onClose, ref, mounted)
  useCloseOnRouteChange(open, onClose)
  if (!mounted) return null
  // the drawer sits below the top bar (z lower than the bar), so you can still click the nav to switch pages while viewing details
  return createPortal(
    <div onSubmit={(e) => e.stopPropagation()} className={cn('fixed inset-0 z-[55] md:top-[57px] md:z-[35]', leaving && 'pointer-events-none')}>
      <div aria-hidden="true" onClick={onClose} className={cn('absolute inset-0 bg-black/50', leaving ? 'animate-fade-out' : 'animate-fade-in')} />
      <aside
        ref={ref}
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        style={{ width: `min(${width}px, 100vw)` }}
        className={cn(
          'sheet absolute outline-none inset-y-0 right-0 flex flex-col border-tint/[0.08] bg-canvas md:border-l md:bg-card/90 md:backdrop-blur-3xl md:backdrop-saturate-[.3] shadow-2xl shadow-black/60',
          leaving ? 'animate-sheet-out' : 'animate-sheet-in',
        )}
      >
        <div className="flex items-start justify-between gap-4 border-b border-tint/[0.06] px-6 py-4">
          <div className="min-w-0">
            <h2 className="truncate text-lg font-semibold tracking-tight">{title}</h2>
            {meta && <div className="mt-1 text-[13px] text-sub">{meta}</div>}
          </div>
          <div className="flex items-center gap-2">
            {actions}
            <CloseButton onClick={onClose} />
          </div>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto [scrollbar-color:rgb(255_255_255/0.14)_transparent] [scrollbar-width:thin]">{children}</div>
      </aside>
    </div>,
    document.body,
  )
}

/** Mobile nav, covers the whole screen */
export function SideMenu({ open, onClose, children }: { open: boolean; onClose: () => void; children: ReactNode }) {
  const { mounted, leaving } = usePresence(open, 200)
  const ref = useRef<HTMLDivElement>(null)
  useModalBehavior(open, onClose, ref)
  useCloseOnRouteChange(open, onClose)
  if (!mounted) return null
  return createPortal(
    <div className={cn('fixed inset-0 z-[60]', leaving && 'pointer-events-none')}>
      <div aria-hidden="true" onClick={onClose} className={cn('absolute inset-0 bg-black/55', leaving ? 'animate-fade-out' : 'animate-fade-in')} />
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label={t`Menu`}
        tabIndex={-1}
        className={cn(
          'absolute inset-y-0 left-0 flex w-[min(300px,82vw)] flex-col overflow-y-auto overscroll-contain bg-card shadow-2xl shadow-black/50 outline-none',
          leaving ? 'animate-drawer-out' : 'animate-drawer-in',
        )}
      >
        {children}
      </div>
    </div>,
    document.body,
  )
}

/** Anchored popover: positioned relative to the trigger (fixed positioning + Portal, so cards don't clip it) */
export function Popover({
  open,
  onClose,
  anchor,
  align = 'end',
  width,
  minWidth,
  grow,
  children,
  className,
}: {
  open: boolean
  onClose: () => void
  anchor: RefObject<HTMLElement | null>
  align?: 'start' | 'end'
  width?: number
  /** without width, fit the content, but no narrower than this */
  minWidth?: number
  /** grow out of the button and shrink back into it, for the larger panels */
  grow?: boolean
  children: ReactNode
  className?: string
}) {
  const { mounted, leaving } = usePresence(open, grow ? 180 : 140)
  const ref = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState<{ top: number; left?: number; right?: number; max: number } | null>(null)

  // Place the popover by its button; also run again when the page scrolls, so it moves with the button instead of closing
  const place = useCallback(() => {
    if (!anchor.current) return
    const r = anchor.current.getBoundingClientRect()
    const h = Math.min(ref.current?.offsetHeight ?? 240, window.innerHeight - 16)
    const w = width ?? ref.current?.offsetWidth ?? 0
    const below = r.bottom + h + 12 <= window.innerHeight
    const above = r.top > h + 12
    // doesn't fit above or below: shift up just enough to show fully, and move aside to the left of the button so it doesn't cover it
    const beside = !below && !above && align === 'end' && r.left - 6 - w >= 8
    const edge = beside ? r.left - 6 : r.right
    setPos({
      top: below ? r.bottom + 6 : above ? r.top - h - 6 : window.innerHeight - h - 8,
      // keep an 8px margin from the edge; max is the width available in the anchor direction, so on narrow screens the popover narrows instead of overflowing the viewport
      // if left-aligned doesn't fit, align right so the popover stays within the viewport
      ...(align === 'end' || (r.left + w > window.innerWidth - 8 && r.right - w >= 8)
        ? { right: Math.max(8, window.innerWidth - edge), max: Math.max(8, edge) - 8 }
        : { left: Math.max(8, r.left), max: window.innerWidth - Math.max(8, r.left) - 8 }),
    })
  }, [anchor, align, width])

  useLayoutEffect(() => {
    if (open) place()
  }, [open, place, minWidth, mounted])

  useEffect(() => {
    if (!open) return
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node
      if (!ref.current?.contains(t) && !anchor.current?.contains(t)) onClose()
    }
    // handled in the capture phase: when the popover is inside a dialog, Esc closes only the popover, not the dialog
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      e.stopPropagation()
      onClose()
    }
    // When the page scrolls the popover follows its button, so a small nudge of the trackpad doesn't close it;
    // it closes only once the button has scrolled out of sight. Scrolling inside the popover itself is ignored.
    let frame = 0
    const onScroll = (e: Event) => {
      if (e.target instanceof Node && ref.current?.contains(e.target)) return
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(() => {
        const r = anchor.current?.getBoundingClientRect()
        if (!r || r.bottom < 0 || r.top > window.innerHeight) onClose()
        else place()
      })
    }
    window.addEventListener('mousedown', onDown)
    window.addEventListener('keydown', onKey, true)
    window.addEventListener('resize', onScroll)
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('hashchange', onClose)
    // A click inside an app's frame (Photos) never reaches this page; all there is to see is the focus going into the frame.
    // Take it out of the frame first, so that the next click there moves it again.
    if (document.activeElement instanceof HTMLIFrameElement) {
      document.activeElement.blur()
      window.focus()
    }
    const onBlur = () => {
      const f = document.activeElement
      if (f instanceof HTMLIFrameElement && !ref.current?.contains(f)) onClose()
    }
    window.addEventListener('blur', onBlur)
    return () => {
      window.removeEventListener('blur', onBlur)
      window.removeEventListener('hashchange', onClose)
      window.removeEventListener('mousedown', onDown)
      window.removeEventListener('keydown', onKey, true)
      window.removeEventListener('resize', onScroll)
      window.removeEventListener('scroll', onScroll, true)
      cancelAnimationFrame(frame)
    }
  }, [open, onClose, anchor, place])

  if (!mounted) return null
  return createPortal(
    <div
      ref={ref}
      style={{
        position: 'fixed',
        top: pos?.top ?? -9999,
        left: pos?.left,
        right: pos?.right,
        width,
        minWidth,
        maxWidth: pos?.max,
        maxHeight: 'calc(100dvh - 16px)',
        visibility: pos ? 'visible' : 'hidden',
        // the corner nearest the button
        transformOrigin: pos?.left === undefined ? 'top right' : 'top left',
      }}
      className={cn('panel z-[70] overflow-y-auto overscroll-contain p-1.5', leaving ? cn('pointer-events-none', grow ? 'animate-grow-out' : 'animate-fade-out') : grow ? 'animate-grow-in' : 'animate-pop-in', className)}
    >
      {children}
    </div>,
    document.body,
  )
}

/** wide: only shown on desktop */
export type MenuItem =
  | { divider: true; wide?: boolean; /** title of the group below */ title?: string }
  | {
      label: string
      icon?: string
      onSelect: () => void
      danger?: boolean
      disabled?: boolean
      hint?: string
      wide?: boolean
      divider?: false
      /** doesn't change anything (view mode, favorites, etc.), so view-only users can use it too */ safe?: boolean
    }

function MenuList({ items: all, label, onClose }: { items: MenuItem[]; label: string; onClose: () => void }) {
  const items = menuFor(all, usePageLevel())
  return (
    <div role="menu" aria-label={label} className="max-w-[360px]">
      {items.map((it, i) =>
        it.divider ? (
          <div key={i} className={cn(it.wide && 'max-md:hidden')}>
            <div className="my-1 h-px bg-edge" />
            {it.title && <div className="px-2.5 pt-1.5 pb-1 text-[11px] text-mute">{it.title}</div>}
          </div>
        ) : (
          <button
            key={`${i}-${it.label}`}
            type="button"
            role="menuitem"
            disabled={it.disabled}
            onClick={() => {
              onClose()
              it.onSelect()
            }}
            className={cn(
              'flex h-9 w-full items-center gap-2.5 rounded-md px-2.5 text-left text-[13px] transition-colors disabled:opacity-40',
              it.danger ? 'text-red-300 hover:bg-bad/15' : 'text-ink hover:bg-tint/[0.06]',
              it.wide && 'max-md:hidden',
            )}
          >
            {it.icon && <Icon d={it.icon} size={15} stroke={1.7} className={it.danger ? '' : 'text-sub'} />}
            <span className="min-w-0 flex-1 truncate">{it.label}</span>
            {it.hint && <span className="shrink-0 pl-2 font-mono text-[11px] text-mute">{it.hint}</span>}
          </button>
        ),
      )}
    </div>
  )
}

/** Context menu: call show in onContextMenu and render menu on the page */
export function useContextMenu() {
  const [at, setAt] = useState<{ x: number; y: number; items: MenuItem[] } | null>(null)
  const close = useCallback(() => setAt(null), [])
  const level = usePageLevel()
  const show = (e: ReactMouseEvent, items: MenuItem[]) => {
    if (!menuFor(items, level).length) return
    e.preventDefault()
    setAt({ x: e.clientX, y: e.clientY, items })
  }
  return { show, menu: at && <ContextMenu key={`${at.x},${at.y}`} {...at} onClose={close} /> }
}

function ContextMenu({ x, y, items, onClose }: { x: number; y: number; items: MenuItem[]; onClose: () => void }) {
  const anchor = useRef<HTMLSpanElement>(null)
  return (
    <>
      {createPortal(<span ref={anchor} aria-hidden="true" className="pointer-events-none fixed" style={{ left: x, top: y }} />, document.body)}
      <Popover open onClose={onClose} anchor={anchor} align="start" minWidth={200}>
        <MenuList label={t`Context menu`} items={items} onClose={onClose} />
      </Popover>
    </>
  )
}

/** Dropdown menu: trigger button + menu items (dangerous actions in red, dividers for groups); width follows the text, no narrower than width */
export function Menu({
  items,
  label,
  align = 'end',
  width = 200,
  trigger,
}: {
  items: MenuItem[]
  label: string
  align?: 'start' | 'end'
  width?: number
  trigger?: (props: { onClick: () => void; 'aria-expanded': boolean; 'aria-haspopup': 'menu'; 'aria-label': string }) => ReactNode
}) {
  const [open, setOpen] = useState(false)
  const anchor = useRef<HTMLSpanElement>(null)
  // with no usable items (e.g. view-only), don't show the button either
  const usable = menuFor(items, usePageLevel()).length > 0
  const props = { onClick: () => setOpen((o) => !o), 'aria-expanded': open, 'aria-haspopup': 'menu' as const, 'aria-label': label }
  if (!usable) return null
  return (
    <span ref={anchor} className="inline-flex" onClick={(e) => e.stopPropagation()}>
      {trigger ? (
        trigger(props)
      ) : (
        <button
          type="button"
          {...props}
          className={cn('flex size-8 items-center justify-center rounded-md text-sub transition-colors hover:bg-tint/[0.07] hover:text-ink', open && 'bg-tint/[0.07] text-ink')}
        >
          <Icon d={ICON.more} size={15} stroke={2.4} />
        </button>
      )}
      <Popover open={open} onClose={() => setOpen(false)} anchor={anchor} align={align} minWidth={width}>
        <MenuList label={label} items={items} onClose={() => setOpen(false)} />
      </Popover>
    </span>
  )
}
