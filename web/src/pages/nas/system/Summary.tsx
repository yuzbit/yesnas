import { containers, host } from '../../../api/live'
import { useCan } from '../../../api/access'
import { channelCount, notify } from '../../../api/notify'
import { remote } from '../../../api/remote'
import { usePhotos } from '../../../api/photos'
import { power, useSticks } from '../../../api/system'
import { NavCard, NavRow } from '../../../components/NavRow'
import { usePhone } from '../../../lib/device'
import { ICON } from '../../../components/icons'
import { Icon } from '../../../components/Icon'
import { Button } from '../../../components/ui'
import { cn } from '../../../lib/cn'
import { useStore } from '../../../lib/store'
import { sharing } from '../../../api/sharing'
import { security } from '../../../api/security'
import type { Props } from './utils'
import { t } from '../../../lib/i18n'

export type SectionId = 'general' | 'network' | 'protect' | 'files' | 'engine' | 'vms' | 'notify' | 'update' | 'power' | 'ai' | 'photos'

/** Page title on a phone; Photos goes by the name it was given (usePhotos) */
export const SECTION_NAME: Record<Exclude<SectionId, 'photos'>, string> = {
  general: t`General`,
  network: t`Network`,
  protect: t`Protection`,
  files: t`File services`,
  engine: 'Docker',
  vms: t`Virtual machines`,
  notify: t`Notifications`,
  update: t`System update`,
  power: t`Power management`,
  ai: t`Smart recognition`,
}

type Tone = 'on' | 'off' | 'info' | 'warn'

/** Overview: device info and power actions; each small block below is a miniature of a settings group, click to jump to it */
export function Summary({ s, onPick, active }: Props & { onPick: (id: SectionId) => void; active?: SectionId }) {
  const h = useStore(host)
  const n = useStore(notify)
  const r = useStore(remote)
  const share = useStore(sharing)
  const guard = useStore(security)
  const tn = r?.tunnel
  const phone = usePhone()
  const sticks = useSticks()
  const u = s.updates
  const photos = usePhotos()
  const admin = useCan()('admin')
  const channels = n ? channelCount(n) : 0
  // Only hardware under the title; the system version goes to the "System version" status block, and uptime becomes a status next to the title
  const name = h?.name ?? ''
  const cpu = h?.cpu
    .replace(/\((R|TM)\)|\bCPU\b|\d+th Gen|@.*$/g, '')
    .replace(/\s+/g, ' ')
    .trim()
  const hw = [s.model, cpu, h && `${Math.ceil(h.memTotal)} GB`].filter(Boolean).join(' · ')

  const out: { value: string; tone: Tone } =
    tn?.state === 'on'
      ? { value: 'Tailscale', tone: 'on' }
      : tn?.on
        ? { value: tn.state === 'login' ? t`Sign-in required` : tn.state === 'starting' ? t`Connecting…` : t`Not connected`, tone: 'warn' }
        : r?.ddns.enabled
          ? { value: 'DDNS', tone: 'on' }
          : { value: t`Off`, tone: 'off' }

  const cts = useStore(containers)
  const live = cts?.filter((c) => c.state === 'running').length ?? 0
  const net = s.ifaces[0]
  const services = [share?.service.smb && 'SMB', share?.service.nfs && 'NFS'].filter(Boolean).join(t`, `)
  const items: { id: SectionId; icon: string; label: string; value: string; tone: Tone }[] = [
    {
      id: 'general',
      icon: ICON.gear,
      label: SECTION_NAME.general,
      value: `${s.timezone.split('/').pop()!.replace(/_/g, ' ')} · ${s.ntp ? t`Auto time` : t`Manual time`}`,
      tone: s.ntp ? 'on' : 'warn',
    },
    {
      id: 'network',
      icon: ICON.globe,
      label: SECTION_NAME.network,
      // the local address, then how it's reached from outside when that's on
      value: [net?.ip || t`Not connected`, out.tone !== 'off' && out.value, r?.upnp.on && 'UPnP'].filter(Boolean).join(' · '),
      tone: !net?.ip ? 'warn' : out.tone === 'off' ? 'on' : out.tone,
    },
    {
      id: 'protect',
      icon: ICON.lock,
      label: SECTION_NAME.protect,
      value: guard?.incidents.some((i) => !i.done) ? t`Possible ransomware` : guard?.check ? t`Score ${guard.check.score}` : guard?.ransom ? t`Ransomware protection on` : t`No checkup yet`,
      tone: guard?.incidents.some((i) => !i.done) ? 'warn' : guard?.ransom && (guard.check?.score ?? 100) >= 90 ? 'on' : 'warn',
    },
    { id: 'files', icon: ICON.folder, label: SECTION_NAME.files, value: services || t`Off`, tone: services ? 'on' : 'off' },
    { id: 'engine', icon: ICON.box, label: SECTION_NAME.engine, value: cts ? t`${live} of ${cts.length} running` : 'Docker', tone: live ? 'on' : 'off' },
    { id: 'notify', icon: ICON.alert, label: SECTION_NAME.notify, value: channels ? t`${channels} channels` : t`Not set up`, tone: channels ? 'on' : 'warn' },
    {
      id: 'update',
      icon: ICON.download,
      label: SECTION_NAME.update,
      value: s.release.latest
        ? t`YesNAS ${s.release.latest.version} available`
        : u.running
          ? t`Installing`
          : u.reboot
            ? t`Restart to finish updating`
            : u.packages.length
              ? t`${u.packages.length} updates available`
              : t`Up to date`,
      tone: s.release.latest || u.running || u.reboot || u.packages.length ? 'info' : 'on',
    },
    { id: 'power', icon: ICON.bolt, label: SECTION_NAME.power, value: t`No UPS connected`, tone: 'off' },
  ]

  // groups without a status
  const rest: { id: SectionId; icon: string; label: string }[] = [
    { id: 'vms', icon: ICON.monitor, label: SECTION_NAME.vms },
    ...(admin ? [{ id: 'ai' as const, icon: ICON.search, label: SECTION_NAME.ai }] : []),
    ...(photos && admin ? [{ id: 'photos' as const, icon: ICON.image, label: photos.name }] : []),
  ]

  if (phone)
    return (
      <div>
        <p className="text-[15px] leading-6 text-sub">
          {name}
          <br />
          {hw}
        </p>
        <NavCard label={t`System`} className="mt-4">
          {[...items, ...rest.map((r) => ({ ...r, value: '' }))].map((it) => (
            <NavRow key={it.id} name={it.label} value={it.value} href={`#/nas?tab=system&go=${it.id}`} />
          ))}
        </NavCard>
        <div className="mt-6 grid grid-cols-2 gap-3">
          <Button className="h-12! text-[15px]!" onClick={() => void power('reboot')}>
            {t`Restart`}
          </Button>
          <Button className="h-12! text-[15px]!" onClick={() => void power('shutdown')}>
            {t`Shut down`}
          </Button>
          {sticks.map((s) => (
            <Button key={s.disk} className="col-span-2 h-12! text-[15px]!" onClick={() => void power('reboot', s)}>
              {sticks.length > 1 ? t`Restart from ${s.name || s.disk}` : t`Restart from USB drive`}
            </Button>
          ))}
        </div>
      </div>
    )

  // On a computer: the same list as the Files sidebar, an icon and a name per group, the current one on a soft rounded highlight
  return (
    <aside className="md:sticky md:top-[72px]">
      <nav aria-label={t`Settings@system`} className="flex flex-col gap-0.5">
        {[...items, ...rest].map((it) => (
          <button
            key={it.id}
            type="button"
            aria-current={active === it.id ? 'page' : undefined}
            onClick={() => onPick(it.id)}
            className={cn(
              'flex h-9 w-full items-center gap-2.5 rounded-md px-3 text-left text-sm transition-colors',
              active === it.id ? 'bg-tint/[0.06] text-ink' : 'text-sub hover:bg-tint/[0.04] hover:text-ink',
            )}
          >
            <Icon d={it.icon} size={16} stroke={1.7} />
            <span className="truncate">{it.label}</span>
          </button>
        ))}
      </nav>
    </aside>
  )
}
