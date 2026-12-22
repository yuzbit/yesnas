import { cn } from '../../lib/cn'
import { Place } from '../../api/place'
import { useEdit } from '../../api/access'
import { useEffect, useState, type ReactNode } from 'react'
import { isRisky, isUp, loadForm, loadSizes, openWeb, pending, pendingOf, SELF, statusOf, updating, upgradeContainer, upgradeProject, upgrading, versionOf, webPort, type Sizes } from '../../api/docker'
import { containerUsage, deploys, host } from '../../api/live'
import { useLogs } from '../../api/logs'
import type { Container } from '../../api/types'
import { Segmented } from '../../components/form'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { LogView } from '../../components/LogView'
import { Menu, Sheet } from '../../components/overlay'
import { Badge, Bar, Blank, Button, KeyValues, List } from '../../components/ui'
import { ago, bytes, dur, mem } from '../../lib/format'
import { useLast } from '../../lib/hooks'
import { t } from '../../lib/i18n'
import { iconOf } from '../../lib/catalog'
import { navigate } from '../../lib/router'
import { useSelect, useStore } from '../../lib/store'
import { AppIcon } from './AppIcon'
import { AutoUpdate } from './AutoUpdate'
import { run, targetOf } from './actions'
import { containerMenu } from './menus'
import { DeployLog, useLog } from './Stacks'
import { ContainerTrouble } from './Trouble'

const RESTART: Record<string, string> = { always: t`Always`, 'unless-stopped': t`Unless stopped`, 'on-failure': t`On failure`, no: t`Never` }

/** Container details: overview / logs */
export function ContainerSheet({ c, onClose, onShell, onEdit }: { c: Container | null; onClose: () => void; onShell: (c: Container) => void; onEdit: (c: Container) => void }) {
  const edit = useEdit()
  const shown = useLast(c)
  const [view, setView] = useState<'overview' | 'logs'>('overview')
  const doing = useStore(pending)
  const id = c?.id
  // Update and store-install progress; the container is recreated on update, so look it up by name
  const deps = useStore(deploys)
  useStore(upgrading) // redraw while an update is being checked
  const key = `container:${shown?.name}`
  const update = !!deps[key] || !!shown?.project
  const log = useLog(update ? key : (shown?.name ?? ''), !!c)
  const working = !!log && !log.done
  useEffect(() => setView('overview'), [id, working])
  if (!shown) return null

  const action = pendingOf(doing, shown)
  const st = statusOf(shown, action)
  const port = webPort(shown)
  const target = targetOf(shown)
  return (
    <Sheet
      open={!!c}
      onClose={onClose}
      width={480}
      title={
        <span className="flex items-center gap-3">
          <AppIcon key={shown.id} slug={iconOf(shown.image)} name={shown.name} size={32} />
          {shown.name}
          <Badge tone={st.tone}>{st.label}</Badge>
        </span>
      }
      meta={<span className="font-mono">{shown.image}</span>}
      actions={
        <Menu
          label={t`More actions`}
          items={containerMenu(
            shown,
            () => onShell(shown),
            () => onEdit(shown),
            true,
          )}
        />
      }
    >
      <div className="flex h-full min-h-0 flex-col">
        <div className="flex shrink-0 flex-wrap items-center gap-2 px-6 pt-5 pb-3">
          {!edit ? null : isUp(shown) ? (
            <Button size="sm" icon={ICON.stop} disabled={!!action} onClick={() => run(target, 'stop')}>
              {t`Stop`}
            </Button>
          ) : (
            <Button size="sm" icon={ICON.play} variant="primary" disabled={!!action} onClick={() => run(target, 'start')}>
              {t`Start`}
            </Button>
          )}
          {port && (
            <Button size="sm" icon={ICON.external} onClick={() => openWeb(port)}>
              {t`Open`}
            </Button>
          )}
          {/* in a project, the whole project is brought up to date together */}
          {edit && shown.newer && (
            <Button
              size="sm"
              icon={ICON.download}
              variant="primary"
              loading={updating(shown.project || `container:${shown.name}`)}
              disabled={!!action || updating(shown.project || `container:${shown.name}`)}
              onClick={() => void (shown.project ? upgradeProject(shown.project) : upgradeContainer(shown))}
            >
              {t`Update@upgrade`}
            </Button>
          )}
          <div className="ml-auto">
            <Segmented
              size="sm"
              label={t`View@tab`}
              value={view}
              onChange={setView}
              options={[
                { id: 'overview', name: t`Overview` },
                { id: 'logs', name: t`Logs` },
              ]}
            />
          </div>
        </div>
        {view === 'overview' ? (
          <Overview c={shown} log={log && <DeployLog d={log} what={update ? 'update' : 'install'} />} trouble={!action && st.tone === 'bad'} onLogs={() => setView('logs')} />
        ) : (
          c && <Logs key={c.id} c={c} />
        )}
      </div>
    </Sheet>
  )
}

function Logs({ c }: { c: Container }) {
  const { lines, clear } = useLogs(c)
  return (
    <div className="flex min-h-0 flex-1 px-6 pt-4 pb-6">
      <LogView lines={lines} live={c.state === 'running'} name={c.name} className="flex-1" onClear={clear} />
    </div>
  )
}

function Overview({ c, log, trouble, onLogs }: { c: Container; log: ReactNode; trouble: boolean; onLogs: () => void }) {
  // once the page scrolls, a line under the buttons marks where the content slides under, instead of cards cut off mid-way
  const [down, setDown] = useState(false)
  return (
    <div
      onScroll={(e) => setDown(e.currentTarget.scrollTop > 0)}
      className={cn('min-h-0 flex-1 space-y-6 overflow-y-auto border-t px-6 pt-2 pb-5 transition-colors', down ? 'border-edge' : 'border-transparent')}
    >
      {log}
      {trouble && <ContainerTrouble c={c} onLogs={onLogs} />}
      <UsageCards c={c} />
      <KeyValues
        items={[
          [t`Container ID`, <span className="font-mono text-xs">{c.id.slice(0, 12)}</span>],
          [
            t`Version`,
            <span className="flex items-center justify-end gap-2">
              <span className="font-mono text-xs">{versionOf(c) || '—'}</span>
              {!!c.built && <span className="text-xs text-sub">{t`Built ${ago(c.built)}`}</span>}
              {c.newer && <Badge tone="info">{t`New version`}</Badge>}
            </span>,
          ],
          ...(c.project
            ? [
                [
                  t`Compose project`,
                  <button type="button" className="text-accent hover:underline" onClick={() => navigate(`#/apps?tab=containers&stack=${c.project}`)}>
                    {c.project}
                  </button>,
                ] as [ReactNode, ReactNode],
              ]
            : []),
          [t`Network`, <span className="font-mono text-xs break-all whitespace-normal">{c.networks.map((n) => [n.network, n.ip].filter(Boolean).join(' ')).join(t`, @clause`) || '—'}</span>],
          [t`Restart policy`, RESTART[c.restart] ?? RESTART.no],
          [t`Created`, ago(c.createdAt)],
          c.startedAt ? [t`Uptime`, dur(Date.now() - c.startedAt)] : [t`Exit code`, c.state === 'created' ? '—' : c.exitCode],
          ...(c.project === SELF
            ? []
            : [
                [
                  t`Auto-update`,
                  isRisky(c.image) ? (
                    <span className="text-xs text-sub">{t`Database major version isn't pinned. Update manually.`}</span>
                  ) : (
                    <AutoUpdate kind="container" name={c.name} path={`containers/${c.id}`} project={c.project} />
                  ),
                ] as [ReactNode, ReactNode],
              ]),
        ]}
      />
      <Section title={t`Ports`} empty={t`No published ports`} items={c.ports.map((p) => [`${p.local ? t`Local only` + ' ' : ''}:${p.host}`, `${p.container}/${p.proto}`])} />
      <Mounts c={c} />
      <Env c={c} />
    </div>
  )
}

/** Usage is computed on demand, only after details are opened; null means unreadable */
function Mounts({ c }: { c: Container }) {
  const [sizes, setSizes] = useState<Sizes | null | undefined>()
  const some = c.mounts.length > 0
  useEffect(() => {
    let on = true
    setSizes(undefined)
    if (some)
      loadSizes(c).then(
        (v) => on && setSizes(v),
        () => on && setSizes(null),
      )
    return () => void (on = false)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [c.id, some])
  const total = !some || sizes === null ? '' : !sizes ? t`Calculating size…` : Object.keys(sizes.each).length ? t`${bytes(sizes.total)} total` : ''
  return <Section title={t`Mounts`} meta={total} empty={t`No mounts`} items={c.mounts.map((m) => [m.source, m.target + (m.ro ? t` (read-only)` : ''), sizes?.each[m.source]])} />
}

const SECRET = /PASS|SECRET|TOKEN|KEY|CREDENTIAL|DSN|DATABASE_URL|_URI$/i

/** Values are read only when details are opened; password-like ones are hidden */
function Env({ c }: { c: Container }) {
  const [env, setEnv] = useState<string[] | null>(null)
  const [open, setOpen] = useState(false) // collapsed by default; the list is long and rarely needed
  useEffect(() => {
    let on = true
    setEnv(null)
    setOpen(false)
    loadForm(c).then(
      (f) => on && setEnv(f.env),
      () => {},
    )
    return () => void (on = false)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [c.id])
  if (!env?.length) return null
  return (
    <div>
      <button
        type="button"
        onClick={() => setOpen(!open)}
        aria-expanded={open}
        className="mb-2 flex items-center gap-1 text-xs text-sub transition-colors hover:text-ink"
      >
        <Icon d={ICON.chevronRight} size={13} stroke={2} className={open ? 'rotate-90 transition-transform' : 'transition-transform'} />
        {t`Environment variables`}
        <span className="font-mono text-mute">{env.length}</span>
      </button>
      {open && (
      <List>
        {env.map((e) => {
          const at = e.indexOf('=')
          const [k, v] = at < 0 ? [e, ''] : [e.slice(0, at), e.slice(at + 1)]
          // URLs with credentials count too
          const hide = SECRET.test(k) || /:\/\/[^/]*:[^/]*@/.test(v)
          return (
            <li key={k} className="flex min-w-0 gap-2 px-3.5 py-2.5 font-mono text-xs">
              <span className="max-w-[60%] shrink-0 truncate text-sub" title={k}>
                {k}
              </span>
              <span className="truncate text-ink" title={hide ? undefined : v}>
                {hide ? '••••••••' : v}
              </span>
            </li>
          )
        })}
      </List>
      )}
    </div>
  )
}

function UsageCards({ c }: { c: Container }) {
  const u = useSelect(containerUsage, (all) => all[c.id])
  const total = useSelect(host, (h) => (h?.memTotal ?? 0) * 1024 ** 3) // GiB → bytes
  const limit = c.memLimit || total
  return (
    <div className="grid gap-3 sm:grid-cols-3">
      {[
        { k: 'CPU', v: u && `${u.cpu.toFixed(1)}%`, pct: u?.cpu ?? 0 },
        { k: c.memLimit ? t`Memory · limit ${mem(c.memLimit)}` : t`Memory · no limit`, v: u && mem(u.mem), pct: u && limit ? (u.mem / limit) * 100 : 0 },
      ].map((m) => (
        <div key={m.k} className="rounded-lg border border-edge px-3.5 py-3">
          <div className="truncate text-xs text-sub">{m.k}</div>
          <div className="mt-1 font-mono text-lg font-light">{m.v ?? '—'}</div>
          <Bar pct={m.pct} tone="bg-accent" className="mt-2.5" thin />
        </div>
      ))}
      <div className="rounded-lg border border-edge px-3.5 py-3">
        <div className="text-xs text-sub">{t`Network`}</div>
        {c.networks.some((n) => n.network === 'host') ? (
          <div className="mt-2 text-xs leading-5 text-sub">{t`Shared with the NAS, can't be measured separately`}</div>
        ) : (
          <dl className="mt-1.5 space-y-0.5 font-mono text-[13px]">
            {(
              [
                ['↓', t`Download speed`, u?.rx],
                ['↑', t`Upload speed`, u?.tx],
              ] as const
            ).map(([arrow, label, v]) => (
              <div key={label} className="flex justify-between gap-2">
                <dt aria-label={label} className="text-sub">
                  {arrow}
                </dt>
                <dd className="truncate">{v == null ? '—' : `${bytes(Math.round(v))}/s`}</dd>
              </div>
            ))}
          </dl>
        )}
      </div>
    </div>
  )
}

/** Host → container mapping */
function Section({ title, meta, items, empty }: { title: string; meta?: string; items: [from: string, to: string, size?: number][]; empty: string }) {
  return (
    <div>
      <div className="mb-2 text-xs text-sub">
        {title}
        {meta && <span className="ml-2 text-mute">{meta}</span>}
      </div>
      {items.length ? (
        <List>
          {items.map(([from, to, size]) => (
            <li key={from + to} className="flex min-w-0 items-center gap-2 px-3.5 py-2.5 font-mono text-xs">
              <span className="min-w-0 break-all text-ink">
                <Place path={from} />
              </span>
              <Icon d={ICON.chevronRight} size={11} stroke={2} className="shrink-0 text-mute" />
              <span className="min-w-0 break-all text-sub">{to}</span>
              {size != null && items.length > 1 && <span className="ml-auto shrink-0 pl-2 text-sub">{bytes(size)}</span>}
            </li>
          ))}
        </List>
      ) : (
        <Blank>{empty}</Blank>
      )}
    </div>
  )
}
