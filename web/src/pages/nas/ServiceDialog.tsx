import { useEffect, useState } from 'react'
import { change, type Options, type Sharing } from '../../api/sharing'
import { Dialog } from '../../components/overlay'
import { DialogRow } from '../../components/Settings'
import { DialogActions, Toggle } from '../../components/ui'
import { Setup } from './Setup'
import { t } from '../../lib/i18n'

export type ServiceId = 'smb' | 'nfs'

/** One file service: on or off and its options, applied together with Save */
export function ServiceDialog({ s, id, onClose }: { s: Sharing; id: ServiceId | null; onClose: () => void }) {
  const [shown, setShown] = useState<ServiceId>('smb')
  const [o, setO] = useState<Options>(s.options)
  const [on, setOn] = useState(false)
  useEffect(() => {
    if (!id) return
    setShown(id)
    setO(s.options)
    setOn(s.service[id])
  }, [id])
  const smb = shown === 'smb'
  const name = shown.toUpperCase()
  const was = s.service[shown]
  const locked = !!(s.setup || s.update)
  const rows: { on: boolean; set: Partial<Options>; title: string; desc: string }[] = smb
    ? [
        {
          on: !o.hidden && !locked,
          set: { hidden: !o.hidden },
          title: t`Show in the Windows Network folder`,
          desc: t`Find this NAS without typing an address. It always appears in the Finder on a Mac`,
        },
        { on: o.smb3, set: { smb3: !o.smb3 }, title: t`SMB 3 only`, desc: t`More secure. Windows 7 and some older TVs and media players won't be able to connect` },
        {
          on: o.encrypt,
          set: { encrypt: !o.encrypt },
          title: t`Require encryption`,
          desc: t`Keeps others on the same network from snooping. It's a little slower, and devices without encryption support won't connect`,
        },
      ]
    : [
        { on: o.nfs4, set: { nfs4: !o.nfs4 }, title: t`NFS 4 only`, desc: t`Uses only port 2049. Older devices won't connect. The service restarts briefly when you save` },
        { on: o.async, set: { async: !o.async }, title: t`Faster writes`, desc: t`Confirms writes before they reach the drive. A sudden power loss may corrupt files written in the last few seconds` },
      ]
  const moved = JSON.stringify(o) !== JSON.stringify(s.options)
  const manual = smb && s.manual.length ? t`, including the manually configured ${s.manual.map((m) => m.name).join(t`, `)}` : ''
  const save = async () => {
    let ok = !moved || (await change('PUT', 'services', o, t`${name} settings saved`))
    if (ok && on !== was) ok = await change('POST', `services/${name}`, { on }, on ? t`${name} is turned on` : t`${name} is turned off`)
    if (ok) onClose()
  }
  return (
    <Dialog
      open={!!id}
      onClose={onClose}
      size="sm"
      title={t`${name} settings`}
      footer={
        <DialogActions onCancel={onClose} onClick={save} disabled={locked || (!moved && on === was)}>
          {t`Save`}
        </DialogActions>
      }
    >
      <Setup command={s.setup || s.update} />
      <div>
        <DialogRow label={t`Turn on ${name}`}>
          <Toggle on={on} label={t`${name} service`} onChange={setOn} disabled={locked} />
        </DialogRow>
        {rows.map((r) => (
          <DialogRow key={r.title} label={r.title} desc={r.desc} off={!on || locked}>
            <Toggle on={r.on} label={r.title} onChange={() => setO({ ...o, ...r.set })} disabled={!on || locked} />
          </DialogRow>
        ))}
      </div>
      {!on && was && <p className="mt-3 text-xs leading-5 text-warn">{t`Devices using it will disconnect, and all ${name} shares will be unavailable${manual}.`}</p>}
    </Dialog>
  )
}
