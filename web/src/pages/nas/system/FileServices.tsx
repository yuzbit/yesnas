import { useState } from 'react'
import { sharing } from '../../../api/sharing'
import { saveSystem, system, type System } from '../../../api/system'
import { Input } from '../../../components/form'
import { Dialog } from '../../../components/overlay'
import { DialogRow, NavRow, SettingsPanel } from '../../../components/Settings'
import { portError } from '../../../lib/net'
import { DialogActions, Toggle } from '../../../components/ui'
import { useStore } from '../../../lib/store'
import { ServiceDialog, type ServiceId } from '../ServiceDialog'
import { PortInput } from './Security'
import { t } from '../../../lib/i18n'

const SERVICES: { id: ServiceId; name: string; desc: string }[] = [
  { id: 'smb', name: 'SMB', desc: t`Access shared folders from Windows, Mac and phones` },
  { id: 'nfs', name: 'NFS', desc: t`Mount shared folders from Linux and other NAS devices` },
]

const state = (on: boolean) => ({ dot: on ? ('ok' as const) : ('mute' as const), value: on ? t`Enabled@status` : t`Not enabled` })

/** File services: each row opens its settings; addresses are under "General" */
export function FileServices() {
  const s = useStore(sharing)
  const [open, setOpen] = useState<ServiceId | null>(null)
  const [ftp, setFtp] = useState(false)
  const sys = useStore(system)
  const f = sys?.ftp
  if (!s) return null
  const noNfs = s.service.nfs && !s.shares.some((x) => x.proto.includes('NFS') && x.path)
  return (
    <SettingsPanel title={t`File services`}>
      {SERVICES.map((x) => (
        <NavRow
          key={x.id}
          title={x.name}
          desc={x.id === 'nfs' && noNfs ? t`No shares use NFS yet. Edit a shared folder and select NFS under Protocols.` : x.desc}
          {...state(s.service[x.id])}
          onClick={() => setOpen(x.id)}
        />
      ))}
      {f?.installed && (
        <NavRow id="row-ftp" title="FTP" desc={f.on ? t`Unencrypted, local network only` : t`File transfer for older devices and apps. Unencrypted`} {...state(f.on)} onClick={() => setFtp(true)} />
      )}
      <ServiceDialog s={s} id={open} onClose={() => setOpen(null)} />
      {sys && <FtpDialog s={sys} open={ftp} onClose={() => setFtp(false)} />}
    </SettingsPanel>
  )
}

function FtpDialog({ s, open, onClose }: { s: System; open: boolean; onClose: () => void }) {
  const [on, setOn] = useState(false)
  const [port, setPort] = useState('')
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [last, setLast] = useState(false)
  if (open !== last) {
    setLast(open)
    if (open) {
      setOn(s.ftp.on)
      setPort(String(s.ftp.port))
      setFrom(s.ftp.from ? String(s.ftp.from) : '')
      setTo(s.ftp.to ? String(s.ftp.to) : '')
    }
  }
  const taken = [s.sshPort, s.web.http, s.web.https, 445, 139, 2049]
  const e1 = on ? portError(port, taken, 21) : ''
  const range = from !== '' || to !== ''
  const e2 = on && range && (!(+from >= 1024 && +to <= 65535 && +from <= +to) || +to - +from > 2000) ? t`Must be between 1024 and 65535, up to 2000 ports` : ''
  const same = on === s.ftp.on && +port === s.ftp.port && (range ? +from : 0) === s.ftp.from && (range ? +to : 0) === s.ftp.to
  const save = async () => {
    const what = on === s.ftp.on ? t`FTP settings saved` : on ? t`FTP turned on` : t`FTP turned off`
    if (await saveSystem('ftp', { on, port: +port, from: range ? +from : 0, to: range ? +to : 0 }, what)) onClose()
  }
  const box = (v: string, set: (v: string) => void, hint: string, label: string) => (
    <Input value={v} onChange={(e) => set(e.target.value.trim())} placeholder={hint} aria-label={label} inputMode="numeric" className="w-20 text-right font-mono" invalid={!!e2} />
  )
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`FTP settings`}
      footer={
        <DialogActions onCancel={onClose} disabled={!!(e1 || e2) || same} onClick={save}>
          {t`Save`}
        </DialogActions>
      }
    >
      <div>
        <DialogRow label={t`Turn on FTP`}>
          <Toggle on={on} label={t`FTP service`} onChange={setOn} />
        </DialogRow>
        <DialogRow label={t`Port`} error={e1} off={!on}>
          <PortInput value={port} onChange={setPort} invalid={!!e1} label={t`Port`} />
        </DialogRow>
        <DialogRow label={t`Passive ports`} error={e2} off={!on}>
          {box(from, setFrom, '50000', t`Passive ports`)}
          <span className="text-sub">–</span>
          {box(to, setTo, '50100', t`Passive port range end`)}
        </DialogRow>
      </div>
      <p className={`mt-3 text-xs leading-5 ${on && !s.ftp.on ? 'text-warn' : 'text-sub'}`}>
        {on && !s.ftp.on
          ? t`FTP passwords and files are not encrypted, so others on the same network can see them. System accounts sign in with their own password and see the shared folders. Port ${port}.`
          : !on && s.ftp.on
            ? t`Devices using FTP will disconnect.`
            : t`To use FTP from the internet, forward these ports on your router. Leave blank to let the system choose`}
      </p>
    </Dialog>
  )
}
