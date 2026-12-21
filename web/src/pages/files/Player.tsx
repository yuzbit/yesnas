import { createContext, useContext, useEffect, useRef, useState, type CSSProperties, type ReactNode, type RefObject } from 'react'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Spinner } from '../../components/ui'
import { cn } from '../../lib/cn'
import { t } from '../../lib/i18n'

// Line icons only the player needs
const P = {
  volume: 'M11 5 6 9H3v6h3l5 4V5zM15.5 8.5a5 5 0 0 1 0 7M18.5 5.5a9 9 0 0 1 0 13',
  muted: 'M11 5 6 9H3v6h3l5 4V5zM22 9l-6 6M16 9l6 6',
  full: 'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5',
  exitFull: 'M9 4v5H4M20 9h-5V4M15 20v-5h5M4 15h5v5',
  page: 'M3 5h18v14H3zM7 9h3M7 9v3M17 15h-3M17 15v-3',
  unpage: 'M3 5h18v14H3zM10 9v3H7M14 15v-3h3',
  pip: 'M3 5h18v14H3zM12 12h7v5h-7z',
  subs: 'M3 5h18v14H3zM7 12h4M13 12h4M7 15.5h10',
  airplay: 'M5 17H4a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1h16a1 1 0 0 1 1 1v11a1 1 0 0 1-1 1h-1M12 15l5 6H7z',
}

const SPEEDS = [0.5, 0.75, 1, 1.25, 1.5, 2]
const HIDE_AFTER = 2500 // ms without the mouse moving before the controls fade out while playing

const clock = (s: number) => {
  if (!Number.isFinite(s) || s < 0) s = 0
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const sec = String(Math.floor(s % 60)).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${sec}` : `${String(m).padStart(2, '0')}:${sec}`
}

type Doc = Document & {
  webkitFullscreenElement?: Element
  webkitExitFullscreen?: () => void
}
type El = HTMLElement & { webkitRequestFullscreen?: () => void }
type Vid = HTMLVideoElement & {
  webkitEnterFullscreen?: () => void
  webkitShowPlaybackTargetPicker?: () => void
}

/** Our own controls over a video file: the browser's own look differs everywhere (Safari's sits on top of the picture
 *  in loose pieces). Along the bottom: a seek bar that shows what is loaded, then time, skip / play / skip, volume,
 *  speed, subtitles when there are any, picture in picture, full screen and AirPlay in Safari. It fades out while playing and comes back when
 *  the mouse moves. Click the picture to pause, double-click for full screen; space, ←/→ (5 s), ↑/↓ (volume), M and F
 *  work once the player has focus. `ratio` sizes the box like the video so the bar sits on the picture. */
/** The window around a player can put its title bar on the picture: it gets the element to draw it into, which shows
 *  and hides with the controls (null when the player goes away) */
/** Set by the window around the player: whether the video fills the whole page, and the switch for it */
export const PlayerPage = createContext<{ on: boolean; toggle: () => void } | null>(null)

export const PlayerTop = createContext<((el: HTMLElement | null) => void) | null>(null)

export function Player({ video, ratio, children }: { video: RefObject<HTMLVideoElement | null>; ratio: number; children: ReactNode }) {
  const top = useContext(PlayerTop)
  const page = useContext(PlayerPage)
  const box = useRef<HTMLDivElement>(null)
  const [playing, setPlaying] = useState(false)
  const [time, setTime] = useState(0)
  const [duration, setDuration] = useState(0)
  const [loaded, setLoaded] = useState(0)
  const [volume, setVolume] = useState(1)
  const [muted, setMuted] = useState(false)
  const [rate, setRate] = useState(1)
  const [waiting, setWaiting] = useState(false)
  const [full, setFull] = useState(false)
  const [tracks, setTracks] = useState<TextTrack[]>([])
  const [track, setTrack] = useState(-1)
  const [menu, setMenu] = useState<'speed' | 'subs' | null>(null)
  const [awake, setAwake] = useState(true)
  const [hover, setHover] = useState<number | null>(null) // where the mouse is on the seek bar, 0–1
  const dragging = useRef(false)
  const sleep = useRef(0)

  useEffect(() => {
    const v = video.current
    if (!v) return
    const sync = () => {
      setPlaying(!v.paused)
      if (!dragging.current) setTime(v.currentTime)
      setDuration(Number.isFinite(v.duration) ? v.duration : 0)
      setVolume(v.volume)
      setMuted(v.muted)
      setRate(v.playbackRate)
      const b = v.buffered
      let end = 0
      for (let i = 0; i < b.length; i++) if (b.start(i) <= v.currentTime + 0.5) end = Math.max(end, b.end(i))
      setLoaded(end)
    }
    const list = () => {
      const all = Array.from(v.textTracks).filter((x) => x.kind === 'subtitles' || x.kind === 'captions')
      setTracks(all)
      setTrack(all.findIndex((x) => x.mode === 'showing'))
    }
    const wait = () => setWaiting(true)
    const go = () => setWaiting(false)
    const names = ['play', 'pause', 'timeupdate', 'durationchange', 'loadedmetadata', 'progress', 'volumechange', 'ratechange', 'seeked']
    names.forEach((n) => v.addEventListener(n, sync))
    v.addEventListener('waiting', wait)
    ;['playing', 'canplay', 'seeked', 'pause'].forEach((n) => v.addEventListener(n, go))
    v.textTracks.addEventListener('addtrack', list)
    v.textTracks.addEventListener('change', list)
    sync()
    list()
    return () => {
      names.forEach((n) => v.removeEventListener(n, sync))
      v.removeEventListener('waiting', wait)
      ;['playing', 'canplay', 'seeked', 'pause'].forEach((n) => v.removeEventListener(n, go))
      v.textTracks.removeEventListener('addtrack', list)
      v.textTracks.removeEventListener('change', list)
    }
  }, [video])

  useEffect(() => {
    const on = () => setFull(!!(document.fullscreenElement || (document as Doc).webkitFullscreenElement))
    document.addEventListener('fullscreenchange', on)
    document.addEventListener('webkitfullscreenchange', on)
    return () => {
      document.removeEventListener('fullscreenchange', on)
      document.removeEventListener('webkitfullscreenchange', on)
    }
  }, [])

  // the controls stay while paused, while a menu is open and while the mouse is on them
  const wake = () => {
    setAwake(true)
    clearTimeout(sleep.current)
    sleep.current = window.setTimeout(() => setAwake(false), HIDE_AFTER)
  }
  useEffect(() => () => clearTimeout(sleep.current), [])
  // listened to on the element itself: the title bar is put in from outside (a portal), and React would count moving onto it as leaving
  const live = useRef({ wake, playing })
  live.current = { wake, playing }
  useEffect(() => {
    const el = box.current
    if (!el) return
    const move = () => live.current.wake()
    const leave = () => live.current.playing && setAwake(false)
    el.addEventListener('pointermove', move)
    el.addEventListener('pointerleave', leave)
    return () => {
      el.removeEventListener('pointermove', move)
      el.removeEventListener('pointerleave', leave)
    }
  }, [])
  const shown = awake || !playing || menu !== null || dragging.current

  // timeupdate fires only about four times a second, so the bar steps; while playing follow the video every frame
  useEffect(() => {
    const m = video.current
    if (!playing || !m) return
    let id = 0
    const tick = () => {
      if (!dragging.current) setTime(m.currentTime)
      id = requestAnimationFrame(tick)
    }
    id = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(id)
  }, [playing, video])

  const v = () => video.current
  const toggle = () => {
    const m = v()
    if (!m) return
    if (m.paused) void m.play().catch(() => {})
    else m.pause()
  }
  const seekTo = (s: number) => {
    const m = v()
    if (!m || !duration) return
    m.currentTime = Math.min(duration, Math.max(0, s))
    setTime(m.currentTime)
  }
  const setVol = (x: number) => {
    const m = v()
    if (!m) return
    m.volume = x
    m.muted = x === 0
  }
  const toggleFull = () => {
    const d = document as Doc
    if (d.fullscreenElement || d.webkitFullscreenElement) return void (d.exitFullscreen?.() ?? d.webkitExitFullscreen?.())
    const el = box.current as El | null
    if (el?.requestFullscreen) void el.requestFullscreen().catch(() => {})
    else if (el?.webkitRequestFullscreen) el.webkitRequestFullscreen()
    else (v() as Vid | null)?.webkitEnterFullscreen?.() // iPhone: only the video itself can go full screen
  }
  const pip = () => {
    const m = v()
    if (!m) return
    if (document.pictureInPictureElement) void document.exitPictureInPicture()
    else void m.requestPictureInPicture?.().catch(() => {})
  }
  const canPip = typeof document !== 'undefined' && document.pictureInPictureEnabled
  const canCast = 'WebKitPlaybackTargetAvailabilityEvent' in window // Safari can send the video to an Apple TV
  const pickTrack = (i: number) => {
    tracks.forEach((x, j) => (x.mode = j === i ? 'showing' : 'disabled'))
    setTrack(i)
    setMenu(null)
  }

  const key = (e: React.KeyboardEvent) => {
    if (e.metaKey || e.ctrlKey || e.altKey || (e.target as HTMLElement).closest('input, header')) return
    const m = v()
    if (!m) return
    const k = e.key.toLowerCase()
    const act: Record<string, () => void> = {
      ' ': toggle,
      k: toggle,
      arrowleft: () => seekTo(m.currentTime - 5),
      arrowright: () => seekTo(m.currentTime + 5),
      arrowup: () => setVol(Math.min(1, m.volume + 0.1)),
      arrowdown: () => setVol(Math.max(0, m.volume - 0.1)),
      m: () => (m.muted = !m.muted),
      f: toggleFull,
    }
    if (!act[k]) return
    e.preventDefault()
    e.stopPropagation()
    act[k]()
    wake()
  }

  const bar = useRef<HTMLDivElement>(null)
  const at = (x: number) => {
    const r = bar.current!.getBoundingClientRect()
    return Math.min(1, Math.max(0, (x - r.left) / r.width))
  }
  const pct = (s: number) => `${duration ? (s / duration) * 100 : 0}%`
  const quiet = muted || volume === 0

  return (
    <div className="flex w-full grow items-center justify-center bg-black">
      <div
        ref={box}
        tabIndex={0}
        onKeyDown={key}
        style={{ '--r': ratio } as CSSProperties}
        className={cn(
          'group/player relative m-auto w-full overflow-hidden bg-black outline-none select-none',
          full || page?.on
            ? 'flex h-full items-center [&_video]:max-h-full'
            : top
              ? 'sm:w-[min(calc(100vw-64px),1080px,calc((100dvh-48px)*var(--r)))]'
              : 'sm:w-[min(calc(100vw-64px),1080px,calc((100dvh-104px)*var(--r)))]',
          !shown && 'cursor-none',
        )}
      >
        <div className="contents" onClick={() => (menu ? setMenu(null) : toggle())} onDoubleClick={toggleFull}>
          {children}
        </div>

        {/* the window's title bar, on a dark fade along the top */}
        {top && (
          <div
            ref={top}
            onPointerEnter={() => setAwake(true)}
            className={cn(
              'absolute inset-x-0 top-0 z-10 bg-gradient-to-b from-black/75 via-black/35 to-transparent pb-10 text-white transition-opacity duration-300',
              shown ? 'opacity-100' : 'pointer-events-none opacity-0',
            )}
          />
        )}

        {waiting && playing && (
          <div className="pointer-events-none absolute inset-0 grid place-items-center">
            <Spinner size={36} className="text-white/90" />
          </div>
        )}

        {/* the controls sit on a dark fade along the bottom: seek bar across the whole width, then time on the left,
          skip / play / skip in the middle, and volume, speed, subtitles, picture in picture, full screen, AirPlay on the right */}
        <div
          onPointerEnter={() => setAwake(true)}
          className={cn(
            '@container absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/35 to-transparent px-4 pt-20 pb-3 text-white transition-opacity duration-300 sm:px-6 sm:pb-4',
            shown ? 'opacity-100' : 'pointer-events-none opacity-0',
          )}
        >
          <div
            ref={bar}
            role="slider"
            aria-label={t`Seek`}
            aria-valuemin={0}
            aria-valuemax={Math.round(duration)}
            aria-valuenow={Math.round(time)}
            className="group/seek relative flex h-5 cursor-pointer touch-none items-center"
            onPointerMove={(e) => {
              setHover(at(e.clientX))
              if (dragging.current) setTime(at(e.clientX) * duration)
            }}
            onPointerLeave={() => setHover(null)}
            onPointerDown={(e) => {
              e.currentTarget.setPointerCapture(e.pointerId)
              dragging.current = true
              setTime(at(e.clientX) * duration)
            }}
            onPointerUp={(e) => {
              dragging.current = false
              seekTo(at(e.clientX) * duration)
            }}
            onPointerCancel={() => (dragging.current = false)}
          >
            <div className="relative h-1 w-full overflow-hidden rounded-full bg-white/25 transition-[height] group-hover/seek:h-1.5">
              <div className="absolute inset-y-0 left-0 bg-white/35" style={{ width: pct(loaded) }} />
              <div className="absolute inset-y-0 left-0 bg-white" style={{ width: pct(time) }} />
            </div>
            <div
              className="absolute size-3.5 -translate-x-1/2 rounded-full bg-white shadow-md transition-transform group-hover/seek:scale-110"
              style={{ left: pct(time) }}
            />
            {hover !== null && duration > 0 && (
              <div
                className="absolute bottom-6 -translate-x-1/2 rounded-md bg-black/80 px-1.5 py-0.5 font-mono text-[11px] tabular-nums"
                style={{ left: `${hover * 100}%` }}
              >
                {clock(hover * duration)}
              </div>
            )}
          </div>

          {/* in a narrow window (a tall video) the row packs tighter and drops the volume slider, picture in picture
            and the skip buttons, in that order */}
          <div className="mt-2 grid grid-cols-[1fr_auto_1fr] items-center gap-2 @max-md:flex @max-md:justify-between">
            <span className="font-mono text-[13px] whitespace-nowrap tabular-nums text-white/95 @max-md:text-[12px]">
              {clock(time)} / {clock(duration)}
            </span>

            <div className="flex items-center gap-3 @max-md:gap-1">
              <span className="contents @max-sm:hidden">
                <Btn label={t`Back 15 seconds`} onClick={() => seekTo(time - 15)}>
                  <Skip back />
                </Btn>
              </span>
              <button
                type="button"
                onClick={toggle}
                aria-label={playing ? t`Pause` : t`Play`}
                title={playing ? t`Pause` : t`Play`}
                className="grid size-12 cursor-pointer place-items-center rounded-full bg-white/15 ring-1 ring-white/10 backdrop-blur-md transition hover:bg-white/25 active:scale-95"
              >
                <Icon d={playing ? ICON.pause : ICON.play} size={22} fill className={playing ? '' : 'translate-x-px'} />
              </button>
              <span className="contents @max-sm:hidden">
                <Btn label={t`Forward 15 seconds`} onClick={() => seekTo(time + 15)}>
                  <Skip />
                </Btn>
              </span>
            </div>

            <div className="flex items-center justify-end gap-1">
              <Btn label={quiet ? t`Unmute@player` : t`Mute@player`} onClick={() => setVol(quiet ? Math.max(volume, 0.5) : 0)}>
                <Icon d={quiet ? P.muted : P.volume} size={19} />
              </Btn>
              <span className="contents @max-lg:hidden">
                <Range value={quiet ? 0 : volume} label={t`Volume`} onChange={setVol} />
              </span>

              <div className="relative ml-1">
                <Btn label={t`Playback speed`} onClick={() => setMenu(menu === 'speed' ? null : 'speed')} wide>
                  <span className="font-mono text-[13px] tabular-nums">{rate}×</span>
                </Btn>
                {menu === 'speed' && (
                  <Menu>
                    {SPEEDS.map((s) => (
                      <Item
                        key={s}
                        on={s === rate}
                        onClick={() => {
                          const m = v()
                          if (m) m.playbackRate = s
                          setMenu(null)
                        }}
                      >
                        {s === 1 ? t`Normal@speed` : `${s}×`}
                      </Item>
                    ))}
                  </Menu>
                )}
              </div>

              {tracks.length > 0 && (
                <div className="relative">
                  <Btn label={t`Subtitles`} onClick={() => setMenu(menu === 'subs' ? null : 'subs')} on={track >= 0}>
                    <Icon d={P.subs} size={19} />
                  </Btn>
                  {menu === 'subs' && (
                    <Menu>
                      <Item on={track < 0} onClick={() => pickTrack(-1)}>
                        {t`Off@subtitles`}
                      </Item>
                      {tracks.map((x, i) => (
                        <Item key={i} on={i === track} onClick={() => pickTrack(i)}>
                          {x.label || x.language || `#${i + 1}`}
                        </Item>
                      ))}
                    </Menu>
                  )}
                </div>
              )}

              {canPip && (
                <span className="contents @max-md:hidden">
                  <Btn label={t`Picture in picture`} onClick={pip}>
                    <Icon d={P.pip} size={19} />
                  </Btn>
                </span>
              )}
              {page && !full && (
                <Btn label={page.on ? t`Exit full window` : t`Full window`} onClick={page.toggle}>
                  <Icon d={page.on ? P.unpage : P.page} size={19} />
                </Btn>
              )}
              <Btn label={full ? t`Exit full screen` : t`Full screen`} onClick={toggleFull}>
                <Icon d={full ? P.exitFull : P.full} size={19} />
              </Btn>
              {canCast && (
                <Btn label={t`AirPlay`} onClick={() => (v() as Vid | null)?.webkitShowPlaybackTargetPicker?.()}>
                  <Icon d={P.airplay} size={19} />
                </Btn>
              )}
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}

/** A circular arrow with 15 in it: skip back or ahead */
function Skip({ back }: { back?: boolean }) {
  return (
    <svg
      width="24"
      height="24"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d={back ? 'M4.5 12a7.5 7.5 0 1 0 2.2-5.3M4.5 3.5v3.7h3.7' : 'M19.5 12a7.5 7.5 0 1 1-2.2-5.3M19.5 3.5v3.7h-3.7'} />
      <text x="12" y="15.3" textAnchor="middle" fontSize="7.5" fontWeight="600" fill="currentColor" stroke="none">
        15
      </text>
    </svg>
  )
}

/** A thin white slider, used for volume */
function Range({ value, label, onChange }: { value: number; label: string; onChange: (v: number) => void }) {
  const ref = useRef<HTMLDivElement>(null)
  const set = (x: number) => {
    const r = ref.current!.getBoundingClientRect()
    onChange(Math.round(Math.min(1, Math.max(0, (x - r.left) / r.width)) * 50) / 50)
  }
  return (
    <div
      ref={ref}
      role="slider"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(value * 100)}
      className="relative flex h-6 w-20 shrink-0 cursor-pointer touch-none items-center"
      onPointerDown={(e) => {
        e.currentTarget.setPointerCapture(e.pointerId)
        set(e.clientX)
      }}
      onPointerMove={(e) => e.currentTarget.hasPointerCapture(e.pointerId) && set(e.clientX)}
    >
      <div className="relative h-1 w-full overflow-hidden rounded-full bg-white/25">
        <div className="absolute inset-y-0 left-0 bg-white" style={{ width: `${value * 100}%` }} />
      </div>
      <div className="absolute size-3 -translate-x-1/2 rounded-full bg-white shadow" style={{ left: `${value * 100}%` }} />
    </div>
  )
}

function Btn({ label, onClick, on, wide, children }: { label: string; onClick: () => void; on?: boolean; wide?: boolean; children: ReactNode }) {
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      onClick={onClick}
      className={cn(
        'grid h-8 shrink-0 cursor-pointer place-items-center rounded-lg transition hover:bg-white/15 active:scale-95',
        wide ? 'min-w-10 px-1.5' : 'w-8',
        on ? 'text-white' : 'text-white/85 hover:text-white',
      )}
    >
      {children}
    </button>
  )
}

const Menu = ({ children }: { children: ReactNode }) => (
  <div className="absolute right-0 bottom-10 z-10 min-w-28 rounded-xl bg-black/80 p-1 shadow-xl ring-1 ring-white/10 backdrop-blur-xl">{children}</div>
)

function Item({ on, onClick, children }: { on: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        'flex w-full cursor-pointer items-center justify-between gap-4 rounded-lg px-2.5 py-1.5 text-left text-xs whitespace-nowrap hover:bg-white/15',
        on ? 'text-white' : 'text-white/75',
      )}
    >
      {children}
      {on && <Icon d={ICON.check} size={14} />}
    </button>
  )
}
