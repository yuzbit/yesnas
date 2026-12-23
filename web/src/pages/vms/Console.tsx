import type RFB from '@novnc/novnc'
import { lazy, Suspense, useEffect, useRef, useState, type CSSProperties, type PointerEvent } from 'react'
import { loadVms, type Vm } from '../../api/vms'
import { dropped, pick, upload, type Picked } from '../../api/upload'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Floating, Menu } from '../../components/overlay'
import { Button } from '../../components/ui'
import { cn } from '../../lib/cn'
import { useLast, usePoll } from '../../lib/hooks'
import { confirm } from '../../lib/confirm'
import { attempt, failed, request } from '../../lib/http'
import { t } from '../../lib/i18n'
import { saveFile } from '../../lib/save'
import { toast } from '../../lib/toast'
import { useSound } from './sound'
import { CLEAR, consoleOf, isText, LIGHTS } from './actions'

const VmTerm = lazy(() => import('./VmTerm'))

const MAC = /Mac/.test(navigator.userAgent)
// On a Mac, Command with these keys is Ctrl in Windows (copy, paste, undo...), as Mac people expect; with other keys it is the Windows key (Win+R, Win+E)
const AS_CTRL = ['KeyA', 'KeyC', 'KeyF', 'KeyN', 'KeyO', 'KeyP', 'KeyS', 'KeyX', 'KeyY', 'KeyZ']
const FULL = 'M6 11v7h7M18 13V6h-7'
const UNFULL = 'M4 13h7v7M20 11h-7V4'
// When to offer the tools again on this page, per VM: never once answered, a little later when Windows wasn't at its desktop yet
const offered = new Map<string, number>()
const AGAIN = 3 * 60_000
// Windows shortcuts the browser may keep for itself (Safari always reloads on ⌘R): keysym and key code, pressed in order and released in reverse
const WIN: [number, string] = [0xffeb, 'MetaLeft']
const COMBOS: { label: () => string; hint: string; keys: [number, string][] }[] = [
  { label: () => t`Start menu`, hint: 'Win', keys: [WIN] },
  { label: () => t`Run`, hint: 'Win+R', keys: [WIN, [0x72, 'KeyR']] },
  { label: () => t`File Explorer`, hint: 'Win+E', keys: [WIN, [0x65, 'KeyE']] },
  { label: () => t`Show desktop`, hint: 'Win+D', keys: [WIN, [0x64, 'KeyD']] },
  { label: () => t`Task Manager`, hint: 'Ctrl+Shift+Esc', keys: [[0xffe3, 'ControlLeft'], [0xffe1, 'ShiftLeft'], [0xff1b, 'Escape']] },
]
const SPEAKER = 'M4 9.5v5h3.5l4.5 4v-13l-4.5 4zM15.5 9a4.2 4.2 0 0 1 0 6M18 6.5a7.8 7.8 0 0 1 0 11'
const MUTED = 'M4 9.5v5h3.5l4.5 4v-13l-4.5 4zM16 9.5l5 5M21 9.5l-5 5'
const KEYBOARD = 'M3 6h18v12H3zM7 10h.01M10.5 10h.01M14 10h.01M17.5 10h.01M8 14h8'

// A phone's keyboard fires no usable key events, so what it types is read from a
// hidden text box and compared with what was there. The padding gives backspace something to delete.
const PAD = ' '.repeat(40)
const keysym = (c: string) => {
  if (c === '\n') return 0xff0d
  if (c === '\t') return 0xff09
  const n = c.codePointAt(0)!
  return n < 0x100 ? n : 0x1000000 | n
}

/** Round buttons at the top left of a Mac window: the icon shows only on mouse hover, always on touch screens */
function Light({ tone, d, label, onClick }: { tone: string; d: string; label: string; onClick: () => void }) {
  return (
    <button type="button" aria-label={label} title={label} onClick={onClick} className="flex h-11 w-6 items-center justify-center pointer-coarse:w-8">
      <span className={cn('flex size-3.5 items-center justify-center rounded-full text-black/60 active:brightness-75 pointer-coarse:size-4', tone)}>
        <Icon d={d} size={10} stroke={3} className="opacity-0 group-hover:opacity-100 pointer-coarse:opacity-100" />
      </span>
    </button>
  )
}

/** Small window on the card; the console grows out of it */
const screenOf = (id: string) => {
  const el = document.querySelector<HTMLElement>(`[data-vm-screen="${id}"]`)
  return el?.querySelector('img')?.naturalWidth ? el : null
}

/** Hold the title bar to move the window. Use left and top, not transform: with transform, fixed content inside cannot fill the window */
function drag(e: PointerEvent<HTMLElement>) {
  const bar: HTMLElement = e.currentTarget
  const win = bar.closest<HTMLElement>('[role=dialog]')
  if (!win || e.button || (e.target as Element).closest('button')) return
  e.preventDefault()
  bar.setPointerCapture(e.pointerId)
  const at = win.getBoundingClientRect()
  const [left, top] = [parseFloat(win.style.left) || 0, parseFloat(win.style.top) || 0]
  const { clientX, clientY } = e
  const stop = new AbortController()
  const { signal } = stop
  // Always keep part of the title bar on screen so it cannot be dragged out of reach
  const keep = (n: number, min: number, max: number) => Math.max(min, Math.min(max, n))
  bar.addEventListener(
    'pointermove',
    (m) => {
      win.style.left = `${left + keep(m.clientX - clientX, 120 - at.right, innerWidth - 120 - at.left)}px`
      win.style.top = `${top + keep(m.clientY - clientY, -at.top, innerHeight - 44 - at.top)}px`
    },
    { signal },
  )
  for (const end of ['pointerup', 'pointercancel', 'lostpointercapture']) bar.addEventListener(end, () => stop.abort(), { signal })
}

/** Console: operate the screen over VNC; the code is downloaded only when used */
export function ConsoleDialog({ vm, onClose }: { vm: Vm | null; onClose: () => void }) {
  const v = useLast(vm)
  const box = useRef<HTMLDivElement>(null)
  const rfb = useRef<RFB | null>(null)
  const keys = useRef<HTMLTextAreaElement>(null)
  const typed = useRef(PAD)
  const queue = useRef(Promise.resolve())
  // Paste: if the local text has not changed, or was just copied in the VM, paste the VM's own
  const last = useRef('')
  const inner = useRef(false)
  const working = useRef(false)
  // Command is down and no other key yet: let go alone, it is the Windows key (opens Start)
  const cmd = useRef(false)
  const [over, setOver] = useState(false)
  useEffect(() => {
    const off = (e: FocusEvent) => e.isTrusted && (inner.current = false)
    window.addEventListener('blur', off)
    return () => window.removeEventListener('blur', off)
  }, [])
  const [state, setState] = useState<'wait' | 'on' | 'off'>('wait')
  const [again, setAgain] = useState(0)
  // Show the picture from the small window before connecting
  const [poster, setPoster] = useState('')
  // Connect after the enlarge finishes: connecting occupies the main thread and makes the animation stutter, and noVNC computes scaling from the on-screen size
  const [shown, setShown] = useState(false)
  // Fill the browser window rather than system full screen: there Esc would be taken by the browser to exit full screen and not reach the VM
  const [full, setFull] = useState(false)
  useEffect(() => {
    if (!full) return
    const root = document.documentElement
    const was = root.style.scrollbarGutter
    root.style.scrollbarGutter = 'auto' // the space reserved for the scrollbar is also filled
    return () => void (root.style.scrollbarGutter = was)
  }, [full])
  const [text, setText] = useState(true)
  // A graphical desktop fills to the window edges and the window's ratio follows it; a text interface keeps margins around.
  // Once a desktop has appeared it stays this way; large black areas on the desktop do not make the window follow
  const [desk, setDesk] = useState(false)
  const [ratio, setRatio] = useState(1.6)
  // A text interface uses the text console, a graphical desktop uses the screen; switchable
  const [term, setTerm] = useState(false)
  usePoll(
    () => {
      const c = box.current?.querySelector('canvas')
      if (!c) return
      if (c.width && c.height) setRatio(c.width / c.height)
      // Reading the screen waits on the GPU and makes the mouse hiccup; stop reading once a desktop is recognized
      if (desk) return
      // Right after connecting or changing resolution the screen is all black; do not change yet
      const now = isText(c, text)
      setText(now)
      if (!now) setDesk(true)
    },
    state === 'on' && !term ? 1000 : 0,
  )
  const vid = vm?.id
  useEffect(() => {
    consoleOf.set(vid ?? '')
    return () => consoleOf.set('')
  }, [vid])
  if (!vid && full) setFull(false)
  if (!vid && shown) setShown(false)
  // Fix the size before showing, so the enlarge animation does not change midway
  const [seen, setSeen] = useState(vid)
  if (vid !== seen) setSeen(vid)
  if (vid && vid !== seen) {
    const el = screenOf(vid)
    const img = el?.querySelector('img')
    setPoster(img?.src ?? '')
    setRatio(img?.naturalHeight ? img.naturalWidth / img.naturalHeight : 1.6)
    setTerm(!!vm?.tty && (!el || !!el.dataset.text))
    setText(!el || !!el.dataset.text)
    setDesk(!!el && !el.dataset.text)
  }
  // Reconnect by itself while the VM runs: each restart, such as during a Windows install, starts its QEMU afresh and ends the connection
  const running = vm?.state === 'running'
  const [tries, setTries] = useState(0)
  useEffect(() => {
    if (state !== 'off' || !running || term) return
    const id = setTimeout(() => {
      setTries((n) => n + 1)
      setAgain((n) => n + 1)
    }, Math.min(1000 * 2 ** tries, 5000))
    return () => clearTimeout(id)
  }, [state, running, tries, term])
  useEffect(() => {
    if (!vid) return
    setState('wait')
    if (!shown || term) return
    let live = true
    void import('@novnc/novnc').then(
      ({ default: Rfb }) => {
        if (!live || !box.current) return
        const r = new Rfb(box.current, `${location.origin.replace(/^http/, 'ws')}/api/v1/vms/${vid}/console`, { wsProtocols: ['binary'] })
        r.scaleViewport = true
        r.background = 'transparent'
        r.addEventListener('connect', () => {
          if (!live) return
          setState('on')
          setTries(0)
          r.focus()
        })
        r.addEventListener('disconnect', () => live && setState('off'))
        rfb.current = r
      },
      () => live && setState('off'),
    )
    return () => {
      live = false
      const r = rfb.current
      rfb.current = null
      // Disconnecting clears the screen, so wait until the window has shrunk back
      if (r) setTimeout(() => r.disconnect(), 380)
    }
  }, [vid, again, shown, term])
  const [sound, setSound] = useSound(vid && vm?.sound && state === 'on' && !term ? vid : '')
  // Offer the tools once Windows is installed and has been up a while, so it is past the first-start setup
  const ask =
    !!vm && vm.kind === 'windows' && !term && state === 'on' && desk && !(vm.tools && vm.toolsV >= 2) && vm.desk && Date.now() > (offered.get(vm.id) ?? 0)
  const offerRef = useRef<() => Promise<boolean>>(null)
  useEffect(() => {
    if (ask) void offerRef.current?.()
  }, [ask])
  if (!v) return null
  const focus = () => (term ? box.current?.parentElement?.querySelector('textarea')?.focus() : rfb.current?.focus())
  const reset = () => {
    typed.current = PAD
    if (keys.current) keys.current.value = PAD
  }
  const type = (t: HTMLTextAreaElement, composing: boolean) => {
    const was = [...typed.current]
    const now = [...t.value]
    let same = 0
    while (same < was.length && same < now.length && was[same] === now[same]) same++
    const r = rfb.current
    // The virtual USB keyboard passes on one event every few milliseconds and drops what does not fit, key releases too.
    const send = (sym: number, shift = false) =>
      (queue.current = queue.current.then(() => {
        if (!r || r !== rfb.current) return
        // QEMU turns a keysym into a key and does not hold Shift by itself.
        if (shift) r.sendKey(0xffe1, 'ShiftLeft', true)
        r.sendKey(sym, null)
        if (shift) r.sendKey(0xffe1, 'ShiftLeft', false)
        return new Promise((ok) => setTimeout(ok, shift ? 45 : 25))
      }))
    for (let i = same; i < was.length; i++) send(0xff08)
    for (const c of now.slice(same)) send(keysym(c), /[A-Z~!@#$%^&*()_+{}|:"<>?]/.test(c))
    typed.current = t.value
    if (!composing && (now.length < 10 || now.length > 400 || t.value.endsWith('\n'))) reset()
  }
  const win = v.kind === 'windows' && !term
  /** Sending things needs the tools in Windows; the user is asked to install them, never without asking */
  const tools = v.tools && v.toolsV >= 2
  const notYet = () => (toast(t`Available once Windows is at its desktop`), false)
  const noSound = () =>
    toast(t`This VM has no sound card yet`, {
      desc: v.snapshots?.some((s) => s.live)
        ? t`Delete the snapshots taken while it was running, then shut it down and start it again.`
        : t`Shut it down and start it again to add one.`,
    })
  const offer = async () => {
    if (!v.desk) return notYet()
    offered.set(v.id, Infinity)
    const ok = await confirm({
      title: t`Install the YesNAS tools in Windows?`,
      desc: t`Once installed, you can move files and text between YesNAS and Windows, open shared folders, and see the memory actually in use.\n\nThe installation starts on its own. If Windows asks for permission, click Yes.`,
      confirmText: t`Install`,
      cancelText: t`Later`,
    })
    if (!ok) return false
    toast(t`Installing. Don't type for a moment.`)
    try {
      await request(`/api/v1/vms/${v.id}/tools`, 'POST', {})
      void loadVms()
      toast.ok(t`YesNAS tools installed`)
      return true
    } catch (e) {
      // Windows is still setting itself up after installing, or nobody has signed in yet: ask again a little later
      if ((e as Error).message !== t`Sign in to the Windows desktop, then try again.`) return failed(e), false
      offered.set(v.id, Date.now() + AGAIN)
      toast(t`Windows isn't at its desktop yet`, { desc: t`You'll be asked again once you've signed in` })
      return false
    }
  }
  offerRef.current = offer
  const paste = async (t: string) => {
    if (working.current) return
    working.current = true
    const fresh = !!t && !inner.current && t !== last.current
    if (fresh && !tools && !(await offer())) return void (working.current = false)
    const ok = await attempt(request(`/api/v1/vms/${v.id}/paste`, 'POST', { text: fresh ? t : '' }))
    if (ok && fresh) last.current = t
    working.current = false
  }
  const put = async (from: Picked | Promise<Picked>) => {
    const list = await Promise.resolve(from).catch(() => null)
    if (!list) return void toast.error(t`Couldn't read the files`)
    if (!list.files.length && !list.dirs.length) return
    if (!tools && !(await offer())) return
    const r = await attempt(request<{ dir: string }>(`/api/v1/vms/${v.id}/drop`, 'POST', {}))
    if (!r || !(await upload(r.dir, list, '', true))) return
    await attempt(request(`/api/v1/vms/${v.id}/dropped`, 'POST', { dir: r.dir }), t`Sent to Windows`, t`Appears on the desktop in a few seconds`)
  }
  const press = (list: [number, string][]) => {
    const r = rfb.current
    if (!r) return
    for (const [sym, code] of list) r.sendKey(sym, code, true)
    for (const [sym, code] of [...list].reverse()) r.sendKey(sym, code, false)
    r.focus()
  }
  const shot = () => rfb.current?.toBlob((b) => b && saveFile(b, `${v.name}.png`), 'image/png')
  const on = state === 'on'
  const bare = !term && desk
  const tool =
    'flex size-8 shrink-0 items-center justify-center rounded-md text-white/55 transition hover:bg-white/10 hover:text-white disabled:pointer-events-none disabled:opacity-35 pointer-coarse:size-9'
  return (
    <Floating
      open={!!vm}
      onClose={onClose}
      onShown={() => setShown(true)}
      from={() => screenOf(v.id)}
      label={t`${v.name} console`}
      className="mt-14 h-fit w-[calc(100%-16px)] self-start overflow-clip rounded-xl shadow-2xl ring-1 shadow-black/80 ring-white/15 sm:mt-0 sm:w-fit sm:self-center"
    >
      <div
        style={{ '--ratio': bare ? Math.max(1, Math.min(2.4, ratio)) : 1.6 } as CSSProperties}
        className={cn(
          'flex flex-col',
          bare ? 'bg-[#13161e]' : 'bg-[#181b25]/75 backdrop-blur-2xl backdrop-saturate-150',
          full ? 'fixed inset-0' : 'sm:w-[min(1120px,calc(100vw-64px),calc((100dvh-108px)*var(--ratio)))]',
        )}
      >
        <div className={cn('flex h-11 shrink-0 items-center gap-2 pr-2 pl-4 select-none', !full && 'cursor-grab touch-none active:cursor-grabbing')} onPointerDown={full ? undefined : drag}>
          <div className="group -ml-1.5 flex shrink-0 items-center">
            <Light tone={LIGHTS[0]} d="M7 7l10 10M17 7L7 17" label={t`Disconnect`} onClick={onClose} />
            <Light tone={LIGHTS[1]} d="M6 12h12" label={t`Minimize@panel`} onClick={onClose} />
            <Light tone={LIGHTS[2]} d={full ? UNFULL : FULL} label={full ? t`Exit full screen` : t`Full screen`} onClick={() => (setFull(!full), focus())} />
          </div>
          <h2 className="min-w-0 flex-1 truncate px-2 text-[13px] text-white/55">{v.name}</h2>
          <div className="flex shrink-0 items-center gap-0.5">
            {v.tty && (
              <button
                type="button"
                className={tool}
                aria-label={term ? t`Switch to graphical console` : t`Switch to text console`}
                title={term ? t`Switch to graphical console` : t`Switch to text console`}
                onClick={() => (setPoster(''), setTerm(!term))}
              >
                <Icon d={term ? ICON.monitor : ICON.terminal} size={16} stroke={1.7} />
              </button>
            )}
            {!term && (
              <>
                <button type="button" className={cn(tool, 'hidden pointer-coarse:flex')} disabled={!on} aria-label={t`Keyboard`} title={t`Keyboard`} onClick={() => keys.current?.focus()}>
                  <Icon d={KEYBOARD} size={17} stroke={1.6} />
                </button>
                {win ? (
                  <Menu
                    label={t`Windows shortcuts`}
                    width={230}
                    trigger={(p) => (
                      <button type="button" className={tool} disabled={!on} title={t`Windows shortcuts`} {...p}>
                        <Icon d={KEYBOARD} size={17} stroke={1.6} />
                      </button>
                    )}
                    items={[
                      // these do nothing before the desktop; Ctrl+Alt+Del is needed to sign in
                      ...COMBOS.map((c) => ({ label: c.label(), hint: c.hint, disabled: !v.desk, onSelect: () => press(c.keys) })),
                      { divider: true as const },
                      { label: 'Ctrl+Alt+Del', onSelect: () => (rfb.current?.sendCtrlAltDel(), rfb.current?.focus()) },
                    ]}
                  />
                ) : (
                  <button
                    type="button"
                    className={cn(tool, 'flex-col text-[8px] leading-[9px] font-medium')}
                    disabled={!on}
                    aria-label="Ctrl+Alt+Del"
                    title={t`Send Ctrl+Alt+Del`}
                    onClick={() => rfb.current?.sendCtrlAltDel()}
                  >
                    <span>Ctrl</span>
                    <span>Alt</span>
                    <span>Del</span>
                  </button>
                )}
                {win && (
                  <button
                    type="button"
                    className={cn(tool, !v.desk && 'opacity-35')}
                    disabled={!on}
                    aria-label={t`Send files`}
                    title={t`Send files to the desktop, or drag them in`}
                    onClick={() => (v.desk ? pick(false, (p) => void put(p)) : notYet())}
                  >
                    <Icon d={ICON.upload} size={16} stroke={1.7} />
                  </button>
                )}
                <button
                  type="button"
                  className={cn(tool, !v.sound && 'opacity-35')}
                  disabled={!on}
                  aria-label={v.sound && sound ? t`Mute@player` : t`Play sound`}
                  title={v.sound && sound ? t`Mute@player` : t`Play sound`}
                  onClick={() => (v.sound ? (setSound(!sound), focus()) : noSound())}
                >
                  <Icon d={v.sound && sound ? SPEAKER : MUTED} size={17} stroke={1.6} />
                </button>
                <button type="button" className={tool} disabled={!on} aria-label={t`Screenshot`} title={t`Screenshot`} onClick={shot}>
                  <Icon d={ICON.camera} size={16} stroke={1.7} />
                </button>
              </>
            )}
          </div>
        </div>
        <div
          className={cn('relative min-h-0 overflow-clip', full ? 'flex-1' : 'aspect-(--ratio)')}
          onKeyDown={(e) => e.stopPropagation()}
          onKeyUpCapture={(e) => {
            if (!MAC || !win || !on || (e.code !== 'MetaLeft' && e.code !== 'MetaRight')) return
            e.stopPropagation()
            if (cmd.current) rfb.current?.sendKey(0xffeb, 'MetaLeft')
            cmd.current = false
          }}
          onKeyDownCapture={(e) => {
            const r = rfb.current
            const mac = MAC && win && on && !!r
            if (mac && (e.code === 'MetaLeft' || e.code === 'MetaRight')) {
              // the screen library would send Command as Alt; it is handled here instead
              e.stopPropagation()
              e.preventDefault()
              cmd.current = true
              return
            }
            if (mac && e.metaKey) cmd.current = false
            if (mac && e.metaKey && !e.altKey && e.code !== 'KeyV' && /^(Key[A-Z]|Digit\d)$/.test(e.code)) {
              e.stopPropagation()
              e.preventDefault() // also keeps the browser from reloading on Command+R
              if (e.code === 'KeyC' || e.code === 'KeyX') inner.current = true
              const [sym, code] = AS_CTRL.includes(e.code) ? [0xffe3, 'ControlLeft'] : [0xffeb, 'MetaLeft']
              r.sendKey(sym, code, true)
              r.sendKey(e.code.slice(-1).toLowerCase().charCodeAt(0), e.code)
              r.sendKey(sym, code, false)
              return
            }
            if (!win || !on || !(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey) return
            if (e.code === 'KeyC' || e.code === 'KeyX') inner.current = true
            if (e.code !== 'KeyV') return
            // Let the browser paste the clipboard into the hidden input; the VM side first releases held keys
            e.stopPropagation()
            if (e.repeat) return e.preventDefault()
            window.dispatchEvent(new FocusEvent('blur'))
            keys.current?.focus()
          }}
          onDragOver={(e) => {
            if (!win || !on || !e.dataTransfer.types.includes('Files')) return
            e.preventDefault()
            setOver(true)
          }}
          onDragLeave={(e) => e.currentTarget.contains(e.relatedTarget as Node) || setOver(false)}
          onDrop={(e) => {
            e.preventDefault()
            setOver(false)
            if (win && on && e.dataTransfer.types.includes('Files')) void put(dropped(e.dataTransfer))
          }}
        >
          <textarea
            ref={keys}
            aria-label={t`VM keyboard`}
            tabIndex={-1}
            autoCapitalize="off"
            autoCorrect="off"
            autoComplete="off"
            spellCheck={false}
            defaultValue={PAD}
            onFocus={(e) => {
              reset()
              e.currentTarget.setSelectionRange(PAD.length, PAD.length)
            }}
            onPaste={(e) => {
              if (!win) return
              e.preventDefault()
              const { files } = e.clipboardData
              const t = e.clipboardData.getData('text/plain')
              if (files.length && !inner.current) void put(dropped(e.clipboardData))
              else void paste(t)
              rfb.current?.focus()
            }}
            onInput={(e) => type(e.currentTarget, (e.nativeEvent as InputEvent).isComposing)}
            className="absolute top-0 left-0 size-px resize-none text-base opacity-0"
          />
          <div className={cn('absolute overflow-clip', bare ? 'inset-0' : 'inset-x-3 top-0 bottom-3 sm:inset-x-4 sm:bottom-4')}>
            <div className="relative size-full">
              {term && shown && (
                <Suspense>
                  <VmTerm key={again} id={v.id} onState={(on) => setState(on ? 'on' : 'off')} />
                </Suspense>
              )}
              {/* The picture from the small window stays under the live screen until that has fully appeared and drawn, so they never both show half through (Safari draws the first frame late) */}
              {poster && state !== 'off' && !term && (
                <img src={poster} alt="" className={cn('pointer-events-none absolute inset-0 size-full object-contain', text && CLEAR, on && 'opacity-0 transition-opacity delay-1000 duration-0')} />
              )}
              <div ref={box} className={cn('absolute inset-0 transition-opacity duration-200', text && CLEAR, !on && 'opacity-0', term && 'hidden')} />
            </div>
          </div>
          {over && (
            <div className="pointer-events-none absolute inset-0 z-10 flex animate-fade-in items-center justify-center bg-black/55 text-sm font-medium text-white">{t`Drop to put on the Windows desktop`}</div>
          )}
          {(state === 'off' || (state === 'wait' && (!poster || term))) && (
            <div className="absolute inset-0 flex items-center justify-center gap-3 text-sm text-white/70">
              {state === 'wait' ? t`Connecting…` : running && !term ? t`Reconnecting…` : t`Disconnected`}
              {state === 'off' && v.state === 'running' && term && (
                <Button size="sm" onClick={() => setAgain((n) => n + 1)}>
                  {t`Reconnect`}
                </Button>
              )}
            </div>
          )}
        </div>
      </div>
    </Floating>
  )
}
