import { sizeOf, thumbUrl } from '../api/files'
import { usePlace } from '../api/place'
import { useEffect, useState } from 'react'
import { listInside, makeDir, volumeOf, type Inside, type Volume } from '../api/sharing'
import { cn } from '../lib/cn'
import { bytes, disk } from '../lib/format'
import { toast } from '../lib/toast'
import { Input, Select } from './form'
import { Icon } from './Icon'
import { ICON } from './icons'
import { Dialog } from './overlay'
import { Button } from './ui'
import { t } from '../lib/i18n'

const PAGE = 120

/** The kind of place, for the headings on the left: the user's own folder, shared folders, local storage, network storage */
const groupOf = (v: Volume) => {
  const k: string = v.kind ?? '' // places from Files also have kinds wider than a volume's
  return v.pool === 'mine' ? 'mine' : k === 'folder' ? 'shared' : !k || ['pool', 'system', 'home'].includes(k) ? 'storage' : 'net'
}
const GROUP_NAME: Record<string, string> = { shared: t`Shared folders`, storage: t`Storage`, net: t`Network storage` }

/**
 * Choose a host directory: storage volumes on the left, step-by-step folder browsing on the right, with in-place folder creation. Files are listed too, to help recognize folders, but can't be chosen.
 * browse: lists folders this way instead of from the storage volumes; only for reading from a folder, so no new ones can be created.
 * check: returns the reason the current directory can't be chosen. ext: switches to choosing a file, listing only these extensions (comma-separated, each with its dot); one click selects.
 * pictures: browse lists pictures to choose one from, shown small; one click selects.
 * multiple: with ext, a click ticks a file instead, across folders, and onPickMany gets all the ticked ones.
 * make: creates a folder (its full path) when browsing, with the user's own permissions; null when it failed and said why.
 */
export function PathPicker({
  ext,
  pictures = false,
  vols,
  open,
  value,
  check,
  onClose,
  onPick,
  title = t`Choose folder`,
  note,
  browse,
  multiple = false,
  onPickMany,
  make,
}: {
  make?: (path: string) => Promise<string | null>
  ext?: string
  multiple?: boolean
  onPickMany?: (paths: string[]) => void
  pictures?: boolean
  browse?: (path: string, all: boolean) => Promise<Inside>
  note?: string
  vols: Volume[]
  open: boolean
  value?: string
  check?: (path: string) => string
  onClose: () => void
  onPick: (path: string) => void
  title?: string
}) {
  const [path, setPath] = useState('')
  const [here, setHere] = useState<Inside | null>(null)
  const dirs = here?.dirs
  const file = !!ext || pictures // choosing a file, not a folder
  const [shown, setShown] = useState(PAGE) // how many pictures; scrolling down shows more
  const [mk, setMk] = useState<string | null>(null)
  const [all, setAll] = useState(false) // also list hidden folders
  const [chosen, setChosen] = useState<string[]>([]) // the files ticked so far, when several can be chosen

  useEffect(() => {
    if (!open) return
    setMk(null)
    setAll(false)
    setChosen([])
    // Start from the parent: the entered directory may not exist yet
    const vol = value ? volumeOf(value, vols) : undefined
    setPath(vol && value && value !== vol.path ? value.slice(0, value.lastIndexOf('/')) : ((vol ?? vols[0])?.path ?? ''))
  }, [open]) // Locate once from the passed value, only when opened

  useEffect(() => {
    if (!open || !path) return
    let live = true
    setHere(null)
    setShown(PAGE)
    ;(browse ? browse(path, all) : listInside(path, ext, all)).then(
      (r) => live && setHere(r),
      () => live && (volumeOf(path, vols)?.path === path ? setHere({ dirs: [], files: [], more: 0 }) : setPath(path.slice(0, path.lastIndexOf('/')))),
    )
    return () => {
      live = false
    }
  }, [open, path, all])

  const vol = volumeOf(path, vols)
  const segs = vol ? path.slice(vol.path.length).split('/').filter(Boolean) : []
  const name = mk?.trim() ?? ''
  const mkError =
    mk == null
      ? ''
      : !name
        ? t`Enter a folder name`
        : /[\\/:*?"<>|%#;]/.test(name) || name.startsWith('.')
          ? t`Can't contain ${'\\'} / : * ? " < > | % # ; or start with .`
          : here && [...here.dirs, ...here.files].includes(name)
            ? t`An item with this name already exists`
            : ''

  const bad = check?.(path) ?? ''

  // The size of what would be chosen, counted on the server after a short pause; a new choice cancels the count before.
  // Whole storage volumes are left out: counting a disk takes long and the free space is shown beside it already.
  const counted = multiple ? chosen : !file && path && !(vol?.path === path && ['storage', 'net'].includes(groupOf(vol))) ? [path] : []
  const key = counted.join('\n')
  const [size, setSize] = useState<{ key: string; size: number; files: number } | null>(null)
  useEffect(() => {
    setSize(null)
    if (!open || !key) return
    const stop = new AbortController()
    const wait = setTimeout(() => {
      void Promise.all(key.split('\n').map((p) => sizeOf(p, stop.signal))).then(
        (l) => setSize({ key, size: l.reduce((n, r) => n + r.size, 0), files: l.reduce((n, r) => n + r.files, 0) }),
        () => {}, // cancelled, or couldn't be counted: nothing is shown
      )
    }, 300)
    return () => (clearTimeout(wait), stop.abort())
  }, [open, key])
  const sized = size?.key === key ? (multiple ? t`${counted.length} chosen, ${bytes(size.size)}` : t`${bytes(size.size)} in ${size.files} files`) : key ? t`Calculating size…` : ''

  const create = async () => {
    if (mk == null || mkError) return
    try {
      const made = await (make ?? makeDir)(`${path}/${name}`)
      if (!made) return
      setPath(made)
      setMk(null)
    } catch (e) {
      toast.error(t`Couldn't create`, { desc: (e as Error).message })
    }
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="lg"
      title={title}
      desc={note}
      footer={
        <>
          {/* the path is in the breadcrumb above already; here, how big the choice is */}
          <span className={cn('mr-auto min-w-0 truncate text-xs tabular-nums', bad ? 'text-red-300' : 'text-sub')}>{bad || sized}</span>
          <Button onClick={onClose}>{t`Cancel`}</Button>
          {!file && (
            <Button variant="primary" disabled={!path || !!bad} onClick={() => (onPick(path), onClose())}>
              {t`Choose this folder`}
            </Button>
          )}
          {multiple && (
            <Button variant="primary" disabled={!chosen.length} onClick={() => (onPickMany?.(chosen), onClose())}>
              {chosen.length ? t`Choose ${chosen.length}` : t`Choose`}
            </Button>
          )}
        </>
      }
    >
      <div className="-mx-6 -mb-6 grid h-[min(420px,60vh)] grid-cols-[200px_minmax(0,1fr)] border-t border-edge max-sm:grid-cols-1">
        <ul className="space-y-0.5 overflow-y-auto border-r border-edge p-2 max-sm:hidden" aria-label={t`Volumes`}>
          {vols.map((v, i) => {
            const on = vol?.path === v.path
            const g = groupOf(v)
            // a heading where the kind of place changes, when there is more than one kind; the user's own folder needs none
            const head = new Set(vols.map(groupOf)).size > 1 && g !== 'mine' && (i === 0 || groupOf(vols[i - 1]) !== g)
            return (
              <li key={v.path}>
                {head && <div className={cn('px-2.5 pb-1 text-[11px] font-medium text-mute', i > 0 && 'pt-3')}>{GROUP_NAME[g]}</div>}
                <button
                  type="button"
                  onClick={() => (setPath(v.path), setMk(null))}
                  className={cn('flex w-full items-start gap-2.5 rounded-md px-2.5 py-2 text-left transition-colors', on ? 'bg-tint/[0.07]' : 'hover:bg-tint/[0.04]')}
                >
                  <Icon d={ICON.disk} size={15} stroke={1.7} className={cn('mt-0.5 shrink-0', on ? 'text-accent' : 'text-sub')} />
                  <span className="min-w-0">
                    <span className="block truncate text-[13px] font-medium">{v.name}</span>
                    {(v.free > 0 || !v.kind) && <span className="block truncate text-[11px] text-mute">{t`${disk(v.free, v.kind)} free`}</span>}
                  </span>
                </button>
              </li>
            )
          })}
        </ul>

        <div className="flex min-h-0 min-w-0 flex-col">
          <div className="flex h-11 shrink-0 items-center gap-2 border-b border-edge px-3 text-[13px] whitespace-nowrap">
            {browse && vols.length > 1 && (
              // the list of storages on the left doesn't fit on a phone
              <Select label={t`Volumes`} size="sm" className="w-32 shrink-0 sm:hidden" value={vol?.path ?? ''} onChange={setPath} options={vols.map((v) => ({ id: v.path, name: v.name }))} />
            )}
            <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto [scrollbar-width:none]">
              <button type="button" onClick={() => vol && setPath(vol.path)} className="rounded px-1.5 py-1 text-sub transition-colors hover:bg-tint/[0.06] hover:text-ink">
                {vol?.name ?? path}
              </button>
              {segs.map((s, i) => (
                <span key={i} className="flex items-center gap-1">
                  <Icon d={ICON.chevronRight} size={12} stroke={2} className="text-mute" />
                  <button
                    type="button"
                    onClick={() => setPath(`${vol!.path}/${segs.slice(0, i + 1).join('/')}`)}
                    className={cn('rounded px-1.5 py-1 transition-colors hover:bg-tint/[0.06]', i === segs.length - 1 ? 'font-medium text-ink' : 'text-sub hover:text-ink')}
                  >
                    {s}
                  </button>
                </span>
              ))}
            </div>
            <button
              type="button"
              title={t`Show hidden files`}
              aria-label={t`Show hidden files`}
              aria-pressed={all}
              onClick={() => setAll(!all)}
              className={cn('ml-auto flex size-7 shrink-0 items-center justify-center rounded-md transition-colors', all ? 'bg-track text-ink' : 'text-sub hover:text-ink')}
            >
              <Icon d={ICON.eye} size={14} stroke={1.8} />
            </button>
            {!file && (!browse || make) && (
              <Button size="sm" variant="ghost" icon={ICON.plus} className="shrink-0" onClick={() => setMk('')}>
                {t`New folder`}
              </Button>
            )}
          </div>

          <ul
            className="min-h-0 flex-1 overflow-y-auto p-2"
            aria-label={t`Folder`}
            onScroll={(e) => {
              const { scrollTop, clientHeight, scrollHeight } = e.currentTarget
              if (pictures && here && shown < here.files.length && scrollTop + clientHeight * 2 > scrollHeight) setShown(shown + PAGE)
            }}
          >
            {mk != null && (
              <li className="px-1 pb-2">
                <form
                  onSubmit={(e) => {
                    e.preventDefault()
                    void create()
                  }}
                  className="flex items-start gap-2"
                >
                  <div className="min-w-0 flex-1">
                    <Input
                      autoFocus
                      value={mk}
                      onChange={(e) => setMk(e.target.value)}
                      onKeyDown={(e) => e.key === 'Escape' && (e.stopPropagation(), setMk(null))}
                      placeholder={t`Folder name`}
                      invalid={!!mk && !!mkError}
                      className="h-8"
                      aria-label={t`New folder name`}
                    />
                    {mk && mkError && <p className="mt-1 text-xs text-red-300">{mkError}</p>}
                  </div>
                  <Button size="sm" variant="primary" type="submit" disabled={!!mkError}>
                    {t`Create`}
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setMk(null)}>
                    {t`Cancel`}
                  </Button>
                </form>
              </li>
            )}
            {dirs?.map((d) => (
              <li key={d}>
                <button
                  type="button"
                  onClick={() => setPath(`${path}/${d}`)}
                  className="group flex h-9 w-full items-center gap-2.5 rounded-md px-2.5 text-left text-[13px] transition-colors hover:bg-tint/[0.05]"
                >
                  <Icon d={ICON.folder} size={15} stroke={1.7} className={cn('shrink-0', here?.hidden?.includes(d) ? 'text-mute' : 'text-accent/80')} />
                  <span className={cn('flex-1 truncate', here?.hidden?.includes(d) && 'text-sub')}>{d}</span>
                  <Icon d={ICON.chevronRight} size={13} stroke={2} className="text-mute opacity-0 transition-opacity group-hover:opacity-100" />
                </button>
              </li>
            ))}
            {here && !file && <FileRows {...here} />}
            {here && pictures && !!here.files.length && (
              <li className="grid grid-cols-[repeat(auto-fill,minmax(76px,1fr))] gap-1.5 p-1">
                {here.files.slice(0, shown).map((f) => (
                  <button
                    key={f}
                    type="button"
                    title={f}
                    aria-label={f}
                    onClick={() => (onPick(`${path}/${f}`), onClose())}
                    className="aspect-square overflow-hidden rounded-md bg-field outline-offset-1 transition-opacity hover:opacity-80"
                  >
                    <img src={thumbUrl(`${path}/${f}`)} alt="" loading="lazy" decoding="async" className="size-full object-cover" onError={(e) => (e.currentTarget.style.visibility = 'hidden')} />
                  </button>
                ))}
              </li>
            )}
            {ext &&
              here?.files.map((f) => {
                const p = `${path}/${f}`
                const on = chosen.includes(p)
                return (
                  <li key={f}>
                    <button
                      type="button"
                      aria-pressed={multiple ? on : undefined}
                      onClick={() => (multiple ? setChosen((c) => (on ? c.filter((x) => x !== p) : [...c, p])) : (onPick(p), onClose()))}
                      className={cn('flex min-h-9 w-full items-center gap-2.5 rounded-md px-2.5 py-1.5 text-left text-[13px] transition-colors', on ? 'bg-tint/[0.07]' : 'hover:bg-tint/[0.05]')}
                    >
                      <Icon d={on ? ICON.check : ICON.file} size={15} stroke={on ? 2 : 1.7} className={cn('shrink-0', on ? 'text-accent' : 'text-sub')} />
                      <span className="flex-1 break-all">{f}</span>
                    </button>
                  </li>
                )
              })}
            {here && !here.dirs.length && !here.files.length && mk == null && (
              <li className="flex h-full flex-col items-center justify-center gap-1 py-10 text-center">
                <Icon d={ICON.folder} size={22} stroke={1.5} className="text-mute" />
                <span className="mt-1 text-[13px] text-sub">{pictures ? t`No pictures here` : ext ? t`No usable files here` : t`This folder is empty`}</span>
                {!file && (!browse || make) && <span className="text-xs text-mute">{t`Choose this folder, or create a new one`}</span>}
              </li>
            )}
          </ul>
        </div>
      </div>
    </Dialog>
  )
}

/** Files listed after the folders when choosing a folder: they help recognize the folder, but can't be chosen */
export const FileRows = ({ files, more }: Inside) => (
  <>
    {files.map((f) => (
      <li key={f} aria-disabled="true" title={f} className="flex h-9 cursor-default items-center gap-2.5 px-2.5 text-[13px] text-mute">
        <Icon d={ICON.file} size={15} stroke={1.7} className="shrink-0" />
        <span className="flex-1 truncate">{f}</span>
      </li>
    ))}
    {more > 0 && <li className="px-2.5 py-2 text-xs text-mute">{t`${more} more files`}</li>}
  </>
)

/** Path input + browse button. Normally shows the stored name; the full editable path appears on click */
export function PathInput({
  vols,
  check,
  value,
  onChange,
  placeholder,
  invalid,
  id,
  title,
}: {
  vols: Volume[]
  check?: (path: string) => string
  value: string
  onChange: (v: string) => void
  placeholder?: string
  invalid?: boolean
  id?: string
  title?: string
}) {
  const [open, setOpen] = useState(false)
  const [typing, setTyping] = useState(false)
  const place = usePlace()
  return (
    <div className="flex gap-2">
      <Input
        id={id}
        value={typing ? value : place(value)}
        onFocus={() => setTyping(true)}
        onBlur={() => setTyping(false)}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        className="min-w-0 flex-1 font-mono text-[13px]"
        invalid={invalid}
        spellCheck={false}
      />
      <Button icon={ICON.folder} onClick={() => setOpen(true)} className="shrink-0">
        {t`Browse`}
      </Button>
      <PathPicker vols={vols} check={check} open={open} value={value} onClose={() => setOpen(false)} onPick={onChange} title={title} />
    </div>
  )
}
