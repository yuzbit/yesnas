import { useEffect, useState } from 'react'
import { loadSharing, sharing } from '../../../api/sharing'
import { loadVms, saveVmDefaults, vmInfo, type VmDefaults } from '../../../api/vms'
import { Select } from '../../../components/form'
import { PathPicker } from '../../../components/PathPicker'
import { NavRow, SettingRow, SettingsPanel } from '../../../components/Settings'
import { Spinner, Toggle } from '../../../components/ui'
import { t } from '../../../lib/i18n'
import { useStore } from '../../../lib/store'
import { NET_HINT, NET_OPTIONS } from '../../vms/actions'

const AUTO = ''
const PICK = 'pick'
const gb = (mb: number) => (mb / 1024).toFixed(1).replace(/\.0$/, '')

/** What new VMs start with: where they go, their network, and the faster drivers for Windows */
export function VmSettings() {
  const info = useStore(vmInfo)
  const vols = useStore(sharing)?.volumes ?? []
  const [picking, setPicking] = useState(false)
  useEffect(() => {
    void loadVms()
    void loadSharing()
  }, [])
  if (!info)
    return (
      <div className="flex justify-center py-24 text-sub">
        <Spinner />
      </div>
    )
  const d = info.defaults
  const save = (p: Partial<VmDefaults>) => void saveVmDefaults({ ...d, ...p })
  // a folder is named by its pool, so /mnt/pool1/VM reads as pool1
  const name = (p: string) => {
    const v = vols.find((x) => p === x.path || p.startsWith(x.path.replace(/\/$/, '') + '/'))
    const rest = v ? p.slice(v.path.replace(/\/$/, '').length) : p
    return v ? `${v.name}${rest && rest !== '/VM' ? rest : ''}` : p
  }
  const label = (p: string) => (info.slow.includes(p) ? t`${name(p)} · hard drive` : name(p))
  const places = d.place && !info.places.includes(d.place) ? [...info.places, d.place] : info.places
  const options = [
    { id: AUTO, name: t`Automatic`, sub: info.place && !d.place ? label(info.place) : undefined },
    ...places.map((p) => ({ id: p, name: label(p) })),
    { id: PICK, name: t`Choose a folder…` },
  ]
  const slow = info.slow.includes(info.place)
  return (
    <>
      <PathPicker vols={vols} open={picking} value={d.place || info.place} title={t`VM location`} onClose={() => setPicking(false)} onPick={(place) => (setPicking(false), save({ place }))} />
      <SettingsPanel title={t`Virtual machines`}>
        <SettingRow
          title={t`Location for new VMs`}
          desc={
            slow ? (
              <span className="text-warn">{t`On a hard drive, so VMs install and run slowly. A pool on SSDs is faster.`}</span>
            ) : d.place ? undefined : (
              t`Automatic picks a pool on SSDs first, then the one with the most free space`
            )
          }
        >
          <Select
            size="sm"
            label={t`Location for new VMs`}
            value={d.place}
            onChange={(v) => (v === PICK ? setPicking(true) : save({ place: v }))}
            options={options}
            className="w-56"
          />
        </SettingRow>
        <SettingRow title={t`Network for new VMs`} desc={NET_HINT[d.net]}>
          <Select size="sm" label={t`Network for new VMs`} value={d.net} onChange={(net) => save({ net })} options={NET_OPTIONS} className="w-56" />
        </SettingRow>
        <SettingRow
          title={t`Faster drivers for Windows`}
          desc={t`New Windows VMs use virtio for the disk and network, which is much faster. In Windows Setup, choose Load driver and open the virtio disc. Downloads an 840 MB driver disc.`}
        >
          <Toggle on={d.virtio} onChange={(virtio) => save({ virtio })} label={t`Faster drivers for Windows`} />
        </SettingRow>
        <NavRow title={t`Memory available`} desc={t`Leave about 2 GB for the NAS itself`} value={t`${gb(info.free)} GB of ${gb(info.memory)} GB`} />
      </SettingsPanel>
    </>
  )
}
