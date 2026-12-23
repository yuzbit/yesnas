import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react'
import { createPortal } from 'react-dom'
import { act, download, kindOf, shareLink, thumbUrl, viewUrl, type Entry } from '../../api/files'
import { CodeEditor } from '../../components/Code'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { FileIcon } from '../../components/FileIcon'
import { Floating } from '../../components/overlay'
import { Button, IconButton, Spinner } from '../../components/ui'
import { cn } from '../../lib/cn'
import { confirm } from '../../lib/confirm'
import { isTouch } from '../../lib/device'
import { bytes, mdhm } from '../../lib/format'
import { request } from '../../lib/http'
import { useAutoPlay } from '../../lib/media'
import { closePreview, minPreviews, previews, showPreview } from '../../lib/previews'
import { openPrint } from '../../lib/print'
import { useStore } from '../../lib/store'
import { canTidy, tidy } from '../../lib/tidy'
import { toast } from '../../lib/toast'
import { Audio } from './Audio'
import { canExtract, extract } from './Extract'
import { MailFile } from './MailFile'
import { Player, PlayerPage, PlayerTop } from './Player'
import { needsStream, StreamVideo } from './Stream'
import { AddTorrent, isTorrent, useDownloads } from './Torrent'
import { t } from '../../lib/i18n'

type Text = { text: string; code: string; modified: number; write: boolean; more: boolean }
/** rows is the row count at open; the window sets its height from it */
type Doc = Text & { rows: number; size: number; saved?: number }
type Run = { text: string; bold?: boolean; italic?: boolean; under?: boolean }
type Block = { kind: 'p' | 'h' | 'li' | 'table' | 'img' | 'page'; level?: number; align?: 'center' | 'right'; runs?: Run[]; rows?: string[][]; src?: string }

const PDF = /\.pdf$/i
const OFFICE = /\.(docx|xlsx|pptx)$/i
const CLOSED = /\.(doc|xls|ppt|key|pages|numbers|epub)$/i
const FILL = 'min-h-0 flex-1 sm:h-[calc(100dvh-104px)] sm:flex-none'
const get = <T,>(what: string, path: string) => request<T>(`/api/v1/files/${what}?path=${encodeURIComponent(path)}`)

/** Open a file: text and code can be edited; images, audio/video, PDF and Office documents are view-only */
function Viewer({ entry: e, open, keep, dock, onClose }: { entry: Entry; open: boolean; keep: boolean; dock: HTMLElement | null; onClose: () => void }) {
  const tile = useRef<HTMLDivElement>(null)
  const [doc, setDoc] = useState<Doc | null>(null)
  const editor = useRef<((text: string) => void) | null>(null)
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [mail, setMail] = useState(false)
  // a playing video carries the title bar on its picture, where it hides with the controls
  const [top, setTop] = useState<HTMLElement | null>(null)
  const [wide, setWide] = useState(false) // the video fills the page
  const page = useMemo(() => ({ on: wide, toggle: () => setWide((w) => !w) }), [wide])
  const win = () => body.current?.closest<HTMLElement>('[role=dialog]')
  // filling the page puts the window back where it opens
  useEffect(() => {
    const w = wide && win()
    if (w) w.style.left = w.style.top = ''
  }, [wide])
  // drag the window by its title bar; it stays where it is let go
  const drag = (ev: React.PointerEvent<HTMLElement>) => {
    const w = win()
    if (ev.button !== 0 || wide || isTouch() || !w || (ev.target as HTMLElement).closest('button, a, input')) return
    const head = ev.currentTarget
    const x0 = ev.clientX - (parseFloat(w.style.left) || 0)
    const y0 = ev.clientY - (parseFloat(w.style.top) || 0)
    head.setPointerCapture(ev.pointerId)
    const move = (m: PointerEvent) => {
      w.style.left = `${Math.min(innerWidth - 8, Math.max(8, m.clientX)) - x0}px`
      w.style.top = `${Math.min(innerHeight - 8, Math.max(8, m.clientY)) - y0}px`
    }
    const up = () => {
      head.removeEventListener('pointermove', move)
      head.removeEventListener('pointerup', up)
      head.removeEventListener('pointercancel', up)
    }
    head.addEventListener('pointermove', move)
    head.addEventListener('pointerup', up)
    head.addEventListener('pointercancel', up)
  }
  const body = useRef<HTMLDivElement>(null)
  // Video pauses when minimized, music keeps playing
  useEffect(() => {
    if (!open) body.current?.querySelector('video')?.pause()
  }, [open])
  const loaded = (t: Text) => {
    // The input holds only \n; converted back on save
    const plain = t.text.replace(/\r\n/g, '\n')
    setDoc({ ...t, text: plain, rows: plain.split('\n').length, size: e.size })
    setText(plain)
    crlf.current = t.text.includes('\r\n')
  }
  const crlf = useRef(false)
  const dirty = !!doc && text !== doc.text

  const save = async (force = false): Promise<void> => {
    if (!doc || busy || !dirty) return
    setBusy(true)
    const r = await act<{ modified: number; size: number; changed?: boolean }>('save', {
      path: e.path,
      text: crlf.current ? text.replace(/\n/g, '\r\n') : text,
      code: doc.code,
      modified: force ? 0 : doc.modified,
    })
    setBusy(false)
    if (!r) return
    if (r.changed) {
      if (await confirm({ title: t`This file was changed by another app`, desc: t`If you overwrite it, those changes will be lost.`, confirmText: t`Overwrite` })) return save(true)
      return
    }
    setDoc({ ...doc, text, modified: r.modified, saved: Date.now(), size: r.size })
    toast.ok(t`Saved`, { desc: e.name })
  }
  const close = async () => {
    if (dirty && !(await confirm({ title: t`Close without saving?`, desc: t`Your changes will be lost.`, confirmText: t`Don't save`, danger: true }))) return
    // silent at once, not after the window has faded out
    body.current?.querySelectorAll<HTMLMediaElement>('audio, video').forEach((m) => m.pause())
    onClose()
  }
  const keys = useRef(save)
  keys.current = save
  useEffect(() => {
    if (!open) return
    const on = (ev: KeyboardEvent) => {
      if (!(ev.metaKey || ev.ctrlKey) || ev.key.toLowerCase() !== 's') return
      ev.preventDefault()
      void keys.current()
    }
    window.addEventListener('keydown', on)
    return () => window.removeEventListener('keydown', on)
  }, [open])
  useEffect(() => {
    if (!dirty) return
    const on = (ev: BeforeUnloadEvent) => ev.preventDefault()
    window.addEventListener('beforeunload', on)
    return () => window.removeEventListener('beforeunload', on)
  }, [dirty])

  const format = () => {
    try {
      const next = tidy(e.name, text)
      if (next === text) return void toast(t`Already formatted`)
      editor.current?.(next)
    } catch (x) {
      toast.error(t`Couldn't format`, { desc: (x as Error).message })
    }
  }
  const mode = modeOf(e)
  const print = () => {
    try {
      // every file prints from a page of its own
      if (mode === 'pdf') openPrint('pdf', e.name, { src: viewUrl(e.path) })
      else if (mode === 'image') openPrint('image', e.name, { src: `${thumbUrl(e.path, 'l')}&v=${e.modified}` })
      else if (mode === 'text' && doc) openPrint('text', e.name, { body: text })
      else {
        const paper = body.current?.querySelector('.paper')
        if (paper) openPrint('html', e.name, { body: paper.outerHTML })
      }
    } catch (x) {
      toast.error(t`Couldn't print`, { desc: (x as Error).message })
    }
  }
  const bar = (
    <header
      onPointerDown={drag}
      className={cn(
        '@container flex h-14 shrink-0 items-center gap-3 pr-2.5 pl-4 select-none',
        top ? 'text-white [&_.text-sub]:text-white/70 [&_button]:text-white/85 [&_button:hover]:text-white' : 'border-b border-tint/[0.06]',
      )}
    >
      <span className="shrink-0 @max-[420px]:hidden">
        <FileIcon e={e} className="h-7 w-7" />
      </span>
      {/* The file name does not stretch the window; the window is as wide as the image */}
      <div className="min-w-0 flex-1 [contain:inline-size]">
        <h2 className="text-sm font-medium" title={e.name}>
          <span className="pointer-events-none block truncate">{e.name}</span>
        </h2>
        <p className="truncate text-[11px] leading-4 text-sub">
          {[bytes(doc ? doc.size : e.size), doc?.more ? t`Too large, showing the beginning only` : doc && !doc.write ? t`Read-only` : mdhm(doc?.saved ?? e.modified)].join(' · ')}
        </p>
      </div>
      {doc?.write && canTidy(e.name) && (
        <Button size="sm" variant="ghost" icon={ICON.wand} onClick={format} aria-label={t`Format`}>
          <span className="max-sm:hidden">{t`Format`}</span>
        </Button>
      )}
      {dirty && doc?.write && (
        <Button size="sm" variant="primary" disabled={busy} onClick={() => void save()}>
          {t`Save`}
        </Button>
      )}
      <div className="flex">
        {['pdf', 'image', 'text', 'office'].includes(mode) && (
          <IconButton label={t`Print`} d={ICON.print} size="sm" onClick={() => void print()} className="group-has-[[data-note]]/viewer:hidden" />
        )}
        <IconButton label={t`Send by email`} d={ICON.mail} size="sm" onClick={() => setMail(true)} />
        <IconButton label={t`Share`} d={ICON.link} size="sm" onClick={() => void shareLink(e)} />
        <IconButton label={t`Download`} d={ICON.download} size="sm" onClick={() => download([e])} />
        <IconButton label={t`Minimize`} d={ICON.minus} size="sm" onClick={minPreviews} />
        <IconButton label={t`Close`} d={ICON.close} size="sm" onClick={() => void close()} />
      </div>
    </header>
  )
  return (
    <>
      <Floating
        open={open}
        keep={keep}
        onClose={() => (wide ? setWide(false) : void close())}
        from={() => tile.current}
        label={e.name}
        className={cn(
          'panel group/viewer flex max-h-dvh w-full flex-col self-center overflow-hidden max-sm:h-dvh max-sm:rounded-none max-sm:border-0 sm:max-h-[calc(100dvh-48px)] sm:rounded-xl',
          // a file that can't be shown leaves only a short note: a small window is enough
          'sm:has-[[data-note]]:w-[480px]',
          mode === 'audio'
            ? 'sm:w-[480px] max-sm:h-auto'
            : mode === 'image' || mode === 'video'
              ? 'panel-media sm:w-fit sm:max-w-[calc(100vw-64px)] sm:min-w-[340px]'
              : doc
                ? 'sm:w-[min(860px,calc(100vw-64px))]'
                : 'sm:w-[min(1080px,calc(100vw-64px))]',
          wide && 'sm:!h-dvh sm:!max-h-dvh sm:!w-screen sm:!max-w-none sm:!rounded-none',
        )}
      >
        {top ? createPortal(bar, top) : bar}
        <PlayerTop.Provider value={mode === 'video' ? setTop : null}>
          <PlayerPage.Provider value={mode === 'video' ? page : null}>
            <div ref={body} data-preview className="contents">
              <Body key={e.path} e={e} doc={doc} text={text} editor={editor} onText={setText} onLoad={loaded} />
            </div>
          </PlayerPage.Provider>
        </PlayerTop.Provider>
      </Floating>
      <MailFile entry={e} open={mail && open} onClose={() => setMail(false)} />
      {keep &&
        dock &&
        createPortal(
          <div ref={tile} className="panel pointer-events-auto flex h-10 max-w-52 min-w-0 shrink-0 items-center pr-1">
            <button type="button" title={e.name} onClick={() => showPreview(e)} className="flex h-full min-w-0 flex-1 items-center gap-2 pl-2.5 text-[13px]">
              <FileIcon e={e} className="h-5 w-5 shrink-0" />
              <span className="pointer-events-none truncate">{e.name}</span>
            </button>
            <button
              type="button"
              aria-label={t`Close ${e.name}`}
              onClick={() => void close()}
              className="flex size-8 shrink-0 items-center justify-center rounded-md text-mute transition-colors hover:text-ink"
            >
              <Icon d={ICON.close} size={11} stroke={2} />
            </button>
          </div>,
          dock,
        )}
    </>
  )
}

/** All open files; minimized ones go at the bottom of the page */
export function Previews() {
  const list = useStore(previews)
  const [dock, setDock] = useState<HTMLElement | null>(null)
  const docked = list.some((p) => p.docked)
  // Make room for the button at the bottom of the page
  useLayoutEffect(() => {
    if (!docked) return
    const root = document.documentElement
    root.style.setProperty('--dock', '56px')
    return () => void root.style.removeProperty('--dock')
  }, [docked])
  useEffect(() => {
    const path = () => window.location.hash.split('?')[0]
    let now = path()
    const moved = () => {
      if (path() !== now) minPreviews()
      now = path()
    }
    // Only one sound at a time
    const play = (ev: Event) => document.querySelectorAll<HTMLMediaElement>('[data-preview] audio, [data-preview] video').forEach((m) => m !== ev.target && m.pause())
    window.addEventListener('hashchange', moved)
    document.addEventListener('play', play, true)
    return () => {
      window.removeEventListener('hashchange', moved)
      document.removeEventListener('play', play, true)
    }
  }, [])
  return (
    <>
      <div aria-hidden="true" style={{ height: 'var(--dock, 0px)' }} />
      {createPortal(
        <div className="pointer-events-none fixed inset-x-0 bottom-[max(1rem,env(safe-area-inset-bottom))] z-[34] flex">
          <div ref={setDock} className="mx-auto flex max-w-full gap-2 overflow-x-auto px-4 [scrollbar-width:none]" />
        </div>,
        document.body,
      )}
      {list.map((p) => (
        <Viewer key={p.id} entry={p.entry} open={p.state === 'open'} keep={p.docked} dock={dock} onClose={() => closePreview(p.id)} />
      ))}
    </>
  )
}

const modeOf = (e: Entry) => {
  const kind = kindOf(e)
  return PDF.test(e.name) ? 'pdf' : OFFICE.test(e.name) ? 'office' : CLOSED.test(e.name) || kind === 'zip' || kind === 'disc' ? 'none' : /\.svg$/i.test(e.name) || kind === 'doc' || kind === 'file' ? 'text' : kind
}

function Body({
  e,
  doc,
  text,
  editor,
  onText,
  onLoad,
}: {
  e: Entry
  doc: Doc | null
  text: string
  editor: RefObject<((text: string) => void) | null>
  onText: (v: string) => void
  onLoad: (t: Text) => void
}) {
  const [bad, setBad] = useState('')
  const downloads = useDownloads()
  const [office, setOffice] = useState<{ blocks: Block[]; more: boolean } | null>(null)
  const svg = /\.svg$/i.test(e.name)
  /** Very long screenshots fill the width and scroll vertically */
  const [long, setLong] = useState(false)
  const mode = modeOf(e)
  const load = useRef(onLoad)
  useEffect(() => {
    let on = true
    const fail = (x: Error) => on && setBad(x.message)
    if (mode === 'text') get<Text>('text', e.path).then((t) => on && load.current(t), fail)
    if (mode === 'office') get<{ blocks: Block[]; more: boolean }>('office', e.path).then((o) => on && setOffice(o), fail)
    return () => void (on = false)
  }, [e.path, mode])

  const torrent = downloads && isTorrent(e.name)
  if (torrent || bad || mode === 'none' || (mode === 'pdf' && isTouch()))
    return (
      <div data-note className="flex min-h-72 w-full flex-1 flex-col items-center justify-center gap-4 px-6 text-center text-[13px] text-sub">
        <FileIcon e={e} className="h-16 w-16" />
        {torrent ? (
          <AddTorrent e={e} />
        ) : mode === 'pdf' ? (
          <a href={viewUrl(e.path)} target="_blank" rel="noreferrer" className="text-accent">
            {t`Open PDF`}
          </a>
        ) : canExtract(e) ? (
          <Button variant="primary" onClick={() => void extract(e)}>
            {t`Extract`}
          </Button>
        ) : (
          bad || t`This file can't be previewed here. Download it to open it.`
        )}
      </div>
    )
  if (mode === 'text') {
    if (!doc) return <Wait />
    return (
      <>
        {svg && <img src={`data:image/svg+xml,${encodeURIComponent(text)}`} alt={e.name} className="mx-auto my-6 h-40 max-w-full shrink-0 object-contain" />}
        <CodeEditor
          name={e.name}
          value={text}
          onChange={doc.write ? onText : undefined}
          editor={editor}
          className="min-h-0 flex-1 sm:flex-none"
          height={`clamp(320px, ${doc.rows * 20 + 60}px, calc(100dvh - ${svg ? 312 : 104}px))`}
        />
      </>
    )
  }
  if (mode === 'office') return office ? <Office {...office} /> : <Wait />
  if (mode === 'pdf') return <iframe src={`${viewUrl(e.path)}#toolbar=0&navpanes=0&view=FitH`} title={e.name} className={cn('block w-full', FILL)} />
  if (mode === 'image') {
    const fit = (i: HTMLImageElement) => !long && i.naturalHeight > 600 && (i.naturalWidth / i.naturalHeight) * (window.innerHeight - 104) < 340 && setLong(true)
    if (long)
      return (
        <div className="min-h-0 flex-1 overflow-y-auto sm:w-[480px]">
          <img
            src={/\.(png|jpe?g|webp)$/i.test(e.name) ? viewUrl(e.path) : `${thumbUrl(e.path, 'l')}&v=${e.modified}`}
            alt={e.name}
            onError={() => setBad(t`Couldn't open this image`)}
            className="block w-full"
          />
        </div>
      )
    return (
      <img
        src={`${thumbUrl(e.path, 'l')}&v=${e.modified}`}
        alt={e.name}
        onLoad={(x) => fit(x.currentTarget)}
        onError={() => setBad(t`Couldn't open this image`)}
        className="m-auto block max-h-[calc(100dvh-104px)] min-h-0 max-w-full object-contain"
      />
    )
  }
  if (mode === 'video') return <Video key={e.path} e={e} onError={() => setBad(t`This browser can't play this video format. Download it to play it.`)} />
  return <Audio src={viewUrl(e.path)} onError={() => setBad(t`This browser can't play this audio format. Download it to play it.`)} />
}

/** Plays the file as it is, or through the server when the browser can't (mkv and the like, or when playing it fails) */
function Video({ e, onError }: { e: Entry; onError: () => void }) {
  const [stream, setStream] = useState(() => needsStream(e.name))
  return stream ? <StreamVideo e={e} onError={onError} /> : <Direct e={e} onError={() => setStream(true)} />
}

function Direct({ e, onError }: { e: Entry; onError: () => void }) {
  const ref = useRef<HTMLVideoElement>(null)
  const [ratio, setRatio] = useState(16 / 9)
  const shape = (v: HTMLVideoElement) => v.videoHeight && setRatio(v.videoWidth / v.videoHeight)
  useAutoPlay(ref, shape)
  return (
    <Player video={ref} ratio={ratio}>
      <video
        ref={ref}
        src={viewUrl(e.path)}
        poster={thumbUrl(e.path, 'l')}
        playsInline
        onLoadedMetadata={(x) => shape(x.currentTarget)}
        onError={onError}
        className="block max-h-[calc(100dvh-48px)] min-h-0 w-full bg-black"
      />
    </Player>
  )
}

const Wait = () => (
  <div className="flex min-h-80 flex-1 items-center justify-center text-sub">
    <Spinner size={20} />
  </div>
)

const SIZE = ['', 'text-2xl', 'text-xl', 'text-lg', 'text-base']

/** Text, tables and images of an Office document, like a sheet of white paper */
function Office({ blocks, more }: { blocks: Block[]; more: boolean }) {
  return (
    <div className={cn('paper overflow-auto bg-[#f6f6f4] px-5 py-6 text-[15px] leading-7 text-[#1d1d1f] select-text [color-scheme:light] sm:px-14 sm:py-12', FILL)}>
      {blocks.map((b, i) => {
        if (b.kind === 'img') return <img key={i} src={b.src} alt="" className="my-4 block max-w-full" />
        if (b.kind === 'page')
          return (
            <div key={i} className="mt-8 mb-3 border-b border-black/10 pb-1.5 text-[13px] text-black/50 first:mt-0">
              {b.runs?.[0].text}
            </div>
          )
        if (b.kind === 'table')
          return (
            <div key={i} className="my-4 overflow-x-auto">
              <table className="border-collapse text-[13px] leading-5">
                <tbody>
                  {b.rows?.map((r, y) => (
                    <tr key={y}>
                      {r.map((c, x) => (
                        <td key={x} className="max-w-80 min-w-12 border border-black/12 px-2.5 py-1 align-top whitespace-pre-wrap">
                          {c}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )
        return (
          <p
            key={i}
            style={{ textAlign: b.align, marginLeft: b.kind === 'li' ? `${1.4 * ((b.level ?? 0) + 1)}em` : undefined }}
            className={cn(
              'min-h-4 break-words whitespace-pre-wrap',
              b.kind === 'h' ? cn('mt-5 mb-2 font-semibold first:mt-0', SIZE[b.level ?? 1]) : b.kind === 'li' ? 'relative before:absolute before:-left-[1em] before:content-["•"]' : 'my-1.5',
            )}
          >
            {b.runs?.map((r, j) => (
              <span key={j} className={cn(r.bold && 'font-semibold', r.italic && 'italic', r.under && 'underline')}>
                {r.text}
              </span>
            ))}
          </p>
        )
      })}
      {!blocks.length && <p className="text-center text-black/50">{t`No content`}</p>}
      {more && <p className="mt-6 text-center text-[13px] text-black/50">{t`Too long, showing the beginning only`}</p>}
    </div>
  )
}
