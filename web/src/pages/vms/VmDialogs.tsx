import { useEffect, useState, type ReactNode } from 'react'
import { loadSharing, sharing } from '../../api/sharing'
import { loadImports, loadIsos, vmCall, vmInfo, vms, type Iso, type Vm } from '../../api/vms'
import { Checkbox, Field, Input, Select } from '../../components/form'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Dialog } from '../../components/overlay'
import { PathInput } from '../../components/PathPicker'
import { DialogActions } from '../../components/ui'
import { cn } from '../../lib/cn'
import { t } from '../../lib/i18n'
import { useStore } from '../../lib/store'
import { coreOptions, NET_HINT, NET_OPTIONS, OS_GLYPH, ramOptions } from './actions'
import { FileSelect } from './FileSelect'

type Hardware = { vcpu: string; ram: string; net: Vm['net'] }

/** CPU, memory, network; children go in the same row */
function HardwareFields({ value: f, onChange, children, ramHint }: { value: Hardware; onChange: (p: Partial<Hardware>) => void; children: ReactNode; ramHint?: ReactNode }) {
  const info = useStore(vmInfo)
  return (
    <>
      <div className="grid gap-5 sm:grid-cols-3">
        <Field label="CPU">{(id) => <Select id={id} value={f.vcpu} onChange={(vcpu) => onChange({ vcpu })} options={coreOptions(info, +f.vcpu)} />}</Field>
        <Field label={t`Memory`} hint={ramHint}>{(id) => <Select id={id} value={f.ram} onChange={(ram) => onChange({ ram })} options={ramOptions(info, +f.ram)} />}</Field>
        {children}
      </div>
      <Field label={t`Network`} hint={NET_HINT[f.net]}>
        {(id) => <Select id={id} value={f.net} onChange={(net) => onChange({ net })} options={NET_OPTIONS} />}
      </Field>
    </>
  )
}

const nameError = (list: Vm[], name: string) => (!name.trim() ? t`Enter a name` : list.some((v) => v.name === name.trim()) ? t`A VM with this name already exists` : '')

/** Default name with no duplicates */
const freeName = (list: Vm[], base: string) => {
  const b = base.replace(/[%#;]/g, '').trim().slice(0, 36)
  let n = b
  for (let i = 2; n && list.some((v) => v.name === n); i++) n = `${b} ${i}`
  return n
}
const LIGHT = { vcpu: '2', ram: '2048', disk: '32' }
const HEAVY = { vcpu: '2', ram: '4096', disk: '64' }

const OWN = 'iso'
const FILE = 'file'
const IMPORT = '.ova,.qcow2,.img,.raw,.vmdk,.vdi,.vhd,.vhdx,.zip,.gz,.xz'

export function CreateVmDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const list = useStore(vms) ?? []
  const info = useStore(vmInfo)
  const vols = useStore(sharing)?.volumes ?? []
  const blank = {
    name: '',
    image: 'ubuntu',
    iso: '',
    file: '',
    kind: 'linux' as Vm['kind'],
    vcpu: '2',
    ram: '2048',
    disk: '32',
    net: info?.defaults.net ?? ('nat' as Vm['net']),
    place: info?.place || info?.places[0] || '',
    autostart: false,
    start: true,
  }
  const [f, setF] = useState(blank)
  const [isos, setIsos] = useState<Iso[] | null>(null)
  const [files, setFiles] = useState<Iso[] | null>(null)
  const [tried, setTried] = useState(false)
  const [saving, setSaving] = useState(false)
  // Changed names and configs are no longer touched when the system changes
  const [named, setNamed] = useState(false)
  const [tuned, setTuned] = useState(false)
  const [more, setMore] = useState(false)
  useEffect(() => {
    if (!open) return
    setF({ ...blank, name: freeName(list, info?.images.find((x) => x.id === blank.image)?.name ?? '') })
    setNamed(false)
    setTuned(false)
    setMore(false)
    setTried(false)
    setIsos(null)
    void loadIsos().then(setIsos)
    void loadSharing()
    setFiles(null)
    void loadImports().then(setFiles)
  }, [open])
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }))
  const file = f.image === FILE
  const own = f.image === OWN
  const choose = (image: string, kind: Vm['kind'], name: string, rest: Partial<typeof f> = {}) =>
    set({ image, kind, ...rest, ...(!named && { name: freeName(list, name) }), ...(!tuned && (kind === 'windows' ? HEAVY : LIGHT)) })
  const pickIso = (iso: string) => {
    const base = (iso.split('/').pop() ?? '').replace(/\.iso$/i, '')
    const win = /win/i.test(base)
    const ver = base.match(/win(?:dows)?[\s_.-]*(xp|\d{1,2}(?!\d))/i)?.[1]
    choose(OWN, win ? 'windows' : 'linux', win ? `Windows${ver ? ` ${ver.toUpperCase()}` : ''}` : base, { iso })
  }
  const pickFile = (path: string) => {
    const base = path.split('/').pop() ?? ''
    choose(FILE, /win(dows|\d|[-_.])/i.test(base) ? 'windows' : 'linux', base.replace(/(\.(ova|qcow2|img|raw|vmdk|vdi|vhdx?|zip|gz|xz))+$/i, ''), { file: path })
  }
  const errors = {
    file: file && !f.file ? t`Choose a file` : '',
    name: nameError(list, f.name),
    iso: own && !f.iso ? t`Choose an ISO` : '',
    place: !f.place.trim() ? t`Choose a location` : '',
    disk: !(+f.disk >= 4 && +f.disk <= 4096) ? '4 – 4096 GB' : '',
  }
  const slow = !!info?.slow.some((p) => f.place === p || f.place.startsWith(p + '/'))
  // memory the NAS keeps once this VM runs; below about 2 GB both slow down
  const left = (info?.free ?? 0) - +f.ram
  const short = !!info?.free && left < 2048
  const gb = (mb: number) => (Math.max(mb, 0) / 1024).toFixed(1).replace(/\.0$/, '')
  const ramHint = info?.free ? (short ? <span className="text-warn">{t`The NAS would have only ${gb(left)} GB of memory left. It and the VM may slow down.`}</span> : t`${gb(info.free)} GB available`) : undefined
  const submit = async () => {
    setTried(true)
    if (errors.place || errors.disk) setMore(true)
    if (Object.values(errors).some(Boolean)) return
    // the list soon has the new VM, whose name must not then show as taken while the dialog closes
    setTried(false)
    setSaving(true)
    const ok = await vmCall('', { ...f, image: own || file ? '' : f.image, file: file ? f.file : '', vcpu: +f.vcpu, ram: +f.ram, disk: +f.disk }, t`${f.name.trim()} created`)
    setSaving(false)
    if (ok) onClose()
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="lg"
      title={t`Create VM`}
      footer={
        <DialogActions onCancel={onClose} form="create-vm" disabled={saving}>
          {t`Create`}
        </DialogActions>
      }
    >
      <form
        id="create-vm"
        className="space-y-5"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <div>
          <div className="mb-1.5 text-[13px] font-medium">{t`System`}</div>
          <div role="radiogroup" className="grid grid-cols-2 gap-2 sm:grid-cols-3">
            {[...(info?.images ?? []), { id: OWN, name: t`Windows or other ISO` }, { id: FILE, name: t`Import VM file` }].map((o) => (
              <button
                key={o.id}
                type="button"
                role="radio"
                aria-checked={f.image === o.id}
                onClick={() => (o.id === OWN && f.iso ? pickIso(f.iso) : o.id === FILE && f.file ? pickFile(f.file) : choose(o.id, 'linux', o.id === OWN || o.id === FILE ? '' : o.name))}
                className={cn(
                  'flex h-12 items-center gap-2.5 rounded-md border px-3 text-left text-[13px] transition-colors',
                  f.image === o.id ? 'border-accent bg-accent/[0.08]' : 'border-edge bg-field hover:border-dash',
                )}
              >
                <Icon d={o.id === FILE ? ICON.download : OS_GLYPH[o.id === OWN ? 'windows' : 'linux']} size={16} stroke={1.5} className="shrink-0 text-sub" />
                {/* the ready-made systems are downloaded from their official sites when the VM is created */}
                <span className="min-w-0">
                  <span className="block truncate">{o.name}</span>
                  {o.id !== OWN && o.id !== FILE && <span className="block truncate text-[11px] leading-4 text-mute">{t`Downloads online`}</span>}
                </span>
              </button>
            ))}
          </div>
        </div>
        {(own || file) && (
          <>
            {file ? (
              <Field
                label={t`VM file`}
                error={tried && errors.file}
                hint={files ? t`Supports OVA, qcow2, VMDK, VDI, VHDX and IMG, plus zip, gz and xz archives. The original file isn't changed.` : t`Searching…`}
              >
                {(id) => <FileSelect id={id} once empty={t`Choose…`} ext={IMPORT} title={t`Choose VM file`} files={files ?? []} value={f.file} onChange={pickFile} />}
              </Field>
            ) : (
              <Field
                label={t`ISO file`}
                error={tried && errors.iso}
                hint={!isos ? t`Searching…` : isos.length || f.iso ? undefined : t`None found. Choose from a folder, or upload one to a storage pool first.`}
              >
                {(id) => <FileSelect id={id} once empty={t`Choose…`} files={isos ?? []} value={f.iso} onChange={pickIso} />}
              </Field>
            )}
          </>
        )}
        {(!own || f.iso) && (!file || f.file) && (
          <Field label={t`Name`} error={tried && errors.name}>
            {(id) => <Input id={id} value={f.name} onChange={(e) => (setNamed(true), set({ name: e.target.value }))} invalid={tried && !!errors.name} autoComplete="off" />}
          </Field>
        )}
        <button
          type="button"
          aria-expanded={more}
          onClick={() => setMore(!more)}
          className="flex w-full items-center gap-3 rounded-md py-1 text-left text-[13px] text-sub transition-colors hover:text-ink"
        >
          <span className="min-w-0 flex-1 truncate">
            {[
              (own ? f.iso : file && f.file) && (f.kind === 'windows' ? 'Windows' : 'Linux'),
              t`${f.vcpu} cores`,
              t`${+f.ram / 1024} GB memory`,
              t`${f.disk} GB disk`,
              NET_OPTIONS.find((x) => x.id === f.net)?.name,
            ]
              .filter(Boolean)
              .join(' · ')}
          </span>
          <span className="shrink-0">{t`More settings`}</span>
          <Icon d={ICON.chevron} size={13} stroke={2} className={cn('-ml-1.5 shrink-0 transition-transform', more && 'rotate-180')} />
        </button>
        {!more && (slow || short) && (
          <p className="-mt-3 text-xs leading-5 text-warn">{[slow && t`On a hard drive, so the VM will install and run slowly`, short && t`The NAS would have only ${gb(left)} GB of memory left. It and the VM may slow down.`].filter(Boolean).join(' · ')}</p>
        )}
        {more && (
          <>
            {(own || file) && (
              <Field label={t`Type`}>
                {(id) => (
                  <Select
                    id={id}
                    value={f.kind}
                    onChange={(kind) => set({ kind, ...(!tuned && (kind === 'windows' ? HEAVY : LIGHT)) })}
                    options={[
                      { id: 'linux', name: t`Linux and others` },
                      { id: 'windows', name: 'Windows' },
                    ]}
                  />
                )}
              </Field>
            )}
            <HardwareFields value={f} onChange={(p) => (setTuned(true), set(p))} ramHint={ramHint}>
              <Field label={t`Disk`} error={tried && errors.disk} hint={file ? t`Keeps the original size if larger` : undefined}>
                {(id) => <Input id={id} type="number" value={f.disk} onChange={(e) => (setTuned(true), set({ disk: e.target.value }))} suffix="GB" invalid={tried && !!errors.disk} />}
              </Field>
            </HardwareFields>
            <Field label={t`Location`} error={tried && errors.place} hint={slow ? <span className="text-warn">{t`On a hard drive, so the VM will install and run slowly`}</span> : undefined}>
              {(id) => <PathInput id={id} vols={vols} value={f.place} onChange={(place) => set({ place })} invalid={tried && !!errors.place} title={t`VM location`} />}
            </Field>
            <div className="flex flex-col gap-3">
              <Checkbox checked={f.start} onChange={(start) => set({ start })}>
                {own ? t`Start after creating` : file ? t`Start after importing` : t`Start after downloading`}
              </Checkbox>
              <Checkbox checked={f.autostart} onChange={(autostart) => set({ autostart })}>
                {t`Start automatically when the NAS starts`}
              </Checkbox>
            </div>
          </>
        )}
      </form>
    </Dialog>
  )
}
