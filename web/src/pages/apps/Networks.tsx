import { useEffect, useState } from 'react'
import { Highlight } from '../../components/Highlight'
import { change } from '../../api/docker'
import type { Container, Engine, Network } from '../../api/types'
import { DataTable, type Column } from '../../components/DataTable'
import { Field, Input, SearchInput, Segmented, Select } from '../../components/form'
import { ICON } from '../../components/icons'
import { Dialog, Menu, type MenuItem } from '../../components/overlay'
import { Badge, Callout, CardTitle, DialogActions, EmptyState } from '../../components/ui'
import { inCidr, ipAt, isCidr, isIp, overlaps, sizeOf, within } from '../../lib/cidr'
import { confirm } from '../../lib/confirm'
import { copyText } from '../../lib/copy'
import { t } from '../../lib/i18n'
import { ContainerChips } from './ContainerChips'
import { NameCell } from './NameCell'

const LAN = { label: t`Local network IP`, tone: 'ok', desc: t`Containers get their own local network address, like a separate device` } as const
const DRIVER: Record<string, { label: string; tone: 'info' | 'ok' | 'muted'; desc: string }> = {
  bridge: { label: t`Bridge`, tone: 'muted', desc: t`Containers can reach each other and serve through port mappings` },
  host: { label: t`Host`, tone: 'info', desc: t`Uses the NAS's network directly, no port mappings needed` },
  macvlan: LAN,
  ipvlan: LAN,
  null: { label: t`No network`, tone: 'muted', desc: t`Fully isolated, not connected to any network` },
}
const BUILTIN = ['bridge', 'host', 'none']
const kind = (n: Network) => DRIVER[n.driver] ?? { label: n.driver, tone: 'muted' as const, desc: n.driver }

export function Networks({ docker, cts, creating, onCreated }: { docker: Engine; cts: Container[]; creating: boolean; onCreated: () => void }) {
  const { networks } = docker
  const [q, setQ] = useState('')
  const usersOf = (n: Network) => cts.flatMap((c) => c.networks.filter((x) => x.network === n.name).map((x) => ({ c, sub: x.ip })))

  const menuOf = (n: Network): MenuItem[] => {
    const users = usersOf(n).length
    const why = BUILTIN.includes(n.name) ? t`Built-in Docker network` : n.project ? t`Managed by Compose project ${n.project}` : users ? t`Used by ${users} containers` : ''
    return [
      ...(n.subnet ? ([{ label: t`Copy subnet`, icon: ICON.copy, onSelect: () => copyText(n.subnet, t`Subnet copied`) }, { divider: true }] as MenuItem[]) : []),
      {
        label: why ? t`Delete (${why})` : t`Delete network`,
        icon: ICON.trash,
        danger: true,
        disabled: !!why,
        onSelect: async () => {
          if (await confirm({ title: t`Delete network ${n.name}?`, desc: t`You won't be able to choose this network for new containers.`, confirmText: t`Delete`, danger: true }))
            await change('DELETE', `docker/networks/${encodeURIComponent(n.name)}`, undefined, t`Deleted network ${n.name}`)
        },
      },
    ]
  }

  const columns: Column<Network>[] = [
    {
      key: 'name',
      header: t`Name`,
      width: 'minmax(0,1fr)',
      cell: (n) => (
        <NameCell
          q={q}
          icon={n.driver === 'host' ? ICON.monitor : n.driver === 'null' ? ICON.x : ICON.globe}
          tone={kind(n) === LAN ? 'bg-ok/10 text-ok' : undefined}
          name={n.name}
          tag={BUILTIN.includes(n.name) ? t`System` : n.internal && t`Internal only`}
          project={n.project}
          sub={kind(n).desc}
        />
      ),
    },
    { key: 'driver', header: t`Type`, width: '88px', show: 'sm', cell: (n) => <Badge tone={kind(n).tone}>{kind(n).label}</Badge> },
    {
      key: 'subnet',
      header: t`Subnet`,
      width: 'minmax(0,0.8fr)',
      show: 'lg',
      cell: (n) =>
        n.subnet ? (
          <div className="min-w-0 font-mono text-xs">
            <div className="truncate text-ink-2">
              <Highlight text={n.subnet} q={q} />
            </div>
            <div className="mt-0.5 truncate text-[11px] text-mute">{n.parent ? `${n.parent}${n.ipRange && ` · ${t`assigns ${n.ipRange}`}`}` : n.gateway && t`Gateway ${n.gateway}`}</div>
          </div>
        ) : (
          <span className="text-xs text-mute">—</span>
        ),
    },
    { key: 'users', header: t`Containers`, width: 'minmax(0,1.3fr)', show: 'md', cell: (n) => <ContainerChips empty={t`No containers`} items={usersOf(n)} /> },
    { key: 'act', header: <span className="sr-only">{t`Actions`}</span>, width: '32px', align: 'right', cell: (n) => <Menu label={t`More actions for ${n.name}`} items={menuOf(n)} /> },
  ]
  const needle = q.trim().toLowerCase()
  const shown = networks.filter((n) => [n.name, n.project, n.subnet, kind(n).label, ...usersOf(n).flatMap((u) => [u.c.name, u.sub])].join('\n').toLowerCase().includes(needle))
  return (
    <>
      <section className="card">
        <CardTitle title={t`Networks`} meta={t`${networks.length} · Compose projects create their own networks`}>
          <SearchInput value={q} onChange={setQ} placeholder={t`Search networks, containers or IPs`} className="w-full sm:w-52" />
        </CardTitle>
        <DataTable columns={columns} rows={shown} rowKey={(n) => n.id} rowMenu={menuOf} empty={<EmptyState icon={ICON.search} title={t`No networks match "${q.trim()}"`} />} />
      </section>
      <CreateNetwork open={creating} docker={docker} onClose={onCreated} />
    </>
  )
}

type Draft = { name: string; driver: 'bridge' | 'macvlan'; subnet: string; gateway: string; parent: string; ipRange: string }

/** Recommended address range: for /24 and larger subnets use .208/28, avoiding the low range routers' DHCP commonly uses */
const suggest = (subnet: string) => (isCidr(subnet) && +subnet.split('/')[1] <= 24 ? `${ipAt(subnet, 208)}/28` : '')
const lanOf = (f: Engine['ifaces'][number]) => ({ parent: f.name, subnet: f.subnet, gateway: f.gateway, ipRange: suggest(f.subnet) })

function blank(driver: Draft['driver'], d: Engine): Draft {
  const empty = { name: '', driver, subnet: '', gateway: '', parent: '', ipRange: '' }
  if (driver === 'macvlan') {
    // Prefer a network card that has no macvlan network yet
    const f = d.ifaces.find((x) => !d.networks.some((n) => n.parent === x.name)) ?? d.ifaces[0]
    return { ...empty, name: 'lan', ...(f && lanOf(f)) }
  }
  const used = [...d.networks, ...d.ifaces].filter((n) => isCidr(n.subnet))
  let x = 0
  while (x < 255 && used.some((n) => overlaps(n.subnet, `10.89.${x}.0/24`))) x++
  return { ...empty, subnet: `10.89.${x}.0/24`, gateway: `10.89.${x}.1` }
}

function errorsOf(n: Draft, d: Engine) {
  const e: Partial<Record<keyof Draft, string>> = {}
  if (!/^[a-zA-Z0-9][\w.-]{1,62}$/.test(n.name)) e.name = t`Start with a letter or number. Can include _ . -, 2–63 characters`
  else if (d.networks.some((x) => x.name === n.name)) e.name = t`A network with this name already exists`
  if (!isCidr(n.subnet)) e.subnet = t`Format: 192.168.1.0/24`
  else {
    const clash = d.networks.find((x) => isCidr(x.subnet) && overlaps(x.subnet, n.subnet))
    const lan = n.driver === 'bridge' && d.ifaces.find((x) => overlaps(x.subnet, n.subnet))
    if (clash) e.subnet = t`Overlaps with network ${clash.name} (${clash.subnet})`
    else if (lan) e.subnet = t`Overlaps with the local network (${lan.subnet}) and would make the NAS unreachable`
  }
  if (!isIp(n.gateway)) e.gateway = t`Enter a valid IP address`
  else if (isCidr(n.subnet) && !inCidr(n.gateway, n.subnet)) e.gateway = t`Gateway is outside the subnet`
  if (n.driver === 'macvlan') {
    if (!n.parent) e.parent = t`No network adapters available`
    if (!/\/\d+$/.test(n.ipRange) || !isCidr(n.ipRange)) e.ipRange = t`Format: 192.168.1.200/29`
    else if (isCidr(n.subnet) && !within(n.ipRange, n.subnet)) e.ipRange = t`Range must be within the subnet`
    else if (isIp(n.gateway) && inCidr(n.gateway, n.ipRange)) e.ipRange = t`Range can't include the gateway`
  }
  return e
}

function CreateNetwork({ open, docker, onClose }: { open: boolean; docker: Engine; onClose: () => void }) {
  const [n, setN] = useState<Draft>(() => blank('bridge', docker))
  const [tried, setTried] = useState(false)
  useEffect(() => {
    if (open) (setN(blank('bridge', docker)), setTried(false))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]) // Reset only on open
  const set = (p: Partial<Draft>) => setN((x) => ({ ...x, ...p }))
  const errs = errorsOf(n, docker)
  const err = (k: keyof Draft) => (tried ? errs[k] : undefined)
  const mac = n.driver === 'macvlan'
  const submit = async () => {
    setTried(true)
    if (!Object.keys(errs).length && (await change('POST', 'docker/networks', n, t`Created network ${n.name}`, mac ? t`Containers can use local network addresses in ${n.ipRange}` : n.subnet)))
      onClose()
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="lg"
      title={t`New network`}
      footer={
        <DialogActions onCancel={onClose} form="create-net">
          {t`Create`}
        </DialogActions>
      }
    >
      <form id="create-net" onSubmit={(e) => (e.preventDefault(), void submit())} className="space-y-5">
        <Segmented
          label={t`Network type`}
          value={n.driver}
          onChange={(d) => (setN(blank(d, docker)), setTried(false))}
          options={[
            { id: 'bridge', name: t`Bridge network` },
            { id: 'macvlan', name: t`Own IP on local network` },
          ]}
        />
        <p className="-mt-2 text-[13px] leading-5 text-sub">
          {mac
            ? t`Containers join your local network like separate devices, with their own IPs that your router can see. Good for apps like AdGuard and Home Assistant that need their own address or broadcast.`
            : t`A custom internal network. Containers on it can reach each other by name and still serve through port mappings.`}
        </p>
        <div className="grid gap-5 sm:grid-cols-2">
          <Field label={t`Name`} error={err('name')}>
            {(id) => (
              <Input
                id={id}
                value={n.name}
                onChange={(e) => set({ name: e.target.value })}
                placeholder={mac ? 'lan' : t`e.g. backend`}
                className="font-mono"
                autoComplete="off"
                spellCheck={false}
                invalid={!!err('name')}
              />
            )}
          </Field>
          {mac && (
            <Field label={t`Network adapter@physical`} error={err('parent')}>
              {(id) => (
                <Select
                  id={id}
                  value={n.parent}
                  onChange={(v) => {
                    const f = docker.ifaces.find((x) => x.name === v)
                    if (f) set(lanOf(f))
                  }}
                  options={docker.ifaces.map((f) => ({ id: f.name, name: f.name, hint: f.subnet }))}
                />
              )}
            </Field>
          )}
          <Field label={t`Subnet`} hint={mac ? t`Same as the adapter's local network` : undefined} error={err('subnet')}>
            {(id) => <Input id={id} value={n.subnet} onChange={(e) => set({ subnet: e.target.value.trim() })} className="font-mono" invalid={!!err('subnet')} />}
          </Field>
          <Field label={t`Gateway`} hint={mac ? t`Usually your router's address` : undefined} error={err('gateway')}>
            {(id) => <Input id={id} value={n.gateway} onChange={(e) => set({ gateway: e.target.value.trim() })} className="font-mono" invalid={!!err('gateway')} />}
          </Field>
          {mac && (
            <Field
              label={t`Address range for containers`}
              hint={isCidr(n.ipRange) ? t`${ipAt(n.ipRange, 0)} – ${ipAt(n.ipRange, sizeOf(n.ipRange) - 1)}, ${sizeOf(n.ipRange)} addresses` : undefined}
              error={err('ipRange')}
              className="sm:col-span-2"
            >
              {(id) => <Input id={id} value={n.ipRange} onChange={(e) => set({ ipRange: e.target.value.trim() })} className="font-mono" invalid={!!err('ipRange')} />}
            </Field>
          )}
        </div>
        {mac && (
          <Callout tone="warn" title={t`Reserve this range on your router`}>
            {t`Exclude ${n.ipRange || t`this range`} from your router's DHCP range so it doesn't conflict with phones and computers. Due to a macvlan limitation, the NAS itself can't reach these containers directly. Other devices on the local network aren't affected.`}
          </Callout>
        )}
      </form>
    </Dialog>
  )
}
