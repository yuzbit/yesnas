import { useState } from 'react'
import { home } from '../api/files'
import { addSource, listSources, moveSource, pauseMove, pauseSource, removeSource, scanSource, stopMove, type Move, type Source } from '../api/photos'
import { usePlace } from '../api/place'
import { confirm } from '../lib/confirm'
import { ago } from '../lib/format'
import { usePoll } from '../lib/hooks'
import { attempt } from '../lib/http'
import { t } from '../lib/i18n'
import { FolderRequest } from './FolderRequest'
import { ICON } from './icons'
import { Menu } from './overlay'
import { Section, SectionRow } from './Sections'
import { Bar } from './ui'
import { Icon } from './Icon'
import { cn } from '../lib/cn'

/** The folders whose photos the signed-in user sees in Photos. They are read in place; the app looks for new photos by itself */
export function PhotoSources() {
  const [list, setList] = useState<Source[] | null>(null)
  const [error, setError] = useState('')
  const [picking, setPicking] = useState<Source | 'new' | null>(null)
  const place = usePlace()
  const [busy, setBusy] = useState(false)
  const load = () =>
    listSources().then(
      (l) => (setList(l), setError('')),
      (e: Error) => setError(e.message),
    )
  usePoll(load, list?.some((s) => (s.move && !s.move.paused) || (s.enabled && !s.last_scan_at)) ? 2000 : 8000) // photos are counted while a folder is scanned
  const run = async (work: Promise<unknown>, done = '') => {
    setBusy(true)
    await attempt(work, done)
    await load()
    setBusy(false)
  }
  const remove = async (s: Source) => {
    if (await confirm({ title: t`Remove ${s.label}?`, desc: t`Its ${s.photos} photos leave Photos. The files stay where they are.`, confirmText: t`Remove`, danger: true }))
      void run(removeSource(s.id))
  }
  const move = async (s: Source, path: string) => {
    const name = s.host_path.slice(s.host_path.lastIndexOf('/') + 1)
    if (
      await confirm({ title: t`Move ${s.label}?`, desc: t`All files in this folder move to ${`${place(path)}/${name}`}. This runs in the background, and Photos keeps working.`, confirmText: t`Move` })
    )
      void run(moveSource(s.id, path))
  }
  const stop = async (s: Source) => {
    if (
      await confirm({
        title: t`Stop moving ${s.label}?`,
        desc: t`Files already moved stay in the new location. The rest stay where they are and are listed as a separate folder.`,
        confirmText: t`Stop moving`,
      })
    )
      void run(stopMove(s.id))
  }
  const state = (s: Source) =>
    [
      t`${(s.photos - (s.videos ?? 0)).toLocaleString()} photos`,
      s.videos && t`${s.videos.toLocaleString()} videos`,
      s.read_only && t`Read-only`,
      !s.enabled && t`Disabled`,
      s.enabled && (s.last_scan_at ? t`Scanned ${ago(Date.parse(s.last_scan_at))}` : t`Scanning…`),
    ]
      .filter(Boolean)
      .join(' · ')

  return (
    <Section title={t`Photo sources`} desc={t`Folders your library is made from`}>
      {/* adding sits above the folders, on the right, like a heading's action */}
      <div className="flex justify-end border-b border-edge pt-3 pb-3">
        <button type="button" disabled={!list || busy} onClick={() => setPicking('new')} className="inline-flex items-center gap-1.5 text-sm font-medium transition-colors hover:text-accent disabled:opacity-50">
          <Icon d={ICON.plus} size={15} stroke={2} />
          {t`Add folder`}
        </button>
      </div>
      {error && !list ? (
        <SectionRow last icon={ICON.alert} title={t`Can't load`} desc={error} />
      ) : list && !list.length ? (
        <SectionRow last icon={ICON.folder} title={t`No folders yet`} desc={t`Photos shows the pictures in the folders you add`} />
      ) : (
        (list ?? []).map((s, i) => (
          <SectionRow
            key={s.id}
            last={i === (list?.length ?? 0) - 1}
            title={s.label}
            desc={place(s.host_path)}
            below={
              (s.move || s.last_error) && (
                <div className="text-[13px] text-sub">
                  {s.move && <Moving move={s.move} from={place(s.move.from)} />}
                  {s.last_error && <span className="mt-1 block text-red-300">{s.last_error}</span>}
                </div>
              )
            }
          >
            <span className="text-[13px] text-sub tabular-nums">{state(s)}</span>
            {/* green while the folder is in use, gray once disabled; the menu turns it on or off */}
            <span title={s.enabled ? t`Enabled@folder` : t`Disabled`} className={cn('size-2 shrink-0 rounded-full', s.enabled ? 'bg-ok' : 'bg-mute')} />
            <Menu
              label={t`More actions for ${s.label}`}
              items={[
                ...(s.move
                  ? [
                      s.move.paused
                        ? { label: t`Continue moving`, icon: ICON.play, disabled: busy, onSelect: () => void run(pauseMove(s.id, false)) }
                        : { label: t`Pause moving`, icon: ICON.pause, disabled: busy, onSelect: () => void run(pauseMove(s.id, true)) },
                      { label: t`Stop moving`, icon: ICON.stop, disabled: busy, onSelect: () => void stop(s) },
                    ]
                  : [
                      s.enabled
                        ? { label: t`Disable`, icon: ICON.pause, disabled: busy, onSelect: () => void run(pauseSource(s.id, false)) }
                        : { label: t`Enable`, icon: ICON.play, disabled: busy, onSelect: () => void run(pauseSource(s.id, true)) },
                      { label: t`Scan now`, icon: ICON.refresh, disabled: busy || !s.enabled, onSelect: () => void run(scanSource(s.id), t`Scanning started`) },
                      ...(s.read_only ? [] : [{ label: t`Move to…`, icon: ICON.folder, disabled: busy, onSelect: () => setPicking(s) }]),
                      ...(s.auto ? [] : [{ label: t`Remove`, icon: ICON.trash, danger: true, disabled: busy, onSelect: () => void remove(s) }]),
                    ]),
              ]}
            />
          </SectionRow>
        ))
      )}
      <FolderRequest
        storage
        wanted={picking && (picking === 'new' ? { id: 'source', title: t`Add a photo folder` } : { id: picking.id, title: t`Move ${picking.label} to` })}
        onAnswer={(path) => {
          setPicking(null)
          if (!path || !picking) return
          // a whole storage is called by its name; its folder is called something like "data"
          if (picking === 'new') void run(addSource(path, home.get()?.places.find((p) => p.path === path)?.name))
          else void move(picking, path)
        }}
      />
    </Section>
  )
}

/** How far a folder is on its way to its new location */
function Moving({ move, from }: { move: Move; from: string }) {
  const { files, files_total: of, bytes, bytes_total: size } = move
  return (
    <span className="mt-1 block max-w-md">
      <span className="block">{[move.paused ? t`Moving paused` : t`Moving from ${from}`, of > 0 && t`${files} / ${of} files`].filter(Boolean).join(' · ')}</span>
      <Bar pct={size ? (bytes / size) * 100 : 0} tone={move.paused ? 'bg-mute' : 'bg-accent'} className="mt-1.5" />
      {move.error && <span className="mt-1.5 block text-red-300">{move.error}</span>}
    </span>
  )
}
