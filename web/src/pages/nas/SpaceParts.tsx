import { KIND_ICON, kindOf } from '../../api/files'
import { useState } from 'react'
import { kindName } from '../../api/usage'
import type { Item, Root } from '../../api/space'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { cn } from '../../lib/cn'
import { t } from '../../lib/i18n'
import { disk, bytes } from '../../lib/format'

/** Rows in a list before the rest is folded away, so the cards stay a moderate height without scrolling inside */
export const MOST = 10

/** One item per row, separated by thin lines */
const LINE = 'flex w-full items-center gap-3 border-t border-tint/[0.05] py-2.5 text-left transition-opacity first:border-t-0 hover:opacity-80 active:opacity-50'
export const ROW = 'flex w-full items-center gap-4 py-3 text-left transition-opacity hover:opacity-80 active:opacity-50'
const YEAR = 365 * 86400_000
export const folderLink = (p: string) => `#/files?path=${encodeURIComponent(p).replaceAll('%2F', '/')}`
export const parentOf = (p: string) => p.slice(0, p.lastIndexOf('/')) || '/'
export const nameOf = (p: string) => p.slice(p.lastIndexOf('/') + 1) || p
export const inside = (p: string, dir: string) => p.startsWith(dir === '/' ? '/' : dir + '/')
export const fileLink = (p: string) => `${folderLink(parentOf(p))}&file=${encodeURIComponent(nameOf(p))}`

/** How long since last modified; said only for over a year */
function idle(mod?: string) {
  const y = (Date.now() - (mod ? Date.parse(mod) : NaN)) / YEAR
  return y >= 1 ? t`Unchanged for ${Math.floor(y)} years` : ''
}

/** Folders and large files one level below a folder */
export const children = (dir: string, folders: Item[], files: Item[]) => [...folders, ...files].filter((f) => parentOf(f.path!) === dir).sort((a, b) => b.bytes - a.bytes)

/** Long unmodified ones: list only the outermost level, without counting what is inside again */
export function stale(folders: Item[], files: Item[]) {
  const old = (x: Item) => !!idle(x.mod)
  const dirs = folders.filter((f) => old(f) && !folders.some((u) => u !== f && old(u) && inside(f.path!, u.path!)))
  const list = [...dirs, ...files.filter((f) => old(f) && !dirs.some((d) => inside(f.path!, d.path!)))]
  return list.sort((a, b) => b.bytes - a.bytes)
}

/** One row of a folder or file; click a folder to see the next level, a file goes to where it is */
/** Share of the used space: a thin bar and the percentage */
function Bar({ n, total, className }: { n: number; total: number; className?: string }) {
  return (
    <span className={cn('h-1 overflow-hidden rounded-full bg-track', className)}>
      <span className="block h-full min-w-0.5 rounded-full bg-accent" style={{ width: `${Math.min(1, n / total) * 100}%` }} />
    </span>
  )
}

function Share({ n, total }: { n: number; total: number }) {
  return (
    <span className="w-9 shrink-0 text-right text-[13px] text-sub tabular-nums" title={t`${pct(n, total)} of total usage`}>
      {pct(n, total)}
    </span>
  )
}

/** Percentage of the total: write <1% when under 1% */
const pct = (n: number, total: number) => (n / total < 0.01 ? '<1%' : `${Math.round((n / total) * 100)}%`)

/** deep keeps the room of the arrow that folders have, so the numbers of all rows line up */
function ItemRow({ x, total, deep, onOpen }: { x: Item; total?: number; deep: boolean; onOpen: (p: string) => void }) {
  const dir = x.kind === 'dir'
  const note = [idle(x.mod)].filter(Boolean)
  // No progress bar: file type icon on the left, size and share on the right
  const inner = (
    <>
      <Icon d={dir ? ICON.folder : KIND_ICON[kindOf({ name: nameOf(x.path!) })]} size={16} stroke={1.6} className="shrink-0 text-sub" />
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-baseline gap-2.5">
          <span className="truncate text-sm">{nameOf(x.path!)}</span>
          {!dir && x.main && x.main !== 'file' && <span className="shrink-0 text-xs text-sub @max-[36rem]:hidden">{kindName(x.main)}</span>}
        </span>
        {note.length > 0 && (
          <span className="mt-0.5 flex gap-2 truncate text-xs text-mute">
            {note.map((n, i) => (
              <span key={i} className="truncate">
                {n}
              </span>
            ))}
          </span>
        )}
      </span>
      {!!total && <Bar n={x.bytes} total={total} className="hidden w-32 shrink-0 @[36rem]:block" />}
      {/* Under 1 GB, write in MB or KB, so small files are not all 0 GB */}
      <span className="w-20 shrink-0 text-right text-[13px] tabular-nums">{x.bytes < 1e9 ? bytes(x.bytes) : disk(x.bytes)}</span>
      {!!total && <Share n={x.bytes} total={total} />}
      {dir ? <Icon d={ICON.chevronRight} size={14} stroke={1.8} className="-ml-1 shrink-0 text-mute" /> : deep && <span className="-ml-1 w-[14px] shrink-0" />}
    </>
  )
  return dir ? (
    <button type="button" onClick={() => onOpen(x.path!)} className={LINE}>
      {inner}
    </button>
  ) : (
    <a href={fileLink(x.path!)} className={LINE}>
      {inner}
    </a>
  )
}

const hasDirs = (list: Item[]) => list.some((x) => x.kind === 'dir')

/** total is the total used for the percentage, e.g. how much this level or the whole storage pool uses. Beyond max, the rest is shown when asked for */
export function ItemList({ list, total, onOpen, max = Infinity }: { list: Item[]; total?: number; onOpen: (p: string) => void; max?: number }) {
  const [all, setAll] = useState(false)
  const long = list.length > max
  return (
    <>
      {(long && !all ? list.slice(0, max - 1) : list).map((x) => (
        <ItemRow key={x.path} x={x} total={total} deep={hasDirs(list)} onOpen={onOpen} />
      ))}
      {long && (
        <button type="button" onClick={() => setAll(!all)} className="w-full border-t border-tint/[0.05] py-2.5 text-[13px] text-sub transition-colors hover:text-ink">
          {all ? t`Show less` : t`Show all ${list.length}`}
        </button>
      )}
    </>
  )
}

/** Click in level by level: path on top, this level's content below */
export function Explorer({ root, dir, folders, files, onOpen }: { root: Root; dir: string; folders: Item[]; files: Item[]; onOpen: (p: string) => void }) {
  const me = dir === root.path ? { bytes: root.used, files: 0 } : folders.find((f) => f.path === dir)
  const list = children(dir, folders, files)
  const total = me?.bytes ?? 0
  // At the top level, list snapshots separately; only the rest count as small files
  const snaps = dir === root.path ? (root.kinds.snaps ?? 0) : 0
  const rest = total - list.reduce((a, x) => a + x.bytes, 0) - snaps
  const steps = [root.path]
  for (let p = dir; p !== root.path && p.length > root.path.length; p = parentOf(p)) steps.splice(1, 0, p)
  return (
    <>
      {/* At the top level, do not write the path and size: the page title and the cards above already have them; the path shows after going in, to make going back easy */}
      {steps.length > 1 && (
        <div className="flex items-center gap-3">
          <nav aria-label={t`Location`} className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 text-[13px]">
            {steps.map((p, i) => (
              <span key={p} className="flex items-center gap-1.5">
                {i > 0 && <Icon d={ICON.chevronRight} size={12} stroke={1.8} className="text-mute" />}
                {i === steps.length - 1 ? (
                  <span className="text-ink">{i ? nameOf(p) : root.name}</span>
                ) : (
                  <button type="button" onClick={() => onOpen(p)} className="text-sub transition-colors hover:text-ink">
                    {i ? nameOf(p) : root.name}
                  </button>
                )}
              </span>
            ))}
          </nav>
          <a
            href={folderLink(dir)}
            title={t`Open in Files`}
            aria-label={t`Open in Files`}
            className="ml-auto grid size-7 shrink-0 place-items-center rounded-md text-sub transition-colors hover:bg-tint/[0.06] hover:text-ink"
          >
            <Icon d={ICON.external} size={15} stroke={1.7} />
          </a>
        </div>
      )}
      <div className={cn(steps.length > 1 && 'mt-3')}>
        {/* Each folder starts short again */}
        <ItemList key={dir} list={list} total={root.used} onOpen={onOpen} max={MOST - (snaps > 0 ? 1 : 0) - (rest > total / 100 ? 1 : 0)} />
        {snaps > 0 && <Extra icon={ICON.camera} name={t`Snapshots`} n={snaps} total={root.used} deep={hasDirs(list)} />}
        {rest > total / 100 && (
          <div className="flex items-center gap-3 border-t border-tint/[0.05] py-2.5 text-sm text-sub">
            <Icon d={ICON.file} size={16} stroke={1.6} className="shrink-0 text-mute" />
            <span className="flex-1">{dir === root.path ? (root.system ? t`System and small files` : t`Small files`) : list.length ? t`Other small files` : t`All small files`}</span>
            <Bar n={rest} total={root.used} className="hidden w-32 shrink-0 @[36rem]:block" />
            <span className="w-20 shrink-0 text-right text-[13px] tabular-nums">{disk(rest)}</span>
            <Share n={rest} total={root.used} />
            {hasDirs(list) && <span className="-ml-1 w-[14px]" />}
          </div>
        )}
      </div>
    </>
  )
}

/** A row that is neither a folder nor a single file, such as a snapshot */
function Extra({ icon, name, n, total, deep }: { icon: string; name: string; n: number; total: number; deep: boolean }) {
  return (
    <div className="flex items-center gap-3 border-t border-tint/[0.05] py-2.5 text-sm first:border-t-0">
      <Icon d={icon} size={16} stroke={1.6} className="shrink-0 text-sub" />
      <span className="flex-1">{name}</span>
      <Bar n={n} total={total} className="hidden w-32 shrink-0 @[36rem]:block" />
            <span className="w-20 shrink-0 text-right text-[13px] tabular-nums">{disk(n)}</span>
      <Share n={n} total={total} />
      {deep && <span className="-ml-1 w-[14px]" />}
    </div>
  )
}
