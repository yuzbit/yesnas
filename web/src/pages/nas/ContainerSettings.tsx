import { Place } from '../../api/place'
import { useEffect, useState } from 'react'
import { change, engine, loadEngine, loadSpace, space } from '../../api/docker'
import { containers } from '../../api/live'
import { loadSharing, sharing } from '../../api/sharing'
import { usePoll } from '../../lib/hooks'
import { request } from '../../lib/http'
import { Select } from '../../components/form'
import { ICON } from '../../components/icons'
import { Dialog, Menu } from '../../components/overlay'
import { PathPicker } from '../../components/PathPicker'
import { DialogRow, NavRow, SettingRow, SettingsPanel } from '../../components/Settings'
import { Bar, Button, Callout, DialogActions, EmptyState, Spinner, Toggle } from '../../components/ui'
import { isCidr, overlaps } from '../../lib/cidr'
import { cn } from '../../lib/cn'
import { confirm, prompt } from '../../lib/confirm'
import { bytes } from '../../lib/format'
import { useStore } from '../../lib/store'
import { t } from '../../lib/i18n'
import { pruneImages } from '../apps/Images'
import { Setup } from './Setup'

type Daemon = { mirrors: string[]; logDriver: string; logMax: string; subnet: string; ipv6: boolean; liveRestore: boolean }
type Prefs = { off: string[]; prune: boolean; pruneEvery: 'daily' | 'weekly' | 'monthly' }
type View = Prefs & {
  dir: string
  apps: string
  daemon: Daemon
  setup: string
  root: string
  driver: string
  cgroup: string
  lost: string
  /** Docker's data is on its way to another folder */ shift?: { step: string; pct: number }
}
type Props = { s: View; save: (p: Partial<Prefs>) => Promise<boolean>; apply: (d: Partial<Daemon>, what: string) => Promise<boolean>; move: (dir: string) => void }

/** Container service settings: changes take effect immediately, no "Save" button */
export function ContainerSettings() {
  const [s, setS] = useState<View | null | undefined>(undefined)
  const [busy, setBusy] = useState(false)
  const [picking, setPicking] = useState(false)
  const [folder, setFolder] = useState(false)
  const vols = useStore(sharing)?.volumes ?? []
  const docker = useStore(engine)
  const cts = useStore(containers) ?? []
  const load = () => request<View>('/api/v1/docker/settings').then(setS, () => setS(null))
  usePoll(() => s?.shift && load(), s?.shift ? 2000 : 0)
  useEffect(() => {
    void load()
    void loadEngine()
    void loadSpace()
    void loadSharing()
  }, [])
  if (s === null) return <EmptyState title={t`Docker isn't responding`} />
  if (!s)
    return (
      <div className="flex justify-center py-24 text-sub">
        <Spinner />
      </div>
    )

  const send = async (path: string, body: unknown, done: string) => {
    const v = await change<View>('POST', path, body, done)
    if (v) setS(v)
    else void load()
    return !!v
  }
  const { daemon, dir: _p, apps: _a, setup: _, root: _r, driver: _d, cgroup: _c, lost: _l, shift: _s, ...prefs } = s
  const save = (p: Partial<Prefs>) => {
    setS({ ...s, ...p })
    return send('docker/settings', { ...prefs, ...p }, t`Saved`)
  }
  const apply = async (d: Partial<Daemon>, what: string) => {
    // The image server can be hot-reloaded; the rest need a Docker restart
    const restart = Object.keys(d).some((k) => k !== 'mirrors')
    if (
      restart &&
      !(await confirm({ title: t`Change ${what}?`, desc: t`Docker needs to restart. All containers will stop for up to a minute, then resume automatically.`, confirmText: t`Change and restart` }))
    )
      return false
    setBusy(true)
    const ok = await send('docker/daemon', { ...daemon, ...d }, t`${what} changed`)
    setBusy(false)
    return ok
  }
  const move = async (dir: string) => {
    const to = dir ? `${dir.replace(/\/+$/, '').replace(/\/docker$/, '')}/docker` : t`Default location`
    const ok = await confirm({
      title: dir ? t`Change the Docker folder to ${to}?` : t`Reset the Docker folder to the default?`,
      desc: s.lost
        ? t`Docker starts over there. Containers and images in the missing folder won't be shown, so you'll need to reinstall them.`
        : t`Containers, images and their data move along. Apps stop for a moment at the end and then start again by themselves.`,
      confirmText: s.lost ? t`Change and restart` : t`Move`,
      danger: !!s.lost,
    })
    if (!ok) return
    setBusy(true)
    await send('docker/place', { dir, move: [] }, s.lost ? t`Docker folder changed` : t`Moving started`)
    setBusy(false)
    void loadEngine()
  }
  const props = { s, save, apply, move }
  return (
    <div className="space-y-4">
      <Setup command={s.setup} />
      {s.lost && (
        <Callout tone="bad" title={t`Can't find the Docker folder`} action={<Button size="sm" onClick={() => setPicking(true)}>{t`Choose again`}</Button>}>
          {t`${s.lost.replace(/\/\.engine$/, '')} is missing, so Docker didn't start. The storage pool may be unmounted or deleted.`}
        </Callout>
      )}
      <div className={cn('grid grid-cols-1 gap-y-4 transition-opacity', busy && 'pointer-events-none opacity-45')} aria-busy={busy}>
        <PathPicker
          vols={vols}
          open={picking}
          value={s.dir}
          title={t`Docker folder`}
          note={t`App data and images go in a docker folder inside the folder you choose.`}
          onClose={() => setPicking(false)}
          onPick={(dir) => void move(dir)}
        />
        <SettingsPanel title="Docker">
          <NavRow title={t`Version`} value={docker ? `${docker.version}${docker.compose ? ` · Compose ${docker.compose}` : ''}` : '—'} />
          <NavRow title={t`Containers`} value={t`${cts.filter((c) => c.state === 'running').length} of ${cts.length} running`} />
          <NavRow title={t`Storage driver`} value={<span className="font-mono">{`${s.driver} · cgroup v${s.cgroup}`}</span>} />
          <NavRow
            title={t`Docker folder`}
            desc={
              s.shift && (
                <span className="mt-1.5 block max-w-md">
                  {[s.shift.step, `${Math.floor(s.shift.pct)}%`].filter(Boolean).join(' · ')}
                  <Bar pct={s.shift.pct} tone="bg-accent" className="mt-1.5" />
                </span>
              )
            }
            value={
              <span className="font-mono" title={s.apps}>
                <Place path={s.apps} />
              </span>
            }
            onClick={s.shift || s.setup ? undefined : () => setFolder(true)}
          />
          <Dialog open={folder} onClose={() => setFolder(false)} size="sm" title={t`Docker folder`} footer={<Button onClick={() => setFolder(false)}>{t`Close`}</Button>}>
            <div>
              <DialogRow
                label={t`Location`}
                desc={
                  <span className="font-mono">
                    <Place path={s.apps} />
                  </span>
                }
              >
                <Button size="sm" onClick={() => (setFolder(false), setPicking(true))}>
                  {t`Change`}
                </Button>
              </DialogRow>
              {s.dir && (
                <DialogRow label={t`Reset to default`}>
                  <Button size="sm" variant="ghost" onClick={() => (setFolder(false), void move(''))}>
                    {t`Reset`}
                  </Button>
                </DialogRow>
              )}
            </div>
            <p className="mt-3 text-xs leading-5 text-sub">{t`App data and images go in a docker folder inside the folder you choose.`}</p>
          </Dialog>
        </SettingsPanel>
        <SettingsPanel title={t`Storage space`}>
          <Storage {...props} />
        </SettingsPanel>
        <SettingsPanel title={t`Container defaults`}>
          <Defaults {...props} />
        </SettingsPanel>
        <Registries {...props} />
      </div>
    </div>
  )
}

/** Cannot be changed when the root component is not up to date */
const Off = ({ when, children }: { when: boolean; children: React.ReactNode }) => (
  <div className={cn('flex items-center gap-2', when && 'pointer-events-none opacity-45')} inert={when}>
    {children}
  </div>
)

type Speed = number | string | null

/** Common image servers: the first three are fast in China, the last is Google's and also works overseas */
const COMMON = ['https://docker.m.daocloud.io', 'https://docker.1ms.run', 'https://docker.xuanyuan.me', 'https://mirror.gcr.io']

function Registries({ s, save, apply }: Props) {
  const [speed, setSpeed] = useState<Record<string, Speed>>({})
  const on = s.daemon.mirrors
  const all = [...on.map((url) => ({ url, on: true })), ...s.off.filter((u) => !on.includes(u)).map((url) => ({ url, on: false }))]
  const locked = !!s.setup
  const put = async (mirrors: string[], off: string[]) => {
    if (mirrors.join() !== on.join() && !(await apply({ mirrors }, t`Registry mirrors`))) return
    if (off.join() !== s.off.join()) await save({ off })
  }
  const test = async (url: string) => {
    setSpeed((m) => ({ ...m, [url]: null }))
    const r = await request<{ ms: number }>('/api/v1/docker/mirror-test', 'POST', { url }).then(
      (x) => x.ms,
      (e: Error) => e.message,
    )
    setSpeed((m) => ({ ...m, [url]: r }))
  }
  const edit = async (old?: string) => {
    const v = await prompt({
      title: old ? t`Edit registry mirror` : t`Add registry mirror`,
      label: t`Address`,
      value: old ?? 'https://',
      confirmText: old ? t`Save` : t`Add`,
      validate: (x) =>
        !/^https?:\/\/[\w.-]+(:\d+)?(\/.*)?$/.test(x.trim())
          ? t`Must start with http:// or https://`
          : all.some((m) => m.url !== old && m.url === x.trim().replace(/\/+$/, ''))
            ? t`This address is already in the list`
            : '',
    })
    if (!v) return
    const url = v.trim().replace(/\/+$/, '')
    void test(url)
    if (!old) return put([...on, url], s.off)
    return put(
      on.map((x) => (x === old ? url : x)),
      s.off.map((x) => (x === old ? url : x)),
    )
  }

  return (
    <SettingsPanel title={t`Registry mirrors`}>
      <SettingRow title={t`Pull order`} desc={on.length ? t`Tried from top to bottom. Docker Hub is used if none can be reached` : t`None turned on. Images are pulled straight from Docker Hub`}>
        <Button size="sm" disabled={!all.length} onClick={() => all.forEach((m) => void test(m.url))}>
          {t`Test speed`}
        </Button>
        <Button size="sm" icon={ICON.plus} disabled={locked} onClick={() => void edit()}>
          {t`Add`}
        </Button>
      </SettingRow>
      {all.map((m, i) => {
        const sp = speed[m.url]
        return (
          <SettingRow
            key={m.url}
            title={<span className={cn('font-mono text-[13px] font-normal', !m.on && 'text-sub')}>{m.url.replace(/^https?:\/\//, '')}</span>}
            desc={<Latency sp={sp} idle={m.on ? t`#${i + 1}` : t`Disabled`} />}
          >
            <Off when={locked}>
              <Toggle
                on={m.on}
                label={t`Enable ${m.url}`}
                onChange={(v) =>
                  void (v
                    ? put(
                        [...on, m.url],
                        s.off.filter((x) => x !== m.url),
                      )
                    : put(
                        on.filter((x) => x !== m.url),
                        [...s.off.filter((x) => x !== m.url), m.url],
                      ))
                }
              />
            </Off>
            <Menu
              label={t`More actions for ${m.url}`}
              items={[
                { label: t`Test speed`, icon: ICON.bolt, onSelect: () => void test(m.url) },
                { label: t`Edit`, icon: ICON.edit, disabled: locked, onSelect: () => void edit(m.url) },
                { label: t`Move up`, icon: ICON.up, disabled: locked || !m.on || i === 0, onSelect: () => void put(swap(on, i, i - 1), s.off) },
                { label: t`Move down`, icon: ICON.down, disabled: locked || !m.on || i >= on.length - 1, onSelect: () => void put(swap(on, i, i + 1), s.off) },
                { divider: true },
                {
                  label: t`Delete`,
                  icon: ICON.trash,
                  danger: true,
                  disabled: locked && m.on,
                  onSelect: () =>
                    void put(
                      on.filter((x) => x !== m.url),
                      s.off.filter((x) => x !== m.url),
                    ),
                },
              ]}
            />
          </SettingRow>
        )
      })}
      {/* Common addresses not yet added; click to add */}
      {!locked && COMMON.some((u) => !all.some((m) => m.url === u)) && (
        <div className="flex flex-wrap items-center gap-2 border-t border-edge px-5 py-3">
          <span className="mr-1 text-xs text-sub">{t`Popular`}</span>
          {COMMON.filter((u) => !all.some((m) => m.url === u)).map((u) => (
            <button
              key={u}
              type="button"
              onClick={() => (void test(u), void put([...on, u], s.off))}
              className="rounded-md bg-tint/[0.06] px-2.5 py-1 font-mono text-xs text-ink-2 transition-colors hover:bg-tint/[0.1] hover:text-ink"
            >
              + {u.replace(/^https?:\/\//, '')}
            </button>
          ))}
        </div>
      )}
    </SettingsPanel>
  )
}

/** Speed test result; idle when never tested */
function Latency({ sp, idle }: { sp: Speed | undefined; idle: string }) {
  if (sp === null)
    return (
      <span className="inline-flex items-center gap-1.5">
        <Spinner size={11} />
        {t`Testing…@speed`}
      </span>
    )
  if (typeof sp === 'string') return <span className="text-red-300">{sp}</span>
  if (sp != null) return <span className={sp < 500 ? 'text-ok' : 'text-orange-300'}>{t`${sp} ms latency`}</span>
  return <>{idle}</>
}

const swap = (list: string[], a: number, b: number) => {
  const out = [...list]
  ;[out[a], out[b]] = [out[b], out[a]]
  return out
}

function Storage({ s, save }: Props) {
  const used = useStore(space)
  const docker = useStore(engine)
  const cts = useStore(containers) ?? []
  const [cleaning, setCleaning] = useState(false)
  const [auto, setAuto] = useState(false)
  const idle = (docker?.images ?? []).filter((i) => !cts.some((c) => c.imageId === i.id)).reduce((a, i) => a + i.size, 0)
  const usage = [
    { label: t`Images`, n: used?.images ?? 0, cls: 'bg-accent' },
    { label: t`Containers`, n: used?.containers ?? 0, cls: 'bg-[#8b7cf6]' },
    { label: t`Named volumes`, n: Object.values(used?.volumes ?? {}).reduce((a, n) => a + n, 0), cls: 'bg-ok' },
  ]
  const total = usage.reduce((a, u) => a + u.n, 0)
  return (
    <>
      <SettingRow title={t`Space used`} desc={used ? t`${bytes(total)} total` : t`Calculating…`}>
        <Button size="sm" disabled={!idle} loading={cleaning} onClick={() => void pruneImages(idle, setCleaning).then(loadSpace)}>
          {cleaning ? t`Cleaning up` : idle ? t`Clean up images` : t`Nothing to clean up`}
        </Button>
      </SettingRow>
      <div className="flex min-h-[60px] flex-col justify-center border-t border-edge px-5 py-3">
        <div className="flex h-1.5 overflow-hidden rounded-full bg-track">
          {total > 0 && usage.map((u) => <span key={u.label} style={{ width: `${(u.n / total) * 100}%` }} className={cn('h-full border-r-2 border-card last:border-r-0', u.cls)} />)}
        </div>
        <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-xs text-sub">
          {usage.map((u) => (
            <span key={u.label} className="flex items-center gap-1.5">
              <span className={cn('size-2 rounded-sm', u.cls)} />
              {u.label}
              <span className="font-mono text-ink-2">{used ? bytes(u.n) : '—'}</span>
            </span>
          ))}
        </div>
      </div>
      <div className="border-t border-edge">
        <NavRow
          title={t`Clean up images automatically`}
          desc={t`Named volumes may hold important data and are never cleaned up`}
          dot={s.prune ? 'ok' : 'mute'}
          value={s.prune ? EVERY[s.pruneEvery] : t`Not enabled`}
          onClick={() => setAuto(true)}
        />
      </div>
      <PruneDialog s={s} save={save} open={auto} onClose={() => setAuto(false)} />
    </>
  )
}

const EVERY: Record<Prefs['pruneEvery'], string> = { daily: t`Daily`, weekly: t`Weekly (Sun)`, monthly: t`Monthly (1st)` }

/** Automatic image cleanup: on or off and how often, saved together */
function PruneDialog({ s, save, open, onClose }: Pick<Props, 's' | 'save'> & { open: boolean; onClose: () => void }) {
  const [on, setOn] = useState(false)
  const [every, setEvery] = useState<Prefs['pruneEvery']>('weekly')
  const [last, setLast] = useState(false)
  if (open !== last) {
    setLast(open)
    if (open) (setOn(s.prune), setEvery(s.pruneEvery))
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`Clean up images automatically`}
      footer={
        <DialogActions onCancel={onClose} disabled={on === s.prune && every === s.pruneEvery} onClick={async () => (await save({ prune: on, pruneEvery: every })) && onClose()}>
          {t`Save`}
        </DialogActions>
      }
    >
      <div>
        <DialogRow label={t`Clean up images automatically`}>
          <Toggle on={on} label={t`Clean up images automatically`} onChange={setOn} />
        </DialogRow>
        <DialogRow label={t`Cleanup frequency`} desc={t`Runs at 3:30 AM`} off={!on}>
          <Select<Prefs['pruneEvery']>
            size="sm"
            label={t`Cleanup frequency`}
            value={every}
            disabled={!on}
            onChange={setEvery}
            className="w-32"
            options={(Object.keys(EVERY) as Prefs['pruneEvery'][]).map((id) => ({ id, name: EVERY[id] }))}
          />
        </DialogRow>
      </div>
      <p className="mt-3 text-xs leading-5 text-sub">{t`Named volumes may hold important data and are never cleaned up`}</p>
    </Dialog>
  )
}

const SIZES = ['10m', '50m', '100m', '500m']

function Defaults({ s, apply }: Props) {
  const d = s.daemon
  const locked = !!s.setup
  const docker = useStore(engine)
  const bridge = docker?.networks.find((n) => n.name === 'bridge')?.subnet ?? ''
  const file = d.logDriver !== 'journald'
  const editSubnet = async () => {
    const v = await prompt({
      title: t`Default subnet`,
      label: t`Subnet`,
      value: d.subnet || bridge,
      confirmText: t`Save`,
      validate: (x) => {
        const c = x.trim()
        if (!isCidr(c)) return t`For example, 172.17.0.0/16`
        const clash = [...(docker?.ifaces ?? []), ...(docker?.networks ?? []).filter((n) => n.name !== 'bridge')].find((n) => isCidr(n.subnet) && overlaps(n.subnet, c))
        return clash ? t`Overlaps with ${clash.name} (${clash.subnet})` : ''
      },
    })
    if (v) await apply({ subnet: v.trim() }, t`Default subnet`)
  }
  return (
    <>
      {/* One choice says both where the logs go and how big they may grow */}
      <SettingRow
        title={t`Container logs`}
        desc={
          !file
            ? t`Kept in the system log; old entries are cleaned up automatically`
            : d.logMax
              ? t`A file per container; past ${parseInt(d.logMax)} MB the oldest part is dropped`
              : t`A file per container that keeps growing`
        }
      >
        <Off when={locked}>
          <Select
            size="sm"
            label={t`Container logs`}
            value={file ? `json-file:${d.logMax}` : 'journald'}
            onChange={(v) => {
              const [logDriver, logMax = ''] = v.split(':')
              void apply({ logDriver, logMax }, t`Container logs`)
            }}
            className="w-48"
            options={[
              { id: 'journald', name: t`In the system log` },
              ...[...new Set([...SIZES, ...(d.logMax ? [d.logMax] : [])])].map((v) => ({ id: `json-file:${v}`, name: t`In a file, up to ${parseInt(v)} MB` })),
              { id: 'json-file:', name: t`In a file, no limit` },
            ]}
          />
        </Off>
      </SettingRow>
      <NavRow
        title={t`Default subnet`}
        value={d.subnet || bridge ? <span className="font-mono">{d.subnet || bridge}</span> : t`Chosen by Docker`}
        onClick={locked ? undefined : () => void editSubnet()}
      />
      <SettingRow title="IPv6" desc={t`Give containers IPv6 addresses`}>
        <Off when={locked}>
          <Toggle on={d.ipv6} label="IPv6" onChange={(ipv6) => void apply({ ipv6 }, t`IPv6 settings`)} />
        </Off>
      </SettingRow>
    </>
  )
}
