import { useState } from 'react'
import { saveSystem } from '../../../api/system'
import { DialogRow, NavRow, SettingsPanel } from '../../../components/Settings'
import { Input } from '../../../components/form'
import { Dialog } from '../../../components/overlay'
import { DialogActions, Toggle } from '../../../components/ui'
import { portError } from '../../../lib/net'
import type { Props } from './utils'
import { t } from '../../../lib/i18n'

/** Reopen the current page with the new protocol or port */
const reopen = (scheme: string, port: number) => setTimeout(() => location.replace(`${scheme}://${location.hostname}:${port}/${location.hash}`), 1000)

/** A port number box on the right of a dialog row */
export const PortInput = ({ value, onChange, invalid, label }: { value: string; onChange: (v: string) => void; invalid?: boolean; label: string }) => (
  <Input value={value} onChange={(e) => onChange(e.target.value.trim())} aria-label={label} inputMode="numeric" className="w-24 text-right font-mono" invalid={invalid} />
)

const warnNote = (s: string) => <p className="mt-3 text-xs leading-5 text-warn">{s}</p>
const note = (s: string) => <p className="mt-3 text-xs leading-5 text-sub">{s}</p>

export function Security({ s }: Props) {
  const [web, setWeb] = useState(false)
  const [ssh, setSsh] = useState(false)
  return (
    <SettingsPanel id="sys-security" title={t`Access & security`}>
      <NavRow
        title={t`YesNAS admin page`}
        desc={`HTTP ${s.web.http} · HTTPS ${s.web.https || t`Not running`}`}
        value={s.web.force ? t`HTTPS required` : t`HTTPS not required`}
        onClick={() => setWeb(true)}
      />
      <NavRow
        title="SSH"
        desc={s.ssh ? (s.sshKeys ? t`Port ${s.sshPort} · Key sign-in only` : t`Port ${s.sshPort} · Sign in with a system account`) : undefined}
        dot={s.ssh ? 'ok' : 'mute'}
        value={s.ssh ? t`Enabled@status` : t`Not enabled`}
        onClick={() => setSsh(true)}
      />
      <WebDialog s={s} open={web} onClose={() => setWeb(false)} />
      <SshDialog s={s} open={ssh} onClose={() => setSsh(false)} />
    </SettingsPanel>
  )
}

function WebDialog({ s, open, onClose }: Props & { open: boolean; onClose: () => void }) {
  const [http, setHttp] = useState('')
  const [https, setHttps] = useState('')
  const [force, setForce] = useState(false)
  const [last, setLast] = useState(false)
  if (open !== last) {
    setLast(open)
    if (open) (setHttp(String(s.web.http)), setHttps(String(s.web.https || 8443)), setForce(s.web.force))
  }
  const e1 = portError(http, [s.sshPort], 80)
  const e2 = portError(https, [s.sshPort, +http], 443)
  const same = +http === s.web.http && +https === s.web.https && force === s.web.force
  const save = async () => {
    if (!(await saveSystem('web', { ...s.web, http: +http, https: +https, force }, t`Admin page settings saved`))) return
    onClose()
    if (force && location.protocol === 'http:') return void reopen('https', +https)
    const tls = location.protocol === 'https:'
    const [was, now] = tls ? [s.web.https, +https] : [s.web.http, +http]
    if (was !== now && +location.port === was) reopen(tls ? 'https' : 'http', now)
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`YesNAS admin page`}
      footer={
        <DialogActions onCancel={onClose} disabled={!!(e1 || e2) || same} onClick={save}>
          {t`Save`}
        </DialogActions>
      }
    >
      <div>
        <DialogRow label={t`HTTP port`} error={e1}>
          <PortInput value={http} onChange={setHttp} invalid={!!e1} label={t`HTTP port`} />
        </DialogRow>
        <DialogRow label={t`HTTPS port`} error={e2}>
          <PortInput value={https} onChange={setHttps} invalid={!!e2} label={t`HTTPS port`} />
        </DialogRow>
        <DialogRow label={t`Require HTTPS`} desc={t`HTTP visits are redirected to a secure connection`}>
          <Toggle on={force} label={t`Require HTTPS`} onChange={setForce} />
        </DialogRow>
      </div>
      {force && !s.web.force
        ? warnNote(t`The certificate is self-signed, so the first time your browser will show a security warning. Just choose to continue. You'll need to sign in again afterward.`)
        : note(t`The page reopens on the new port automatically.`)}
    </Dialog>
  )
}

function SshDialog({ s, open, onClose }: Props & { open: boolean; onClose: () => void }) {
  const [on, setOn] = useState(false)
  const [port, setPort] = useState('')
  const [keys, setKeys] = useState(false)
  const [last, setLast] = useState(false)
  if (open !== last) {
    setLast(open)
    if (open) (setOn(s.ssh), setPort(String(s.sshPort)), setKeys(s.sshKeys))
  }
  const e = on ? portError(port, [s.web.http, s.web.https, s.ftp?.port ?? 21, 445, 139, 2049], 22) : ''
  const same = on === s.ssh && (!on || (+port === s.sshPort && keys === s.sshKeys))
  // one Save applies everything: SSH on or off, then the port, then key-only sign-in
  const save = async () => {
    if (!on) {
      if (await saveSystem('ssh', { on: false }, t`SSH turned off`, { ssh: false })) onClose()
      return
    }
    let ok = s.ssh || (await saveSystem('ssh', { on: true }, t`SSH on`, { ssh: true }))
    if (ok && +port !== s.sshPort) ok = await saveSystem('ssh-port', { port: +port }, t`SSH port changed to ${port}`)
    if (ok && keys !== s.sshKeys) ok = await saveSystem(keys ? 'ssh-keys' : 'ssh-pass', {}, keys ? t`SSH now allows only key sign-in` : t`SSH allows password sign-in again`, { sshKeys: keys })
    if (ok) onClose()
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`SSH settings`}
      footer={
        <DialogActions onCancel={onClose} disabled={!!e || same} onClick={save}>
          {t`Save`}
        </DialogActions>
      }
    >
      <div>
        <DialogRow label={t`Turn on SSH`}>
          <Toggle on={on} label={t`Turn on SSH`} onChange={setOn} />
        </DialogRow>
        <DialogRow label={t`Port`} error={e} off={!on}>
          <PortInput value={port} onChange={setPort} invalid={!!e} label={t`Port`} />
        </DialogRow>
        <DialogRow label={t`Key sign-in only`} off={!on}>
          <Toggle on={keys} label={t`Key sign-in only`} onChange={setKeys} disabled={!on} />
        </DialogRow>
      </div>
      {!on && s.ssh
        ? warnNote(t`You won't be able to sign in from the command line until you turn it back on here. Existing sessions aren't affected.`)
        : on && keys && !s.sshKeys
          ? warnNote(t`Accounts without an SSH key won't be able to sign in over SSH with a password. Existing sessions aren't affected.`)
          : on && !e && +port !== s.sshPort
            ? note(t`After saving, sign in with ssh -p ${port} username@${s.mdns || location.hostname}. Existing connections stay open.`)
            : note(t`The built-in terminal isn't affected`)}
    </Dialog>
  )
}
