import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import { FilesRequest, FolderRequest, type FilesWanted, type Wanted } from '../components/FolderRequest'
import { appTasks, forgetUploads, reportUploads } from '../api/appUploads'
import { account, post } from '../api/auth'
import { webApps } from '../api/webapps'
import { choose, confirmState } from '../lib/confirm'
import { useTouch } from '../lib/device'
import { home, listDir, loadHome, viewUrl } from '../api/files'
import { place } from '../api/place'
import { showPreview } from '../lib/previews'
import { currentRoute, navigate } from '../lib/router'
import { useStore } from '../lib/store'
import { toast, toasts } from '../lib/toast'
import { t } from '../lib/i18n'
import { report } from '../lib/report'
import { NotFound } from './NotFound'

/** The app id and the page inside it from #/app/<id>/<path> */
function where() {
  const rest = window.location.hash.replace(/^#\/?app\/?/, '')
  const i = rest.indexOf('/')
  return i < 0 ? { id: rest, path: '/' } : { id: rest.slice(0, i), path: rest.slice(i) }
}

/** The app on screen, empty on YesNAS's own pages */
const current = () => (currentRoute() === 'app' ? where().id : '')
const onHash = (fn: () => void) => {
  window.addEventListener('hashchange', fn)
  return () => window.removeEventListener('hashchange', fn)
}

/** The app on screen, plus any that is still uploading: closing its frame would cut the upload off, so it stays, out of sight */
export function WebApps() {
  const at = useSyncExternalStore(onHash, current)
  const busy = useStore(appTasks).map((x) => x.app!)
  return [...new Set([at, ...busy])]
    .filter(Boolean)
    .sort()
    .map((id) => <WebApp key={id} id={id} shown={id === at} />)
}

const TONES = ['ok', 'info', 'warn', 'bad'] as const
/** A message from an app, shown like our own; the same one isn't stacked while it is still there */
function say(m: { tone?: unknown; title?: unknown; desc?: unknown }) {
  if (typeof m.title !== 'string' || !m.title) return
  const title = m.title.slice(0, 200)
  const desc = typeof m.desc === 'string' && m.desc ? m.desc.slice(0, 300) : undefined
  if (toasts.get().some((x) => !x.leaving && x.title === title && x.desc === desc)) return
  toast(title, { desc, tone: TONES.find((x) => x === m.tone) ?? 'info', duration: 5000 })
}

const text = (v: unknown, max: number) => (typeof v === 'string' && v ? v.slice(0, max) : undefined)
/** A question from an app, asked with our own dialog; one at a time, another one meanwhile counts as cancelled. checkText: an optional checkbox */
async function ask(m: { title?: unknown; desc?: unknown; confirmText?: unknown; cancelText?: unknown; checkText?: unknown; checkHint?: unknown; danger?: unknown }) {
  const title = text(m.title, 200)
  if (!title || confirmState.get()) return { ok: false }
  const label = text(m.checkText, 100)
  const picked = await choose({
    title,
    desc: text(m.desc, 600),
    confirmText: text(m.confirmText, 40),
    cancelText: text(m.cancelText, 40),
    danger: m.danger === true,
    options: label ? [{ id: 'check', label, hint: text(m.checkHint, 300) }] : undefined,
  })
  return { ok: !!picked, checked: !!picked?.length }
}

/** An app ran into an error or a page that doesn't exist; app is its name in the release center */
const complain = (m: { app?: unknown; version?: unknown; kind?: unknown; title?: unknown; desc?: unknown; url?: unknown; status?: unknown }) => {
  const message = text(m.title, 1000)
  if (message)
    report({
      kind: m.kind === '404' ? '404' : 'error',
      message,
      detail: text(m.desc, 5000),
      url: text(m.url, 1000),
      status: typeof m.status === 'number' ? m.status : undefined,
      app: text(m.app, 32),
      version: text(m.version, 40),
    })
}

/** An app sets the signed-in user's avatar: a small square picture as a data URL. The answer carries the reason when it fails */
async function changeAvatar(image: unknown) {
  if (typeof image !== 'string' || !image.startsWith('data:image/')) return { ok: false, error: t`Can't read this image` }
  const out = await post<{ avatar: string }>('avatar', { avatar: image })
  if (typeof out === 'string') return { ok: false, error: out }
  account.set((a) => (a ? { ...a, avatar: out.avatar } : a))
  return { ok: true }
}

/**
 * An embedded web app (internal/webapps) in a frame that fills the page under the navigation.
 * It is on the same site, so it shares YesNAS's look (it follows data-theme and lang on <html>).
 * The app tells us which page it is on (message app:path), and we keep that in our address so a refresh lands there;
 * when our address changes from outside (⌘K results), we ask the app to go there (app:navigate) instead of reloading it.
 * The frame runs under the see-through navigation, so the app's pages scroll up behind it; we tell the app how tall the navigation is (app:inset)
 * so it leaves that room at the top. On touch devices the frame starts below the navigation instead and that room is 0: their scrollbar
 * can't be styled, and its upper end would be hidden behind the navigation. While the app shows something that fills the window (a photo, a slideshow), it says so (app:immersive).
 * While it has a dialog open it says so too (app:modal), and the navigation is dimmed with the page; a click on it is passed back (app:dismiss)
 * and the frame goes over the navigation.
 * Its questions (app:confirm, answered with app:confirmed) are asked with our own dialog.
 * Its messages (app:toast) and uploads (app:uploads, answered with app:upload) are shown as YesNAS's own messages and background tasks.
 * It can make a photo the user's avatar (app:avatar, answered with app:avatar-set).
 * The errors it runs into (app:error) are reported like our own.
 * The app can ask the user for a folder on the NAS (app:pick-folder); it only gets the path (app:folder-picked, null when cancelled).
 * It can also ask for files with some extensions (app:pick-files, one or several); it gets their names and contents, read as
 * Files reads them, so only what the user may open (app:files-picked, null when cancelled).
 * It can ask how folders are shown here (app:places with paths), and gets their names as Files shows them (app:placed): My Files/Downloads.
 */
function WebApp({ id, shown: onScreen }: { id: string; shown: boolean }) {
  const apps = useStore(webApps)
  const frame = useRef<HTMLIFrameElement>(null)
  const shown = useRef(where().path) // the page the app is on now
  const [start] = useState(() => ({ id, path: where().path })) // the app and page when opened; later moves happen inside the frame
  const visible = useRef(onScreen) // for the message handler
  useLayoutEffect(() => void (visible.current = onScreen), [onScreen])
  const app = apps.find((a) => a.id === start.id)
  const [immersive, setImmersive] = useState(false)
  const [modal, setModal] = useState(false) // the app has a dialog open: our top bar is dimmed like the page under it
  const [nav, setNav] = useState(0) // how tall the navigation is
  const under = !useTouch() || immersive // the frame starts at the top of the window, not below the navigation
  const inset = under ? nav : 0
  const insetNow = useRef(inset) // for when the app asks
  // Hidden until the app's page has loaded: before that Safari paints the empty frame white, which flashes on every reload
  const [loaded, setLoaded] = useState(false)
  const [wanted, setWanted] = useState<Wanted | null>(null)
  const asked = useRef<string | null>(null) // the request still to be answered
  const answer = (path: string | null) => {
    if (asked.current === null) return
    frame.current?.contentWindow?.postMessage({ type: 'app:folder-picked', id: asked.current, path }, location.origin)
    asked.current = null
    setWanted(null)
  }
  const [filesWanted, setFilesWanted] = useState<FilesWanted | null>(null)
  const askedFiles = useRef<string | null>(null)
  const answerFiles = async (paths: string[] | null) => {
    const id = askedFiles.current
    if (id === null) return
    askedFiles.current = null
    setFilesWanted(null)
    let files: { name: string; data: string }[] | null = null
    if (paths?.length)
      try {
        files = await Promise.all(paths.slice(0, 50).map(readFile))
      } catch (e) {
        toast.error(t`Couldn't read the file`, { desc: (e as Error).message })
      }
    frame.current?.contentWindow?.postMessage({ type: 'app:files-picked', id, files }, location.origin)
  }

  // The frame fills the window, so the page behind it has nothing to scroll; give up its scrollbar and the room kept for it,
  // otherwise the app's own scrollbar sits a strip away from the window's edge (the frame is fixed to the window and
  // doesn't care). The navigation is laid out in the page, though, and would grow wider by that strip and move its
  // right-hand buttons, so the page keeps the same width with padding instead
  useEffect(() => {
    if (!onScreen) return
    const root = document.documentElement
    // the width kept for the scrollbar now (0 where scrollbars float over the content); the body is as wide as the page's content,
    // which is what the navigation is laid out in (the root's clientWidth doesn't count a reserved but empty strip)
    const strip = Math.max(0, Math.round(window.innerWidth - document.body.getBoundingClientRect().width))
    const before = [root.style.overflow, root.style.scrollbarGutter, root.style.paddingRight]
    root.style.overflow = 'hidden'
    root.style.scrollbarGutter = 'auto'
    root.style.paddingRight = `${strip}px`
    return () => {
      root.style.overflow = before[0]
      root.style.scrollbarGutter = before[1]
      root.style.paddingRight = before[2]
    }
  }, [onScreen])

  useEffect(() => () => forgetUploads(start.id), [start])

  useLayoutEffect(() => {
    const el = document.querySelector('header')
    if (!el) return
    const measure = () => setNav(el.offsetHeight)
    measure()
    const sized = new ResizeObserver(measure)
    sized.observe(el)
    return () => sized.disconnect()
  }, [])

  useLayoutEffect(() => {
    insetNow.current = inset
    frame.current?.contentWindow?.postMessage({ type: 'app:inset', top: inset, tasks: true }, location.origin) // tasks: we show its messages, questions and uploads
  }, [inset])

  useEffect(() => {
    const onMessage = (e: MessageEvent) => {
      const m = e.data as {
        type?: string
        path?: unknown
        on?: unknown
        id?: unknown
        title?: unknown
        desc?: unknown
        tone?: unknown
        state?: unknown
        confirmText?: unknown
        cancelText?: unknown
        checkText?: unknown
        checkHint?: unknown
        danger?: unknown
        image?: unknown
        reveal?: unknown
        ext?: unknown
        multiple?: unknown
        paths?: unknown
      } | null
      if (e.origin !== location.origin || e.source !== frame.current?.contentWindow) return
      // a dialog of ours opens over the app: take the keyboard from the app, so Esc closes ours and not the app's own
      if (typeof m?.type === 'string' && ['app:pick-folder', 'app:pick-files', 'app:confirm', 'app:avatar'].includes(m.type)) frame.current?.blur()
      // Esc pressed inside the app while one of our dialogs is open over it: close ours, as if pressed here
      if (m?.type === 'app:escape') return void window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
      if (m?.type === 'app:immersive') return setImmersive(m.on === true)
      if (m?.type === 'app:modal') return setModal(m.on === true)
      if (m?.type === 'app:pick-folder' && typeof m.id === 'string') {
        answer(null) // one at a time: a new request cancels the one before
        asked.current = m.id
        return setWanted({ id: m.id, title: typeof m.title === 'string' ? m.title.slice(0, 80) : '' })
      }
      if (m?.type === 'app:pick-files' && typeof m.id === 'string') {
        void answerFiles(null) // one at a time, like folders
        askedFiles.current = m.id
        return setFilesWanted({ id: m.id, title: typeof m.title === 'string' ? m.title.slice(0, 80) : '', ext: typeof m.ext === 'string' ? m.ext.slice(0, 100) : '', multiple: m.multiple === true })
      }
      if (m?.type === 'app:hello') setModal(false) // a fresh page has no dialog open
      if (m?.type === 'app:hello') return frame.current?.contentWindow?.postMessage({ type: 'app:inset', top: insetNow.current, tasks: true }, location.origin)
      if (m?.type === 'app:toast') return say(m)
      if (m?.type === 'app:places' && typeof m.id === 'string' && Array.isArray(m.paths)) {
        const paths = (m.paths as unknown[]).slice(0, 50).map((p) => (typeof p === 'string' ? p : ''))
        return void (home.get() ? Promise.resolve() : loadHome()).then(() =>
          frame.current?.contentWindow?.postMessage({ type: 'app:placed', id: m.id, names: paths.map((p) => (p ? place(p) : '')) }, location.origin),
        )
      }
      if (m?.type === 'app:error') return complain(m)
      if (m?.type === 'app:confirm' && typeof m.id === 'string')
        return void ask(m).then((answer) => frame.current?.contentWindow?.postMessage({ type: 'app:confirmed', id: m.id, ...answer }, location.origin))
      if (m?.type === 'app:avatar' && typeof m.id === 'string')
        return void changeAvatar(m.image).then((answer) => frame.current?.contentWindow?.postMessage({ type: 'app:avatar-set', id: m.id, ...answer }, location.origin))
      if (m?.type === 'app:open' && typeof m.path === 'string' && m.path.startsWith('/')) return void openPath(m.path, m.reveal === true)
      if (m?.type === 'app:uploads') return reportUploads(start.id, m.state, (order) => frame.current?.contentWindow?.postMessage({ type: 'app:upload', order }, location.origin))
      if (m?.type !== 'app:path' || typeof m.path !== 'string') return
      shown.current = m.path
      if (!visible.current) return
      const hash = `#/app/${start.id}${m.path === '/' ? '' : m.path}`
      if (hash !== window.location.hash) history.replaceState(null, '', hash)
    }
    const onHash = () => {
      const { id, path } = where()
      if (id !== start.id || path === shown.current) return
      frame.current?.contentWindow?.postMessage({ type: 'app:navigate', path }, location.origin)
    }
    window.addEventListener('message', onMessage)
    window.addEventListener('hashchange', onHash)
    return () => {
      window.removeEventListener('message', onMessage)
      window.removeEventListener('hashchange', onHash)
    }
  }, [start])

  if (!app) return apps.length && onScreen ? <NotFound title={t`This app isn't set up, or you don't have access`} /> : null
  return (
    <>
      {modal && onScreen && (
        // over our top bar while the app has a dialog open, dimmed as the app dims its page; a click there closes the app's dialog
        <div
          aria-hidden="true"
          onClick={() => frame.current?.contentWindow?.postMessage({ type: 'app:dismiss' }, location.origin)}
          className="fixed inset-x-0 top-0 z-[45] animate-fade-in bg-black/60 backdrop-blur-sm"
          style={{ height: document.querySelector("header")?.getBoundingClientRect().bottom ?? insetNow.current }}
        />
      )}
      <iframe
        ref={frame}
        aria-label={app.name} // not title: the site-wide tips (Tips.tsx) would pop up the app name over the page when the frame is touched
        src={`/apps/${app.id}${start.path}`}
        allow="fullscreen"
        onLoad={() => setLoaded(true)}
        style={{ top: under ? 0 : nav, height: under ? '100dvh' : `calc(100dvh - ${nav}px)` }}
        className={`fixed inset-x-0 block w-full border-0 transition-opacity duration-200 ${onScreen ? '' : 'pointer-events-none invisible'} ${immersive ? 'z-50 bg-black' : 'bg-transparent'} ${loaded ? '' : 'opacity-0'}`}
      />
      <FolderRequest wanted={wanted} onAnswer={answer} />
      <FilesRequest wanted={filesWanted} onAnswer={(p) => void answerFiles(p)} />
    </>
  )
}

/** A small file chosen for an app, read as Files reads it, in base64; larger than 10 MB is refused */
async function readFile(path: string) {
  const res = await fetch(viewUrl(path))
  if (!res.ok) throw new Error(path.slice(path.lastIndexOf('/') + 1))
  const blob = await res.blob()
  if (blob.size > 10 << 20) throw new Error(t`${path.slice(path.lastIndexOf('/') + 1)} is larger than 10 MB`)
  const data = await new Promise<string>((ok, bad) => {
    const r = new FileReader()
    r.onload = () => ok(String(r.result).replace(/^data:[^,]*,/, ''))
    r.onerror = () => bad(r.error)
    r.readAsDataURL(blob)
  })
  return { name: path.slice(path.lastIndexOf('/') + 1), data }
}

const folderHash = (path: string) => `#/files?path=${encodeURIComponent(path).replaceAll('%2F', '/')}`

/** An app asked to open something in Files: the item in its folder (reveal), a folder, or a file in the preview window */
async function openPath(path: string, reveal: boolean) {
  const cut = path.lastIndexOf('/')
  const parent = path.slice(0, cut) || '/'
  const name = path.slice(cut + 1)
  if (!name) return navigate(folderHash(path))
  const showIn = () => navigate(`${folderHash(parent)}&file=${encodeURIComponent(name)}`)
  if (reveal) return showIn()
  const entry = await listDir(parent).then(
    (l) => l.entries.find((e) => e.name === name),
    () => undefined,
  )
  if (!entry) return showIn()
  if (entry.dir) navigate(folderHash(entry.path))
  else showPreview(entry)
}
