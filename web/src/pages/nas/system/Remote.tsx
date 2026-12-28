import { useState, type ReactNode } from 'react'
import { DDNS_PROVIDERS, loadRemote, remote, saveRemote, type Ddns, type Remote as State } from '../../../api/remote'
import { Field, Input, Select } from '../../../components/form'
import { Icon } from '../../../components/Icon'
import { ICON } from '../../../components/icons'
import { Dialog } from '../../../components/overlay'
import { Qr } from '../../../components/Qr'
import { DialogRow, NavRow, SettingsPanel } from '../../../components/Settings'
import { Button, DialogActions, Spinner, Toggle, Knock } from '../../../components/ui'
import { usePoll } from '../../../lib/hooks'
import { confirm } from '../../../lib/confirm'
import { copyText } from '../../../lib/copy'
import { useStore } from '../../../lib/store'
import { toast } from '../../../lib/toast'
import { PortEditor, useOpenPorts, type Entry } from './Outside'
import { setOutside } from '../../../api/security'
import { day, type Props } from './utils'
import { t } from '../../../lib/i18n'

const bad = (s: string) => <span className="text-red-300">{s}</span>
const addr = (s: string) => <span className="font-mono">{s}</span>

const ACT = { my: t`Couldn't change go.yesnas.com`, tunnel: t`Couldn't set up Tailscale`, logout: t`Couldn't sign out`, upnp: t`Couldn't set up UPnP`, cert: t`Couldn't get a certificate` }

async function act(action: 'my' | 'tunnel' | 'logout' | 'upnp' | 'cert', body: object) {
  const err = await saveRemote(action, body)
  if (err) toast.error(ACT[action], { desc: err })
}

function tunnelDesc({ state, error }: State['tunnel']) {
  if (state === 'login') return t`Not signed in. Use the same account on your phone`
  if (state === 'approve') return t`Approve this device in the Tailscale admin console`
  if (state === 'error') return bad(error)
  return state === 'starting' ? t`Connecting…` : t`Access from the internet through an encrypted tunnel. No public IP needed`
}

/** The first request requires agreeing to the terms of service */
async function askCert(domain: string, again = false) {
  const ok =
    again ||
    (await confirm({
      title: t`Get an HTTPS certificate?`,
      desc: t`With a certificate, browsers won't show a security warning. Let's Encrypt issues it for free. By continuing, you agree to its terms of service (letsencrypt.org/repository). ${domain} will appear in public certificate logs. It renews automatically before it expires.`,
      confirmText: t`Agree and continue`,
    }))
  if (ok) await act('cert', {})
}

/** go.yesnas.com: one link that finds this NAS; it belongs with the local network, since from outside it needs DDNS or Tailscale */
export function FinderRow() {
  const r = useStore(remote)
  const [open, setOpen] = useState(false)
  if (!r) return null
  return (
    <>
      <NavRow
        title="go.yesnas.com"
        desc={r.my.on && r.my.error ? bad(r.my.error) : undefined}
        dot={!r.my.on ? 'mute' : r.my.error ? 'bad' : 'ok'}
        value={r.my.on ? t`Enabled@status` : t`Not enabled`}
        onClick={() => setOpen(true)}
      />
      <FinderDialog open={open} now={r.my.on} onClose={() => setOpen(false)} />
    </>
  )
}

function FinderDialog({ open, now, onClose }: { open: boolean; now: boolean; onClose: () => void }) {
  const [on, setOn] = useState(now)
  const [last, setLast] = useState(false)
  if (open !== last) {
    setLast(open)
    if (open) setOn(now)
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title="go.yesnas.com"
      footer={
        <DialogActions onCancel={onClose} disabled={on === now} onClick={async () => (await act('my', { on }), onClose())}>
          {t`Save`}
        </DialogActions>
      }
    >
      <div>
        <DialogRow label={t`Turn on go.yesnas.com`} desc={t`Use one link to access this NAS. Shares its name and network addresses.`}>
          <Toggle on={on} label="go.yesnas.com" onChange={setOn} />
        </DialogRow>
        {now && (
          <DialogRow label={t`Address`} desc={addr('https://go.yesnas.com')}>
            <Button size="sm" variant="ghost" icon={ICON.copy} onClick={() => copyText('https://go.yesnas.com', t`Address copied`)}>
              {t`Copy`}
            </Button>
          </DialogRow>
        )}
      </div>
      <p className="mt-3 text-xs leading-5 text-sub">{t`For remote access, set up DDNS or Tailscale, then sign in once through it on the local network. Other VPNs or proxies may interfere.`}</p>
    </Dialog>
  )
}

/** Tailscale's own mark: nine dots, a T of them bright */
const Mark = () => (
  <svg viewBox="0 0 20 20" className="size-5 shrink-0" fill="currentColor" aria-hidden="true">
    {[3, 10, 17].flatMap((y) => [3, 10, 17].map((x) => <circle key={`${x} ${y}`} cx={x} cy={y} r="2.3" opacity={y === 10 || (y === 17 && x === 10) ? 1 : 0.35} />))}
  </svg>
)

/** Everything in one place: turning it on, signing in, and the address once it is connected */
function TailscaleDialog({ open, tn, onClose }: { open: boolean; tn: State['tunnel']; onClose: () => void }) {
  const [want, setWant] = useState<boolean | null>(null) // while the NAS is switching
  const on = want ?? tn.on
  const turn = async (next: boolean) => {
    // This page itself may have come through the tunnel
    if (!next && tn.url && new URL(tn.url).hostname === location.hostname) {
      const ok = await confirm({
        title: t`Turn off Tailscale?`,
        desc: t`You're connected through Tailscale right now, so this page will stop working. Turn it back on from your local network.`,
        confirmText: t`Turn off`,
        danger: true,
      })
      if (!ok) return
    }
    setWant(next)
    await act('tunnel', { on: next })
    setWant(null)
  }
  const logout = async () => {
    const ok = await confirm({
      title: t`Sign out of Tailscale?`,
      desc: t`You won't be able to reach this NAS from the internet, and devices connected through Tailscale will disconnect. To sign in again, open this page on your local network. The address may change after you sign in again.`,
      confirmText: t`Sign out`,
      danger: true,
    })
    if (ok) await act('logout', {})
  }
  const login = tn.state === 'login'
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={
        <span className="flex items-center gap-3">
          <Mark />
          Tailscale
        </span>
      }
    >
      <div>
        <DialogRow label={t`Turn on Tailscale`} desc={t`Access from the internet through an encrypted tunnel. No public IP needed`}>
          <Toggle on={on} label="Tailscale" disabled={want !== null} onChange={(v) => void turn(v)} />
        </DialogRow>
        {on && !tn.auth && tn.state !== 'on' && (
          <div role="status" className="flex min-h-48 items-center justify-center gap-2.5 px-4 text-center text-[13px] text-sub">
            {tn.state === 'error' ? (
              bad(tn.error)
            ) : (
              <>
                <Spinner />
                {t`Connecting…`}
              </>
            )}
          </div>
        )}
        {on && !!tn.auth && (
          <div className="pt-5 pb-1">
            <p className="text-[15px] font-medium">{login ? t`Sign in to Tailscale` : t`Approve this device`}</p>
            <p className="mt-1 text-[13px] leading-relaxed text-sub">{login ? t`Choose either way. This window updates once you've signed in.` : tunnelDesc(tn)}</p>
            <div className="mt-5 flex items-center">
              {/* phones show no code: they can't scan their own screen */}
              {login && tn.auth.length <= 106 && (
                <div className="mr-5 flex shrink-0 flex-col items-center border-r border-edge pr-5 max-sm:hidden">
                  <div className="rounded-lg bg-white p-2">
                    <Qr text={tn.auth} className="size-28" />
                  </div>
                  <div className="mt-2.5 flex items-center gap-1.5 text-xs">
                    <Icon d={ICON.scan} size={13} stroke={2} />
                    {t`Scan with your phone`}
                  </div>
                </div>
              )}
              <div className="min-w-0 flex-1">
                <Button variant="accent" icon={ICON.external} className="w-full" onClick={() => window.open(tn.auth, '_blank', 'noopener')}>
                  {login ? t`Sign in with browser` : t`Approve`}
                </Button>
                {login && (
                  <>
                    <Button icon={ICON.copy} className="mt-2 w-full border-dash!" onClick={() => copyText(tn.auth, t`Link copied`)}>
                      {t`Copy sign-in link`}
                    </Button>
                    <p className="mt-2.5 text-xs leading-relaxed text-sub">{t`You can also open the link on another device to sign in.`}</p>
                  </>
                )}
              </div>
            </div>
            <div role="status" className="mt-5 flex items-center gap-2 text-[13px] text-sub">
              <Spinner size={14} className="text-accent" />
              {t`Waiting for approval…`}
            </div>
          </div>
        )}
        {on && tn.state === 'on' && (
          <DialogRow label={t`Address`} desc={addr(tn.url)}>
            <Button size="sm" variant="ghost" icon={ICON.copy} onClick={() => copyText(tn.url, t`Address copied`)}>
              {t`Copy`}
            </Button>
          </DialogRow>
        )}
        {on && !!tn.user && (
          <DialogRow label={t`Account`} desc={tn.user}>
            <Button size="sm" variant="ghost" onClick={() => void logout()}>
              {t`Sign out`}
            </Button>
          </DialogRow>
        )}
      </div>
    </Dialog>
  )
}

function PortMapDialog({ open, onClose, upnp, status, onUpnp }: { open: boolean; onClose: () => void; upnp: boolean; status: ReactNode; onUpnp: (on: boolean) => Promise<void> }) {
  const { entries, choices } = useOpenPorts()
  const [list, setList] = useState<Entry[]>([])
  const [on, setOn] = useState(false)
  const [last, setLast] = useState(false)
  if (open !== last) {
    setLast(open)
    if (open) (setList(entries), setOn(upnp))
  }
  const key = (l: Entry[]) =>
    l
      .map((e) => `${e.admin ? 'a' : ''}${e.port}${e.tcp ? 't' : ''}${e.udp ? 'u' : ''}`)
      .sort()
      .join()
  const moved = key(list) !== key(entries)
  const save = async () => {
    if (moved) {
      const own = list.filter((e) => !e.admin)
      const ports = [...new Set(own.map((e) => e.port))].sort((a, b) => a - b)
      if (
        !(await setOutside(
          ports,
          list.some((e) => e.admin),
          own.filter((e) => e.udp).map((e) => e.port),
          own.filter((e) => !e.tcp).map((e) => e.port),
        ))
      )
        return
    }
    onClose()
    if (on !== upnp) await onUpnp(on)
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="md"
      title={t`Port mapping`}
      footer={
        <DialogActions onCancel={onClose} disabled={!moved && on === upnp} onClick={save}>
          {t`Save`}
        </DialogActions>
      }
    >
      <div>
        <DialogRow label={t`UPnP port mapping`} desc={status}>
          <Toggle on={on} label={t`UPnP port mapping`} onChange={setOn} />
        </DialogRow>
      </div>
      <div className="mt-4 mb-2 text-xs text-sub">{t`Ports open to the internet`}</div>
      <PortEditor list={list} setList={setList} choices={choices} />
    </Dialog>
  )
}

export function Remote({ s }: Props) {
  const r = useStore(remote)
  const [ddns, setDdns] = useState(false)
  const [ts, setTs] = useState(false)
  const [map, setMap] = useState(false)
  const [asking, setAsking] = useState(false) // waiting for the router to open the port
  const open = useOpenPorts().list
  // Check more often while it is changing
  const busy =
    !!r &&
    ((r.my.on && !r.my.ready && !r.my.error) ||
      (r.tunnel.on && r.tunnel.state !== 'on') ||
      r.cert.busy ||
      (r.ddns.enabled && !r.ddns.at) ||
      (r.upnp.on && !r.upnp.port && !r.upnp.extra?.length && !r.upnp.error && !r.upnp.failed && open.length > 0))
  usePoll(loadRemote, busy ? 2000 : 30_000)

  const tn = r?.tunnel
  const d = r?.ddns
  const site = d?.enabled ? `https://${d.domain}${s.web.https === 443 ? '' : `:${s.web.https}`}` : ''
  const upnp = async (on: boolean) => {
    setAsking(on)
    await act('upnp', { on })
    setAsking(false)
  }
  const c = r?.cert
  const u = r?.upnp
  const upnpStatus =
    u?.on && u.error ? (
      bad(u.error)
    ) : u?.on && (u.port || u.extra?.length) ? (
      <>
        <span title={[u.port, ...(u.extra ?? [])].filter((p) => p > 0).join(t`, `)}>{t`${[u.port, ...(u.extra ?? [])].filter((p) => p > 0).length} ports mapped`}</span>
        {r?.wan.ip && !r.wan.public ? t`, but there's no public IP, so the internet can't reach it` : ''}
        {u.failed && bad(t`; couldn't open: ${u.failed}`)}
      </>
    ) : (
      t`Automatically open the ports below on your router`
    )

  return (
    <SettingsPanel
      id="sys-remote"
      title={t`Remote access`}
      actions={
        r?.wan.ip && (
          <span className="text-[13px] text-sub">
            {r.wan.public ? (
              <>
                {t`Public IP`} <span className="ml-1 font-mono text-ink-2">{r.wan.ip}</span>
              </>
            ) : (
              t`No public IP (carrier NAT)`
            )}
          </span>
        )
      }
    >
      <NavRow
        title="Tailscale"
        desc={tn?.on ? (tn.state === 'on' ? addr(tn.url) : tunnelDesc(tn)) : undefined}
        dot={!tn?.on ? 'mute' : tn.state === 'on' ? 'ok' : tn.state === 'error' ? 'bad' : tn.state === 'starting' ? 'mute' : 'warn'}
        value={!tn ? '' : !tn.on ? t`Not enabled` : tn.state === 'on' ? t`Enabled@status` : tn.state === 'starting' ? t`Connecting…` : t`Action needed`}
        onClick={tn && (() => setTs(true))}
      />
      <NavRow
        title="DDNS"
        desc={d?.enabled ? (d.error ? bad(d.error) : addr(site)) : undefined}
        dot={!d?.enabled ? 'mute' : d.error ? 'bad' : 'ok'}
        value={d?.enabled ? t`Enabled@status` : t`Not configured@status`}
        onClick={d && (() => setDdns(true))}
      />
      {d?.enabled && c && (
        <NavRow
          title={t`HTTPS certificate`}
          desc={
            c.error ? bad(c.error) : c.busy ? t`Requesting. This takes a few minutes…` : c.ends ? t`Let's Encrypt · Renews automatically` : t`No certificate yet. Browsers will show a security warning`
          }
          value={c.ends > 0 && !c.busy ? t`Expires ${day(c.ends)}` : c.busy ? undefined : c.error ? t`Try again` : t`Get certificate`}
          onClick={c.busy || (c.ends > 0 && !c.error) ? undefined : () => void askCert(d.domain, !!c.ends)}
        />
      )}
      <NavRow
        id="sys-ports"
        title={t`Port mapping`}
        desc={u?.on && u.error ? bad(u.error) : open.map((p) => `${p.name} ${p.port}`).join(' · ') || t`No ports allowed yet`}
        dot={u?.on ? (u.error ? 'bad' : 'ok') : undefined}
        value={asking ? <Knock className="w-11 justify-center" label={t`Opening ports on the router…`} /> : u?.on ? t`UPnP on` : t`UPnP off`}
        onClick={() => setMap(true)}
      />
      {tn && <TailscaleDialog open={ts} tn={tn} onClose={() => setTs(false)} />}
      {d && <DdnsDialog open={ddns} now={d} onClose={() => setDdns(false)} />}
      <PortMapDialog open={map} onClose={() => setMap(false)} upnp={!!u?.on} status={upnpStatus} onUpnp={upnp} />
    </SettingsPanel>
  )
}

function DdnsDialog({ open, now, onClose }: { open: boolean; now: State['ddns']; onClose: () => void }) {
  const start = (): Ddns => ({ enabled: now.enabled || !now.saved, provider: now.provider, domain: now.domain, key: '' })
  const [d, setD] = useState(start)
  const [tried, setTried] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [last, setLast] = useState(open)
  if (open !== last) {
    setLast(open)
    if (open) (setD(start()), setTried(false), setError(''))
  }
  const p = DDNS_PROVIDERS.find((x) => x.id === d.provider) ?? DDNS_PROVIDERS[0]
  const kept = now.saved && d.provider === now.provider
  const duck = d.provider === 'duckdns'
  const domainErr = !/^([\w-]+\.)+[a-z][\w-]*$/i.test(d.domain)
    ? t`Enter a full domain, like nas.example.com`
    : duck && !/\.duckdns\.org$/i.test(d.domain)
      ? t`The domain must end with .duckdns.org`
      : ''
  const keyErr = !kept && !d.key ? t`Required the first time` : ''
  const save = async () => {
    setTried(true)
    if (d.enabled && (domainErr || keyErr)) return
    setSaving(true)
    const err = await saveRemote('ddns', d, d.enabled ? t`DDNS turned on` : t`DDNS turned off`)
    setSaving(false)
    setError(err)
    if (err) return
    onClose()
    // After adding the domain, go on to request the certificate
    const c = remote.get()?.cert
    if (d.enabled && c && !c.ends && !c.busy) await askCert(d.domain)
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title="DDNS"
      desc={t`Updates your domain automatically when your public IP changes.`}
      footer={
        <DialogActions onCancel={onClose} disabled={saving} onClick={save}>
          {saving ? t`Checking…` : t`Save`}
        </DialogActions>
      }
    >
      <div className="space-y-5">
        <div className="-mt-2">
          <DialogRow label={t`Turn on DDNS`}>
            <Toggle on={d.enabled} label={t`Turn on DDNS`} onChange={(enabled) => setD({ ...d, enabled })} />
          </DialogRow>
        </div>
        <div className={d.enabled ? 'space-y-5' : 'pointer-events-none space-y-5 opacity-45'}>
          <Field label={t`Provider`}>
            {(id) => <Select id={id} value={d.provider} onChange={(provider) => setD({ ...d, provider, key: '' })} options={DDNS_PROVIDERS.map((x) => ({ id: x.id, name: x.name }))} />}
          </Field>
          <Field label={t`Domain`} error={tried && domainErr}>
            {(id) => (
              <Input
                id={id}
                value={d.domain}
                onChange={(e) => setD({ ...d, domain: e.target.value.trim() })}
                placeholder={duck ? 'nas.duckdns.org' : 'nas.example.com'}
                className="font-mono"
                invalid={tried && !!domainErr}
                spellCheck={false}
                autoCapitalize="none"
              />
            )}
          </Field>
          <Field label={p.field} hint={kept ? t`Leave blank to keep the current key` : p.hint} error={(tried && keyErr) || error}>
            {(id) => <Input id={id} type="password" value={d.key} onChange={(e) => setD({ ...d, key: e.target.value })} autoComplete="new-password" invalid={(tried && !!keyErr) || !!error} />}
          </Field>
        </div>
      </div>
    </Dialog>
  )
}
