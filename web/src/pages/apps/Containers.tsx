import { Place } from '../../api/place'
import { Highlight } from '../../components/Highlight'
import { useEdit } from '../../api/access'
import { useEffect, useRef, useState } from 'react'
import { deploy, engine, isUp, openWeb, pending, pendingOf, projectStatus, statusOf, webPort } from '../../api/docker'
import { containerUsage, deploys } from '../../api/live'
import type { Container, Deploy, Project, Usage } from '../../api/types'
import { DataTable, type Column } from '../../components/DataTable'
import { SearchInput, Segmented } from '../../components/form'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Menu } from '../../components/overlay'
import { Stats } from '../../components/Stats'
import { Badge, Bar, Button, CardTitle, Dot, EmptyState, IconButton } from '../../components/ui'
import { cn } from '../../lib/cn'
import { usePhone } from '../../lib/device'
import { iconOf, ownIcon, projectIcon } from '../../lib/catalog'
import { useOwnIcons } from '../../api/setup'
import { bytes, dur, mem } from '../../lib/format'
import { t } from '../../lib/i18n'
import { dropQuery, useQueryParam } from '../../lib/router'
import { useSelect, useStore } from '../../lib/store'
import { projectTarget, run, targetOf } from './actions'
import { AppIcon } from './AppIcon'
import { ContainerSheet } from './ContainerSheet'
import { ContainerShell } from './ContainerShell'
import { containerMenu, projectMenu } from './menus'
import { ProjectSheet } from './Stacks'

/** List row: Compose project (expandable) or container (standalone / in a project) */
type Row = { kind: 'project'; p: Project; name: string; cs: Container[]; open: boolean; deploy?: Deploy } | { kind: 'ct'; c: Container; child?: boolean; last?: boolean }

const listOf = (r: Row) => (r.kind === 'ct' ? [r.c] : r.cs)

type SortKey = 'name' | 'state' | 'ports' | 'cpu' | 'mem' | 'up'
type Sort = { key: SortKey; dir: 'asc' | 'desc' } | null
/** Numbers start high first (the busiest, the longest running); text starts A to Z */
const firstDir = (key: SortKey) => (key === 'cpu' || key === 'mem' || key === 'up' ? 'desc' : 'asc')

/** The value a project or container sorts by; a project adds up its containers */
function sortValue(key: SortKey, name: string, cs: Container[], usage: Usage | null): string | number {
  switch (key) {
    case 'name':
      return name
    case 'state':
      return cs.length ? cs.filter(isUp).length / cs.length : -1
    case 'ports':
      return Math.min(...cs.flatMap((c) => c.ports.map((p) => Number(p.host) || Infinity)), Infinity)
    case 'cpu':
    case 'mem':
      return cs.reduce((a, c) => a + (usage?.[c.id]?.[key] ?? 0), 0)
    case 'up': {
      const starts = cs.flatMap((c) => c.startedAt || [])
      return starts.length ? Date.now() - Math.min(...starts) : -1
    }
  }
}

/** Usage updates every 2 seconds, subscribed separately so the table need not re-render */
function Usage({ of, field }: { of: Container[]; field: 'cpu' | 'mem' }) {
  const v = useSelect(containerUsage, (all) => {
    const on = of.flatMap((c) => all[c.id] ?? [])
    return on.length ? on.reduce((a, u) => a + u[field], 0) : null
  })
  return v == null ? '—' : field === 'cpu' ? `${v.toFixed(1)}%` : mem(v)
}

/** Tree connector: ├ / └ */
function Branch({ last }: { last?: boolean }) {
  return (
    <span aria-hidden="true" className="relative ml-[7px] w-5 shrink-0 self-stretch">
      <span className={cn('absolute left-0 -top-4 border-l border-dash/70', last ? 'h-[calc(50%+16px)]' : '-bottom-4')} />
      <span className="absolute top-1/2 left-0 w-3 border-t border-dash/70" />
    </span>
  )
}

export function Containers({ cts, onHub, onEdit, onEditStack }: { cts: Container[]; onHub: (q: string) => void; onEdit: (c: Container) => void; onEditStack: (name: string) => void }) {
  useOwnIcons()
  const edit = useEdit()
  const doing = useStore(pending)
  const docker = useStore(engine)
  const deps = useStore(deploys)
  const [q, setQ] = useState('')
  const [filter, setFilter] = useState<'all' | 'running' | 'stopped'>('all')
  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set())
  const [sort, setSort] = useState<Sort>(null)
  // live usage only while sorting by it: otherwise the list would re-render on every update
  const usage = useSelect(containerUsage, (all) => (sort?.key === 'cpu' || sort?.key === 'mem' ? all : null))
  const qid = useQueryParam('id')
  const qs = useQueryParam('stack')
  const [open, setOpen] = useState<string | null>(qid)
  const [openStack, setOpenStack] = useState<string | null>(qs)
  const [shell, setShell] = useState<Container | null>(null)
  // The two drawers are mutually exclusive: clicking a service in project details switches to container details, and vice versa
  useEffect(() => {
    if (qid) (setOpen(qid), setOpenStack(null))
  }, [qid])
  useEffect(() => {
    if (qs) (setOpenStack(qs), setOpen(null))
  }, [qs])

  // Until Docker details are read, list projects by container
  const names = [...new Set(cts.flatMap((c) => c.project ?? []))]
  const known = docker?.projects ?? []
  const projects = [
    ...known,
    ...names.filter((n) => !known.some((p) => p.name === n)).map((name): Project => ({ name, dir: cts.find((c) => c.project === name)?.dir ?? '', file: '', reason: ' ', updated: 0 })),
  ].sort((a, b) => a.name.localeCompare(b.name))

  const needle = q.trim().toLowerCase()
  const byState = (c: Container) => filter === 'all' || (filter === 'running') === isUp(c)
  const hit = (c: Container) => byState(c) && `${c.name} ${c.image}`.toLowerCase().includes(needle)

  // Projects first (expanded like directories), standalone containers after; auto-expand while searching.
  // Sorted by a column, projects and standalone containers sort together, and a project's containers sort among themselves.
  const order = <T extends { name: string; cs: Container[] }>(list: T[]) => {
    if (!sort) return list
    const at = new Map(list.map((x) => [x, sortValue(sort.key, x.name, x.cs, usage)]))
    const sign = sort.dir === 'asc' ? 1 : -1
    return [...list].sort((a, b) => {
      const x = at.get(a)!
      const y = at.get(b)!
      const by = typeof x === 'string' || typeof y === 'string' ? String(x).localeCompare(String(y)) : x === y ? 0 : x < y ? -1 : 1
      return by * sign || a.name.localeCompare(b.name)
    })
  }
  type Unit = { name: string; cs: Container[]; p?: Project; kids: Container[] }
  const units: Unit[] = []
  for (const p of projects) {
    const cs = cts.filter((c) => c.project === p.name)
    const named = !!needle && p.name.includes(needle)
    const kids = cs.filter((c) => (named ? byState(c) : hit(c)))
    if (!kids.length && (cs.length || filter !== 'all' || (needle && !named))) continue
    units.push({ name: p.name, cs, p, kids })
  }
  for (const c of cts) if (!c.project && hit(c)) units.push({ name: c.name, cs: [c], kids: [] })
  const rows: Row[] = []
  for (const u of order(units)) {
    if (!u.p) {
      rows.push({ kind: 'ct', c: u.cs[0] })
      continue
    }
    const isOpen = !!needle || !collapsed.has(u.name)
    const d = deps[u.name]
    rows.push({ kind: 'project', p: u.p, name: u.name, cs: u.cs, open: isOpen, deploy: d && !d.done ? d : undefined })
    const kids = order(u.kids.map((c) => ({ name: c.name, cs: [c] }))).map((k) => k.cs[0])
    if (isOpen) kids.forEach((c, i) => rows.push({ kind: 'ct', c, child: true, last: i === kids.length - 1 }))
  }
  // a click sorts by the column; again turns it around; a third time goes back to the usual order
  const sorter = (key: SortKey) => ({
    dir: sort?.key === key ? sort.dir : null,
    onClick: () =>
      setSort((s) => (s?.key !== key ? { key, dir: firstDir(key) } : s.dir === firstDir(key) ? { key, dir: s.dir === 'asc' ? 'desc' : 'asc' } : null)),
  })

  // The container is recreated on update or config change: the old one is renamed first, then replaced by the new one, and details follow by name
  const opened = useRef({ id: '', name: '' })
  const at = cts.find((c) => c.id === open)
  if (at && opened.current.id !== at.id && !at.name.endsWith('-yesnas-old')) opened.current = { id: at.id, name: at.name }
  const current = (open && opened.current.id === open && cts.find((c) => c.name === opened.current.name)) || at || null
  const currentId = current?.id
  useEffect(() => {
    if (open && currentId && currentId !== open && !cts.some((c) => c.id === open)) setOpen(currentId)
  }, [open, currentId, cts])

  const toggle = (name: string) => setCollapsed((s) => new Set(s.has(name) ? [...s].filter((x) => x !== name) : [...s, name]))

  const stateOf = (r: Row) => ({
    target: r.kind === 'ct' ? targetOf(r.c) : projectTarget(r.name),
    up: listOf(r).some(isUp),
    busy: r.kind === 'ct' ? !!pendingOf(doing, r.c) : !!doing[r.name] || !!r.deploy,
  })

  const phone = usePhone()
  const menuOf = (r: Row) =>
    r.kind === 'ct'
      ? containerMenu(
          r.c,
          () => setShell(r.c),
          () => onEdit(r.c),
        )
      : projectMenu(r.p, onEditStack)

  const columns: Column<Row>[] = [
    {
      key: 'name',
      header: t`Name`,
      width: 'minmax(0,1.6fr)',
      sort: sorter('name'),
      className: 'self-stretch',
      cell: (r) =>
        r.kind === 'project' ? (
          <div className="flex min-w-0 items-center gap-2">
            <button
              type="button"
              aria-label={r.open ? t`Collapse ${r.name}` : t`Expand ${r.name}`}
              aria-expanded={r.open}
              onClick={(e) => (e.stopPropagation(), toggle(r.name))}
              className="-ml-1.5 flex size-6 shrink-0 items-center justify-center rounded text-sub transition-colors hover:bg-tint/[0.08] hover:text-ink"
            >
              <Icon d={ICON.chevronRight} size={13} stroke={2.2} className={cn('transition-transform duration-200', r.open && 'rotate-90')} />
            </button>
            <span className="relative shrink-0">
              {projectIcon(r.cs) ? (
                <AppIcon slug={projectIcon(r.cs)} name={r.name} size={32} />
              ) : (
                <span className="flex size-8 items-center justify-center rounded-md bg-gradient-to-br from-track to-hover ring-1 ring-tint/[0.06] ring-inset">
                  <Icon d={ICON.layers} size={16} stroke={1.6} className="text-sub" />
                </span>
              )}
              <span className="absolute -right-0.5 -bottom-0.5 flex rounded-full bg-card p-[2px]">
                <Dot tone={projectStatus(r.cs, doing[r.name], r.deploy).dot} />
              </span>
            </span>
            <div className="ml-1 min-w-0">
              <div className="flex items-center gap-2">
                <span className="truncate text-sm font-semibold">{r.name}</span>
                {r.cs.some((c) => c.newer) && <span className="shrink-0 rounded bg-accent/15 px-1.5 py-px text-[10.5px] text-blue-300">{t`New version`}</span>}
                <span className="hidden shrink-0 items-center gap-1 rounded bg-tint/[0.06] px-1.5 py-px text-[10.5px] text-sub sm:inline-flex">
                  <Icon d={ICON.layers} size={10} stroke={2} />
                  Compose · {r.cs.length}
                </span>
              </div>
              <div className="mt-0.5 truncate font-mono text-[11px] text-mute max-sm:hidden">
                <Place path={r.p.dir || t`Compose project`} />
              </div>
              <div className="mt-0.5 truncate text-[11px] text-mute sm:hidden">Compose · {t`${r.cs.length} containers`}</div>
            </div>
          </div>
        ) : (
          <div className="flex min-w-0 items-center gap-3">
            {r.child && <Branch last={r.last} />}
            <span className="relative shrink-0">
              <AppIcon slug={ownIcon(r.c.project) ?? iconOf(r.c.image)} name={r.c.name} size={r.child ? 28 : 32} />
              <span className="absolute -right-0.5 -bottom-0.5 flex rounded-full bg-card p-[2px]">
                <Dot tone={statusOf(r.c, pendingOf(doing, r.c)).dot} />
              </span>
            </span>
            <div className="min-w-0">
              <div className={cn('flex items-center gap-2 text-sm font-medium', !isUp(r.c) && 'text-sub')}>
                {/* inside a project the service says it; the container's own name ends in its number, -1 */}
                <span className="truncate" title={r.c.name}>
                  <Highlight text={(r.child && r.c.service) || r.c.name} q={q} />
                </span>
                {r.c.newer && <span className="shrink-0 rounded bg-accent/15 px-1.5 py-px text-[10.5px] text-blue-300">{t`New version`}</span>}
              </div>
              <div className="mt-0.5 truncate font-mono text-[11px] text-mute max-md:hidden">
                <Highlight text={r.c.image} q={q} />
              </div>
            </div>
          </div>
        ),
    },
    {
      key: 'state',
      header: t`Status`,
      width: '96px',
      show: 'sm',
      sort: sorter('state'),
      cell: (r) => {
        const st = r.kind === 'ct' ? statusOf(r.c, pendingOf(doing, r.c)) : projectStatus(r.cs, doing[r.name], r.deploy)
        return <Badge tone={st.tone}>{st.label}</Badge>
      },
    },
    {
      key: 'ports',
      header: t`Ports`,
      width: 'minmax(0,1fr)',
      show: 'lg',
      sort: sorter('ports'),
      cell: (r) => {
        if (r.kind === 'ct') return <span className="truncate font-mono text-xs text-sub">{r.c.ports.map((p) => `${p.host}:${p.container}`).join('  ') || '—'}</span>
        if (r.deploy) return <Bar pct={r.deploy.pct} tone="bg-accent" className="w-full max-w-40" thin />
        const ports = [...new Set(r.cs.flatMap((c) => c.ports.map((p) => `:${p.host}`)))]
        return <span className="truncate font-mono text-xs text-mute">{ports.join('  ') || (r.cs.length ? '—' : t`No containers`)}</span>
      },
    },
    ...(['cpu', 'mem'] as const).map((field): Column<Row> => ({
      key: field,
      header: field === 'cpu' ? 'CPU' : t`Memory`,
      width: field === 'cpu' ? '64px' : '80px',
      align: 'right',
      show: 'md',
      sort: sorter(field),
      cell: (r) => (
        <span className={cn('font-mono text-xs', r.kind === 'project' ? 'text-ink-2' : 'text-sub')}>
          <Usage of={listOf(r)} field={field} />
        </span>
      ),
    })),
    {
      key: 'up',
      header: t`Uptime`,
      width: '80px',
      align: 'right',
      show: 'xl',
      sort: sorter('up'),
      cell: (r) => {
        const starts = listOf(r).flatMap((c) => c.startedAt || [])
        return <span className="text-xs text-sub">{starts.length ? dur(Date.now() - Math.min(...starts)) : '—'}</span>
      },
    },
    {
      key: 'act',
      header: <span className="sr-only">{t`Actions`}</span>,
      width: phone ? '66px' : '104px',
      align: 'right',
      cell: (r) => {
        const { target, up, busy } = stateOf(r)
        const port = listOf(r).map(webPort).find(Boolean)
        return (
          <div className="flex items-center gap-0.5" onClick={(e) => e.stopPropagation()}>
            {port && <IconButton size="sm" label={t`Open ${target.name} in browser`} d={ICON.external} onClick={() => openWeb(port)} />}
            {phone || !edit ? null : r.kind === 'project' && !r.cs.length && !busy ? (
              <IconButton size="sm" label={t`Deploy project ${r.name}`} d={ICON.refresh} className={r.p.reason ? 'pointer-events-none opacity-30' : ''} onClick={() => deploy(r.name)} />
            ) : (
              <IconButton
                size="sm"
                label={up ? t`Stop ${target.name}` : t`Start ${target.name}`}
                d={up ? ICON.stop : ICON.play}
                fill
                className={busy ? 'pointer-events-none opacity-30' : ''}
                onClick={() => run(target, up ? 'stop' : 'start')}
              />
            )}
            <Menu label={t`More actions for ${target.name}`} items={menuOf(r)} />
          </div>
        )
      },
    },
  ]

  const images = docker?.images ?? []
  const imgSize = images.reduce((a, i) => a + i.size, 0)
  return (
    <>
      <Stats
        items={[
          { label: t`Containers`, value: cts.filter((c) => c.state === 'running').length, unit: t`/ ${cts.length} running` },
          { label: 'CPU', value: <Usage of={cts} field="cpu" /> },
          { label: t`Memory`, value: <Usage of={cts} field="mem" /> },
          { label: t`Images`, value: docker ? images.length : '—', unit: docker && t` · ${bytes(imgSize)}` },
        ]}
      />
      <section className="card md:mt-8">
        <CardTitle title={t`Containers`} meta={phone ? cts.length : `${t`${projects.length} Compose projects`} · ${t`${cts.length} containers`}`}>
          <SearchInput value={q} onChange={setQ} placeholder={t`Search containers, images or projects`} className="w-full sm:w-60" />
          <Segmented
            size="sm"
            label={t`Filter`}
            value={filter}
            onChange={setFilter}
            options={[
              { id: 'all', name: t`All` },
              { id: 'running', name: t`Running` },
              { id: 'stopped', name: t`Stopped` },
            ]}
          />
        </CardTitle>
        <DataTable
          columns={columns}
          rows={rows}
          rowKey={(r) => (r.kind === 'project' ? `project:${r.name}` : r.c.id)}
          selected={(r) => (r.kind === 'project' ? r.name === openStack : r.c.id === open)}
          onRowClick={(r) => (r.kind === 'project' ? (setOpenStack(r.name), setOpen(null)) : (setOpen(r.c.id), setOpenStack(null)))}
          rowMenu={menuOf}
          rowClassName={(r) => (r.kind === 'ct' && r.child ? 'min-h-[52px] py-2 border-t-transparent' : '')}
          empty={
            <EmptyState
              title={
                docker === null
                  ? t`Docker isn't responding`
                  : needle
                    ? t`No containers match "${q.trim()}"`
                    : cts.length
                      ? filter === 'running'
                        ? t`No running containers`
                        : t`No stopped containers`
                      : t`No containers yet`
              }
              desc={docker && !cts.length ? t`Install from the App Center in one click, or create a container manually.` : undefined}
              action={
                needle ? (
                  <div className="flex gap-2">
                    <Button onClick={() => setQ('')}>{t`Clear search`}</Button>
                    {docker && (
                      <Button icon={ICON.search} onClick={() => onHub(q.trim())}>
                        {t`Search Docker Hub`}
                      </Button>
                    )}
                  </div>
                ) : undefined
              }
            />
          }
        />
      </section>
      <ContainerSheet c={current} onClose={() => (setOpen(null), dropQuery('id'))} onShell={setShell} onEdit={onEdit} />
      <ProjectSheet p={projects.find((p) => p.name === openStack) ?? null} cts={cts} onClose={() => (setOpenStack(null), dropQuery('stack'))} onEdit={onEditStack} />
      <ContainerShell c={shell} onClose={() => setShell(null)} />
    </>
  )
}
