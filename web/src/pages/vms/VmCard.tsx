import { useState } from 'react'
import { useEdit } from '../../api/access'
import type { Vm } from '../../api/vms'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Menu } from '../../components/overlay'
import { Bar, Dot, IconButton } from '../../components/ui'
import { cn } from '../../lib/cn'
import { disk as size, dur, mem } from '../../lib/format'
import { usePoll } from '../../lib/hooks'
import { t } from '../../lib/i18n'
import { useStore } from '../../lib/store'
import { allIps, busy, CLEAR, consoleOf, gb, inCorner, ipLabel, isText, LIGHTS, OS_GLYPH, preparing, SCREEN_BG, restart, start, startText, STATE, stop, vmMenu, WALL } from './actions'

/** Window floating on the wallpaper: the live screen while running, replaced every 10 seconds; a text interface is enlarged until readable, a graphical desktop fills to the edges, like the console */
function Screen({ vm: v, large, onClick }: { vm: Vm; large?: boolean; onClick: () => void }) {
  const [n, setN] = useState(0)
  const [shown, setShown] = useState<'' | 'fit' | 'zoom'>('')
  const [text, setText] = useState(true)
  const [ratio, setRatio] = useState(1.6)
  // The VM pauses briefly during a screenshot; no screenshot while watching the console; take a new one right after closing it
  usePoll(() => setN((x) => x + 1), useStore(consoleOf) === v.id ? 0 : 10_000)
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={t`Open ${v.name} console`}
      title={t`Open console`}
      data-vm-screen={v.id}
      data-text={text || undefined}
      // Large window: the title bar takes 1/16 of the width, and the screen fits exactly below
      style={large ? { aspectRatio: text ? 16 / 11 : 1 / (1 / ratio + 1 / 16) } : undefined}
      className={cn(
        'relative overflow-hidden rounded-lg shadow-2xl ring-1 shadow-black/80 ring-white/15 transition duration-500 ease-soft hover:scale-[1.02]',
        SCREEN_BG,
        large ? 'w-[74%] sm:w-[66%] lg:h-[84%] lg:w-auto' : 'w-[62%] max-w-[250px] @md:w-[48%] @2xl:w-[68%] @2xl:max-w-none @5xl:w-[48%]',
        !shown && 'translate-y-2 opacity-0',
      )}
    >
      <span style={large && !text ? { height: `calc(100% * ${ratio / (ratio + 16)})` } : undefined} className={cn('flex h-6 items-center gap-1.5 px-3', large && 'absolute top-0 left-0')}>
        {LIGHTS.map((x) => (
          <span key={x} className={cn('size-2 rounded-full', x)} />
        ))}
      </span>
      <span
        style={text ? undefined : { aspectRatio: ratio }}
        className={cn('block overflow-hidden', text ? (large ? 'absolute inset-x-2 top-6 bottom-2' : 'mx-2 mb-2 aspect-[16/10]') : large && 'absolute inset-x-0 bottom-0')}
      >
        {!!n && (
          <img
            src={`/api/v1/vms/${v.id}/screen?n=${n}`}
            alt=""
            onLoad={(e) => {
              setShown(inCorner(e.currentTarget, 1 / 2) ? 'zoom' : 'fit')
              setText(isText(e.currentTarget, text))
              setRatio(e.currentTarget.naturalWidth / e.currentTarget.naturalHeight || 1.6)
            }}
            onError={() => setShown('')}
            className={cn('size-full origin-top-left object-contain', text && CLEAR, text && shown === 'zoom' && 'scale-200 object-left-top')}
          />
        )}
      </span>
    </button>
  )
}

/** Desktop wallpaper: lit when powered on, click the screen to open the console; dark when powered off, click the play icon to start */
export function Stage({ vm: v, large, onConsole }: { vm: Vm; large?: boolean; onConsole: () => void }) {
  const on = v.state === 'running'
  return (
    <div
      className={cn(
        'relative flex items-center justify-center overflow-hidden bg-canvas',
        large ? 'aspect-[16/10] sm:aspect-[16/9] lg:aspect-auto lg:min-h-0 lg:flex-1' : 'aspect-[2/1] @md:aspect-[5/2] @2xl:aspect-auto @2xl:h-full',
      )}
    >
      <div className={cn('absolute inset-0 transition duration-1000', on ? 'brightness-[.8]' : 'opacity-25 brightness-50 saturate-[.35]')} style={{ background: WALL[v.kind] }} />
      {on || busy(v.state) ? (
        <Icon d={OS_GLYPH[v.kind]} size={44} stroke={0.9} className={cn('absolute', on ? 'text-white/50' : 'animate-pulse text-white/25')} />
      ) : (
        <button
          type="button"
          onClick={() => void start(v)}
          aria-label={`${startText(v)} ${v.name}`}
          title={startText(v)}
          className="relative flex size-12 items-center justify-center rounded-full bg-white/10 text-ink transition hover:scale-105 hover:bg-white/20"
        >
          <Icon d={ICON.play} size={18} stroke={1.5} />
        </button>
      )}
      {on && <Screen vm={v} large={large} onClick={onConsole} />}
    </div>
  )
}

/** Big number; text looks like "652 MB", the unit is shrunk */
export function Figure({ text, className }: { text: string; className: string }) {
  const [, num, unit] = /^([\d.]+)\s*(.*)$/.exec(text) ?? ['', text, '']
  return (
    <div className={cn('truncate font-light tracking-tight tabular-nums', className)}>
      {num}
      <span className="ml-1 text-xs font-normal tracking-normal text-sub">{unit}</span>
    </div>
  )
}

function Metric({ text, label, pct }: { text: string; label: string; pct: number }) {
  return (
    <div className="min-w-0">
      <Figure text={text} className="text-lg leading-6" />
      <Bar pct={pct} tone={pct >= 90 ? 'bg-warn' : 'bg-ink'} className="mt-1.5" thin />
      <div className="mt-1.5 truncate text-xs text-sub">{label}</div>
    </div>
  )
}

/** Placed in a three-column grid */
function Metrics({ vm: v }: { vm: Vm }) {
  const on = v.state === 'running'
  if (v.state === 'preparing')
    return (
      <div className="col-span-3">
        <Metric text={`${Math.floor(v.pct)} %`} label={preparing(v)} pct={v.pct} />
      </div>
    )
  return (
    <>
      <Metric text={on ? `${v.cpu} %` : '—'} label={t`CPU · ${v.vcpu} cores`} pct={on ? v.cpu : 0} />
      <Metric text={on ? mem(v.guest || v.mem) : '—'} label={t`Memory · ${gb(v.ram)}`} pct={on ? ((v.guest || v.mem) / 2 ** 20 / v.ram) * 100 : 0} />
      <Metric text={size(v.used)} label={t`Disk · ${v.disk} GB`} pct={(v.used / 2 ** 30 / v.disk) * 100} />
    </>
  )
}

export const StateDot = ({ vm: { state } }: { vm: Vm }) => <Dot tone={state === 'running' ? 'ok' : state === 'stopped' ? 'mute' : STATE[state].tone === 'warn' ? 'warn' : 'accent'} />

function Fact({ label, children }: { label: string; children: string }) {
  return (
    <div className="flex items-baseline gap-2 text-[13px]">
      <dt className="text-sub">{label}</dt>
      <dd className="tabular-nums">{children}</dd>
    </div>
  )
}

/** When the card is wide the text is on the left and the screen on the right; when narrow, stacked */
export function VmCard({ vm: v, onOpen, onConsole }: { vm: Vm; onOpen: () => void; onConsole: () => void }) {
  const edit = useEdit()
  const on = v.state === 'running'
  return (
    <article className="card @container relative min-w-0 cursor-pointer overflow-hidden" onClick={(e) => !(e.target as Element).closest('button, [role=menu]') && onOpen()}>
      <div className="grid @2xl:min-h-[232px] @2xl:grid-cols-[minmax(25rem,1fr)_minmax(0,1fr)]">
        <div className="@2xl:order-last">
          <Stage vm={v} onConsole={onConsole} />
        </div>
        <div className="card-pad flex min-w-0 flex-col">
          <div className="flex items-center justify-between gap-3">
            <h3 className="min-w-0 truncate text-lg leading-7 font-semibold tracking-tight @2xl:text-[22px]">
              <button type="button" onClick={onOpen}>
                {v.name}
              </button>
            </h3>
            <div className="-mr-2 flex shrink-0 items-center">
              {!edit ? null : on ? (
                <>
                  <IconButton d={ICON.terminal} label={t`Console for ${v.name}`} onClick={onConsole} />
                  <IconButton d={ICON.refresh} label={t`Restart ${v.name}`} onClick={() => void restart(v)} />
                  <IconButton d={ICON.power} label={t`Shut down ${v.name}`} onClick={() => void stop(v)} />
                </>
              ) : (
                <IconButton className="max-md:hidden" d={ICON.play} label={`${startText(v)} ${v.name}`} disabled={busy(v.state)} onClick={() => void start(v)} />
              )}
              <Menu label={t`More actions for ${v.name}`} items={vmMenu(v, onOpen)} />
            </div>
          </div>
          <p className="mt-0.5 flex items-center gap-2 text-[13px] text-sub">
            <StateDot vm={v} />
            <span className="truncate">
              {STATE[v.state].label} · {v.error || v.os}
            </span>
          </p>
          <dl className="mt-3 flex flex-wrap gap-x-7 gap-y-1">
            <Fact label={t`Uptime`}>{on && v.startedAt ? dur(Date.now() - v.startedAt) : '—'}</Fact>
            <Fact label={ipLabel(v)}>{on ? allIps(v) : '—'}</Fact>
          </dl>
          <div className="mt-auto grid grid-cols-3 gap-5 pt-4 @2xl:gap-6 @4xl:gap-8">
            <Metrics vm={v} />
          </div>
        </div>
      </div>
    </article>
  )
}
