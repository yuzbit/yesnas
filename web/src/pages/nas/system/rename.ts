import { saveSystem } from '../../../api/system'
import { prompt } from '../../../lib/confirm'
import { hostnameError } from '../../../lib/net'
import { t } from '../../../lib/i18n'

/** Rename host: the device name on the LAN, also shown in the web page and notifications */
export async function renameDevice(name: string, local = `${name}.local`) {
  const v = (
    await prompt({
      title: t`Hostname`,
      desc: t`The device name shown on your local network. You can also open the admin page at ${local}`,
      label: t`Hostname`,
      value: name,
      confirmText: t`Save`,
      validate: (x) => hostnameError(x.trim()),
    })
  )?.trim()
  if (v && v !== name) void saveSystem('hostname', { value: v }, t`Hostname changed`)
}
