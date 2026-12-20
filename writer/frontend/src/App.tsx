import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { BrowserOpenURL } from '../wailsjs/runtime/runtime'
import { backend, type Drive, type Latest, type LatestState, type Progress, type Source, type Update } from './backend'
import { errText, fill, t } from './i18n'
import * as I from './icons'

type Screen = 'home' | 'writing' | 'done' | 'failed'
type Sheet = null | 'pick' | 'confirm' | 'stop'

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

  const download = async () => {
    setSrcErr(null)
    setBusy(true)
    setP(null)
    try {
      setSrc(await backend.download())
    } catch (e) {
      if (String(e) !== 'cancelled') setSrcErr(String(e))
    } finally {
      setBusy(false)
    }
  }
  const choose = async () => {
    setSrcErr(null)
    setBusy(true)
    setP(null)
    try {
      const s = await backend.chooseFile(t.chooseTitle)
      if (s) setSrc(s)
    } catch (e) {
      if (String(e) !== 'cancelled') setSrcErr(String(e))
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
    setPending(drive?.id ?? drives.find((d) => !d.tooSmall)?.id ?? null)
    setSheet('pick')
  }
  const write = async () => {
    if (!drive) return
    setSheet(null)
    setP(null)
    setDrives([]) // listed again when back on the main screen
    setScreen('writing')
    try {
      setEjected((await backend.write(drive.id)).ejected)
      setScreen('done')
    } catch (e) {
      setFailure(String(e))
      setScreen('failed')
    }
    setSheet(null)
  }
  const finish = () => {
    setDrive(null)
    setScreen('home')
  }

  let view: ReactNode
  if (screen === 'writing') view = <Writing p={p} drive={drive} onStop={() => setSheet('stop')} />
  else if (screen === 'done')
    view = (
      <Result ok title={t.doneTitle} sub={ejected ? t.doneSub : t.doneSubEject} more={<Next />}>
        <button className="pill" onClick={finish}>{t.done}</button>
      </Result>
    )
  else if (screen === 'failed')
    view = (
      <Result title={t.failTitle} sub={errText(failure)}>
        <button className="pill" onClick={finish}>{t.back}</button>
      </Result>
    )
  else
    view = (
      <Home
        latest={latest} latestErr={latestErr} loading={loading} src={src} srcErr={srcErr} busy={busy} p={p} drive={drive}
        onDownload={download} onChoose={choose} onCancel={() => backend.cancel()} onChange={change}
        onRetry={loadLatest} onPick={openPicker} onWrite={() => setSheet('confirm')}
      />
    )

  return (
    <div className="win">
      <div className="tb">
        <div className="name">{I.logo}YesNAS</div>
      </div>
      <div className="view" key={screen === 'home' ? 'home' : screen}>{view}</div>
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
                  const on = pending === d.id && !d.tooSmall
                  return (
                    <button key={d.id} className={`row ${on ? 'on' : ''}`} disabled={d.tooSmall} onClick={() => setPending(d.id)}>
                      <span className="ri">{d.bus === 'SD' ? I.sd : I.usbSmall}</span>
                      <span className="n"><b>{d.name}</b><span>{d.tooSmall ? t.tooSmall : d.bus}</span></span>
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
                disabled={!drives.some((d) => d.id === pending && !d.tooSmall)}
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
            <div className="hint">{t.passwordNext}</div>
            <div className="btns">
              <button className="pill line" autoFocus onClick={() => setSheet(null)}>{t.cancel}</button>
              <button className="pill red" onClick={write}>{t.erase}</button>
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

function Ring({ v }: { v: number }) {
  const r = 37.5
  const c = 2 * Math.PI * r
  return (
    <svg className="ring" width="78" height="78">
      <circle cx="39" cy="39" r={r} fill="none" stroke="var(--ink)" strokeWidth="1.5" strokeLinecap="round"
        strokeDasharray={c} strokeDashoffset={c * (1 - v)} style={{ transition: 'stroke-dashoffset .2s linear' }} />
    </svg>
  )
}

function Col(props: { state: '' | 'cur' | 'done'; icon: ReactNode; extra?: ReactNode; label: string; children: ReactNode }) {
  return (
    <div className={`col ${props.state}`}>
      <div className="icon">
        {props.icon}
        {props.extra}
        {props.state === 'done' && <span className="tick">{I.tick}</span>}
      </div>
      <div className="lbl">{props.label}</div>
      {props.children}
    </div>
  )
}

function Home(props: {
  latest: Latest | null; latestErr: string | null; loading: boolean; src: Source | null; srcErr: string | null; busy: boolean
  p: Progress | null; drive: Drive | null
  onDownload(): void; onChoose(): void; onCancel(): void; onChange(): void; onRetry(): void; onPick(): void; onWrite(): void
}) {
  const { latest, src, busy, p, drive } = props
  const frac = p && p.total > 0 ? p.done / p.total : 0
  let c1: ReactNode
  if (busy) {
    const what = p?.phase === 'download' ? t.downloading : t.checking
    c1 = (
      <Col state="cur" icon={I.sys} extra={<Ring v={frac} />} label={t.system}>
        <div className="val">{Math.floor(frac * 100)}%</div>
        <div className="cap">{[what, rate(p?.rate ?? 0)].filter(Boolean).join(' · ')}</div>
        <div className="act"><button className="txt" onClick={props.onCancel}>{t.cancel}</button></div>
      </Col>
    )
  } else if (src) {
    c1 = (
      <Col state="done" icon={I.sys} label={t.system}>
        <div className="val" title={src.name}>{src.download ? `YesNAS ${src.version}` : src.name}</div>
        {src.download ? <div className="cap ok">{t.verified}</div>
          : src.official ? <div className="cap ok">{fill(t.official, { v: src.version })}</div>
          : <div className="cap warn">{t.unofficial}</div>}
        <div className="act"><button className="txt" onClick={props.onChange}>{t.change}</button></div>
      </Col>
    )
  } else {
    // a saved image stays usable when the release center can't be reached; only with nothing known is it an error
    const latestErr = latest ? null : props.latestErr
    const err = props.srcErr ?? latestErr
    const waiting = !latest && !latestErr && props.loading
    c1 = (
      <Col state="cur" icon={I.sys} label={t.system}>
        {waiting ? (
          <>
            <div className="val"><span className="shim" style={{ width: 118 }} /></div>
            <div className="cap"><span className="shim small" style={{ width: 58 }} /></div>
          </>
        ) : (
          <>
            <div className="val">{latest ? `YesNAS ${latest.version}` : 'YesNAS'}</div>
            {err ? <div className="cap bad">{errText(err)}</div> : <div className="cap">{latest ? size(latest.size) : ' '}</div>}
          </>
        )}
        <div className="act">
          {err ? (
            <button className="pill" onClick={latestErr && !props.srcErr ? props.onRetry : props.onDownload}>{t.retry}</button>
          ) : (
            <button className="pill" disabled={!latest} onClick={props.onDownload}>
              {/* the label stays (hidden) under the spinner so the button keeps its width */}
              {waiting ? <><span className="hide">{t.download}</span><span className="spin abs" /></> : t.download}
            </button>
          )}
          <button className="txt" onClick={props.onChoose}>{t.orFile}</button>
        </div>
      </Col>
    )
  }
  const srcDone = !!src && !busy
  const ready = srcDone && !!drive
  return (
    <div className="trio">
      <div className={`link-line l1 ${srcDone ? 'on' : ''}`}><i /></div>
      <div className={`link-line l2 ${ready ? 'on' : ''}`}><i /></div>
      {c1}
      {drive && srcDone ? (
        <Col state="done" icon={I.usb} label={t.drive}>
          <div className="val">{drive.name}</div>
          <div className="cap">{size(drive.size)} · {drive.bus}</div>
          <div className="act"><button className="txt" onClick={props.onPick}>{t.change}</button></div>
        </Col>
      ) : (
        <Col state={srcDone ? 'cur' : ''} icon={I.usb} label={t.drive}>
          <div className="val dim">—</div>
          <div className="cap" />
          <div className="act"><button className="pill" disabled={!srcDone} onClick={props.onPick}>{t.selectDrive}</button></div>
        </Col>
      )}
      <Col state={ready ? 'cur' : ''} icon={I.bolt} label={t.write}>
        <div className={`val ${ready ? '' : 'dim'}`}>{ready ? t.ready : '—'}</div>
        <div className="cap" />
        <div className="act"><button className="pill" disabled={!ready} onClick={props.onWrite}>{t.write}</button></div>
      </Col>
    </div>
  )
}

function Writing({ p, drive, onStop }: { p: Progress | null; drive: Drive | null; onStop(): void }) {
  const phase = p?.phase
  const frac = p && p.total > 0 && phase !== 'eject' ? p.done / p.total : phase === 'eject' ? 1 : 0
  const status = phase === 'verify' ? t.verifying : phase === 'eject' ? t.ejecting : phase === 'write' ? t.writing : t.preparing
  const left = p && p.rate > 0 && phase !== 'eject' ? seconds((p.total - p.done) / p.rate) : ''
  return (
    <>
      <div className="huge">{Math.floor(frac * 100)}<small>%</small></div>
      <div className={`track ${phase ? '' : 'wait'}`}><i style={{ width: `${frac * 100}%` }} /></div>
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

// what to do with the drive, with yesnas.local opening in the browser
function Next() {
  const [before, after] = t.doneOpen.split('{link}')
  return (
    <div className="next">
      {t.doneNext}
      <br />
      {before}
      <a href="http://yesnas.local" onClick={(e) => { e.preventDefault(); BrowserOpenURL('http://yesnas.local') }}>yesnas.local</a>
      {after}
    </div>
  )
}
