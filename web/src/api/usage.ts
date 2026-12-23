import { createStore, useStore } from '../lib/store'
import { request } from '../lib/http'
import { usePoll } from '../lib/hooks'
import { t } from '../lib/i18n'

/** How many files of a kind there are and how much they take */
type Amount = { files: number; bytes: number }
/** Each local storage: mount point → kind → amount */
type Kinds = Record<string, Record<string, Amount>>
export const kinds = createStore<Kinds | null>(null)
export const loadKinds = () => request<Kinds>('/api/v1/search/kinds').then(kinds.set, () => {})

export function useKinds() {
  usePoll(loadKinds, 120_000)
  return useStore(kinds)
}

const KINDS = [
  { id: 'video', label: t`Videos`, hex: '#00a888', cls: 'bg-[#00a888]' },
  { id: 'image', label: t`Images@photos`, hex: '#338ced', cls: 'bg-[#338ced]' },
  { id: 'audio', label: t`Audio`, hex: '#4f62c4', cls: 'bg-[#4f62c4]' },
  { id: 'doc', label: t`Documents`, hex: '#c9a33a', cls: 'bg-[#c9a33a]' },
  { id: 'zip', label: t`Archives`, hex: '#a0804f', cls: 'bg-[#a0804f]' },
  { id: 'disc', label: t`Disk images`, hex: '#8fa659', cls: 'bg-[#8fa659]' },
  { id: 'docker', label: t`Apps`, hex: '#3aa9bd', cls: 'bg-[#3aa9bd]' },
  { id: 'vm', label: t`Virtual machines`, hex: '#8b7fd9', cls: 'bg-[#8b7fd9]' },
  { id: 'snaps', label: t`Snapshots`, hex: '#c77fa6', cls: 'bg-[#c77fa6]' },
  { id: 'trash', label: t`Trash`, hex: '#9a7186', cls: 'bg-[#9a7186]' },
]
/** Kinds that have a list of their files; the others are managed on pages of their own */
const LISTED = ['video', 'image', 'audio', 'doc', 'zip', 'disc'] as const
export type Listed = (typeof LISTED)[number]
export const listed = (id?: string | null): id is Listed => LISTED.some((x) => x === id)

/** Colors used in SVG; system files and the like count as Other */
export const kindHex = (kind?: string) => KINDS.find((x) => x.id === kind)?.hex ?? 'var(--color-grey)'
export const kindName = (kind: string) => KINDS.find((x) => x.id === kind)?.label ?? ({ file: t`Other files`, system: t`System and other` } as Record<string, string>)[kind] ?? kind

/** The order empty kinds are added in: the ones people store most first */
const FILL = ['video', 'image', 'doc', 'docker', 'audio', 'zip', 'disc', 'vm', 'snaps', 'trash']

/** With little stored yet, a legend lists the main kinds that are still empty at 0, after the ones with data and before
 * Other, until it names least kinds (all of them when least is left out), so it keeps its shape and shows what is counted.
 * Nothing is added while nothing is counted */
export function withEmpty(parts: Part[], least = KINDS.length + 1): Part[] {
  if (!parts.length || parts.length >= least) return parts
  const empty = FILL.filter((id) => !parts.some((x) => x.id === id))
    .map((id): Part => ({ ...KINDS.find((k) => k.id === id)!, n: 0, files: listed(id) ? 0 : undefined }))
    .slice(0, least - parts.length)
  return [...parts.filter((x) => x.id !== 'other'), ...empty, ...parts.filter((x) => x.id === 'other')]
}

/** Part of the used space; files is empty for what isn't counted in files */
export type Part = { id: string; label: string; n: number; files?: number; cls: string; hex: string }

/** Used space of a storage split by kind: files from the list of all files, the rest from the space scan. Empty until the files are counted */
export function partsOf(files: Record<string, Amount> | undefined, scanned: Record<string, number> | undefined, used: number): Part[] {
  if (!files || !used) return []
  const raw = KINDS.map((x) => ({ ...x, n: (listed(x.id) ? files[x.id]?.bytes : scanned?.[x.id]) ?? 0, files: listed(x.id) ? (files[x.id]?.files ?? 0) : undefined }))
  const sum = raw.reduce((a, x) => a + x.n, 0)
  // When the same data is shared by several files, the sum is larger than actual usage
  const k = sum > used ? used / sum : 1
  const list: Part[] = raw.map((x) => ({ ...x, n: x.n * k })).filter((x) => x.n > 0)
  const rest = used - list.reduce((a, x) => a + x.n, 0)
  return rest > 0 ? [...list, { id: 'other', label: t`Other`, n: rest, cls: 'bg-rest', hex: 'var(--color-rest)' }] : list
}

/** The same parts of several storages added up */
export function addParts(all: Part[][]): Part[] {
  const out = new Map<string, Part>()
  for (const p of all.flat()) {
    const x = out.get(p.id)
    out.set(p.id, x ? { ...x, n: x.n + p.n, files: p.files == null ? x.files : (x.files ?? 0) + p.files } : p)
  }
  const at = (id: string) => (KINDS.findIndex((x) => x.id === id) + 100) % 100
  return [...out.values()].sort((a, b) => at(a.id) - at(b.id))
}
