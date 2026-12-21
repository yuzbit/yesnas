import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { BrowserOpenURL } from '../wailsjs/runtime/runtime'
import { backend, type Drive, type Latest, type LatestState, type Progress, type Source, type Update } from './backend'
import { codeOf, errText, fill, locale, onWindows, t } from './i18n'
import * as I from './icons'
import { isSet, Settings, summary, type Preset } from './settings'

type Screen = 'home' | 'settings' | 'writing' | 'done' | 'failed'
type Sheet = null | 'source' | 'pick' | 'confirm' | 'stop'

// bigger than any common USB stick: more likely a backup or external disk, so it is called out before erasing
const big = (d: Drive) => d.size > 260e9

// a publish date in the page's language, such as Dec 20, 2026
function day(iso: string) {
  const d = new Date(iso)
  return isNaN(d.getTime()) ? '' : d.toLocaleDateString(locale, { year: 'numeric', month: 'short', day: 'numeric' })
}

// sizes in decimal units, as macOS shows them
function size(n: number) {
  if (n >= 10e9) return `${Math.round(n / 1e9)} GB`
  if (n >= 1e9) return `${(n / 1e9).toFixed(2)} GB`
  return `${Math.round(n / 1e6)} MB`
}
function rate(n: number) {
  return n > 0 ? `${Math.round(n / 1e6)} MB/s` : ''
}
function seconds(n: number) {
  if (!isFinite(n) || n <= 0) return ''
  const s = Math.ceil(n)
  return s >= 60 ? `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}` : `${s}s`
}

export default function App() {
  const [latest, setLatest] = useState<Latest | null>(null)
  const [latestErr, setLatestErr] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [src, setSrc] = useState<Source | null>(null)
  const [srcErr, setSrcErr] = useState<string | null>(null)
  const [busy, setBusy] = useState(false) // downloading or checking the source
  const [drives, setDrives] = useState<Drive[]>([])
  const [drive, setDrive] = useState<Drive | null>(null)
  const [pending, setPending] = useState<string | null>(null)
  const [sheet, setSheet] = useState<Sheet>(null)
  const [screen, setScreen] = useState<Screen>('home')
  const [update, setUpdate] = useState<Update | null>(null)
  const [older, setOlder] = useState<Latest[]>([]) // earlier releases, once the release center lists them
  const [want, setWant] = useState('') // the release to download; empty is the latest
  const chosen = (want && older.find((r) => r.version === want)) || latest
  // asked again each time the image list opens, so a release published meanwhile shows up
  const loadOlder = () => { backend.olderReleases().then(setOlder, () => {}) }
  useEffect(loadOlder, [])
  const [preset, setPreset] = useState<Preset | null>(null) // first-boot settings, saved into config.ini after writing

  // once per launch: is there a newer YesNAS Writer? Failures stay silent.
  useEffect(() => {
    backend.checkUpdate(__APP_VERSION__, navigator.language).then(setUpdate, () => {})
  }, [])
  const [failure, setFailure] = useState('failed')
  const [p, setP] = useState<Progress | null>(null)
  const [ejected, setEjected] = useState(true)

  useEffect(() => backend.onProgress(setP), [])

  // The newest image never holds up the window: Go answers at once with what it knows (saved from the last start,
  // or nothing yet) and sends each answer from the release center as an event.
  const showLatest = useCallback((s: LatestState) => {
    setLatest(s.latest)
    setLoading(s.loading)
    setLatestErr(s.error || null)
  }, [])
  useEffect(() => {
    const off = backend.onLatest(showLatest)
    backend.latest().then(showLatest, () => {})
    return off
  }, [showLatest])
  const loadLatest = useCallback(() => {
    setLatestErr(null)
    setLoading(true)
    backend.refreshLatest()
  }, [])

  // keep the drive list current while on the main screen; drives appear and vanish as they are plugged in
  useEffect(() => {
    if (screen !== 'home') return
    let live = true
    const poll = () =>
      backend.drives().then(
        (l) => {
          if (!live) return
          setDrives(l)
          setDrive((d) => (d ? l.find((x) => x.id === d.id && !x.tooSmall) ?? null : null))
        },
        () => live && setDrives([]),
      )
    poll()
    const id = setInterval(poll, 2000)
    return () => {
      live = false
      clearInterval(id)
    }
  }, [screen, src])

  const choose = async () => {
    setSrcErr(null)
    setBusy(true)
    setP(null)
    try {
      const s = await backend.chooseFile(t.chooseTitle)
      if (s) setSrc(s)
    } catch (e) {
      if (codeOf(e) !== 'cancelled') setSrcErr(codeOf(e))
    } finally {
      setBusy(false)
    }
  }
  const change = () => {
    backend.clearSource()
    setSrc(null)
    setDrive(null)
  }
  const openPicker = () => {
    // a drive the size of a disk is never picked for the user
    setPending(drive?.id ?? drives.find((d) => !small(d) && !big(d))?.id ?? null)
    setSheet('pick')
  }
  const need = src?.size ?? chosen?.size ?? 0
  const [sure, setSure] = useState(false) // ticked to erase a big drive
  const small = (d: Drive) => d.tooSmall || d.size < need
  const write = async () => {
    if (!drive) return
    setSheet(null)
    setP(null)
    setDrives([]) // listed again when back on the main screen
    setScreen('writing')
    try {
      // the latest image is fetched (or its saved copy checked) as the first step of writing
      if (!src) setSrc(await backend.download(want))
      setEjected((await backend.write(drive.id, isSet(preset) ? preset : null)).ejected)
      setScreen('done')
    } catch (e) {
      setFailure(codeOf(e))
      setScreen('failed')
    }
    setSheet(null)
  }
  const finish = () => {
    setDrive(null)
    setScreen('home')
  }

  let view: ReactNode
  if (screen === 'settings')
    view = <Settings initial={preset} onSave={(v) => { setPreset(v); setScreen('home') }} onCancel={() => setScreen('home')} />
  else if (screen === 'writing') view = <Writing p={p} drive={drive} onStop={() => setSheet('stop')} />
  else if (screen === 'done')
    view = (
      <Result ok title={t.doneTitle} sub={ejected ? t.doneSub : t.doneSubEject} more={<Next name={preset?.hostname} />}>
        <button className="pill" onClick={finish}>{t.done}</button>
      </Result>
    )
  else if (screen === 'failed')
    view = (
      <Result title={t.failTitle} sub={errText(failure)}>
        {/* the download failed (already tried three times) before anything was written: writing again needs no new confirmation */}
        {NET.includes(failure) && drive ? (
          <>
            <button className="pill line" onClick={finish}>{t.back}</button>
            <button className="pill" onClick={() => void write()}>{t.retry}</button>
          </>
        ) : (
          <button className="pill" onClick={finish}>{t.back}</button>
        )}
      </Result>
    )
  else
    view = (
      <Home
        latest={chosen} latestErr={latestErr} loading={loading} src={src} srcErr={srcErr} busy={busy} p={p} drive={drive}
        onSource={() => { loadOlder(); setSheet('source') }} onChoose={choose} onCancel={() => backend.cancel()}
        onRetry={loadLatest} onPick={openPicker} onWrite={() => { setSure(false); setSheet('confirm') }}
        preset={preset} onSettings={() => setScreen('settings')}
      />
    )

  return (
    <div className={`win ${onWindows ? 'windows' : ''}`}>
      <div className="tb">
        <div className="name">{I.logo}YesNAS</div>
      </div>
      <div className={`view ${screen === 'settings' ? 'full' : ''}`} key={screen === 'home' ? 'home' : screen}>{view}</div>
      {screen === 'home' && (
        <div className="ver">
          v{__APP_VERSION__}
          {update && (
            <a href={update.url} onClick={(e) => { e.preventDefault(); BrowserOpenURL(update.url) }}>
              {fill(t.newVersion, { v: update.version })}
            </a>
          )}
        </div>
      )}
      {sheet === 'source' && (
        <div className="scrim" onClick={(e) => e.target === e.currentTarget && setSheet(null)}>
          <div className="sheet pick src">
            <div className="srchead">
              <h3>{t.srcTitle}</h3>
              <button className="x" aria-label={t.cancel} onClick={() => setSheet(null)}>{I.x}</button>
            </div>
            <div className="list">
              {[...(latest ? [latest] : []), ...older].map((r, i) => {
                const on = src ? src.download && src.version === r.version : chosen?.version === r.version
                return (
                  <button key={r.version} className={`row ${on ? 'on' : ''}`}
                    onClick={() => {
                      // another release than the image already fetched (or a local file) is downloaded when writing
                      if (src && !(src.download && src.version === r.version)) { backend.clearSource(); setSrc(null) }
                      setWant(i === 0 ? '' : r.version)
                      setSheet(null)
                    }}>
                    <span className="ri big">{I.yesnas}</span>
                    <span className="n"><b>YesNAS {r.version}</b>
                      <span>{i === 0 ? t.latestRel : t.olderRel}{r.publishedAt ? ` · ${day(r.publishedAt)}` : ''}</span></span>
                    <span className="sz">{size(r.size)}</span>
                    <span className="ck">{on ? I.check : null}</span>
                  </button>
                )
              })}
              {!latest && <div className="row dim">{props404(latestErr, loading)}</div>}
            </div>
            <button className="row local" onClick={() => { setSheet(null); choose() }}>
              <span className="ri big">{I.folder}</span>
              <span className="n"><b>{t.orFile}</b></span>
              <span className="chev">{I.chev}</span>
            </button>
          </div>
        </div>
      )}
      {sheet === 'pick' && (
        <div className="scrim">
          <div className="sheet pick">
            <h3>{t.pickTitle}</h3>
            <p>{t.pickSub}</p>
            {drives.length === 0 ? (
              <div className="empty">
                <div className="tile pulse">{I.usbBig}</div>
                <div className="et">{t.plugIn}</div>
                <div className="es">{t.plugInSub}</div>
              </div>
            ) : (
              <div className="list">
                {drives.map((d) => {
                  const on = pending === d.id && !small(d)
                  return (
                    <button key={d.id} className={`row ${on ? 'on' : ''}`} disabled={small(d)} onClick={() => setPending(d.id)}>
                      <span className="ri">{d.bus === 'SD' ? I.sd : I.usbSmall}</span>
                      <span className="n"><b>{d.name}</b>{small(d) ? <span>{t.tooSmall}</span> : big(d) ? <span className="warn">{d.bus} · {t.bigTag}</span> : <span>{d.bus}</span>}</span>
                      <span className="sz">{size(d.size)}</span>
                      <span className="ck">{on ? I.check : null}</span>
                    </button>
                  )
                })}
              </div>
            )}
            <div className="btns foot">
              <button className="pill line" onClick={() => setSheet(null)}>{t.cancel}</button>
              <button
                className="pill"
                disabled={!drives.some((d) => d.id === pending && !small(d))}
                onClick={() => {
                  setDrive(drives.find((d) => d.id === pending) ?? null)
                  setSheet(null)
                }}
              >
                {t.select}
              </button>
            </div>
          </div>
        </div>
      )}
      {sheet === 'confirm' && drive && (
        <div className="scrim">
          <div className="sheet alert">
            <div className="ahead">
              <div className="warnmark">{I.warn}</div>
              <div>
                <h3>{t.eraseTitle}</h3>
                <p>{t.eraseSub}</p>
              </div>
            </div>
            <div className="drvrow">
              <span className="di">{drive.bus === 'SD' ? I.sd : I.usbMark}</span>
              <span><b>{drive.name}</b><span>{size(drive.size)} · {drive.bus}</span></span>
            </div>
            {big(drive) && (
              <label className="bigwarn">
                <input type="checkbox" checked={sure} onChange={(e) => setSure(e.target.checked)} />
                <span>{fill(t.bigWarn, { s: size(drive.size) })}</span>
              </label>
            )}
            {isSet(preset) && <div className="hint set">{fill(t.ps.willSet, { s: summary(preset) })}</div>}
            <div className="hint">{t.passwordNext}</div>
            <div className="btns">
              <button className="pill line" autoFocus onClick={() => setSheet(null)}>{t.cancel}</button>
              <button className="pill red" disabled={big(drive) && !sure} onClick={write}>{t.erase}</button>
            </div>
          </div>
        </div>
      )}
      {sheet === 'stop' && screen === 'writing' && (
        <div className="scrim">
          <div className="sheet alert">
            <div className="ahead">
              <div className="warnmark">{I.warn}</div>
              <div>
                <h3>{t.stopTitle}</h3>
                <p>{t.stopSub}</p>
              </div>
            </div>
            <div className="btns">
              <button className="pill line" autoFocus onClick={() => setSheet(null)}>{t.keep}</button>
              <button className="pill red" onClick={() => { backend.cancel(); setSheet(null) }}>{t.stop}</button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}

// what the image row says while nothing is known yet
function props404(err: string | null, loading: boolean) {
  return loading ? t.checkingLatest : errText(err ?? 'offline')
}

function Line(props: { icon: ReactNode; label: string; value?: ReactNode; sub?: ReactNode; onClick(): void; disabled?: boolean; accent?: boolean; on?: boolean }) {
  return (
    <button className={`hl ${props.accent ? 'accent' : ''} ${props.on ? 'on' : ''}`} disabled={props.disabled} onClick={props.onClick}>
      <span className="li">{props.icon}</span>
      <span className="ll">{props.label}</span>
      <span className="lv">
        <span className="lvv">{props.value}</span>
        {props.sub && <span className="lvs">{props.sub}</span>}
      </span>
      <span className="chev">{I.chev}</span>
    </button>
  )
}

function Home(props: {
  latest: Latest | null; latestErr: string | null; loading: boolean; src: Source | null; srcErr: string | null; busy: boolean
  p: Progress | null; drive: Drive | null; preset: Preset | null
  onSettings(): void; onSource(): void; onChoose(): void; onCancel(): void; onRetry(): void; onPick(): void; onWrite(): void
}) {
  const { latest, src, busy, p, drive } = props
  // a saved image stays usable when the release center can't be reached; only with nothing known is it an error
  const err = props.srcErr ?? (latest ? null : props.latestErr)
  const waiting = !src && !latest && !err && props.loading

  let value: ReactNode, sub: ReactNode = null
  if (busy) {
    // a local file is being checked
    const frac = p && p.total > 0 ? p.done / p.total : 0
    value = `${t.checking} ${Math.floor(frac * 100)}%`
    sub = <a onClick={(e) => { e.stopPropagation(); props.onCancel() }}>{t.cancel}</a>
  } else if (src) {
    value = src.download ? `YesNAS ${src.version}` : src.name
    sub = src.download || src.official ? null : <span className="warn">{t.unofficial}</span>
  } else if (waiting) {
    value = <span className="shim" style={{ width: 90 }} />
  } else if (latest) {
    value = `YesNAS ${latest.version}`
  } else {
    value = <span className="bad">{errText(err)}</span>
    sub = <a onClick={(e) => { e.stopPropagation(); props.onRetry() }}>{t.retry}</a>
  }
  const net = isSet(props.preset) ? props.preset : null
  const ready = !busy && !!drive && (!!src || !!latest)
  return (
    <div className="home">
      <div className="lines">
        <Line icon={src && !src.download && !src.official ? I.sys : I.yesnas} label={t.imageLbl} value={value} sub={sub} onClick={props.onSource} on />
        <Line icon={I.usb} label={t.driveLbl} value={drive ? drive.name : t.selectDrive} on={!!drive}
          sub={drive ? `${size(drive.size)} · ${drive.bus}` : null} onClick={props.onPick} />
        <Line icon={net ? I.tick : I.wifi} label={net ? t.ps.openSet : t.ps.open} accent={!net}
          value={net ? summary(net) : null} onClick={props.onSettings} />
      </div>
      <button className="go" disabled={!ready} onClick={props.onWrite}>{t.write}{I.arrow}</button>
    </div>
  )
}

function Writing({ p, drive, onStop }: { p: Progress | null; drive: Drive | null; onStop(): void }) {
  const phase = p?.phase
  const frac = p && p.total > 0 && phase !== 'eject' ? p.done / p.total : phase === 'eject' ? 1 : 0
  const status = phase === 'download' ? t.downloading : phase === 'check' || phase === 'hash' ? t.checking
    : phase === 'verify' ? t.verifying : phase === 'settings' ? t.ps.saving : phase === 'eject' ? t.ejecting : phase === 'write' ? t.writing : t.preparing
  const left = p && p.rate > 0 && phase !== 'eject' ? seconds((p.total - p.done) / p.rate) : ''
  return (
    <>
      {/* each step (write, then verify) starts its own number and bar, instead of the bar running back from 100% to 0 */}
      <div className="huge fresh" key={`n-${phase}`}>{Math.floor(frac * 100)}<small>%</small></div>
      <div className={`track ${phase ? '' : 'wait'}`} key={`b-${phase}`}><i style={{ width: `${frac * 100}%` }} /></div>
      <div className="status">{status}{drive ? ` · ${drive.name}` : ''}</div>
      <div className="meta">
        {p && phase !== 'eject'
          ? [`${size(p.done)} / ${size(p.total)}`, rate(p.rate), left && fill(t.left, { s: left })].filter(Boolean).join(' · ')
          : ' '}
      </div>
      {phase !== 'eject' && (
        <div className="bottom"><button className="txt" onClick={onStop}>{t.stop}</button></div>
      )}
    </>
  )
}

/** Failures while downloading the image, which happen before the drive is touched */
const NET = ['offline', 'download', 'checksum']

function Result({ ok, title, sub, more, children }: { ok?: boolean; title: string; sub: string; more?: ReactNode; children: ReactNode }) {
  return (
    <>
      <div className={`mark ${ok ? 'ok' : 'bad'}`}>{ok ? I.okBig : I.xBig}</div>
      <div className="title">{title}</div>
      <div className="sub">{sub}</div>
      {more}
      <div className="rbtns">{children}</div>
    </>
  )
}

const GO = 'go.yesnas.com'

// a link that opens in the browser
function Out({ url, label }: { url: string; label: string }) {
  return <a href={url} onClick={(e) => { e.preventDefault(); BrowserOpenURL(url) }}>{label}</a>
}

// what to do with the drive: the NAS's .local address (the name set for it, or yesnas), or go.yesnas.com, which finds it
// on networks where .local names don't work
function Next({ name }: { name?: string }) {
  const host = `${name || 'yesnas'}.local`
  const parts = t.doneOpen.split(/(\{link\}|\{go\})/)
  return (
    <div className="next">
      {t.doneNext}
      <br />
      {parts.map((p, i) => (p === '{link}' ? <Out key={i} url={`http://${host}`} label={host} /> : p === '{go}' ? <Out key={i} url={`https://${GO}`} label={GO} /> : p))}
    </div>
  )
}
