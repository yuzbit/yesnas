import { disks, volumes } from '../../api/live'
import { useStore } from '../../lib/store'
import { onUsb } from '../nas/localPools'

/** This NAS's own storage, the system drive and the pools: the same ones as on the storage page. Network storage and USB drives come and go, so they aren't counted.
 * total is what files can use, so used and free add up to it */
export function useOwnSpace() {
  const vols = useStore(volumes)
  const layout = useStore(disks)
  if (!vols) return null
  const list = vols.filter((v) => {
    const p = layout?.pools.find((x) => x.mount === v.id)
    return !v.network && !(p && layout && onUsb(p, layout.disks))
  })
  const on = list.filter((v) => v.online)
  const used = on.reduce((a, v) => a + v.used, 0)
  const free = on.reduce((a, v) => a + v.free, 0)
  return { list, used, free, total: used + free }
}
