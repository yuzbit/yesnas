import { backups } from '../../api/backups'
import { useCan, type Need } from '../../api/access'
import { vms } from '../../api/vms'
import type { ReactNode } from 'react'
import { containers, host, metrics, offline, volumes } from '../../api/live'
import { useRunning } from '../../api/tasks'
import { usage } from '../../api/types'
import { Amount } from '../../components/Amount'
import { PhoneCard } from '../../components/ui'
import { cn } from '../../lib/cn'
import { disk, dur } from '../../lib/format'
import { useSelect, useStore } from '../../lib/store'
import { locale, t } from '../../lib/i18n'
import { useOwnSpace } from './ownSpace'

function greeting() {
  const h = new Date().getHours()
  if (h < 5) return t`It's late`
  if (h < 11) return t`Good morning`
  if (h < 13) return t`Hello`
  if (h < 18) return t`Good afternoon`
  return t`Good evening`
}

/** The server's time, in its own time zone; noted when it differs from this device's time zone */
function ServerTime({ zone }: { zone: string }) {
  const at = useSelect(metrics.live, (l) => l.length && Math.floor(l[l.length - 1].t / 60_000) * 60_000)
  if (!at) return null
  const text = (o: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat(locale, { ...o, timeZone: zone || 'UTC' }).format(at)
  const full = { dateStyle: 'short', timeStyle: 'short' } as const
  const same = text(full) === new Intl.DateTimeFormat(locale, full).format(at)
  return (
    <span>
      {t`Server time`}{' '}
      <span className="text-ink tabular-nums">
        {text({ month: 'long', day: 'numeric' })} {text({ hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })}
      </span>
      {!same && ` ${(zone || 'UTC').split('/').pop()!.replace(/_/g, ' ')}`}
    </span>
  )
}

/** need: shown only with access to that feature */
type Stat = { label: string; href: string; need?: Need; value: ReactNode; unit: string; more?: string }

/** Top of the home page: greeting, overall status and running summary */
export function Overview() {
  const info = useStore(host)
  const down = useStore(offline)
  const vols = useStore(volumes)
  const going = useRunning()
  const ct = useSelect(containers, (l) => l && { on: l.filter((c) => c.state === 'running').length, all: l.length })

  const vm = useSelect(vms, (l) => l && { on: l.filter((v) => v.state === 'running').length, all: l.length })

  const bk = useStore(backups)
  const failed = bk.filter((b) => b.dests.some((d) => d.state === 'fail')).length

  // Capacity counts only this NAS's own storage; nearly-full and offline alerts include network storage
  const { free, total } = useOwnSpace() ?? { free: 0, total: 0 }
  const full = vols?.filter((v) => usage(v) >= 0.9).sort((a, b) => usage(b) - usage(a)) ?? []
  const lost = vols?.filter((v) => !v.online) ?? []
  // Two of a kind are named; more are counted, naming the worst, so the line stays short however many there are
  const issues = [
    ...(lost.length > 2 ? [t`${lost.length} storage locations are offline, including ${lost[0].name}`] : lost.map((v) => t`${v.name} is offline`)),
    ...(full.length > 2 ? [t`${full.length} storage locations are low on space, including ${full[0].name}`] : full.map((v) => t`${v.name} is low on space`)),
  ]
  const status = down ? t`Disconnected. Reconnecting…` : !vols ? t`Connecting…` : issues.length ? t`${issues.join(t`, @clause`)}. Everything else looks good.` : t`Everything looks good.`

  const can = useCan()
  const all: Stat[] = [
    { label: t`Containers`, href: '#/apps', need: 'apps', value: ct ? String(ct.on) : '—', unit: ct ? t`/ ${ct.all} running` : '' },
    { label: t`Virtual machines`, href: '#/vm', need: 'vm', value: vm?.all ? String(vm.on) : '—', unit: vm?.all ? t`/ ${vm.all} running` : t`None yet` },
    { label: t`Backup`, href: '#/files?place=backup', value: bk.length ? String(bk.length) : '—', unit: !bk.length ? t`Not set up` : failed ? t`${failed} failed@count` : t('jobs', bk.length) },
    { label: t`Background tasks`, href: '#/tasks', value: String(going), unit: t`running` },
    { label: t`Storage`, href: '#/nas', value: vols ? <Amount text={disk(free)} /> : '—', unit: vols ? t`free` : '', more: t` · ${disk(total)} total` },
  ]
  const stats = all.filter((x) => can(x.need))

  return (
    <>
      {/* Greeting + status */}
      <section aria-label={t`System status`} className="flex flex-wrap items-end justify-between gap-x-8 gap-y-3 pt-2 md:pt-9">
        <div className="min-w-0">
          <h1 className="text-[34px] md:text-[40px] leading-tight font-semibold tracking-tight">{greeting()}</h1>
          <p className="mt-1.5 flex gap-2 text-[15px] text-sub md:text-[13px]">
            <span aria-hidden="true" className="flex h-[1.5em] shrink-0 items-center pl-[3px]">
              <span className={cn('size-2 rounded-full', down || issues.length ? 'bg-warn ring-[3px] ring-warn/20' : vols ? 'bg-ok' : 'bg-mute')} />
            </span>
            {status}
          </p>
        </div>
        {info && (
          <div className="flex gap-x-5 pb-1 text-[13px] text-sub">
            <ServerTime zone={info.zone} />
            <span className="max-md:hidden">
              {t`Uptime`} <span className="text-ink tabular-nums">{dur(Date.now() - info.bootAt)}</span>
            </span>
          </div>
        )}
      </section>

      {/* Phones: one card per thing, storage first and full width */}
      <section aria-label={t`System details`} className="mt-6 grid grid-cols-2 gap-2.5 md:hidden">
        <PhoneCard
          wide
          href="#/nas"
          label={t`Storage`}
          value={vols ? <Amount text={disk(free)} /> : '—'}
          unit={vols ? t`free` : ''}
          sub={vols && total ? t`${disk(total)} total · ${Math.round(((total - free) / total) * 100)}% used` : undefined}
        >
          {vols && total > 0 && (
            <div className="mt-3.5 h-[5px] overflow-hidden rounded-full bg-track">
              <div className={cn('h-full rounded-full', (total - free) / total >= 0.9 ? 'bg-orange-300' : 'bg-accent')} style={{ width: `${((total - free) / total) * 100}%` }} />
            </div>
          )}
        </PhoneCard>
        {stats
          .filter((s) => s.href !== '#/nas')
          .map((s) => (
            <PhoneCard key={s.label} href={s.href} label={s.href === '#/tasks' ? t`Tasks` : s.label} value={s.value} sub={s.unit} />
          ))}
      </section>
    </>
  )
}
