import { useEffect, useState } from 'react'
import { useEdit } from '../../api/access'
import { usePlace } from '../../api/place'
import { loadSharing, sharing } from '../../api/sharing'
import { loadDisks, loadIsos, vmCall, vmInfo, type Iso, type Vm, type VmDisk, type VmFolder } from '../../api/vms'
import { Checkbox, Field, Input, Segmented, Select } from '../../components/form'
import { ICON } from '../../components/icons'
import { Dialog, Menu } from '../../components/overlay'
import { PathInput } from '../../components/PathPicker'
import { Button, DialogActions, IconButton } from '../../components/ui'
import { confirm } from '../../lib/confirm'
import { copyText } from '../../lib/copy'
import { disk as size } from '../../lib/format'
import { useLast } from '../../lib/hooks'
import { t } from '../../lib/i18n'
import { useStore } from '../../lib/store'
import { added, coreOptions, NET, NET_HINT, NET_OPTIONS, ramOptions, SETTLED } from './actions'
import { AddDeviceDialog, DEVICE, isPci } from './Devices'
import { Group, Item, PLAIN } from './Group'
import { FileSelect } from './FileSelect'

const CHIP = 'M7 5h10a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2zM10 10h4v4h-4zM9 2v3M15 2v3M9 19v3M15 19v3M2 9h3M2 15h3M19 9h3M19 15h3'
const RAM = 'M4 7h16a1 1 0 0 1 1 1v8a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V8a1 1 0 0 1 1-1zM7 17v3M12 17v3M17 17v3M7 10v3M11 10v3M15 10v3'
const DISC = 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM12 9.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5z'
const BOOT = [
  { id: 'disk', name: t`Drive first` },
  { id: 'cd', name: t`Disc first` },
]
const base = (p: string) => p.split('/').pop() ?? p
const gib = (n: number) => `${+(n / 2 ** 30).toFixed(1)} GB`

/** Optical disc: takes effect as soon as it is chosen */
function DiscSelect({ vm: v }: { vm: Vm }) {
  const [isos, setIsos] = useState<Iso[]>([])
  useEffect(() => void loadIsos().then(setIsos), [v.id])
  return (
    <FileSelect
      size="sm"
      label={t`Disc`}
      className={PLAIN}
      empty={t`No disc`}
      disabled={!SETTLED.includes(v.state)}
      files={isos}
      value={v.iso}
      onChange={(path) => void vmCall(`${v.id}/iso`, { path }, path ? t`Disc inserted` : t`Disc ejected`)}
    />
  )
}

/** An empty nic means the first network card */
export type IpTarget = { nic: string; fixed: string }

export function IpDialog({ vm: v, target, onClose }: { vm: Vm; target: IpTarget | null; onClose: () => void }) {
  const tg = useLast(target)
  const [mode, setMode] = useState<'auto' | 'fixed'>('auto')
  const [net, setNet] = useState<Vm['net']>('nat')
  const [ip, setIp] = useState('')
  const [saving, setSaving] = useState(false)
  useEffect(() => {
    if (!target) return
    setMode(target.fixed ? 'fixed' : 'auto')
    setNet(target.nic ? (v.nics.find((n) => n.id === target.nic)?.net ?? 'nat') : v.net)
    setIp(target.fixed || (target.nic ? '' : v.ip))
  }, [target])
  const lan = net === 'lan'
  const bad = lan && mode === 'fixed' && !/^\d{1,3}(\.\d{1,3}){3}$/.test(ip.trim())
  return (
    <Dialog
      open={!!target}
      onClose={onClose}
      size="sm"
      title={t`Network adapter`}
      footer={
        <DialogActions onCancel={onClose} form="vm-ip" disabled={bad} loading={saving}>
          {t`Save`}
        </DialogActions>
      }
    >
      <form
        id="vm-ip"
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          if (bad || !tg) return
          setSaving(true)
          // The first adapter's network can be changed here; the IP can only be set on the local network
          const moved = !tg.nic && net !== v.net
          let ok = !moved || (await vmCall(`${v.id}/edit`, { name: v.name, vcpu: v.vcpu, ram: v.ram, net }, lan ? '' : added(v, t`Saved`)))
          if (ok && lan) ok = await vmCall(`${v.id}/ip`, { dev: tg.nic, ip: mode === 'fixed' ? ip.trim() : '' }, added(v, t`Saved`))
          setSaving(false)
          if (ok) onClose()
        }}
      >
        {!tg?.nic && (
          <Field label={t`Network`} hint={NET_HINT[net]}>
            {() => <Segmented full label={t`Network`} value={net} onChange={setNet} options={NET_OPTIONS} />}
          </Field>
        )}
        {!lan ? (
          tg?.nic ? <p className="text-xs leading-5 text-sub">{NET_HINT.nat}</p> : null
        ) : (
          <>
            <Field label={t`IP address`}>
              {() => (
                <Segmented
                  full
                  label={t`IP address`}
                  value={mode}
                  onChange={setMode}
                  options={[
                    { id: 'auto', name: t`Automatic` },
                    { id: 'fixed', name: t`Manual` },
                  ]}
                />
              )}
            </Field>
            {mode === 'fixed' ? (
              <Field label="IP" hint={t`Leave the VM set to get its IP automatically; nothing to change inside it. Pick an IP outside the router's automatic range.`}>
                {(id) => <Input id={id} value={ip} onChange={(e) => setIp(e.target.value)} inputMode="decimal" autoComplete="off" placeholder={t`e.g. 192.168.1.50`} className="font-mono" />}
              </Field>
            ) : (
              <p className="text-xs leading-5 text-sub">{t`Assigned by the router.`}</p>
            )}
          </>
        )}
      </form>
    </Dialog>
  )
}

/** System drive, optical disc, and additional drives, network cards, shared folders and passed-through hardware */
export function Hardware({ vm: v, onIp }: { vm: Vm; onIp: (t: IpTarget) => void }) {
  const edit = useEdit()
  const del = useEdit(3)
  const [adding, setAdding] = useState<'' | 'disk' | 'nic' | 'folder' | 'device'>('')
  const [using, setUsing] = useState<VmFolder | null>(null)
  const off = v.state === 'stopped'
  const where = usePlace() // Pool name/folder rather than /mnt/pool6/...
  const still = !SETTLED.includes(v.state)
  const info = useStore(vmInfo)
  // CPU and memory are set here too, so every setting is in this one list
  const set = (p: { vcpu?: number; ram?: number }) => void vmCall(`${v.id}/edit`, { name: v.name, vcpu: v.vcpu, ram: v.ram, net: v.net, ...p }, added(v, t`Saved`))
  const close = () => setAdding('')
  const drop = async (what: string, dev: string, ask?: { title: string; desc: string; confirmText: string }) => {
    if (!ask || (await confirm({ ...ask, danger: true })))
      void vmCall(`${v.id}/${what}`, { dev }, what === 'detach' || (what === 'folder-remove' && v.kind === 'windows') ? t`Removed` : added(v, t`Removed`))
  }
  const dropDisk = (d: VmDisk) =>
    drop('disk-remove', d.id, d.own ? { title: t`Delete this drive?`, desc: t`The ${gib(d.size)} virtual drive and its data will be permanently deleted.`, confirmText: t`Delete` } : undefined)
  const disks = v.disks.map((d) => ({
    id: d.id,
    icon: ICON.disk,
    name: d.own ? t`Virtual drive` : d.name,
    sub: [gib(d.size), d.own && !off && t`Shut down to remove`],
    locked: d.own && !off,
    extra: null,
    drop: () => dropDisk(d),
  }))
  const nics = v.nics.map((n, i) => ({
    id: n.id,
    icon: ICON.globe,
    name: t`Network adapter ${i + 2}`,
    sub: [NET[n.net], v.ips?.[n.id] || n.fixed, n.mac],
    locked: false,
    extra: null,
    open: () => onIp({ nic: n.id, fixed: n.fixed }),
    value: n.net === 'lan' ? n.fixed || t`Automatic` : '',
    drop: () => drop('nic-remove', n.id),
  }))
  const others = [
    ...v.folders.map((f) => ({
      id: f.id,
      icon: ICON.folder,
      name: base(f.path),
      sub: [where(f.path), f.readonly && t`Read-only`, v.kind === 'windows' && !v.tools && t`Install the YesNAS tools from the screen window`],
      locked: false,
      extra: v.kind === 'linux' && (
        <Button size="sm" variant="ghost" onClick={() => setUsing(f)}>
          {t`Mount`}
        </Button>
      ),
      drop: () => drop('folder-remove', f.id),
    })),
    ...v.devices.map((d) => ({
      id: d.id,
      icon: DEVICE[d.kind].icon,
      name: d.name || DEVICE[d.kind].label,
      sub: [t`Passthrough · ${DEVICE[d.kind].label}`, isPci(d) && !off && t`Shut down to remove`],
      locked: isPci(d) && !off,
      extra: null,
      drop: () => drop('detach', d.id),
    })),
  ]
  const row = (r: (typeof disks | typeof nics | typeof others)[number]) => (
    <Item key={r.id} icon={r.icon} name={r.name} sub={r.sub.filter(Boolean).join(' · ')} {...('open' in r && { onClick: r.open, value: r.value, disabled: !edit || still })}>
      {r.extra}
      {del && <IconButton size="sm" danger d={ICON.trash} label={t`Remove ${r.name}`} disabled={r.locked || still} onClick={() => void r.drop()} />}
    </Item>
  )
  return (
    <>
      <Group
        title={t`Hardware`}
        action={
          <Menu
            label={t`Add hardware`}
            items={[
              { label: t`Virtual drive`, icon: ICON.disk, onSelect: () => setAdding('disk') },
              { label: t`Network adapter`, icon: ICON.globe, onSelect: () => setAdding('nic') },
              { label: t`Shared folders`, icon: ICON.folder, onSelect: () => setAdding('folder') },
              { label: t`Passthrough device`, icon: ICON.bolt, onSelect: () => setAdding('device') },
            ]}
            trigger={(p) => (
              <Button size="sm" variant="ghost" icon={ICON.plus} disabled={still} {...p}>
                {t`Add`}
              </Button>
            )}
          />
        }
      >
        <Item icon={CHIP} name="CPU" sub="">
          <Select size="sm" label="CPU" className={PLAIN} disabled={still || !edit} value={String(v.vcpu)} onChange={(n) => set({ vcpu: +n })} options={coreOptions(info, v.vcpu)} />
        </Item>
        <Item icon={RAM} name={t`Memory`} sub="">
          <Select size="sm" label={t`Memory`} className={PLAIN} disabled={still || !edit} value={String(v.ram)} onChange={(n) => set({ ram: +n })} options={ramOptions(info, v.ram)} />
        </Item>
        <Item icon={ICON.disk} name={t`System drive`} sub={where(v.dir)}>
          <span className="px-2">{v.disk} GB</span>
        </Item>
        {disks.map(row)}
        <Item icon={DISC} name={t`Disc`} sub="">
          <DiscSelect vm={v} />
        </Item>
        <Item
          icon={ICON.globe}
          name={v.nics.length ? t`Network adapter 1` : t`Network adapter`}
          sub={[NET[v.net], v.mac].join(' · ')}
          value={v.net === 'lan' ? v.fixed || v.ip || t`Automatic` : ''}
          disabled={!edit || still}
          onClick={() => onIp({ nic: '', fixed: v.fixed })}
        />
        {nics.map(row)}
        <Item icon={ICON.monitor} name={t`Graphics card`} sub={t`Virtual graphics`} />
        {v.kind === 'windows' && <Item icon={ICON.lock} name={t`Security chip`} sub="TPM 2.0" />}
        {others.map(row)}
        <Item icon={ICON.list} name={t`Boot order`} sub={v.cdFirst ? t`After installing the system, switch back to Drive first, or it will start the installer again` : ''}>
          <Select
            size="sm"
            label={t`Boot order`}
            className={PLAIN}
            disabled={still}
            value={v.cdFirst ? 'cd' : 'disk'}
            onChange={(x) => void vmCall(`${v.id}/cd-first`, { on: x === 'cd' }, off ? t`Saved` : t`Saved. The new order applies on next start.`)}
            options={BOOT}
          />
        </Item>
      </Group>
      <AddDiskDialog vm={v} open={adding === 'disk'} onClose={close} />
      <AddNicDialog vm={v} open={adding === 'nic'} onClose={close} />
      <FolderDialog vm={v} open={adding === 'folder'} onClose={close} />
      <AddDeviceDialog vm={v} open={adding === 'device'} onClose={close} />
      <MountDialog folder={using} onClose={() => setUsing(null)} />
    </>
  )
}

type AddProps = { vm: Vm; open: boolean; onClose: () => void }

function AddDiskDialog({ vm: v, open, onClose }: AddProps) {
  const [mode, setMode] = useState<'new' | 'file'>('new')
  const [gb, setGb] = useState('32')
  const [path, setPath] = useState('')
  const [files, setFiles] = useState<Iso[] | null>(null)
  const [saving, setSaving] = useState(false)
  useEffect(() => {
    if (!open) return
    setMode('new')
    setPath('')
    setFiles(null)
    void loadDisks().then(setFiles)
  }, [open])
  const bad = mode === 'new' ? !(Number.isInteger(+gb) && +gb >= 1 && +gb <= 4096) : !path
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`Add virtual drive`}
      footer={
        <DialogActions onCancel={onClose} form="vm-disk" disabled={bad} loading={saving}>
          {t`Add`}
        </DialogActions>
      }
    >
      <form
        id="vm-disk"
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          if (bad) return
          setSaving(true)
          const ok = await vmCall(`${v.id}/disk-add`, mode === 'new' ? { size: +gb } : { path }, added(v, t`Drive added`))
          setSaving(false)
          if (ok) onClose()
        }}
      >
        <Segmented
          full
          label={t`Source`}
          value={mode}
          onChange={setMode}
          options={[
            { id: 'new', name: t`New` },
            { id: 'file', name: t`Existing file` },
          ]}
        />
        {mode === 'new' ? (
          <Field label={t`Size`} hint={t`Uses space only as needed. Format it inside the VM after adding.`}>
            {(id) => <Input id={id} type="number" value={gb} onChange={(e) => setGb(e.target.value)} suffix="GB" />}
          </Field>
        ) : (
          <Field
            label={t`Drive file`}
            hint={
              !files
                ? t`Searching…`
                : files.length
                  ? t`The VM reads and writes this file directly. The file stays when you remove the drive.`
                  : t`None found. Upload a qcow2, img, vmdk, vdi or vhdx file to a storage pool first.`
            }
          >
            {(id) => (
              <Select
                id={id}
                value={path}
                onChange={setPath}
                options={[...(path ? [] : [{ id: '', name: t`Choose…` }]), ...(files ?? []).map((x) => ({ id: x.path, name: x.name, hint: size(x.size) }))]}
              />
            )}
          </Field>
        )}
      </form>
    </Dialog>
  )
}

function AddNicDialog({ vm: v, open, onClose }: AddProps) {
  const [net, setNet] = useState<Vm['net']>('lan')
  const [saving, setSaving] = useState(false)
  const add = async () => {
    setSaving(true)
    const ok = await vmCall(`${v.id}/nic-add`, { net }, added(v, t`Network adapter added`))
    setSaving(false)
    if (ok) onClose()
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`Add network adapter`}
      footer={
        <DialogActions onCancel={onClose} loading={saving} onClick={() => void add()}>
          {t`Add`}
        </DialogActions>
      }
    >
      <Field label={t`Network`} hint={NET_HINT[net]}>
        {(id) => <Select id={id} value={net} onChange={setNet} options={NET_OPTIONS} />}
      </Field>
    </Dialog>
  )
}

function FolderDialog({ vm: v, open, onClose }: AddProps) {
  const vols = useStore(sharing)?.volumes ?? []
  const [path, setPath] = useState('')
  const [readonly, setReadonly] = useState(false)
  const [saving, setSaving] = useState(false)
  useEffect(() => {
    if (!open) return
    setPath('')
    setReadonly(false)
    void loadSharing()
  }, [open])
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t`Add shared folder`}
      desc={v.kind === 'windows' ? t`Appears as a drive in Windows.` : t`The VM uses the folder on the NAS directly, not over the network.`}
      footer={
        <DialogActions onCancel={onClose} form="vm-folder" disabled={!path.trim()} loading={saving}>
          {t`Add`}
        </DialogActions>
      }
    >
      <form
        id="vm-folder"
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault()
          setSaving(true)
          const ok = await vmCall(`${v.id}/folder-add`, { path: path.trim(), readonly }, v.kind === 'windows' ? t`Shared folder added` : added(v, t`Shared folder added`))
          setSaving(false)
          if (ok) onClose()
        }}
      >
        <Field
          label={t`Folder`}
          hint={
            v.kind === 'windows'
              ? t`Installs automatically once Windows reaches the desktop, then appears in This PC a few seconds later.`
              : t`After adding, mount it once inside the VM. With a shared folder, snapshots can only be taken while the VM is off.`
          }
        >
          {(id) => <PathInput id={id} vols={vols} value={path} onChange={setPath} title={t`Choose shared folder`} />}
        </Field>
        <Checkbox checked={readonly} onChange={setReadonly}>
          {t`Read-only`}
        </Checkbox>
      </form>
    </Dialog>
  )
}

const mountCommand = (t: string) =>
  `sudo mkdir -p /mnt/${t}; grep -q '^${t} ' /etc/fstab || echo '${t} /mnt/${t} 9p trans=virtio,version=9p2000.L,msize=1048576,nofail 0 0' | sudo tee -a /etc/fstab; sudo mount /mnt/${t}`

function MountDialog({ folder, onClose }: { folder: VmFolder | null; onClose: () => void }) {
  const f = useLast(folder)
  if (!f) return null
  const text = mountCommand(f.tag)
  return (
    <Dialog
      open={!!folder}
      onClose={onClose}
      title={t`Mount in the VM`}
      desc={t`Run this once in the VM's terminal. After that, it mounts at /mnt/${f.tag} on every boot.`}
      footer={
        <Button variant="primary" icon={ICON.copy} onClick={() => void copyText(text, t`Command copied`, '')}>
          {t`Copy`}
        </Button>
      }
    >
      <pre className="rounded-md bg-field p-3.5 font-mono text-xs leading-5 break-all whitespace-pre-wrap select-all">{text}</pre>
    </Dialog>
  )
}
