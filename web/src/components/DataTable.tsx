import { useRef, useState, type CSSProperties, type PointerEvent, type ReactNode } from 'react'
import { cn } from '../lib/cn'
import { Icon } from './Icon'
import { ICON } from './icons'
import { useContextMenu, type MenuItem } from './overlay'
import { t } from '../lib/i18n'

type Breakpoint = 'sm' | 'md' | 'lg' | 'xl'
const ORDER: (Breakpoint | 'base')[] = ['base', 'sm', 'md', 'lg', 'xl']

export type Column<T> = {
  key: string
  header: ReactNode
  /** grid column width, e.g. '1fr' / 'minmax(120px,1fr)' / '96px' */
  width: string
  align?: 'left' | 'right' | 'center'
  /** Hidden below this breakpoint */
  show?: Breakpoint
  cell: (row: T) => ReactNode
  className?: string
  /** Click the header to sort; empty dir means the table isn't currently sorted by this column */
  sort?: { dir: 'asc' | 'desc' | null; onClick: () => void }
  /** With the table's resize key: drag the line on the column's left edge to change its width */
  resizable?: boolean
}

const MIN = 48 // narrowest a dragged column gets, in px

/** Column widths the user dragged, kept per table in the browser */
function useWidths(key?: string) {
  const name = `yesnas.cols.${key}`
  const [widths, setWidths] = useState<Record<string, number>>(() => {
    try {
      return key ? (JSON.parse(localStorage.getItem(name) ?? '{}') as Record<string, number>) : {}
    } catch {
      return {}
    }
  })
  const save = (w: Record<string, number>) => {
    setWidths(w)
    if (key) localStorage.setItem(name, JSON.stringify(w))
  }
  return [widths, save] as const
}

const SHOW: Record<Breakpoint, string> = { sm: 'hidden sm:flex', md: 'hidden md:flex', lg: 'hidden lg:flex', xl: 'hidden xl:flex' }
const ALIGN = { left: 'justify-start text-left', right: 'justify-end text-right', center: 'justify-center text-center' }

/** Generate a column template per breakpoint and pass it to the grid via CSS variables, avoiding concatenated dynamic class names */
function templates<T>(cols: Column<T>[]): CSSProperties {
  const vars: Record<string, string> = {}
  ORDER.forEach((bp, i) => {
    const visible = cols.filter((c) => !c.show || ORDER.indexOf(c.show) <= i)
    vars[`--cols-${bp}`] = visible.map((c) => c.width).join(' ')
  })
  return vars as CSSProperties
}

const GRID = 'grid grid-cols-(--cols-base) sm:grid-cols-(--cols-sm) md:grid-cols-(--cols-md) lg:grid-cols-(--cols-lg) xl:grid-cols-(--cols-xl) items-center px-5'

/** Unified table: header and rows share the column template; text columns left-aligned, number columns right-aligned; all rows highlight on hover */
export function DataTable<T>({
  columns,
  rows,
  rowKey,
  onRowClick,
  onRowOpen,
  rowMenu,
  selected,
  rowClassName,
  empty,
  dense,
  gap = 'gap-x-5 lg:gap-x-8',
  resize,
}: {
  columns: Column<T>[]
  rows: T[]
  rowKey: (row: T) => string
  onRowClick?: (row: T) => void
  /** Double-click */
  onRowOpen?: (row: T) => void
  /** Context menu */
  rowMenu?: (row: T) => MenuItem[]
  selected?: (row: T) => boolean
  /** Extra row styles, e.g. tree child rows */
  rowClassName?: (row: T) => string
  empty?: ReactNode
  dense?: boolean
  /** Column gap, default gap-x-5 lg:gap-x-8 */
  gap?: string
  /** Turns on dragging the width of resizable columns; the widths are kept under this name */
  resize?: string
}) {
  const [widths, setWidths] = useWidths(resize)
  const cols = resize ? columns.map((c) => (c.resizable && widths[c.key] ? { ...c, width: `${widths[c.key]}px` } : c)) : columns
  const style = templates(cols)
  const head = useRef<HTMLDivElement>(null)
  // Dragging the line between two columns: the column on the right takes what the one on the left gives up,
  // or the flexible column (the name) does when the left one isn't resizable
  const drag = (i: number) => (e: PointerEvent) => {
    e.preventDefault()
    e.stopPropagation()
    const cells = [...(head.current?.children ?? [])] as HTMLElement[]
    const width = (j: number) => cells[j]?.getBoundingClientRect().width ?? 0
    const me = columns[i]
    const left = columns[i - 1]?.resizable ? columns[i - 1] : undefined
    const start = { x: e.clientX, me: width(i), left: left ? width(i - 1) : 0 }
    const move = (ev: globalThis.PointerEvent) => {
      let dx = ev.clientX - start.x
      dx = Math.min(dx, start.me - MIN)
      if (left) dx = Math.max(dx, MIN - start.left)
      const next = { ...widths, [me.key]: Math.round(start.me - dx) }
      if (left) next[left.key] = Math.round(start.left + dx)
      setWidths(next)
    }
    const up = () => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
      document.body.style.cursor = ''
    }
    document.body.style.cursor = 'col-resize'
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
  }
  // a double click puts the column back to its own width
  const reset = (key: string) => {
    const next = { ...widths }
    delete next[key]
    setWidths(next)
  }
  const { show, menu } = useContextMenu()
  // Both clicks must land on the same row: the first may already have changed the list
  const first = useRef('')
  return (
    <div role="table" style={style}>
      <div ref={head} role="row" className={cn(GRID, gap, 'border-b border-edge py-2.5 text-xs text-sub max-sm:hidden')}>
        {columns.map((c, i) => (
          <div
            key={c.key}
            role="columnheader"
            aria-sort={c.sort?.dir ? (c.sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}
            className={cn('relative min-w-0', c.show ? SHOW[c.show] : 'flex', ALIGN[c.align ?? 'left'])}
          >
            {resize && c.resizable && (
              <span
                aria-hidden
                data-tip={t`Drag to resize, double-click to reset`}
                onPointerDown={drag(i)}
                onDoubleClick={() => reset(c.key)}
                className="group/rs absolute -inset-y-2.5 -left-3 z-10 flex w-3 cursor-col-resize justify-center lg:-left-[18px]"
              >
                <span className="w-px bg-edge transition-colors group-hover/rs:bg-accent" />
              </span>
            )}
            {c.sort ? (
              <button
                type="button"
                onClick={c.sort.onClick}
                className={cn('group/sort flex items-center gap-1 transition-colors hover:text-ink', c.align === 'right' && 'flex-row-reverse', c.sort.dir && 'text-ink')}
              >
                <span className="truncate">{c.header}</span>
                <Icon d={ICON.chevron} size={11} stroke={2.2} className={cn('shrink-0 transition', c.sort.dir === 'asc' && 'rotate-180', !c.sort.dir && 'opacity-0 group-hover/sort:opacity-50')} />
              </button>
            ) : (
              <span className="min-w-0 truncate">{c.header}</span>
            )}
          </div>
        ))}
      </div>
      {rows.length === 0 ? (
        <div className="px-5 py-14">{empty ?? <p className="text-center text-sm text-sub">{t`No data`}</p>}</div>
      ) : (
        <div role="rowgroup">
          {rows.map((r) => {
            const key = rowKey(r)
            const on = selected?.(r) ?? false
            return (
              <div
                key={key}
                role="row"
                data-key={key}
                tabIndex={onRowClick ? 0 : undefined}
                onClick={onRowClick && ((e) => (e.detail < 2 && (first.current = key), onRowClick(r)))}
                onDoubleClick={onRowOpen && ((e) => first.current === key && !(e.target as Element).closest('button, input, label') && onRowOpen(r))}
                onContextMenu={rowMenu && ((e) => show(e, rowMenu(r)))}
                onKeyDown={onRowClick && ((e) => e.key === 'Enter' && e.target === e.currentTarget && onRowClick(r))}
                className={cn(
                  GRID,
                  gap,
                  // Hover background is provided uniformly to help read across horizontally; clickable rows also get a pointer cursor
                  'border-t border-edge transition-colors first:border-t-0',
                  !on && 'hover:bg-hover',
                  dense ? 'min-h-12 py-2' : 'min-h-[60px] py-3',
                  onRowClick && 'cursor-pointer',
                  on && 'bg-accent/[0.07] shadow-[inset_2px_0_0_var(--color-accent)] hover:bg-accent/[0.09]',
                  rowClassName?.(r),
                )}
              >
                {columns.map((c) => (
                  <div key={c.key} role="cell" className={cn('min-w-0 items-center', c.show ? SHOW[c.show] : 'flex', ALIGN[c.align ?? 'left'], c.className)}>
                    {c.cell(r)}
                  </div>
                ))}
              </div>
            )
          })}
        </div>
      )}
      {menu}
    </div>
  )
}
