import { useEffect, useRef, useState, type ReactNode } from 'react'
import { navigate } from '../lib/router'
import { account, submit } from '../api/auth'
import {
  rebootNow,
  restartWizard,
  sameZone,
  setupInfo,
  setupJob,
  startSetup,
  adoptSaved,
  updateDrive,
  wizard,
  firstApps,
  pickApps,
  type Choice,
  type FirstApp,
  type Lost,
  type Mode,
  type Saved,
  type SetupInfo,
  type SetupJob,
} from '../api/setup'
import { nameError } from '../api/sharing'
import { Checkbox } from '../components/form'
import { ConfirmHost } from '../components/ConfirmHost'
import { Spinner } from '../components/ui'
import { Wave } from '../components/Wave'
import { cn } from '../lib/cn'
import { confirm } from '../lib/confirm'
import { disk as size, ymdhm } from '../lib/format'
import { applyPrefs, cachedPrefs, isEn, t, type Lang } from '../lib/i18n'
import { useStore } from '../lib/store'
import { fieldCls, Label, Message } from './Login'
import { byBay, modelOf } from './nas/poolUtils'
import { DriveShape } from './nas/DriveShape'

type Step = 'welcome' | 'mode' | 'place' | 'account' | 'apps' | 'run'

const RESUME = 'yesnas.setup'
/** Changing the language reloads the page; remember the step so setup continues there */
const kept = (() => {
  try {
    const v = JSON.parse(sessionStorage.getItem(RESUME) ?? 'null') as { step: Step; mode: Mode | null; choice: Choice | null } | null
    sessionStorage.removeItem(RESUME)
    return v
  } catch {
    return null
  }
})()

/** First run of the USB system: welcome → how to run → where the system lives → admin → apps to install → progress → restart */
export function Setup() {
  const me = useStore(account)
  // already signed in: the page was reloaded halfway through setup, keep showing progress
  const [step, setStep] = useState<Step>(() => kept?.step ?? (me?.name ? 'run' : 'welcome'))
  const [info, setInfo] = useState<SetupInfo | null>(null)
  const [choice, setChoice] = useState<Choice | null>(kept?.choice ?? null) // null means try it first, nothing saved
  const [mode, setMode] = useState<Mode | null>(kept?.mode ?? null)
  const [fresh, setFresh] = useState(kept?.choice?.fresh ?? false) // chose to erase the systems saved earlier
  useEffect(() => wizard.set('open'), [])
  // wait for the server to read the drives; read again on returning to the choice page
  const choosing = step === 'mode' || step === 'place'
  useEffect(() => {
    let stop = false
    const load = () =>
      setupInfo().then(
        (x) => !stop && setInfo(x),
        () => !stop && setTimeout(load, 2000),
      )
    void load()
    return () => void (stop = true)
  }, [choosing])

  const finish = async (picked: string[]) => {
    // installed by the server once the system runs from where it is set up to; a failure here only means no apps
    if (picked.length) await pickApps(picked, isEn ? 'en' : 'zh').catch(() => {})
    if (!choice) return wizard.set('closed')
    setStep('run')
  }

  // running from memory has no drive step, and keeps nothing to install apps into
  const path: Step[] = mode === 'disk' ? ['mode', 'place', 'account', 'apps'] : ['mode', 'account']
  const at = path.indexOf(step)
  return (
    <main className="relative flex min-h-svh flex-col overflow-x-clip bg-canvas">
      <Wave className={cn('pointer-events-none fixed inset-0 size-full transition-opacity duration-1000', step === 'welcome' ? 'opacity-100' : 'opacity-0')} />
      <header className="relative flex h-[clamp(56px,9vh,80px)] shrink-0 items-center justify-between gap-3 px-5 sm:px-12">
        <span className={cn('flex items-center gap-2.5 text-[15px] font-semibold tracking-wide text-ink transition-opacity duration-500', step === 'welcome' && 'opacity-0')}>
          <img src="/brand/logo.svg" alt="" className="size-7" />
          <span className="flex flex-col leading-tight">
            YesNAS
            {info?.version && <span className="font-mono text-[11px] font-normal tracking-normal text-mute">{info.version}</span>}
          </span>
        </span>
        <div className="flex shrink-0 items-center gap-4 sm:gap-8">
          {at >= 0 && (
            <div className="flex gap-1.5" role="img" aria-label={t`Step ${at + 1} of ${path.length}`}>
              {path.map((_, i) => (
                <span key={i} className={cn('h-1 rounded-full transition-all duration-500', i === at ? 'w-6 bg-accent' : i < at ? 'w-3 bg-accent/50' : 'w-3 bg-track')} />
              ))}
            </div>
          )}
          {step !== 'run' && <LangSwitch onBefore={() => sessionStorage.setItem(RESUME, JSON.stringify({ step, mode, choice }))} />}
        </div>
      </header>
      {step === 'welcome' && (
        <Welcome lost={me?.storage === 'unavailable' ? info?.lost : undefined} found={info && !fresh ? info.found : []} ready={!!info} onFresh={() => setFresh(true)} onNext={() => setStep('mode')} />
      )}
      {step === 'mode' && (
        <ModePage
          info={info}
          mode={mode}
          onMode={setMode}
          onBack={() => setStep('welcome')}
          // running from memory starts as it is; where to keep it is chosen later, from the notice at the top of the page
          onNext={() => (mode === 'disk' ? setStep('place') : me?.name ? wizard.set('closed') : (setChoice(null), setStep('account')))}
        />
      )}
      {step === 'place' && mode && info && <PlacePage info={info} onBack={() => setStep('mode')} onNext={(c) => (setChoice({ ...c, fresh }), setStep(account.get()?.name ? 'run' : 'account'))} />}
      {step === 'account' && <AccountPage fixed={me?.admin_name} onBack={() => setStep(choice ? 'place' : 'mode')} onDone={() => (choice ? setStep('apps') : void finish([]))} />}
      {step === 'apps' && <AppsPage onDone={(picked) => void finish(picked)} />}
      {step === 'run' && <RunPage choice={choice} onRetry={() => setStep('mode')} />}
      <ConfirmHost />
    </main>
  )
}

/** Both languages are listed in their own language, so people who can't read the current one can still find theirs */
function LangSwitch({ onBefore }: { onBefore: () => void }) {
  const pick = (lang: Lang) => {
    if ((lang === 'en') === isEn) return
    onBefore()
    applyPrefs({ ...cachedPrefs(), lang })
  }
  return (
    <div role="group" aria-label={t`Language`} className="flex gap-3 text-[13px] whitespace-nowrap sm:gap-4">
      {(['zh', 'en'] as const).map((l) => {
        const on = (l === 'en') === isEn
        return (
          <button key={l} type="button" lang={l} aria-pressed={on} onClick={() => pick(l)} className={cn('py-1 transition-colors', on ? 'text-ink' : 'text-mute hover:text-ink')}>
            {l === 'zh' ? '\u4e2d\u6587' : 'English'}
          </button>
        )
      })}
    </div>
  )
}

/* ——— 1. Welcome ——— */

function Welcome({ lost, found, ready, onFresh, onNext }: { lost?: Lost; found: Saved[]; ready: boolean; onFresh: () => void; onNext: () => void }) {
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [since, setSince] = useState(0)
  const [greeted, setGreeted] = useState(false) // the welcome comes first, then the saved systems found
  const use = async (pool: string) => {
    setBusy(pool)
    setErr('')
    try {
      await adoptSaved(pool)
    } catch (e) {
      setBusy('')
      return setErr((e as Error).message)
    }
    setSince(Date.now())
    // wait for it to go down first, then for the saved system to come up with its own accounts
    let down = false
    for (;;) {
      await new Promise((r) => setTimeout(r, 2500))
      const res = await fetch('/api/v1/auth', { signal: AbortSignal.timeout(4000) }).catch(() => null)
      if (!res?.ok) down = true
      else if (down) {
        navigate('#/')
        return location.reload()
      }
    }
  }
  const fresh = async () => {
    const names = found.map((f) => f.name).join(t`, `)
    const ok = await confirm({
      title: t`Start fresh?`,
      desc: t`The system saved on ${names} is erased when setup runs, including its accounts, settings and app data. Files in shared folders are kept.`,
      confirmText: t`Start fresh`,
      danger: true,
    })
    if (ok) (onFresh(), onNext())
  }
  if (since) return <Restarting since={since} unplug={false} />
  if (lost) return <LostSystem lost={lost} onAgain={onNext} />
  if (found.length && greeted)
    return (
      <div className="relative flex flex-1 flex-col items-center px-6 pt-[clamp(8px,9vh,110px)] text-center">
        <img src="/brand/logo.svg" alt="" className="relative size-16 animate-rise" />
        <h1 className="mt-8 animate-rise text-[clamp(30px,5vw,42px)] leading-tight font-semibold tracking-tight [animation-delay:120ms]">{t`Found a saved system`}</h1>
        <p className="mt-3 max-w-md animate-rise text-[15px] leading-6 text-sub [animation-delay:240ms]">{t`Use it to pick up where you left off. If it no longer works, start fresh.`}</p>
        <ul className="mt-8 w-full max-w-md animate-rise divide-y divide-line rounded-2xl border border-line text-left [animation-delay:300ms]">
          {found.map((f) => (
            <li key={f.pool} className="flex items-center justify-between gap-4 px-5 py-4">
              <div className="min-w-0">
                <div className="truncate text-[15px] text-ink">{f.name}</div>
                {f.used > 0 && <div className="mt-0.5 text-[13px] text-mute">{t`Last used ${ymdhm(f.used * 1000)}`}</div>}
              </div>
              <Big onClick={() => void use(f.pool)} busy={busy === f.pool} off={!!busy && busy !== f.pool}>
                {t`Use it`}
              </Big>
            </li>
          ))}
        </ul>
        {err && <p className="mt-4 max-w-md text-[13px] text-red-300">{err}</p>}
        <div className="mt-8 animate-rise [animation-delay:360ms]">
          <Plain onClick={() => void fresh()}>{t`Start fresh`}</Plain>
        </div>
      </div>
    )
  return (
    <div className="relative flex flex-1 flex-col items-center px-6 pt-[clamp(8px,9vh,110px)] text-center">
      <div className="relative animate-rise">
        <span aria-hidden className="absolute inset-[-110%] rounded-full bg-[radial-gradient(closest-side,rgba(76,141,255,0.28),transparent)]" />
        <img src="/brand/logo.svg" alt="" className="relative size-20" />
      </div>
      <h1 className="mt-8 animate-rise bg-gradient-to-b from-ink to-ink/55 bg-clip-text pb-2 text-[clamp(40px,7vw,76px)] leading-none font-semibold tracking-tight text-transparent [animation-delay:120ms]">
        {t`Welcome to YesNAS`}
      </h1>
      <p className="mt-4 animate-rise text-[17px] text-sub [animation-delay:240ms]">{t`Your data, in your own hands.`}</p>
      <button
        type="button"
        autoFocus
        disabled={!ready}
        onClick={() => (found.length ? setGreeted(true) : onNext())}
        className="mt-10 h-12 animate-rise disabled:opacity-40 rounded-full bg-accent px-10 text-[15px] font-medium text-white shadow-[0_0_48px_-6px_rgba(76,141,255,0.65)] transition hover:bg-[#5d99ff] hover:shadow-[0_0_64px_-6px_rgba(76,141,255,0.9)] focus-visible:outline-offset-4 [animation-delay:360ms]"
      >
        {t`Get started`}
      </button>
    </div>
  )
}

/* ——— 2. How to run ——— */

const MODES: { id: Mode; art: ReactNode; name: string; tag: string; mem: string; bay: string; stick: string; note: string }[] = [
  {
    id: 'disk',
    art: (
      <>
        <rect x="9" y="4" width="30" height="40" rx="4.5" />
        <circle cx="24" cy="20" r="10.5" />
        <circle cx="24" cy="20" r="2.5" />
        <path d="M33 37l-6-11" />
        <circle cx="33.5" cy="38" r="1.2" />
        <path d="M14 38h6" />
      </>
    ),
    name: t`Internal drive@system`,
    tag: t`Recommended for long-term use`,
    mem: t`Low`,
    bay: t`1 drive`,
    stick: t`Can be removed after installation`,
    note: t`Installation erases the selected drive. You can use the remaining space for your data. After installation, you can no longer switch back to running from memory.`,
  },
  {
    id: 'memory',
    art: (
      <>
        <rect x="10" y="10" width="28" height="28" rx="4.5" />
        <rect x="18" y="18" width="12" height="12" rx="2" />
        <path d="M17 10V4M24 10V4M31 10V4M17 44v-6M24 44v-6M31 44v-6M10 17H4M10 24H4M10 31H4M44 17h-6M44 24h-6M44 31h-6" />
      </>
    ),
    name: t`Memory`,
    tag: t`Saves a drive`,
    mem: t`About 1 GB`,
    bay: t`None`,
    stick: t`Leave plugged in`,
    note: t`Startup takes about 30 seconds longer. YesNAS reads the USB drive only during startup.`,
  },
]

function ModePage({ info, mode, onMode, onBack, onNext }: { info: SetupInfo | null; mode: Mode | null; onMode: (m: Mode) => void; onBack: () => void; onNext: () => void }) {
  // too little memory to load the system into: the memory choice runs from the USB stick instead
  const low = !!info && info.mem < 4e9
  const drives = !info || info.disks.some((d) => d.install)
  const shown = drives ? MODES : MODES.filter((m) => m.id !== 'disk')
  const pick = (m: Mode) => onMode(m === 'memory' && low ? 'usb' : m)
  const best: Mode = drives ? 'disk' : 'memory'
  const chosen = mode === 'usb' ? 'memory' : mode
  useEffect(() => {
    if (info && !mode && info.usb) onMode(best === 'memory' && low ? 'usb' : best)
  }, [info, mode, best, low, onMode])
  const off = () => (info && !info.usb ? t`Boot USB stick not found` : '')
  return (
    <Panel title={t`Where should YesNAS run?`} wide foot={<Foot onBack={onBack} onNext={onNext} next={t`Continue`} off={!mode || !info || !!off()} />}>
      <div role="radiogroup" aria-label={t`Run mode`} className={cn('grid gap-3 sm:gap-5', shown.length > 1 ? 'sm:grid-cols-2' : 'mx-auto w-full sm:max-w-md')}>
        {shown.map((m) => {
          const no = off()
          const on = m.id === chosen && !no
          const usb = m.id === 'memory' && low
          return (
            <button
              key={m.id}
              type="button"
              role="radio"
              aria-checked={on}
              disabled={!!no}
              onClick={() => pick(m.id)}
              className={cn(
                // one card per row with the icon on the left on phones; separate cards side by side on wide screens
                'group relative grid grid-cols-[40px_1fr] items-start gap-x-4 rounded-2xl bg-card px-5 py-4 text-left ring-inset transition-shadow duration-300 sm:flex sm:flex-col sm:items-stretch sm:justify-start sm:rounded-3xl sm:px-8 sm:pt-[clamp(20px,4vh,36px)] sm:pb-[clamp(16px,3.5vh,32px)] sm:text-center',
                on ? 'bg-accent/[0.06] ring-2 ring-accent' : 'ring-1 ring-edge group-enabled:hover:ring-tint/20',
                no && 'opacity-40',
              )}
            >
              <svg
                viewBox="0 0 48 48"
                aria-hidden
                fill="none"
                stroke="currentColor"
                strokeWidth={1.3}
                strokeLinecap="round"
                strokeLinejoin="round"
                className={cn('row-span-4 size-10 transition-colors sm:mx-auto sm:size-[clamp(40px,7vh,56px)] duration-300', on ? 'text-accent' : 'text-sub group-enabled:group-hover:text-ink')}
              >
                {m.art}
              </svg>
              <span className="block text-[17px] font-semibold tracking-tight sm:mt-5 sm:text-[21px]">{usb ? t`USB stick` : m.name}</span>
              <span className={cn('mt-1 block text-[13px]', m.id === best && !no ? 'text-accent' : 'text-sub')}>{no || (usb ? t`No system drive needed` : m.tag)}</span>
              <span className="mt-6 hidden sm:block">
                {[
                  [t`Memory usage`, m.mem],
                  [t`Internal drive required`, m.bay],
                  [t`Boot USB drive`, usb ? t`Leave plugged in` : m.stick],
                ].map(([k, v], i) => (
                  <span key={i} className="flex h-[clamp(32px,5vh,40px)] items-center justify-between border-t border-tint/[0.06] text-[13px]">
                    <span className="text-sub">{k}</span>
                    {v}
                  </span>
                ))}
              </span>
              <span className="mt-2 block text-left text-[12px] leading-5 text-sub sm:mt-0 sm:border-t sm:border-tint/[0.06] sm:pt-4">
                {usb ? t`Keep the USB stick plugged in so the system keeps running.` : m.note}
              </span>
            </button>
          )
        })}
      </div>
    </Panel>
  )
}

/* ——— Where the system lives ——— */

function PlacePage({ info, onBack, onNext }: { info: SetupInfo; onBack: () => void; onNext: (c: Choice) => void }) {
  return <DiskPage info={info} onBack={onBack} onNext={onNext} />
}

type SetupDisk = SetupInfo['disks'][number]
const diskName = (d: SetupDisk) => [d.bay, modelOf(d)].filter(Boolean).join(' · ')

/** Serial number and temperature, leaving out what can't be read */
const diskInfo = (d: SetupDisk) => [d.serial && `SN ${d.serial}`, d.temp > 0 && `${d.temp} °C`].filter(Boolean).join(' · ')
const eraseNote = (d: SetupDisk) => (d.empty ? '' : d.old?.what ? t`${d.old.what}, will be erased` : t`Existing data will be erased`)

/** When the system goes on an internal drive, the name of the storage pool on it */
/** The label of the pool made when installing: kept in English on the drive, and shown in the viewer's language */
const SYSTEM = 'System drive'

/** Internal system drive: pick a drive. One with YesNAS installed can just have its system updated, keeping everything on it */
function DiskPage({ info, onBack, onNext }: { info: SetupInfo; onBack: () => void; onNext: (c: Choice) => void }) {
  // a drive left from an array whose other drives are missing is shown greyed, and can be used only by formatting it
  const list = info.disks.filter((d) => d.install || d.yesnas || d.array).sort(byBay)
  const ready = list.filter((d) => !d.array)
  const [picked, setPicked] = useState(() => (ready.find((d) => d.yesnas) ?? ready.find((d) => d.empty) ?? (ready.length === 1 ? ready[0] : undefined))?.id)
  const [format, setFormat] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [since, setSince] = useState(0)
  const d = list.find((x) => x.id === picked)
  // a drive with YesNAS keeps its contents unless formatting is ticked
  const keep = !!d?.yesnas && !format
  const next = async () => {
    if (!d) return
    if (!keep) {
      if (await confirmErase([d])) onNext({ mode: 'disk', disk: d.id, name: SYSTEM })
      return
    }
    setBusy(true)
    setErr('')
    try {
      await updateDrive(d.id)
      setSince(Date.now())
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  if (since) return <Restarting since={since} unplug />
  return (
    <Panel
      title={t`Choose a drive to install YesNAS`}
      desc={t`YesNAS uses only a few GB. The remaining space is available for your data.`}
      foot={<Foot onBack={onBack} onNext={() => void next()} next={keep ? t`Update system` : t`Continue`} off={!picked || busy || (!!d?.array && !format)} busy={busy} />}
    >
      <div role="radiogroup" aria-label={t`Drives`} className="space-y-4">
        {list.map((x) => (
          <Row
            key={x.id}
            on={x.id === picked}
            onClick={() => (setPicked(x.id), setFormat(false))}
            slot={x}
            name={modelOf(x)}
            tag={x.yesnas ? 'YesNAS' : undefined}
            sub={diskInfo(x)}
            meta={size(x.size)}
            dim={!!x.array}
            open={x.id === picked || !!x.array}
          >
            {x.array && (
              <div className="-mt-1 border-t border-edge/60 px-4 pt-4 pb-5 text-[13px] leading-5 sm:px-6">
                <p className="mb-3 text-sub">{t`This drive belongs to the array ${x.array}.`}</p>
                {/* ticking it also chooses the drive */}
                <Checkbox checked={x.id === picked && format} onChange={(v) => (setPicked(x.id), setFormat(v))}>
                  {t`Format this drive`}
                </Checkbox>
                <p className={cn('mt-1.5', x.id === picked && format ? 'text-orange-300' : 'text-sub')}>
                  {x.id === picked && format ? t`What is left of the array on this drive will be erased` : t`Format it to install YesNAS here`}
                </p>
              </div>
            )}
            {x.yesnas && (
              <div className="-mt-1 border-t border-edge/60 px-4 pt-4 pb-5 text-[13px] leading-5 sm:px-6">
                <Checkbox checked={x.id === picked && format} onChange={setFormat}>
                  {t`Format this drive`}
                </Checkbox>
                {/* one line swapped in a fixed space, so nothing moves */}
                <p className={cn('mt-1.5 min-h-10', format ? 'text-orange-300' : 'text-sub')}>
                  {format ? (
                    <>
                      <span className="block">{eraseNote(x) || t`Existing data will be erased`}</span>
                      {!x.install && <span className="block">{t`Its storage pool is in use. It is unmounted before formatting.`}</span>}
                    </>
                  ) : (
                    t`A system was found on this drive. It is updated to the USB stick's version, keeping files, accounts and settings.`
                  )}
                </p>
              </div>
            )}
          </Row>
        ))}
      </div>
      {err && <p className="mt-4 text-center text-[13px] text-red-300">{err}</p>}
    </Panel>
  )
}

const confirmErase = (list: SetupDisk[]) =>
  confirm({
    title: list.length > 1 ? t`Erase ${list.length} drives?` : t`Erase this drive?`,
    desc: t`Everything on the drive will be permanently lost. This can't be undone.`,
    items: list.map((d) => ({ name: diskName(d), note: d.serial && `SN ${d.serial}`, meta: size(d.size) })),
    confirmText: t`Erase and use`,
    danger: true,
  })

/** A choice card. children open below it when open is set (by default when chosen), sliding instead of jumping */
function Row({
  on,
  onClick,
  slot,
  name,
  tag,
  sub,
  meta,
  warn,
  dim,
  open = on,
  children,
}: {
  on: boolean
  onClick: () => void
  /** where the drive sits in this computer */
  slot?: SetupDisk
  name: string
  tag?: string
  sub?: ReactNode
  meta?: string
  warn?: string
  /** can't be used as it is: greyed until chosen */
  dim?: boolean
  open?: boolean
  children?: ReactNode
}) {
  return (
    <div className={cn('rounded-2xl ring-inset transition-[box-shadow,background-color] duration-200', on ? 'bg-accent/[0.04] ring-2 ring-accent' : 'ring-1 ring-edge hover:ring-dash')}>
      {slot?.bay ? (
        <button
          type="button"
          role="radio"
          aria-checked={on}
          onClick={onClick}
          className={cn('flex w-full items-center gap-3 rounded-2xl px-4 py-4 text-left transition-opacity sm:gap-4 sm:px-6 sm:py-5', dim && !on && 'opacity-45')}
        >
          <span
            className={cn('grid size-11 shrink-0 place-items-center rounded-xl ring-1 ring-inset transition-colors', on ? 'bg-accent/10 text-accent ring-accent/30' : 'bg-field text-sub ring-edge')}
          >
            <DriveShape kind={slot.kind} className="size-[22px]" />
          </span>
          <span className="min-w-0 flex-1">
            <span className={cn('block text-[11px] font-medium tracking-[0.12em] uppercase transition-colors', on ? 'text-accent' : 'text-sub')}>{slot.bay}</span>
            <span className="mt-1.5 flex items-center gap-2 text-[17px] font-medium tracking-tight">
              <span className="truncate">{name}</span>
              {tag && <span className="shrink-0 rounded-full bg-accent/15 px-2 py-px text-[11px] font-medium tracking-normal text-accent">{tag}</span>}
            </span>
            {sub && <span className="mt-1 block truncate text-[12px] text-sub tabular-nums">{sub}</span>}
          </span>
          {meta && (
            <span className="shrink-0 text-right whitespace-nowrap tabular-nums">
              <span className="text-[20px] leading-none font-light tracking-tight">{meta.split(' ')[0]}</span>
              <span className="ml-1 text-[13px] text-sub">{meta.split(' ')[1]}</span>
            </span>
          )}
        </button>
      ) : (
        <button type="button" role="radio" aria-checked={on} onClick={onClick} className="flex w-full items-center gap-2.5 rounded-2xl px-4 py-4 text-left sm:px-6 sm:py-5">
          <span className={cn('flex size-4 shrink-0 rounded-full border transition-all', on ? 'border-[5px] border-accent' : 'border-dash')} />
          <span className="min-w-0 flex-1">
            <span className="flex items-center gap-2 text-[16px] font-medium">
              <span className="truncate">{name}</span>
              {tag && <span className="shrink-0 rounded-full bg-accent/15 px-2 py-px text-[11px] font-medium text-accent">{tag}</span>}
            </span>
            {sub && <span className="mt-1 block text-[13px] text-sub">{sub}</span>}
            {warn && <span className="mt-1 block text-[13px] text-orange-300">{warn}</span>}
          </span>
          <span className="shrink-0 font-mono text-[13px] text-sub">{meta}</span>
        </button>
      )}
      {children && (
        <div className={cn('grid transition-[grid-template-rows,opacity] duration-300 ease-out', open ? 'grid-rows-[1fr] opacity-100' : 'grid-rows-[0fr] opacity-0')} inert={!open}>
          <div className="overflow-hidden">{children}</div>
        </div>
      )}
    </div>
  )
}

/* ——— 3. Admin ——— */

function AccountPage({ fixed, onBack, onDone }: { fixed?: string; onBack: () => void; onDone: () => void }) {
  const [name, setName] = useState(fixed ?? '')
  const [pass, setPass] = useState('')
  const [again, setAgain] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const form = useRef<HTMLFormElement>(null)
  const send = async () => {
    if (busy) return
    const user = name.trim()
    const bad = nameError(user) || ([...pass].length < 8 ? t`Password must be at least ${8} characters` : pass !== again ? t`Passwords don't match` : '')
    if (bad) return setErr(bad)
    setBusy(true)
    const r = await submit('setup', { name: user, password: pass, remember: true })
    if (r.error) return (setErr(r.error), setBusy(false))
    await sameZone()
    setBusy(false)
    localStorage.setItem('nas.lastUser', user)
    onDone()
  }
  const set = (fn: (v: string) => void) => (e: React.ChangeEvent<HTMLInputElement>) => (fn(e.target.value), setErr(''))
  return (
    <Panel
      title={t`Create admin`}
      desc={t`Used to sign in to YesNAS and SSH.`}
      narrow
      foot={<Foot onBack={onBack} onNext={() => form.current?.requestSubmit()} next={t`Continue`} off={!name.trim() || !pass || !again} busy={busy} />}
    >
      <form ref={form} onSubmit={(e) => (e.preventDefault(), void send())}>
        <Label htmlFor="setup-name">{t`Username`}</Label>
        <input
          id="setup-name"
          autoFocus={!fixed}
          value={name}
          readOnly={busy || !!fixed}
          maxLength={24}
          onChange={set(setName)}
          autoComplete="username"
          autoCapitalize="off"
          spellCheck={false}
          aria-describedby="setup-name-hint"
          className={fieldCls()}
        />
        <p id="setup-name-hint" className="mt-2 text-[12px] text-sub">{t`Can't be changed later.`}</p>
        <div className="mt-5">
          <Label htmlFor="setup-pass">{t`Password`}</Label>
          <input
            id="setup-pass"
            type="password"
            value={pass}
            readOnly={busy}
            onChange={set(setPass)}
            autoComplete="new-password"
            placeholder={t`At least ${8} characters`}
            className={fieldCls(!!err)}
          />
        </div>
        <div className="mt-5">
          <Label htmlFor="setup-again">{t`Confirm password`}</Label>
          <input id="setup-again" type="password" value={again} readOnly={busy} onChange={set(setAgain)} autoComplete="new-password" className={fieldCls(!!err)} />
        </div>
        <Message err={err} />
        <button type="submit" hidden aria-hidden tabIndex={-1} />
      </form>
    </Panel>
  )
}

/* ——— Apps to install ——— */

/** Apps to install once the system is set up, as the release center lists them. The admin exists by now, so there is no
 * way back; when nothing can be offered (no internet) the step is skipped */
function AppsPage({ onDone }: { onDone: (picked: string[]) => void }) {
  const [apps, setApps] = useState<FirstApp[] | null>(null)
  const [picked, setPicked] = useState<string[]>([])
  const done = useRef(onDone)
  useEffect(() => {
    let stop = false
    firstApps().then(
      (list) => {
        if (stop) return
        if (!list.length) return done.current([])
        setApps(list)
        setPicked(list.map((a) => a.id))
      },
      () => !stop && done.current([]),
    )
    return () => void (stop = true)
  }, [])
  const text = (v: Record<string, string>) => (isEn ? v.en : v.zh || v.en) ?? ''
  const flip = (id: string) => setPicked((p) => (p.includes(id) ? p.filter((x) => x !== id) : [...p, id]))
  return (
    <Panel
      title={t`Install apps`}
      desc={t`They install in the background once setup is done, with progress in the corner of the page.`}
      foot={
        <Foot
          onNext={() => onDone(picked)}
          next={picked.length ? t`Finish` : t`Skip`}
          off={!apps}
          extra={picked.length > 0 && <span className="hidden text-[12px] text-sub sm:inline">{t`Needs an internet connection`}</span>}
        />
      }
    >
      <div role="group" aria-label={t`Apps`} className="grid gap-3 sm:grid-cols-2 sm:gap-5">
        {!apps && (
          <div className="col-span-full flex justify-center py-10">
            <Spinner />
          </div>
        )}
        {apps?.map((a) => {
          const on = picked.includes(a.id)
          return (
            <button
              key={a.id}
              type="button"
              role="checkbox"
              aria-checked={on}
              aria-label={text(a.name)}
              onClick={() => flip(a.id)}
              className={cn(
                'group relative grid grid-cols-[40px_1fr] items-start gap-x-4 rounded-2xl bg-card px-5 py-4 text-left ring-inset transition-shadow duration-300 sm:rounded-3xl sm:px-7 sm:py-6',
                on ? 'bg-accent/[0.06] ring-2 ring-accent' : 'ring-1 ring-edge hover:ring-tint/20',
              )}
            >
              <svg
                viewBox="0 0 48 48"
                aria-hidden
                fill="none"
                stroke="currentColor"
                strokeWidth={1.3}
                strokeLinecap="round"
                strokeLinejoin="round"
                className={cn('row-span-3 size-10 transition-colors duration-300', on ? 'text-accent' : 'text-sub group-hover:text-ink')}
              >
                {a.art.map((d, i) => (
                  <path key={i} d={d} />
                ))}
              </svg>
              <span className="flex items-center justify-between gap-3">
                <span className="text-[17px] font-semibold tracking-tight">{text(a.name)}</span>
                <span aria-hidden className={cn('grid size-5 place-items-center rounded-full transition-colors', on ? 'bg-accent text-white' : 'ring-[1.5px] ring-tint/30 ring-inset')}>
                  {on && (
                    <svg viewBox="0 0 16 16" className="size-3" fill="none" stroke="currentColor" strokeWidth={2.2} strokeLinecap="round" strokeLinejoin="round">
                      <path d="M3.5 8.5l3 3 6-7" />
                    </svg>
                  )}
                </span>
              </span>
              <span className="mt-1 text-[13px] leading-5 text-sub">{text(a.desc)}</span>
              {a.size && <span className="mt-3 font-mono text-[12px] text-mute">{t`About ${a.size}`}</span>}
            </button>
          )
        })}
      </div>
    </Panel>
  )
}

/* ——— 4. Progress and restart ——— */

const DOING: Record<string, string> = {
  clean: t`Erasing the old system`,
  prepare: t`Preparing the drive`,
  copy: t`Copying the system`,
  save: t`Saving your account and settings`,
  mode: t`Saving the run mode`,
  pool: t`Creating the storage pool`,
}
/** Roughly how much of the whole each step takes */
const WEIGHT: Record<string, number> = { clean: 5, prepare: 10, copy: 65, save: 25, mode: 5, pool: 35 }

function RunPage({ choice, onRetry }: { choice: Choice | null; onRetry: () => void }) {
  const [job, setJob] = useState<SetupJob | null>(null)
  const [err, setErr] = useState('')
  const [pct, setPct] = useState(0)
  const [since, setSince] = useState(0) // when the restart began
  const sent = useRef(false)
  useEffect(() => {
    let stop = false
    let timer = 0
    const poll = async () => {
      // the database pauses for a few seconds while saving; if the read fails, wait for the next one
      const j = await setupJob().catch(() => null)
      if (stop) return
      if (j?.steps.length) {
        setJob(j)
        setErr(j.error ?? '')
        if (j.done || j.error) return
      }
      timer = setTimeout(poll, 700)
    }
    const begin = async () => {
      if (choice && !sent.current) {
        sent.current = true
        const bad = await startSetup(choice).then(
          () => '',
          (e: Error) => e.message,
        )
        if (bad) return !stop && setErr(bad)
      }
      void poll()
    }
    void begin()
    return () => {
      stop = true
      clearTimeout(timer)
    }
  }, [choice])

  // stay within this step's range; when progress is unknown creep forward slowly without reaching the end
  useEffect(() => {
    if (err || !job) return
    if (job.done) return setPct(100)
    const w = job.steps.map((s) => WEIGHT[s] ?? 10)
    const all = w.reduce((a, b) => a + b, 0)
    const from = (w.slice(0, job.step).reduce((a, b) => a + b, 0) / all) * 100
    const span = (w[job.step] / all) * 100
    const id = setInterval(() => setPct((p) => (job.pct ? Math.max(p, from + (span * job.pct) / 100) : p < from ? p + (from - p) * 0.2 + 0.1 : p + (from + span * 0.92 - p) * 0.012)), 100)
    return () => clearInterval(id)
  }, [job, err])

  const restart = async () => {
    setErr('')
    setSince(Date.now())
    try {
      await rebootNow()
    } catch (e) {
      setSince(0)
      return setErr((e as Error).message)
    }
    // wait for it to go down first, then for the new system to come up
    let down = false
    for (;;) {
      await new Promise((r) => setTimeout(r, 2500))
      const res = await fetch('/api/v1/auth', { signal: AbortSignal.timeout(4000) }).catch(() => null)
      const a = res?.ok ? await res.json().catch(() => null) : null
      if (!a) down = true
      else if (down && !a.wizard && !a.setup) {
        navigate('#/')
        return location.reload()
      }
    }
  }

  if (since) return <Restarting since={since} unplug={job?.mode === 'disk'} />
  if (err)
    return (
      <Center>
        <h1 className="text-[32px] font-medium tracking-tight">{job?.done ? t`Couldn't restart` : t`Setup didn't finish`}</h1>
        <p className="mt-3 max-w-md text-[15px] leading-6 text-red-300">{err}</p>
        <div className="mt-9 flex items-center gap-6">
          <Big onClick={job?.done ? () => void restart() : onRetry}>{job?.done ? t`Try again` : t`Choose again`}</Big>
          {!job?.done && <Plain onClick={() => wizard.set('closed')}>{t`Open YesNAS`}</Plain>}
        </div>
      </Center>
    )
  if (job?.done)
    return (
      <Center>
        {/* the ring draws itself, the check mark follows, then a ring of light spreads out */}
        <span className="done-mark relative flex size-20 items-center justify-center text-ok">
          <span aria-hidden className="done-glow absolute inset-0 rounded-full bg-ok/10 shadow-[0_0_60px_-10px_rgba(52,211,153,0.6)]" />
          <span aria-hidden className="done-wave absolute inset-0 rounded-full border border-ok" />
          <svg viewBox="0 0 80 80" aria-hidden fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round" className="relative size-full">
            <circle cx="40" cy="40" r="39" pathLength={1} strokeWidth={1.2} opacity={0.5} className="done-ring" transform="rotate(-90 40 40)" />
            <path d="M28.5 41l7.5 7.5L52 32.5" pathLength={1} strokeWidth={3} className="done-tick" />
          </svg>
        </span>
        <h1 className="mt-8 text-[36px] font-medium tracking-tight">{t`All set`}</h1>
        <p className="mt-3 text-[15px] text-sub">
          {job.mode === 'disk' ? t`Restart, then unplug the USB stick. YesNAS will start from the drive.` : t`Ready to use after a restart. Keep the USB stick in.`}
        </p>
        <div className="mt-9">
          <Big onClick={() => void restart()}>{t`Restart`}</Big>
        </div>
      </Center>
    )
  return (
    <Center>
      <div className="font-mono text-[clamp(64px,12vw,112px)] leading-none font-light tracking-tighter tabular-nums">
        {Math.floor(pct)}
        <span className="ml-1 text-[0.36em] text-sub">%</span>
      </div>
      <div
        role="progressbar"
        aria-valuenow={Math.floor(pct)}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-label={t`Setup progress`}
        className="mt-10 h-[3px] w-full max-w-[420px] overflow-hidden rounded-full bg-track"
      >
        <div className="h-full rounded-full bg-accent shadow-[0_0_16px_rgba(76,141,255,0.9)] transition-[width] duration-200 ease-linear" style={{ width: `${pct}%` }} />
      </div>
      <p className="mt-5 text-[15px] text-sub" aria-live="polite">
        {job ? DOING[job.steps[job.step]] : t`Starting`}
      </p>
      <p className="mt-2 text-[13px] text-mute">{t`Don't turn off or unplug the USB stick`}</p>
    </Center>
  )
}

function Restarting({ since, unplug }: { since: number; unplug: boolean }) {
  const [now, setNow] = useState(since)
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(id)
  }, [])
  const s = Math.floor((now - since) / 1000)
  return (
    <Center>
      <Spinner size={32} className="text-accent" />
      <h1 className="mt-8 text-[28px] font-medium tracking-tight">{t`Restarting`}</h1>
      <p className="mt-3 text-[15px] text-sub">{t`This usually takes 1 to 3 minutes. The page reopens when done`}</p>
      {unplug && s < 90 && <p className="mt-2 text-[13px] text-orange-300">{t`You can unplug the USB stick now`}</p>}
      {s > 240 && <p className="mt-2 text-[13px] text-orange-300">{t`Not connected yet? The address may have changed. Check the device screen.`}</p>}
      <span className="mt-6 font-mono text-sm text-mute tabular-nums">{`${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`}</span>
    </Center>
  )
}

/* ——— Shared small parts ——— */

function Panel({ title, desc, wide, narrow, foot, children }: { title: string; desc?: ReactNode; wide?: boolean; narrow?: boolean; foot: ReactNode; children: ReactNode }) {
  return (
    <div className="relative flex flex-1 justify-center px-5 pt-[clamp(8px,4vh,64px)] pb-4 sm:px-6">
      <div className={cn('w-full animate-rise', wide ? 'max-w-[960px]' : narrow ? 'max-w-[400px]' : 'max-w-[760px]')}>
        <h1 className="text-center text-[clamp(26px,5vw,42px)] leading-tight font-semibold tracking-tight text-balance">{title}</h1>
        {desc && <p className="mt-3 text-center text-[14px] leading-6 text-pretty text-sub sm:text-[15px]">{desc}</p>}
        <div className="mt-[clamp(20px,4.5vh,40px)]">{children}</div>
        {foot}
      </div>
    </div>
  )
}

function Foot({ onBack, onNext, next, off, busy, extra }: { onBack?: () => void; onNext: () => void; next: string; off?: boolean; busy?: boolean; extra?: ReactNode }) {
  return (
    <div className="sticky bottom-0 mt-4 flex items-center justify-between gap-4 bg-canvas py-5">
      {onBack ? <Plain onClick={onBack}>{t`Back`}</Plain> : <span />}
      <div className="flex items-center gap-6">
        {extra}
        <Big onClick={onNext} off={off} busy={busy}>
          {next}
        </Big>
      </div>
    </div>
  )
}

/** The system was saved on a pool but didn't start from it. Setting up again isn't offered first: it is how a drive gets erased by mistake */
function LostSystem({ lost, onAgain }: { lost: Lost; onAgain: () => void }) {
  const [since, setSince] = useState(0)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const restart = async () => {
    setBusy(true)
    setErr('')
    try {
      await restartWizard()
    } catch (e) {
      setBusy(false)
      return setErr((e as Error).message)
    }
    setSince(Date.now())
    // wait for it to go down, then come back up
    let down = false
    for (;;) {
      await new Promise((r) => setTimeout(r, 2500))
      const res = await fetch('/api/v1/auth', { signal: AbortSignal.timeout(4000) }).catch(() => null)
      if (!res?.ok) down = true
      else if (down) return location.reload()
    }
  }
  const again = async () => {
    const ok = await confirm({
      title: t`Set up again?`,
      desc: t`Setup starts from the beginning. A drive is only erased when you choose it and confirm.`,
      confirmText: t`Set up again`,
    })
    if (ok) onAgain()
  }
  if (since) return <Restarting since={since} unplug={false} />
  const why = lost.here
    ? t`The storage pool ${lost.name ?? ''} is connected, but the system saved on it is gone.`
    : lost.others
      ? t`This computer has another drive with YesNAS on it and may have started the wrong one. Choose the right drive in the computer's boot menu, or check that all drives are connected, then restart.`
      : t`The storage pool it was saved on isn't connected. Check that all drives are connected, then restart.`
  return (
    <div className="relative flex flex-1 flex-col items-center px-6 pt-[clamp(8px,9vh,110px)] text-center">
      <img src="/brand/logo.svg" alt="" className="relative size-16 animate-rise" />
      <h1 className="mt-8 animate-rise text-[clamp(30px,5vw,42px)] leading-tight font-semibold tracking-tight [animation-delay:120ms]">{t`Can't find the saved system`}</h1>
      <p className="mt-3 max-w-md animate-rise text-[15px] leading-6 text-sub [animation-delay:240ms]">{why}</p>
      {err && <p className="mt-4 max-w-md text-[13px] text-red-300">{err}</p>}
      <div className="mt-10 flex animate-rise flex-col items-center gap-6 [animation-delay:360ms]">
        {!lost.here && (
          <Big onClick={() => void restart()} busy={busy}>
            {t`Restart`}
          </Big>
        )}
        {lost.here ? <Big onClick={() => void again()}>{t`Set up again`}</Big> : <Plain onClick={() => void again()}>{t`Set up again`}</Plain>}
      </div>
    </div>
  )
}

function Plain({ onClick, children }: { onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" onClick={onClick} className="text-sm whitespace-nowrap text-sub transition-colors hover:text-ink">
      {children}
    </button>
  )
}

function Big({ onClick, off, busy, children }: { onClick: () => void; off?: boolean; busy?: boolean; children: ReactNode }) {
  return (
    <button
      type="button"
      disabled={off || busy}
      onClick={onClick}
      className="flex h-11 min-w-32 items-center justify-center rounded-full bg-accent px-7 text-[15px] font-medium text-white transition-colors hover:bg-[#5d99ff] disabled:cursor-default disabled:bg-accent/30 disabled:text-white/50"
    >
      {busy ? <Spinner size={16} /> : children}
    </button>
  )
}

const Center = ({ children }: { children: ReactNode }) => <div className="relative flex flex-1 animate-rise flex-col items-center justify-center px-6 pb-28 text-center">{children}</div>
