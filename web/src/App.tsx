import { zone } from './lib/clock'
import { useRemovableToasts } from './components/RemovableToasts'
import { lazy, Suspense, useEffect } from 'react'
import { allowed, hrefNeed, levelOf, pageNeed, PageLevel } from './api/access'
import { appTasks } from './api/appUploads'
import { account, oidcNext } from './api/auth'
import { rememberMe } from './api/my'
import { useLive } from './api/live'
import { loadMounts } from './api/mounts'
import { loadSharing } from './api/sharing'
import { loadWebApps } from './api/webapps'
import { keepNetwork } from './api/system'
import { CommandPalette } from './components/CommandPalette'
import { ConfirmHost } from './components/ConfirmHost'
import { RebootScreen } from './components/RebootScreen'
import { Tips } from './components/Tips'
import { Toaster } from './components/Toaster'
import { TopNav } from './components/TopNav'
import { isTouch } from './lib/device'
import { lazyPage } from './lib/lazyPage'
import { previews } from './lib/previews'
import { currentRoute, replaceHash, useQueryParam, useRoute } from './lib/router'
import { useSelect, useStore } from './lib/store'
import { Login } from './pages/Login'
import { LiveStorage } from './components/LiveStorage'
import { wizard } from './api/setup'
import { ExtractDialog } from './pages/files/Extract'

const Setup = lazy(() => import('./pages/Setup').then((m) => ({ default: m.Setup })))

const PAGES = {
  home: lazyPage(() => import('./pages/Home').then((m) => m.Home)),
  files: lazyPage(() => import('./pages/Files').then((m) => m.Files)),
  apps: lazyPage(() => import('./pages/Apps').then((m) => m.Apps)),
  vm: lazyPage(() => import('./pages/Vms').then((m) => m.Vms)),
  nas: lazyPage(() => import('./pages/Nas').then((m) => m.Nas)),
  terminal: lazyPage(() => import('./pages/Terminal').then((m) => m.Terminal)),
  logs: lazyPage(() => import('./pages/Logs').then((m) => m.Logs)),
  tasks: lazyPage(() => import('./pages/Tasks').then((m) => m.Tasks)),
  me: lazyPage(() => import('./pages/Me').then((m) => m.Me)),
  app: lazyPage(() => import('./pages/WebApp').then((m) => m.WebApps)),
  missing: lazyPage(() => import('./pages/NotFound').then((m) => m.NotFound)),
}

const Previews = lazy(() => import('./pages/files/Viewer').then((m) => ({ default: m.Previews })))

/** Download the code for the current page */
export const preload = () => PAGES[currentRoute()].preload()

/** The terminal is rarely used on phones and is the largest, so download it only when opened */
const preloadRest = () => Object.entries(PAGES).forEach(([name, p]) => (name === 'terminal' && isTouch()) || p.preload().catch(() => {}))

export default function App() {
  const me = useStore(account)
  const guide = useStore(wizard)

  useEffect(() => {
    // Show the current page first, then download the other pages in the background so switching is instant afterwards; if a download fails, retry when that page is opened
    const t = setTimeout(() => preloadRest(), 800)
    return () => clearTimeout(t)
  }, [])

  useEffect(rememberMe, [me, guide])

  if (!me) return null
  // Single sign-on: if already signed in, go straight back to that app
  if (me.name && oidcNext) {
    location.replace(oidcNext)
    return null
  }
  // First use of the USB stick system
  if (guide === 'open' || (me.wizard && !guide))
    return (
      <Suspense>
        <Setup />
      </Suspense>
    )
  // When signed out, show only the login page; after signing in, stay at the original address (#/nas etc.)
  return me.name ? <Main /> : <Login key={String(me.setup)} setup={me.setup} fixed={me.admin_name} temporary={!!me.storage && me.storage !== 'pending'} recover={me.recover} />
}

function Main() {
  useLive()
  useRemovableToasts()
  useStore(zone) // Changing the time zone updates the times on the page
  useEffect(keepNetwork, [])
  // Paths everywhere are shown using stored names
  useEffect(() => void (loadSharing(), loadMounts()), [])
  // The apps shown are the ones this user may use
  const rights = useSelect(account, (a) => JSON.stringify(a?.perm?.apps))
  useEffect(() => void loadWebApps(), [rights])
  const viewing = useStore(previews).length > 0
  // Close everything on sign-out
  useEffect(() => () => previews.set([]), [])
  const route = useRoute()
  const tab = useQueryParam('tab')
  const acc = useStore(account)
  // Switch from a page without permission to the first usable one; this happens when a link is opened directly or permission was just revoked
  const ok = allowed(acc, pageNeed(route, tab))
  const first = ['#/', '#/files', '#/nas', '#/apps', '#/vm', '#/terminal', '#/tasks', '#/app/photos', '#/app/downloads'].find((h) => allowed(acc, hrefNeed(h)))
  useEffect(() => {
    if (!ok && first && location.hash !== first) replaceHash(first)
  }, [ok, first])
  const Page = PAGES[route]
  // An embedded app stays open behind other pages while it uploads (pages/WebApp.tsx)
  const uploading = useSelect(appTasks, (l) => l.length > 0)
  return (
    <>
      <TopNav route={route} />
      <LiveStorage />
      {/* Page switches are instant, with no full-page fade-in: rapid consecutive clicks would replay the fade repeatedly and feel sluggish */}
      {((ok && route === 'app') || uploading) && (
        <PageLevel.Provider value={levelOf(acc, pageNeed('app', null))}>
          <PAGES.app />
        </PageLevel.Provider>
      )}
      {ok && route !== 'app' && (
        <PageLevel.Provider value={levelOf(acc, pageNeed(route, tab))}>
          <Page key={route} />
        </PageLevel.Provider>
      )}
      {viewing && (
        <Suspense>
          <Previews />
        </Suspense>
      )}
      <ExtractDialog />
      <Toaster />
      <Tips />
      <RebootScreen />
      <ConfirmHost />
      <CommandPalette />
    </>
  )
}
