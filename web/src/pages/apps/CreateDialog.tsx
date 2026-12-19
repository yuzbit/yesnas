import { useEffect, useRef, useState, type ReactNode } from 'react'
import { change, engine, imageDefaults, loadForm, type Form } from '../../api/docker'
import { sharing } from '../../api/sharing'
import type { Container, Network } from '../../api/types'
import { Checkbox, Field, Input, Select } from '../../components/form'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Dialog } from '../../components/overlay'
import { PathInput } from '../../components/PathPicker'
import { Button, Callout, DialogActions, IconButton, Spinner } from '../../components/ui'
import { freeIp, inCidr, isIp } from '../../lib/cidr'
import { useLast } from '../../lib/hooks'
import { t } from '../../lib/i18n'
import { useStore } from '../../lib/store'
import { cn } from '../../lib/cn'
import { toast } from '../../lib/toast'
import { parseRun } from '../../lib/dockerRun'

const NAME = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{1,62}$/
const VOLUME = /^[a-zA-Z0-9][\w.-]{1,63}$/
const MB = 1024 ** 2

type Port = { host: string; ct: string; proto: string; ip: string }
type Mount = { source: string; target: string; ro: boolean }
type Env = { k: string; v: string }

const PORT: Port = { host: '', ct: '', proto: 'tcp', ip: '' }
const MOUNT: Mount = { source: '', target: '', ro: false }
const named = (s: string) => !!s && !s.startsWith('/')

/** List of rows that can be added and removed */
function Rows<T>({
  label,
  hint,
  items,
  onChange,
  blank,
  render,
  addText,
}: {
  label: string
  hint?: string
  items: T[]
  onChange: (v: T[]) => void
  blank: T
  render: (it: T, set: (p: Partial<T>) => void) => ReactNode
  addText: string
}) {
  if (!items.length) return null
  return (
    <div className="space-y-2">
      <div className="flex items-baseline justify-between">
        <span className="text-[13px] font-medium">{label}</span>
        {hint && <span className="text-xs text-sub">{hint}</span>}
      </div>
      {items.map((it, i) => (
        <div key={i} className="flex items-start gap-2">
          <div className="min-w-0 flex-1">{render(it, (p) => onChange(items.map((x, j) => (j === i ? { ...x, ...p } : x))))}</div>
          <IconButton label={t`Remove`} d={ICON.close} onClick={() => onChange(items.filter((_, j) => j !== i))} />
        </div>
      ))}
      <button type="button" onClick={() => onChange([...items, blank])} className="flex h-8 items-center gap-1.5 rounded-md px-2 text-[13px] text-accent transition-colors hover:bg-accent/10">
        <Icon d={ICON.plus} size={13} stroke={2} />
        {addText}
      </button>
    </div>
  )
}

/** Unfilled items and more settings, collapsed into one row and expanded on click */
function Chip({ children, onClick, on }: { children: ReactNode; onClick: () => void; on?: boolean }) {
  return (
    <button type="button" onClick={onClick} className="flex h-8 items-center gap-1.5 rounded-md bg-tint/[0.05] px-3 text-[13px] text-ink-2 transition-colors hover:bg-tint/[0.1] hover:text-ink">
      <Icon d={on === undefined ? ICON.plus : ICON.chevron} size={13} stroke={2} className={cn(on && 'rotate-180')} />
      {children}
    </button>
  )
}

/** Open the create dialog: with an image (may be empty) or a container to edit */
export type Creating = { image: string; edit?: Container }

export function CreateDialog({ at, cts, onClose, onEditStack }: { at: Creating | null; cts: Container[]; onClose: () => void; onEditStack: (name: string) => void }) {
  const shown = useLast(at)
  const editing = shown?.edit
  const docker = useStore(engine)
  const vols = useStore(sharing)?.volumes ?? []
  const [ready, setReady] = useState(false)
  const [busy, setBusy] = useState(false)
  const [tried, setTried] = useState(false)
  const [name, setName] = useState('')
  const [img, setImg] = useState('')
  const [ports, setPorts] = useState<Port[]>([])
  const [mounts, setMounts] = useState<Mount[]>([])
  const [env, setEnv] = useState<Env[]>([])
  const [restart, setRestart] = useState('unless-stopped')
  const [mem, setMem] = useState('')
  const [start, setStart] = useState(true)
  const [net, setNet] = useState('bridge')
  const [ip, setIp] = useState('')
  const [more, setMore] = useState(false)
  const [pasting, setPasting] = useState(false)
  const [cmd, setCmd] = useState('')
  const [cmdErr, setCmdErr] = useState('')
  const [note, setNote] = useState<{ text: string; warn: string } | null>(null)
  // What was last auto-filled from the image: parts the user has not changed are replaced together when the image changes
  const auto = useRef<{ ref: string; name: string; ports: Port[]; mounts: Mount[] }>({ ref: '', name: '', ports: [], mounts: [] })
  const tags = (docker?.images ?? []).flatMap((i) => i.tags)
  const nets = docker?.networks ?? []

  const others = cts.filter((c) => c.id !== editing?.id)
  const portErr = (p: Port) => {
    if (!p.host && !p.ct) return ''
    if (!p.host || !+p.ct || +p.host > 65535 || +p.ct > 65535) return t`Port must be 1–65535`
    const by = others.find((c) => c.ports.some((x) => String(x.host) === p.host && x.proto === p.proto))
    if (by && +p.host) return t`Host port ${p.host} is used by ${by.name}`
    return +p.host && ports.filter((x) => x.host === p.host && x.proto === p.proto && x.ip === p.ip).length > 1 ? t`Host port ${p.host} is a duplicate` : ''
  }
  const badSource = (m: Mount) => !!(m.source || m.target) && (!m.source || (named(m.source) && !VOLUME.test(m.source)))
  const mountErr = (m: Mount) =>
    !m.source && !m.target
      ? ''
      : !m.source
        ? t`Choose a host folder or enter a volume name`
        : badSource(m)
          ? t`Volume names can only contain letters, numbers, _ . -`
          : !m.target.startsWith('/')
            ? t`Container path must start with /`
            : ''
  const info = nets.find((n) => n.name === net)
  const managed = docker?.projects.find((p) => p.name === editing?.project)
  const mac = info?.driver === 'macvlan'
  const usedIps = (n: Network) => new Set([n.gateway, ...others.flatMap((c) => c.networks.filter((x) => x.network === n.name).map((x) => x.ip))])
  const ipErr = !mac
    ? ''
    : !isIp(ip)
      ? t`Enter a valid IP address`
      : info.ipRange && !inCidr(ip, info.ipRange)
        ? t`Must be within ${info.ipRange}`
        : usedIps(info).has(ip)
          ? t`${ip} is already in use`
          : ''
  const nameErr = !name
    ? t`Enter a container name`
    : !NAME.test(name)
      ? t`Letters, numbers, - _ . only, 2–63 characters`
      : !busy && others.some((c) => c.name === name)
        ? t`A container with this name already exists`
        : ''
  const memErr = mem && +mem < 64 ? t`At least 64 MB. Leave empty for no limit` : ''
  const invalid = !!nameErr || !img || !!memErr || !!ipErr || ports.some(portErr) || mounts.some(mountErr) || env.some((e) => e.v && !e.k)

  /** After an image is chosen, prefill the image's own ports and data directories; leave what the user already filled */
  const pick = async (ref: string, cur: { name: string; ports: Port[]; mounts: Mount[] } = { name, ports, mounts }) => {
    setImg(ref)
    auto.current.ref = ref
    if (!ref) return
    const d = await imageDefaults(ref).catch(() => null)
    if (!d || auto.current.ref !== ref) return
    const a = auto.current
    const same = (x: unknown, y: unknown) => JSON.stringify(x) === JSON.stringify(y)
    const words = ref
      .split('@')[0]
      .replace(/:[^:/]+$/, '')
      .split('/')
      .filter((w) => w !== 'latest')
    const base = (words.pop() ?? '').replace(/[^\w.-]/g, '-')
    // If a container with the same name exists, add -2, -3
    let n = base
    for (let k = 2; others.some((c) => c.name === n); k++) n = `${base}-${k}`
    if (cur.name && cur.name !== a.name) n = cur.name
    // If the host port is taken by another container, look for a free one further on
    const taken = new Set(others.flatMap((c) => c.ports.map((p) => `${p.host}/${p.proto}`)))
    const ps = d.ports.map((p) => {
      const [ct, proto = 'tcp'] = p.split('/')
      let host = +ct
      while (taken.has(`${host}/${proto}`) && host < 65535) host++
      taken.add(`${host}/${proto}`)
      return { host: String(host), ct, proto, ip: '' }
    })
    const ms = d.volumes.map((t) => ({ source: `${d.apps}/${n}/${t.split('/').filter(Boolean).pop() ?? 'data'}`, target: t, ro: false }))
    setName(n)
    if (!cur.ports.some((p) => p.ct) || same(cur.ports, a.ports)) setPorts(ps)
    if (!cur.mounts.some((m) => m.target) || same(cur.mounts, a.mounts)) setMounts(ms)
    auto.current = { ref, name: n, ports: ps, mounts: ms }
  }

  useEffect(() => {
    if (!at) return
    setTried(false)
    setBusy(false)
    setReady(!at.edit)
    const fill = (f: Form) => {
      setName(f.name)
      setImg(f.image)
      setPorts(f.ports.map((p) => ({ host: String(p.host), ct: String(p.container), proto: p.proto, ip: p.ip })))
      setMounts(f.mounts)
      setEnv(f.env.map((e) => ({ k: e.split('=')[0], v: e.slice(e.indexOf('=') + 1) })))
      setRestart(f.restart || 'no')
      setMem(f.memory ? String(Math.round(f.memory / MB)) : '')
      setStart(f.start)
      setNet(f.network || 'bridge')
      setIp(f.ip)
      // Expand more settings only if defaults were changed
      setMore(f.network !== 'bridge' || (f.restart || 'no') !== 'unless-stopped' || !!f.memory)
      setPasting(false)
      setCmd('')
      setCmdErr('')
      setNote(null)
      auto.current = { ref: '', name: '', ports: [], mounts: [] }
      setReady(true)
      if (!at.edit && at.image) void pick(at.image, { name: f.name, ports: [], mounts: [] })
    }
    if (at.edit)
      loadForm(at.edit).then(fill, (e: Error) => {
        toast.error(t`Couldn't read the container settings`, { desc: e.message })
        onClose()
      })
    else fill({ name: '', image: at.image || '', ports: [], mounts: [], env: [], restart: 'unless-stopped', memory: 0, network: 'bridge', ip: '', start: true })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [at]) // Fill in only on open

  /** Fill the form from a docker run command; tell the user about the parts that cannot be used */
  const importRun = () => {
    const r = parseRun(cmd)
    if (typeof r === 'string') return setCmdErr(r)
    const left = [...r.skipped]
    auto.current = { ref: '', name: '', ports: [], mounts: [] }
    setImg(r.image)
    setName(
      r.name ||
        r.image
          .split('/')
          .pop()!
          .split(/[:@]/)[0]
          .replace(/[^\w.-]/g, '-'),
    )
    setPorts(r.ports)
    setMounts(r.mounts)
    setEnv(r.env)
    if (r.restart) {
      if (['unless-stopped', 'always', 'on-failure', 'no'].includes(r.restart)) setRestart(r.restart)
      else left.push(`--restart ${r.restart}`)
    }
    if (r.network) {
      if (nets.some((n) => n.name === r.network)) setNet(r.network)
      else left.push(t`--network ${r.network} (no such network)`)
    }
    setMem(r.memory)
    if ((r.network && r.network !== 'bridge') || r.restart || r.memory) setMore(true)
    const got = [r.ports.length && t`${r.ports.length} ports`, r.mounts.length && t`${r.mounts.length} mounts`, r.env.length && t`${r.env.length} variables`].filter(Boolean).join(t`, `)
    setNote({ text: (got ? t`Filled in the image, name, ${got}.` : t`Filled in the image and name.`) + (left.length ? t` Not used: ${left.join(t`, @clause`)}` : ''), warn: r.warn.join(t`; `) })
    setPasting(false)
    setCmdErr('')
  }

  const submit = async () => {
    setTried(true)
    if (invalid || !ready) return
    const body: Form = {
      name,
      image: img,
      ports: ports.filter((p) => p.ct).map((p) => ({ host: +p.host, container: +p.ct, proto: p.proto, ip: p.ip })),
      mounts: mounts.filter((m) => m.target),
      env: env.filter((e) => e.k).map((e) => `${e.k}=${e.v}`),
      restart,
      memory: +mem * MB,
      network: net,
      // After the network changes, the old fixed address no longer applies
      ip: mac || (info && ip && info.subnet && inCidr(ip, info.subnet)) ? ip : '',
      start,
    }
    setBusy(true)
    const ok = editing ? await change('PUT', `containers/${editing.id}`, body, t`Rebuilt ${name} with the new settings`) : await change('POST', 'containers', body, t`Created container ${name}`)
    setBusy(false)
    if (ok) onClose()
  }

  return (
    <Dialog
      open={!!at}
      onClose={onClose}
      size="lg"
      title={editing ? t`Edit ${editing.name}` : t`Create container`}
      desc={editing ? t`Saving rebuilds the container with the new settings. Mounted data isn't affected.` : undefined}
      footer={
        <DialogActions onCancel={onClose} form="create-ct" loading={busy} disabled={!ready}>
          {editing ? t`Save and rebuild` : t`Create`}
        </DialogActions>
      }
    >
      {!ready ? (
        <div className="flex justify-center py-16 text-sub">
          <Spinner />
        </div>
      ) : (
        <form id="create-ct" className="space-y-6" onSubmit={(e) => (e.preventDefault(), void submit())}>
          {editing?.project && (
            <Callout
              tone="warn"
              title={t`This container is managed by the Compose project ${editing.project}`}
              action={
                managed &&
                !managed.reason && (
                  <Button size="sm" onClick={() => (onClose(), onEditStack(editing.project!))}>
                    {t`Edit Compose file`}
                  </Button>
                )
              }
            >
              {managed?.keeper
                ? t`Changes saved here take effect right away, but ${managed.keeper} will revert them when it redeploys. To keep them, make the change in ${managed.keeper}, or let YesNAS manage the project from its details.`
                : managed?.reason
                  ? t`Changes saved here take effect right away, but will be reverted when the project redeploys.`
                  : t`Changes here will be overwritten by the Compose file when the project redeploys. Edit the Compose file instead.`}
            </Callout>
          )}
          {!editing &&
            (pasting ? (
              <div className="space-y-2">
                <textarea
                  autoFocus
                  value={cmd}
                  onChange={(e) => (setCmd(e.target.value), setCmdErr(''))}
                  placeholder="docker run -d -p 8080:80 --name web nginx"
                  spellCheck={false}
                  className="field block h-28 resize-none py-2.5 font-mono text-[13px] leading-5"
                  aria-label={t`docker run command`}
                />
                {cmdErr && <p className="text-xs text-red-300">{cmdErr}</p>}
                <div className="flex gap-2">
                  <Button size="sm" disabled={!cmd.trim()} onClick={importRun}>
                    {t`Parse and fill in`}
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => (setPasting(false), setCmdErr(''))}>
                    {t`Cancel`}
                  </Button>
                </div>
              </div>
            ) : (
              <div className="space-y-1">
                <button type="button" onClick={() => setPasting(true)} className="flex items-center gap-1.5 text-[13px] text-accent hover:underline">
                  <Icon d={ICON.terminal} size={13} stroke={2} />
                  {t`Fill in from a docker run command`}
                </button>
                {note && <p className="text-xs leading-5 text-sub">{note.text}</p>}
                {note?.warn && <p className="text-xs leading-5 text-orange-300">{note.warn}</p>}
              </div>
            ))}
          <div className="grid gap-5 sm:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
            <Field label={t`Images`} error={tried && !img && t`Choose an image`}>
              {(id) =>
                editing ? (
                  <Input id={id} value={img} disabled title={img} className="font-mono text-[13px] text-sub" />
                ) : (
                  <Select id={id} mono value={img} onChange={(v) => void pick(v)} placeholder={t`Search images`} options={[...(img && !tags.includes(img) ? [img] : []), ...tags]} />
                )
              }
            </Field>
            <Field label={t`Name`} error={tried && nameErr}>
              {(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} placeholder={t`e.g. nginx`} invalid={tried && !!nameErr} autoComplete="off" />}
            </Field>
          </div>

          <Rows
            label={t`Port mappings`}
            items={ports}
            onChange={setPorts}
            blank={PORT}
            addText={t`Add port`}
            render={(p, set) => (
              <div>
                <div className="grid grid-cols-[1fr_auto_1fr_88px] items-center gap-2">
                  <Input
                    value={p.host}
                    onChange={(e) => set({ host: e.target.value.replace(/\D/g, '') })}
                    placeholder={t`Host port`}
                    inputMode="numeric"
                    className="font-mono"
                    aria-label={t`Host port`}
                    invalid={tried && !!portErr(p)}
                  />
                  <Icon d={ICON.chevronRight} size={13} stroke={2} className="text-mute" />
                  <Input
                    value={p.ct}
                    onChange={(e) => set({ ct: e.target.value.replace(/\D/g, '') })}
                    placeholder={t`Container port`}
                    inputMode="numeric"
                    className="font-mono"
                    aria-label={t`Container port`}
                    invalid={tried && !!portErr(p)}
                  />
                  <Select
                    label={t`Protocol`}
                    value={p.proto}
                    onChange={(proto) => set({ proto })}
                    options={[
                      { id: 'tcp', name: 'TCP' },
                      { id: 'udp', name: 'UDP' },
                    ]}
                  />
                </div>
                {tried && portErr(p) && <p className="mt-1 text-xs text-red-300">{portErr(p)}</p>}
              </div>
            )}
          />

          <Rows
            label={t`Storage mounts`}
            items={mounts}
            onChange={setMounts}
            blank={MOUNT}
            addText={t`Add mount`}
            render={(m, set) => (
              <div>
                <div className="grid items-center gap-2 sm:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)]">
                  <PathInput vols={vols} value={m.source} onChange={(source) => set({ source })} placeholder={t`Host folder or volume name`} invalid={tried && badSource(m)} />
                  <Icon d={ICON.chevronRight} size={13} stroke={2} className="text-mute max-sm:hidden" />
                  <Input
                    value={m.target}
                    onChange={(e) => set({ target: e.target.value })}
                    placeholder={t`Container path`}
                    className="font-mono text-[13px]"
                    aria-label={t`Container path`}
                    invalid={tried && !!mountErr(m) && !m.target.startsWith('/')}
                  />
                </div>
                {tried && mountErr(m) && <p className="mt-1 text-xs text-red-300">{mountErr(m)}</p>}
              </div>
            )}
          />

          <Rows
            label={t`Environment variables`}
            items={env}
            onChange={setEnv}
            blank={{ k: '', v: '' }}
            addText={t`Add variable`}
            render={(e, set) => (
              <div className="grid grid-cols-2 gap-2">
                <Input
                  value={e.k}
                  onChange={(ev) => set({ k: ev.target.value.replace(/[=\s]/g, '') })}
                  placeholder={t`Name`}
                  className="font-mono text-[13px]"
                  aria-label={t`Variable name`}
                  invalid={tried && !!e.v && !e.k}
                  autoComplete="off"
                  spellCheck={false}
                />
                <Input
                  value={e.v}
                  onChange={(ev) => set({ v: ev.target.value })}
                  placeholder={t`Value`}
                  className="font-mono text-[13px]"
                  aria-label={t`Variable value`}
                  autoComplete="off"
                  spellCheck={false}
                />
              </div>
            )}
          />

          <div className="flex flex-wrap gap-2">
            {!ports.length && <Chip onClick={() => setPorts([PORT])}>{t`Port mappings`}</Chip>}
            {!mounts.length && <Chip onClick={() => setMounts([MOUNT])}>{t`Storage mounts`}</Chip>}
            {!env.length && <Chip onClick={() => setEnv([{ k: '', v: '' }])}>{t`Environment variables`}</Chip>}
            <Chip on={more} onClick={() => setMore(!more)}>
              {t`Network, restart and memory`}
            </Chip>
          </div>

          {more && (
            <div className="grid gap-5 sm:grid-cols-3">
              <Field label={t`Network`}>
                {(id) => (
                  <Select
                    id={id}
                    value={net}
                    onChange={(v) => {
                      const n = nets.find((x) => x.name === v)
                      setNet(v)
                      setIp(n?.driver === 'macvlan' ? freeIp(n.ipRange || n.subnet, usedIps(n)) : '')
                    }}
                    options={[
                      ...(info ? [] : [{ id: net, name: net }]),
                      ...nets
                        .filter((n) => !n.project || n.name === net)
                        .map((n) => ({
                          id: n.name,
                          name: n.name,
                          sub: n.driver === 'macvlan' ? t`Local network IP` : n.driver === 'host' ? t`Host network` : n.driver === 'null' ? t`No network` : undefined,
                        })),
                    ]}
                  />
                )}
              </Field>
              <Field label={t`Restart policy`}>
                {(id) => (
                  <Select
                    id={id}
                    value={restart}
                    onChange={setRestart}
                    options={[
                      { id: 'unless-stopped', name: t`Unless stopped`, hint: t`Recommended` },
                      { id: 'always', name: t`Always` },
                      { id: 'on-failure', name: t`On failure` },
                      { id: 'no', name: t`Never` },
                    ]}
                  />
                )}
              </Field>
              <Field label={t`Memory limit`} error={tried && memErr}>
                {(id) => <Input id={id} type="number" min={64} value={mem} onChange={(e) => setMem(e.target.value)} placeholder={t`No limit`} suffix="MB" invalid={tried && !!memErr} />}
              </Field>
              {mac && (
                <Field label={t`IP address`} hint={t`Local network ${info.ipRange || info.subnet}`} error={tried && ipErr}>
                  {(id) => <Input id={id} value={ip} onChange={(e) => setIp(e.target.value.trim())} className="font-mono" invalid={tried && !!ipErr} />}
                </Field>
              )}
            </div>
          )}
          <Checkbox checked={start} onChange={setStart}>
            <span>{editing ? t`Start after saving` : t`Start after creating`}</span>
          </Checkbox>
        </form>
      )}
    </Dialog>
  )
}
