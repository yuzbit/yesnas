import { ICON } from '../components/icons'
import { copyText } from '../lib/copy'
import { createStore } from '../lib/store'
import { toast } from '../lib/toast'
import { attempt, request } from '../lib/http'
import { t } from '../lib/i18n'

/** id and deleted exist only for items in the trash, where path is the original location */
export type Entry = {
  path: string
  name: string
  dir: boolean
  size: number
  items: number
  modified: number
  shared: boolean
  starred: boolean
  /** Has a share link the current user can stop */
  link?: boolean
  /** A hidden file or a folder the system keeps, listed only when asked */
  hidden?: boolean
  id?: string
  deleted?: number
  /** Location in the trash */ at?: string
}
export type Place = { name: string; path: string; free: number; kind: string }
export type Listing = { path: string; entries: Entry[]; write: boolean; free: number }
/** mine is the user's personal folder ("My files"); empty when there is no storage pool to hold it */
export type Home = { mine: string; places: Place[]; shared: Entry[]; starred: Entry[]; recent: Entry[]; trash: Entry[] }

export type Kind = 'folder' | 'image' | 'video' | 'audio' | 'doc' | 'zip' | 'disc' | 'file'
const KIND_BY_EXT: [RegExp, Kind][] = [
  [/\.(jpe?g|png|gif|webp|heic|heif|avif|bmp|tiff?|svg|arw|raw|dng)$/i, 'image'],
  [/\.(mp4|mov|mkv|avi|webm|m4v|ts|m2ts|wmv|flv)$/i, 'video'],
  [/\.(mp3|flac|m4a|aac|wav|ogg|opus)$/i, 'audio'],
  [/\.(pdf|docx?|xlsx?|pptx?|key|pages|numbers|md|txt)$/i, 'doc'],
  [/\.((zip|rar|7z)(\.001)?|tar|t?gz|t?xz|tbz2?|bz2|t?zst)$/i, 'zip'],
  [/\.(iso|img|dmg)$/i, 'disc'],
]
/** A small .ts is TypeScript code, not a video */
export const kindOf = (e: { name: string; dir?: boolean; size?: number }): Kind =>
  e.dir ? 'folder' : /\.ts$/i.test(e.name) && (e.size ?? 0) < 1 << 20 ? 'file' : (KIND_BY_EXT.find(([re]) => re.test(e.name))?.[1] ?? 'file')
export const KIND_ICON: Record<Kind, string> = { folder: ICON.folder, image: ICON.image, video: ICON.video, audio: ICON.play, doc: ICON.doc, zip: ICON.zip, disc: ICON.disc, file: ICON.file }

const API = '/api/v1/files'
/** Copied or cut, waiting to be pasted */
export const clipboard = createStore<{ paths: string[]; move: boolean } | null>(null)

export async function paste(dir: string) {
  const c = clipboard.get()
  if (!c) return
  clipboard.set(null)
  const move = c.move
  const r = await act<{ later: boolean; left?: string[] }>(c.move ? 'move' : 'copy', { paths: c.paths, path: dir })
  if (!r) return clipboard.set((now) => now ?? c)
  const skipped = r.left?.length
  if (skipped) toast.warn(t`Copied, except ${skipped} files that couldn't be read`, { desc: r.left!.slice(0, 5).join(', '), duration: 10000 })
  else if (r.later) toast(move ? t`Moving…` : t`Copying…`, { desc: t`Running in the background. See progress in Tasks` })
  else toast.ok(move ? t`Moved ${c.paths.length} items` : t`Copied ${c.paths.length} items`)
}

/** Items being deleted or restored: cloud drives take a while */
export const working = createStore<ReadonlySet<string>>(new Set())

/** Lists of individual storages and across folders */
export const home = createStore<Home | null>(null)
export const loadHome = () => request<Home>(`${API}/home`).then(home.set, () => {})
/** Which folder to enter when opening a storage pool: the system drive opens the one for user files, same as the "Files" sidebar */
export const poolFolder = (p: { system?: boolean; mount: string }) => (p.system && home.get()?.places.find((x) => x.kind === 'system')?.path) || p.mount
export const listDir = (path: string, hidden = false) => request<Listing>(`${API}?path=${encodeURIComponent(path)}${hidden ? '&hidden=1' : ''}`)
/** Total size of all files in the folder */
/** The size of a folder or a file; the server stops counting when signal aborts */
export async function sizeOf(path: string, signal: AbortSignal) {
  const res = await fetch(`${API}/size?path=${encodeURIComponent(path)}`, { signal })
  const out = await res.json().catch(() => null)
  if (!res.ok || !out) throw new Error(out?.error || t`Couldn't calculate size`)
  return out as { size: number; files: number }
}
export const dirSize = (path: string) => request<{ size: number; files: number }>(`${API}/size?path=${encodeURIComponent(path)}`)

/** Run a change; on failure show the reason and return null */
export async function act<T = object>(action: string, body: object): Promise<T | null> {
  const out = await attempt(request<T>(`${API}/${action}`, 'POST', body))
  void loadHome()
  return out
}

/** Open directly (images, videos, PDF); other types are served as downloads by the server */
export const viewUrl = (path: string) => `${API}/raw?view&path=${encodeURIComponent(path)}`
/** Thumbnails: s for lists, l for full-screen viewing */
export const thumbUrl = (path: string, size: 's' | 'l' = 's') => `${API}/thumb?size=${size}&path=${encodeURIComponent(path)}`
/** Videos the browser can't open as they are are played through the server (see files/Stream.tsx) */
export const playUrl = (path: string) => `${API}/play?path=${encodeURIComponent(path)}`
export const streamUrl = (path: string, t: number, copy: boolean) => `${API}/stream?mode=${copy ? 'copy' : 'encode'}&t=${t.toFixed(3)}&path=${encodeURIComponent(path)}`
export const subtitleUrl = (path: string, i: number) => `${API}/subtitle?i=${i}&path=${encodeURIComponent(path)}`

export function download(list: Pick<Entry, 'path' | 'name' | 'dir'>[]) {
  if (!list.length) return
  const a = document.createElement('a')
  a.href = `${API}/raw?${list.map((e) => `path=${encodeURIComponent(e.path)}`).join('&')}`
  a.download = ''
  a.click()
  const zip = list.length > 1 || list[0].dir
  toast.ok(list.length > 1 ? t`Downloading ${list.length} items` : t`Downloading`, { desc: zip ? (list.length > 1 ? t`As a ZIP` : t`${list[0].name} (as a ZIP)`) : list[0].name })
}

export async function shareLink(e: Pick<Entry, 'path'>) {
  const r = await act<{ token: string }>('link', { path: e.path })
  if (!r) return
  const url = `${location.origin}/s/${r.token}`
  await copyText(url, t`Share link copied`, t`${url} · Valid for 7 days. Anyone with the link can download without signing in`, {
    label: t`Stop sharing@link`,
    onClick: () => void stopLink({ token: r.token }),
  })
}

/** Stop a share link: the one just made (token), or all of an item's links (path) */
export async function stopLink(which: { token: string } | { path: string }) {
  if (await act('unlink', which)) toast.ok(t`Share link stopped`)
}
