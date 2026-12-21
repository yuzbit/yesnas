import { disks } from '../../../api/live'
import { NavRow, SettingsPanel } from '../../../components/Settings'
import { useSelect } from '../../../lib/store'
import { t } from '../../../lib/i18n'

/** Power management: nothing to set yet, so the rows only say why; same row layout as the other settings pages */
export function PowerSettings() {
  const hdd = useSelect(disks, (l) => l?.disks.some((d) => d.kind === 'HDD'))
  return (
    <SettingsPanel id="sys-power" title={t`Power management`}>
      <NavRow title="UPS" desc={t`Keeps power on during outages and tells the NAS to shut down safely`} dot="mute" value={t`Not available yet`} />
      <NavRow title={t`Shut down on power loss`} desc={t`Shuts down safely when UPS battery falls below a set level`} value={t`Requires a UPS`} />
      <NavRow title={t`Drive sleep`} desc={t`Spins down after a period of inactivity and wakes when accessed`} value={hdd ? t`Not available yet` : t`No hard drives, not needed`} />
      <NavRow title={t`Start after power failure`} desc={t`Starts the NAS automatically when power returns`} value={t`Set in the motherboard BIOS`} />
    </SettingsPanel>
  )
}
