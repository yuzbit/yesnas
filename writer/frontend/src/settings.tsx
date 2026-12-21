// First-boot settings: what YesNAS reads from config.ini on the drive's YesNAS volume when the NAS starts
// (see image/build-src/README.md). Every field is optional; an empty form leaves config.ini as the image has it.
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { backend, type WifiNet } from './backend'
import { codeOf, fill, t } from './i18n'
import { ipProblem, network, splitCidr } from './ipv4'

export interface Preset {
  hostname: string
  wired: { mode: 'dhcp' | 'static'; address: string; gateway: string; dns: string }
  wifi: { enabled: boolean; ssid: string; password: string; country: string; hidden: boolean }
}

// the Wi-Fi country from the system language's region, so channels match the local rules
function localCountry() {
  const m = /-([A-Z]{2})\b/i.exec(navigator.language || '')
  if (m) return m[1].toUpperCase()
  return (navigator.language || '').toLowerCase().startsWith('zh') ? 'CN' : 'US'
}


export function blankPreset(): Preset {
  return {
    hostname: '',
    wired: { mode: 'dhcp', address: '', gateway: '', dns: '' },
    wifi: { enabled: false, ssid: '', password: '', country: localCountry(), hidden: false },
  }
}

/** Whether the form sets anything at all. */
export function isSet(p: Preset | null): p is Preset {
  return !!p && (!!p.hostname || p.wired.mode === 'static' || p.wifi.enabled)
}

/** One line for the confirm sheet and the Write column: what will be preset. */
export function summary(p: Preset) {
  const parts: string[] = []
  if (p.hostname) parts.push(p.hostname)
  if (p.wired.mode === 'static') parts.push(p.wired.address)
  if (p.wifi.enabled) parts.push(`Wi‑Fi ${p.wifi.ssid}`)
  return parts.join(' · ')
}

const HOST = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/i

// what is wrong with one typed address, in words
function ipText(s: string) {
  const w = ipProblem(s)
  return w === 'parts' ? t.ps.ipParts : w === 'range' ? t.ps.ipRange : ''
}

/** The fixed address as saved: a missing prefix becomes /24, the usual home network. */
export function fullAddress(s: string) {
  return s && !s.includes('/') ? `${s}/24` : s
}

/** The problem with each field that has one, keyed by field. */
function problems(p: Preset) {
  const e: Record<string, string> = {}
  if (p.hostname && !HOST.test(p.hostname)) e.hostname = t.ps.badHost
  if (p.wired.mode === 'static') {
    const a = splitCidr(p.wired.address)
    const net = !ipText(a.ip) && a.prefix >= 8 && a.prefix <= 30 ? network(a.ip, a.prefix) : null
    if (!p.wired.address) e.address = t.ps.needIp
    else if (ipText(a.ip)) e.address = ipText(a.ip)
    else if (!net) e.address = t.ps.badPrefix
    else if (a.ip === net.base || a.ip === net.last) e.address = fill(t.ps.netEdge, { v: a.ip })
    if (p.wired.gateway) {
      if (ipText(p.wired.gateway)) e.gateway = ipText(p.wired.gateway)
      else if (net && p.wired.gateway === a.ip) e.gateway = t.ps.sameAsNas
      else if (net && !net.contains(p.wired.gateway)) e.gateway = fill(t.ps.otherNet, { v: `${net.base}/${a.prefix}` })
    }
    const bad = p.wired.dns.split(/[\s,]+/).filter(Boolean).find((d) => ipText(d))
    if (bad) e.dns = ipText(bad)
  }
  if (p.wifi.enabled) {
    if (!p.wifi.ssid.trim()) e.ssid = t.ps.needSsid
    if (p.wifi.password && (p.wifi.password.length < 8 || p.wifi.password.length > 63)) e.wpass = t.ps.badWpass
  }
  return e
}

export function Settings({ initial, onSave, onCancel }: { initial: Preset | null; onSave(p: Preset | null): void; onCancel(): void }) {
  const [p, setP] = useState<Preset>(initial ?? blankPreset())
  const [tried, setTried] = useState(false)
  const e = problems(p)
  const err = (k: string) => (tried ? e[k] : undefined)
  const set = (f: (q: Preset) => void) => setP((q) => { const n = structuredClone(q); f(n); return n })

  type Tab = 'wifi' | 'wired' | 'name'
  const [tab, setTab] = useState<Tab>('wifi')
  // where each problem is, so Save can open the tab that has one
  const where: Record<string, Tab> = { ssid: 'wifi', wpass: 'wifi', address: 'wired', gateway: 'wired', dns: 'wired', hostname: 'name' }
  // Save first checks a fixed address on the network; what it finds is shown once, and Save then means "save anyway"
  const [checking, setChecking] = useState(false)
  const [warn, setWarn] = useState<{ key: string; w: Record<string, string> }>({ key: '', w: {} })
  const key = `${fullAddress(p.wired.address)}|${p.wired.gateway}`
  const warnings = p.wired.mode === 'static' && warn.key === key ? warn.w : {}
  const save2 = async () => {
    const bad = Object.keys(e)
    if (bad.length) { setTried(true); setTab(where[bad[0]] ?? tab); return }
    const q = structuredClone(p)
    q.wired.address = fullAddress(q.wired.address)
    if (q.wired.mode === 'static' && warn.key !== key) {
      setChecking(true)
      const r = await backend.checkAddress(q.wired.address, q.wired.gateway).catch(() => null)
      setChecking(false)
      const w: Record<string, string> = {}
      const net = splitCidr(q.wired.address)
      if (r && !r.onNetwork) w.address = fill(t.ps.notChecked, { v: `${network(net.ip, net.prefix).base}/${net.prefix}` })
      else if (r?.mine) w.address = t.ps.isMine
      else if (r?.inUse) w.address = t.ps.inUse
      if (r?.onNetwork && r.routerSilent) w.gateway = t.ps.routerSilent
      if (Object.keys(w).length) { setWarn({ key, w }); setTab('wired'); return }
    }
    onSave(isSet(q) ? q : null)
  }
  // once the address is right, the router and DNS start as the network's first address, where routers usually are
  const fillRouter = () => set((q) => {
    const a = splitCidr(q.wired.address)
    if (ipProblem(a.ip) || !(a.prefix >= 8 && a.prefix <= 30)) return
    const first = network(a.ip, a.prefix).first
    if (!q.wired.gateway && first !== a.ip) q.wired.gateway = first
    if (!q.wired.dns && q.wired.gateway && !ipProblem(q.wired.gateway)) q.wired.dns = q.wired.gateway
  })
  const tabs: [Tab, string][] = [
    ['wifi', 'Wi‑Fi'],
    ['wired', t.ps.wired],
    ['name', t.ps.hostname],
  ]

  return (
    <div className="settings">
      {/* title and tabs on one line, so nothing moves as values change */}
      <div className="shead">
        <h3>{t.ps.title}</h3>
        <div className="tabs" role="tablist">
          {tabs.map(([k, label]) => (
            <button key={k} role="tab" aria-selected={tab === k} className={tab === k ? 'on' : ''} onClick={() => setTab(k)}>
              {label}
            </button>
          ))}
        </div>
      </div>
      <div className="sbody" key={tab}>
        {tab === 'wifi' && (
          <>
            <Field label={t.ps.useWifi}>
              <button className={`sw ${p.wifi.enabled ? 'on' : ''}`} role="switch" aria-checked={p.wifi.enabled} aria-label={t.ps.useWifi}
                onClick={() => set((q) => { q.wifi.enabled = !q.wifi.enabled })}><i /></button>
            </Field>
            <fieldset disabled={!p.wifi.enabled} className={p.wifi.enabled ? '' : 'off'}>
              <Field label={t.ps.ssid} error={err('ssid')}>
                <SsidBox value={p.wifi.ssid} active={p.wifi.enabled} onChange={(v) => set((q) => { q.wifi.ssid = v })} />
              </Field>
              <Field label={t.ps.wifiPass} error={err('wpass')}>
                <Secret value={p.wifi.password} placeholder={t.ps.wifiPassNote} onChange={(v) => set((q) => { q.wifi.password = v })} />
              </Field>
              <Field label="">
                <label className="check"><input type="checkbox" checked={p.wifi.hidden} onChange={(v) => set((q) => { q.wifi.hidden = v.target.checked })} />{t.ps.hidden}</label>
              </Field>
            </fieldset>
            <div className="plain">{t.ps.plain}</div>
          </>
        )}
        {tab === 'wired' && (
          <>
            <Field label={t.ps.address}>
              <Seg value={p.wired.mode} options={[['dhcp', t.ps.dhcp], ['static', t.ps.static]]} onChange={(m) => set((q) => { q.wired.mode = m })} />
            </Field>
            {/* only a fixed address has fields; with Automatic the router hands one out */}
            {p.wired.mode === 'static' ? (
              <fieldset>
                <Field label={t.ps.ipCidr} error={err('address')} warn={warnings.address}>
                  <input value={p.wired.address} placeholder={fill(t.ps.eg, { v: '192.168.1.50' })} spellCheck={false} onBlur={fillRouter} onChange={(v) => set((q) => { q.wired.address = v.target.value.trim() })} />
                </Field>
                <Field label={t.ps.gateway} error={err('gateway')} warn={warnings.gateway}>
                  <input value={p.wired.gateway} placeholder={fill(t.ps.eg, { v: '192.168.1.1' })} spellCheck={false} onChange={(v) => set((q) => { q.wired.gateway = v.target.value.trim() })} />
                </Field>
                <Field label="DNS" error={err('dns')}>
                  <input value={p.wired.dns} placeholder={fill(t.ps.eg, { v: '192.168.1.1' })} spellCheck={false} onChange={(v) => set((q) => { q.wired.dns = v.target.value })} />
                </Field>
              </fieldset>
            ) : (
              <div className="auto">{t.ps.autoNote}</div>
            )}
          </>
        )}
        {tab === 'name' && (
          <Field label={t.ps.hostname} error={err('hostname')} note={fill(t.ps.hostnameNote, { v: `${p.hostname || 'yesnas'}.local` })}>
            {/* only the name is typed; .local is how it is found on the network */}
            <div className="suffix">
              <input value={p.hostname} placeholder="yesnas" spellCheck={false} onChange={(v) => set((q) => { q.hostname = v.target.value.trim().toLowerCase() })} />
              <span>.local</span>
            </div>
          </Field>
        )}
      </div>
      <div className="sfoot">
        {isSet(initial) && <button className="txt clear" onClick={() => onSave(null)}>{t.ps.clear}</button>}
        <button className="pill line" onClick={onCancel}>{t.cancel}</button>
        <button className="pill" disabled={checking} onClick={save2}>{checking ? t.ps.checking : t.ps.save}</button>
      </div>
    </div>
  )
}

function Field({ label, error, warn, note, children }: { label: string; error?: string; warn?: string; note?: string; children: ReactNode }) {
  return (
    <div className={`fld ${error ? 'bad' : warn ? 'warned' : ''}`}>
      <label>{label}</label>
      <div className="fv">
        {children}
        {error ? <div className="fe">{error}</div> : warn ? <div className="fw">{warn}</div> : note ? <div className="fn">{note}</div> : null}
      </div>
    </div>
  )
}

function Seg<T extends string>({ value, options, onChange }: { value: T; options: [T, string][]; onChange(v: T): void }) {
  return (
    <div className="seg">
      {options.map(([v, l]) => <button key={v} className={v === value ? 'on' : ''} onClick={() => onChange(v)}>{l}</button>)}
    </div>
  )
}

function Secret({ value, placeholder, onChange }: { value: string; placeholder?: string; onChange(v: string): void }) {
  const [show, setShow] = useState(false)
  return (
    <div className="secret">
      <input type={show ? 'text' : 'password'} value={value} placeholder={placeholder} spellCheck={false} onChange={(v) => onChange(v.target.value)} />
      <button className="txt" onClick={() => setShow(!show)}>{show ? t.ps.hide : t.ps.show}</button>
    </div>
  )
}

// The network name: picked from the networks the Mac sees, or typed (a hidden network, or one out of range)
// The scan starts once Wi-Fi is switched on, since on a Mac the first one asks for Location access.
function SsidBox({ value, active, onChange }: { value: string; active: boolean; onChange(v: string): void }) {
  const [open, setOpen] = useState(false)
  const [nets, setNets] = useState<WifiNet[] | null>(null)
  const [why, setWhy] = useState('') // why there is no list: location, no_wifi
  const box = useRef<HTMLDivElement>(null)
  const [busy, setBusy] = useState(false) // a fresh scan is running
  // the networks seen last come first, at once; a fresh scan then replaces them
  const scan = () => {
    setWhy('')
    setBusy(true)
    backend.wifiNetworks(true).then((l) => { if (l.length) setNets((n) => n ?? l) }, () => {})
    backend.wifiNetworks(false).then(setNets, (e) => { setWhy(codeOf(e)); setNets((n) => n ?? []) })
      .finally(() => setBusy(false))
  }
  useEffect(() => { if (active && nets === null) scan() }, [active]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => {
    if (!open) return
    const close = (e: MouseEvent) => { if (!box.current?.contains(e.target as Node)) setOpen(false) }
    document.addEventListener('mousedown', close)
    return () => document.removeEventListener('mousedown', close)
  }, [open])
  // an empty box picks the network the Mac is on
  useEffect(() => {
    const cur = nets?.find((n) => n.current)
    if (cur && !value) onChange(cur.ssid)
  }, [nets]) // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <div className="combo" ref={box}>
      <input value={value} spellCheck={false} placeholder={t.ps.ssidHint} onFocus={() => setOpen(true)}
        onChange={(v) => { onChange(v.target.value); setOpen(true) }} />
      <button className="cbtn" aria-label={t.ps.pickNet} onClick={() => setOpen(!open)}>
        <svg width="10" height="10" viewBox="0 0 10 10"><path d="M2 3.5l3 3 3-3" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" /></svg>
      </button>
      {open && (
        <div className="menu">
          {nets === null && !active ? (
            <div className="mi dim">{t.ps.noNets}</div>
          ) : nets === null ? (
            <div className="mi dim"><span className="spin" />{t.ps.scanning}</div>
          ) : why === 'location' ? (
            <div className="mi dim wrap">
              <span>{t.ps.needLocation} <a onClick={() => backend.openLocationSettings()}>{t.ps.openSettings}</a></span>
            </div>
          ) : nets.length === 0 ? (
            <div className="mi dim">{why === 'no_wifi' ? t.ps.wifiOff : t.ps.noNets}</div>
          ) : (
            nets.map((n) => (
              <button key={n.ssid} className={`mi ${n.ssid === value ? 'on' : ''}`} onClick={() => { onChange(n.ssid); setOpen(false) }}>
                <Bars v={n.signal} />
                <span className="ms">{n.ssid}</span>
                {n.current && <span className="mc">{t.ps.thisMac}</span>}
                {n.secure && <svg className="lock" width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4"><rect x="5" y="11" width="14" height="10" rx="2" /><path d="M8 11V8a4 4 0 0 1 8 0v3" /></svg>}
              </button>
            ))
          )}
          <button className="mi rescan" disabled={busy} onClick={scan}>
            {busy && nets?.length ? <><span className="spin" />{t.ps.scanning}</> : t.ps.rescan}
          </button>
        </div>
      )}
    </div>
  )
}

function Bars({ v }: { v: number }) {
  const n = v > 75 ? 3 : v > 45 ? 2 : 1
  return (
    <svg className="bars" width="14" height="12" viewBox="0 0 14 12">
      {[0, 1, 2].map((i) => <rect key={i} x={i * 5} y={8 - i * 4} width="3.5" height={4 + i * 4} rx="1" opacity={i < n ? 1 : 0.25} fill="currentColor" />)}
    </svg>
  )
}
