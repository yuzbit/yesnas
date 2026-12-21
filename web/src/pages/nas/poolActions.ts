import { loadHome } from '../../api/files'
import { navigate } from '../../lib/router'
import { disks } from '../../api/live'
import { toast } from '../../lib/toast'
import { manage } from '../../api/pools'
import type { Disk, Pool } from '../../api/types'
import { ICON } from '../../components/icons'
import type { MenuItem } from '../../components/overlay'
import { confirm, prompt } from '../../lib/confirm'
import { copyText } from '../../lib/copy'
import { disk as size } from '../../lib/format'
import { t } from '../../lib/i18n'
import { LEVELS, SINGLE, type DiskPick } from './poolUtils'

/** Consistent with the server's rule: length counts bytes, shorter for ext4 */
export function nameError(v: string, fs: string, self?: Pool) {
  const name = v.trim()
  if (!name) return t`Enter a name`
  if (!/^[\p{L}\p{N}]([\p{L}\p{N} ._-]*[\p{L}\p{N}._-])?$/u.test(name)) return t`Use only letters, numbers, spaces and . _ -`
  const max = fs === 'ext4' ? 16 : 45
  if (new TextEncoder().encode(name).length > max) return t`Name is too long: up to ${max} letters or ${Math.floor(max / 3)} Chinese characters`
  return disks.get()?.pools.some((p) => p.id !== self?.id && p.name === name) ? t`A pool with this name already exists` : ''
}

/** Storage actions need the root component; if it is not installed, give the install command */
export async function ready() {
  const setup = disks.get()?.setup
  if (!setup) return true
  if (
    await confirm({
      title: t`Install or update the storage helper`,
      desc: `${t`Storage actions need admin privileges. Run this once in a terminal on your computer:`}\n${setup}`,
      confirmText: t`Copy command`,
    })
  )
    copyText(setup, t`Command copied`)
  return false
}

const diskOf = (id: string) => disks.get()?.disks.find((d) => d.id === id)

/** One drive row in the confirm dialog: position, model, capacity; capacity built into the model is removed */
const diskRow = (d: Disk) => ({
  sub: d.bay,
  name: d.model.replace(/\s+\d+(\.\d+)?\s*[GT]B$/i, ''),
  meta: size(d.size),
})

/** Before wiping, say clearly which drive and how big, and require typing the name */
function confirmErase(p: Pool, word: string, after = '') {
  // Sorted by drive slot; capacity built into the model is removed and shown uniformly on the right
  const items = [...p.disks, ...(p.spare ? [p.spare] : [])]
    .map((id) => diskOf(id))
    .filter((d) => !!d)
    .sort((a, b) => a.bay.localeCompare(b.bay, undefined, { numeric: true }))
    .map(diskRow)
  return confirm({
    title: t`${word} ${p.name}?`,
    desc: t`All data${p.mount ? t` (${size(p.used)})` : ''} will be permanently lost. This can't be undone.${after}`,
    items,
    confirmText: word,
    danger: true,
    requireText: p.name,
  })
}

async function unmount(p: Pool) {
  if (
    await confirm({
      title: t`Unmount ${p.name}?`,
      desc: t`Data is kept and becomes accessible again when you mount it. Stop any containers using it first.`,
      confirmText: t`Unmount`,
    })
  )
    manage('unmount', t`${p.name} unmounted`, { pool: p.id })
}

/** All drives of the storage pool are USB external drives */
export const isRemovable = (p: Pool) => p.disks.length > 0 && p.disks.every((id) => diskOf(id)?.kind === 'USB') && !p.system && !p.kept

export const eject = async (p: Pool) => {
  const ok = await manage('eject', t`${p.name} ejected. You can unplug it now.`, { pool: p.id })
  if (ok) void loadHome() // "My files" no longer lists it
  return ok
}

async function rename(p: Pool) {
  const name = await prompt({
    title: t`Rename pool`,
    label: t`Name`,
    value: p.name,
    confirmText: t`Save`,
    validate: (v) => nameError(v, p.fs, p),
  })
  if (name && name !== p.name) manage('rename', t`Renamed to ${name}`, { pool: p.id, name })
}

async function format(p: Pool) {
  // A multi-drive storage pool not created by this system: pick one by drive count
  const level = LEVELS.some((l) => l.id === p.level && p.disks.length >= l.min && p.disks.length <= l.max) ? p.level : [SINGLE, 'RAID 1', 'RAID 5'][Math.min(p.disks.length, 3) - 1]
  // the name can be left as it is: keep it, or when another pool has the same name, take the next free "Pool n"
  const pools = disks.get()?.pools ?? []
  let n = 1
  while (pools.some((x) => x.name === t`Pool ${n}`)) n++
  const fallback = nameError(p.name, 'btrfs', p) ? t`Pool ${n}` : p.name
  const typed = await prompt({
    title: t`Format ${p.name}`,
    desc: t`Erase and rebuild with the same drives: ${t(level)} · Btrfs${p.enc ? t` · Encrypted` : ''}`,
    label: t`Name`,
    value: fallback,
    placeholder: fallback,
    confirmText: t`Next`,
    validate: (v) => (v.trim() ? nameError(v, 'btrfs', p) : ''),
  })
  if (typed === null) return
  const name = typed.trim() || fallback
  if (await confirmErase(p, t`Format`))
    manage('format', t`${name} formatted`, {
      pool: p.id,
      name,
      level,
      fs: 'btrfs',
    })
}

async function remove(p: Pool) {
  if (await confirmErase(p, t`Delete`, p.enc ? t` The key will be deleted too.` : '')) manage('delete', t`${p.name} deleted`, { pool: p.id })
}

export async function backupKey(p: Pool) {
  const out = await manage('key', '', { pool: p.id })
  if (
    out?.key &&
    (await confirm({
      title: t`Key for ${p.name}`,
      desc: `${t`You'll need this key to unlock the pool if the system drive fails or you reinstall the system. Keep a copy somewhere other than this NAS.`}\n${out.key}`,
      confirmText: t`Copy key`,
      cancelText: t`Close`,
    }))
  )
    copyText(out.key, t`Key copied`, '')
}

export async function removeSpare(p: Pool) {
  if (!(await ready())) return
  const d = diskOf(p.spare)
  if (
    await confirm({
      title: t`Remove the hot spare from ${p.name}?`,
      desc: t`${d?.bay ?? p.spare} will become unassigned. Data isn't affected. If a drive fails later, you'll need to replace it manually.`,
      confirmText: t`Remove`,
    })
  )
    manage('unspare', t`Hot spare removed`, { pool: p.id })
}

export async function wipeDisk(d: Disk) {
  if (!(await ready())) return
  const l = disks.get()
  const inside = l?.pools.filter((p) => p.disks.includes(d.id)).map((p) => p.name) ?? []
  const others = d.old?.with.map((id) => diskOf(id)?.bay ?? id) ?? []
  const desc = [
    t`Everything on the drive will be permanently lost. This can't be undone.`,
    d.old && t`Current contents: ${(inside.length ? inside : [d.old.what]).join(t`, @clause`)}`,
    others.length > 0 && t`It's grouped with ${others.join(t`, `)}. After erasing, data on those drives may become unreadable too.`,
  ]
  if (
    await confirm({
      title: t`Erase ${d.bay}?`,
      desc: desc.filter(Boolean).join('\n'),
      items: [diskRow(d)],
      confirmText: t`Erase`,
      danger: true,
      requireText: d.bay,
    })
  )
    await manage('wipe', t`${d.bay} erased`, { disks: [d.id] })
}

async function bench(p: Pool) {
  if (!(await manage('bench', '', { pool: p.id }))) return
  const i = disks.get()?.pools.find((x) => x.id === p.id)?.info
  toast.ok(t`Speed test finished for ${p.name}`, {
    desc: i?.read ? t`Read ${Math.round(i.read)} MB/s · Write ${Math.round(i.write)} MB/s` : undefined,
    duration: 10000,
  })
}

/** Storage pool menu: shared by the card's ⋯, right-click and details */
export function poolItems(p: Pool, busy: boolean, pick: (s: DiskPick) => void): MenuItem[] {
  const copy: MenuItem = {
    label: t`Copy path`,
    icon: ICON.copy,
    disabled: !p.mount,
    onSelect: () => copyText(p.mount, t`Path copied`),
  }
  const item = (label: string, icon: string, go: () => void, off = '', danger = false): MenuItem => ({
    label,
    icon,
    danger,
    disabled: busy || !!off,
    hint: off,
    onSelect: async () => (await ready()) && go(),
  })
  const speed = item(t`Test speed`, ICON.bolt, () => bench(p), p.mount ? '' : t`Not mounted`)
  if (p.system) return [copy, speed]
  // The array can do only one thing at a time; operations that change drives wait for it to finish
  const wait = p.action
    ? {
        resync: t`Wait for sync to finish`,
        recover: t`Wait for rebuild to finish`,
        reshape: t`Wait for expansion to finish`,
        check: t`Wait for scrub to finish`,
        repair: t`Wait for repair to finish`,
      }[p.action]
    : ''
  const redundant = p.array ? wait : p.level === 'RAID 1' ? t`Old format` : t`No redundancy`
  return [
    {
      label: t`Manage snapshots`,
      icon: ICON.camera,
      disabled: p.fs !== 'btrfs',
      onSelect: () => navigate(`#/nas?tab=snaps&pool=${encodeURIComponent(p.id)}`),
    },
    item(t`Expand`, ICON.plus, () => pick({ pool: p, mode: 'expand' }), ['RAID 5', 'RAID 6'].includes(p.level) && p.array ? (p.degraded ? t`Degraded` : wait) : t`RAID 5/6 only`),
    item(t`Replace drive`, ICON.disk, () => pick({ pool: p, mode: 'replace' }), redundant),
    item(p.spare ? t`Change hot spare` : t`Set up hot spare`, ICON.shield, () => pick({ pool: p, mode: 'spare' }), redundant),
    ...(p.spare ? [item(t`Remove hot spare`, ICON.close, () => removeSpare(p), wait)] : []),
    item(
      t`Scrub`,
      ICON.refresh,
      () => manage('scrub', t`Scrubbing ${p.name}`, { pool: p.id }),
      p.info?.scrubbing ? t`In progress` : !p.mount ? t`Not mounted` : p.fs === 'btrfs' ? '' : p.array ? wait : t`Not supported`,
    ),
    speed,
    item(t`Rename`, ICON.edit, () => rename(p)),
    copy,
    p.mount && isRemovable(p)
      ? item(t`Eject`, ICON.eject, () => void eject(p))
      : p.mount
        ? item(t`Unmount`, ICON.power, () => unmount(p), p.kept ? t`Holds the system` : '')
        : item(t`Mount`, ICON.play, () => manage('mount', t`${p.name} mounted`, { pool: p.id })),
    ...(p.enc ? [item(t`Back up key`, ICON.lock, () => backupKey(p))] : []),
    { divider: true },
    item(t`Format`, ICON.restore, () => format(p), p.kept ? t`Holds the system` : '', true),
    item(t`Delete pool`, ICON.trash, () => remove(p), p.kept ? t`Holds the system` : '', true),
  ]
}

/** Blink the drive's light for 30 seconds, to find it in the case */
export async function locateDisk(d: Disk) {
  if (await ready()) void manage('locate', t`The light of ${d.bay} blinks for 30 seconds`, { disks: [d.id] })
}

export async function testDisk(d: Disk, full = false) {
  if (!(await ready())) return
  const hours = Math.max(1, Math.round((d.size / 1e12) * (d.kind === 'HDD' ? 1.5 : 0.3)))
  if (
    full &&
    !(await confirm({
      title: t`Start a full test?`,
      desc: t`A full test scans the entire drive. For ${size(d.size)} it takes about ${hours} hours. Performance drops meanwhile; data isn't affected.`,
      confirmText: t`Start test`,
    }))
  )
    return
  manage('test', t`Testing ${d.bay}`, { disks: [d.id], full })
}
