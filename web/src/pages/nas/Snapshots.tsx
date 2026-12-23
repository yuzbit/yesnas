import { useEdit } from '../../api/access'
import { useEffect, useState } from 'react'
import { loadSnaps, snapAction, snapName, snaps, planText } from '../../api/snaps'
import type { Pool } from '../../api/types'
import { Checkbox, Segmented } from '../../components/form'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Menu } from '../../components/overlay'
import { Button, IconButton, Toggle } from '../../components/ui'
import { cn } from '../../lib/cn'
import { t } from '../../lib/i18n'
import { confirm } from '../../lib/confirm'
import { ago, bytes } from '../../lib/format'
import { usePoll } from '../../lib/hooks'
import { useStore } from '../../lib/store'
import { CreateDialog } from './snaps/CreateDialog'
import { DEFAULT_POLICY, PlanDialog } from './snaps/PlanDialog'
import { RestoreDialog, type PoolSnap } from './snaps/RestoreDialog'

const PAGE = 12
/** busy from the server is "Restore" or "Clone" */
const CLONE = 'Clone'

const size = (n: number) => (n < 0 ? '—' : bytes(n))
const keyOf = (x: PoolSnap) => `${x.pool}/${x.id}`

/** Snapshots: per-pool schedule and restore options on top, all snapshots below (restore, lock, delete) */
export function Snapshots({ pools, only }: { pools: Pool[]; only: string }) {
  const data = useStore(snaps)
  const busy = !!data && Object.values(data.pools).some((p) => p.busy)
  usePoll(loadSnaps, busy ? 1500 : 30_000)
  const ps = pools.filter((p) => !p.system && p.id === only)
  const usable = ps.filter((p) => data?.pools[p.id])
  const all: PoolSnap[] = usable.flatMap((p) => data!.pools[p.id].snaps.map((x) => ({ ...x, name: snapName(x), pool: p.id }))).sort((a, b) => b.t - a.t)
  const policyOf = (id: string) => data?.pools[id]?.policy ?? DEFAULT_POLICY
  const [kind, setKind] = useState<'all' | 'manual' | 'locked'>('all')
  const [chosen, setPicked] = useState<string[]>([])
  // Ignore selected snapshots that were deleted since (auto cleanup, someone else), otherwise the delete would fail
  const picked = chosen.filter((id) => all.some((x) => keyOf(x) === id))
  const [editing, setEditing] = useState<Pool | null>(null)
  // When turning on scheduled snapshots, let the user set the rules first; it is enabled only after saving
  const [enabling, setEnabling] = useState(false)
  const edit = (p: Pool, on = false) => (setEnabling(on), setEditing(p))
  const [creating, setCreating] = useState(false)
  const [restoring, setRestoring] = useState<PoolSnap | null>(null)
  const [limit, setLimit] = useState(PAGE)
  const can = useEdit()
  useEffect(() => {
    setPicked([])
    setLimit(PAGE)
  }, [kind])

  const inPool = all
  const list = inPool.filter((x) => (kind === 'manual' ? !x.auto : kind === 'locked' ? x.locked : true))
  const deletable = picked.filter((id) => !all.find((x) => keyOf(x) === id)?.locked)

  const plan = (() => {
    if (!ps[0]) return null
    const now = data?.pools[ps[0].id]
    const pol = policyOf(ps[0].id)
    if (!now) return null
    if (now.busy) return { text: now.busy === CLONE || now.busy === t(CLONE) ? t`Cloning…` : t`Restoring…`, tone: 'text-accent' }
    if (now.error) return { text: now.error, tone: 'text-red-300' }
    return { text: pol.on ? planText(pol) : t`Scheduled snapshots off`, tone: 'text-sub' }
  })()

  const askDelete = async (ids: string[]) => {
    const items = all.filter((x) => ids.includes(keyOf(x)))
    if (!items.length) return
    const ok = await confirm({
      title: items.length > 1 ? t`Delete ${items.length} snapshots?` : t`Delete "${items[0].name}"?`,
      desc: `${items.some((x) => x.size > 0) ? t`Frees at least ${size(items.reduce((a, x) => a + Math.max(x.size, 0), 0))}. ` : ''}${items.length > 1 ? t`You won't be able to restore to these points in time.` : t`You won't be able to restore to this point in time.`}`,
      confirmText: t`Delete`,
      danger: true,
    })
    if (!ok) return
    for (const p of new Set(items.map((x) => x.pool))) {
      const mine = items.filter((x) => x.pool === p).map((x) => x.id)
      if (!(await snapAction('delete', { pool: p, ids: mine }, t`Deleted ${mine.length} snapshots`))) return
    }
    setPicked((l) => l.filter((x) => !ids.includes(x)))
  }

  return (
    <div id="pool-snaps" className="space-y-6">
      <section className="card">
        {/* Title, filter and main button on one row; once snapshots are checked, the right side switches to bulk actions */}
        <div className="flex min-h-[64px] flex-wrap items-center gap-x-3 gap-y-2 border-b border-edge px-4 py-3 md:px-5">
          <h2 className="text-[13px] font-medium text-sub">{t`Snapshots`}</h2>
          <span className="mr-auto text-[13px] text-sub">
            {picked.length ? t`${picked.length} selected@snapshots` : inPool.length}
            {!picked.length && plan && (
              <span className={cn('ml-3 text-xs', plan.tone)}>
                <span className="mr-2 text-mute">·</span>
                {plan.text}
              </span>
            )}
          </span>
          {can && ps[0] && data?.pools[ps[0].id] && !picked.length && (
            <span className="flex items-center gap-1 border-r border-edge pr-3">
              <IconButton label={t`Snapshot settings`} d={ICON.gear} onClick={() => edit(ps[0])} />
              <Toggle
                on={policyOf(ps[0].id).on}
                label={t`Scheduled snapshots`}
                onChange={(on) => (on ? edit(ps[0], true) : void snapAction('policy', { pool: ps[0].id, policy: { ...policyOf(ps[0].id), on } }, t`Scheduled snapshots turned off for ${ps[0].name}`))}
              />
            </span>
          )}
          {picked.length > 0 ? (
            <>
              <Button size="sm" variant="ghost" onClick={() => setPicked(picked.length === list.length ? [] : list.map(keyOf))}>
                {picked.length === list.length ? t`Deselect all` : t`Select all ${list.length}`}
              </Button>
              {deletable.length ? (
                <Button size="sm" variant="danger" onClick={() => askDelete(deletable)}>
                  {t`Delete ${deletable.length}`}
                  {deletable.length < picked.length ? t` (skipping ${picked.length - deletable.length} locked)` : ''}
                </Button>
              ) : (
                <span className="text-xs text-mute">{t`Unlock locked snapshots before deleting them`}</span>
              )}
            </>
          ) : (
            <>
              <Segmented
                size="sm"
                label={t`Snapshot type`}
                value={kind}
                onChange={setKind}
                options={[
                  { id: 'all', name: t`All` },
                  { id: 'manual', name: t`Manual` },
                  { id: 'locked', name: t`Locked` },
                ]}
              />
              {can && (
                <Button size="sm" icon={ICON.camera} disabled={!usable.length} onClick={() => setCreating(true)}>
                  {t`Take snapshot`}
                </Button>
              )}
            </>
          )}
        </div>

        {list.length === 0 ? (
          <p className="py-10 text-center text-[13px] text-sub">{all.length ? t`No matching snapshots` : t`No snapshots yet`}</p>
        ) : (
          <ul className="divide-y divide-edge">
            <li className="hidden h-9 items-center gap-3 px-5 text-xs text-sub sm:flex">
              <span className="size-4 shrink-0" />
              <span className="flex-1">{t`Name`}</span>
              <span className="w-28">{t`Time`}</span>
              <span className="w-20 text-right" title={t`How much data the pool held when this snapshot was taken`}>
                {t`Data@content`}
              </span>
              <span
                className="hidden w-20 text-right lg:block"
                title={t`Space used only by this snapshot, freed when you delete it. New files don't make it grow; old data counts once files are deleted or changed`}
              >
                {t`Exclusive`}
              </span>
              <span className="-mr-2 w-[92px]" />
            </li>
            {list.slice(0, limit).map((x) => {
              const on = picked.includes(keyOf(x))
              return (
                <li key={keyOf(x)} className={cn('flex h-14 items-center gap-3 px-5 text-xs sm:h-10 text-sub transition-colors', on ? 'bg-accent/[0.05]' : 'hover:bg-hover')}>
                  <Checkbox label={t`Select ${x.name}`} checked={on} onChange={(v) => setPicked((l) => (v ? [...l, keyOf(x)] : l.filter((id) => id !== keyOf(x))))} />
                  <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-0.5">
                    <span className="max-w-[calc(100%-20px)] truncate text-sm text-ink">{x.name}</span>
                    {x.locked && (
                      <span title={t`Locked, won't be cleaned up automatically`} className="shrink-0 text-mute">
                        <Icon d={ICON.lock} size={12} stroke={1.9} />
                      </span>
                    )}
                    <span className="w-full truncate tabular-nums sm:hidden">
                      {ago(x.t)}
                      {(x.total ?? -1) >= 0 && ` · ${size(x.total ?? -1)}`}
                    </span>
                  </span>
                  <span className="hidden w-28 shrink-0 tabular-nums sm:block">{ago(x.t)}</span>
                  <span className="hidden w-20 text-right text-ink-2 tabular-nums sm:block">{size(x.total ?? -1)}</span>
                  <span className="hidden w-20 text-right tabular-nums lg:block">{size(x.size)}</span>
                  <div className="-mr-2 flex shrink-0 items-center justify-end sm:w-[92px]">
                    {can && (
                      <Button size="sm" variant="ghost" disabled={!!data?.pools[x.pool]?.busy} onClick={() => setRestoring(x)}>
                        {t`Restore@snapshot`}
                      </Button>
                    )}
                    <Menu
                      label={t`More actions for ${x.name}`}
                      items={[
                        {
                          label: x.locked ? t`Unlock` : t`Lock (keep from cleanup)`,
                          icon: ICON.lock,
                          onSelect: () => void snapAction('lock', { pool: x.pool, ids: [x.id], locked: !x.locked }, x.locked ? t`Unlocked` : t`Locked`),
                        },
                        { divider: true },
                        { label: t`Delete`, icon: ICON.trash, danger: true, disabled: x.locked, onSelect: () => askDelete([keyOf(x)]) },
                      ]}
                    />
                  </div>
                </li>
              )
            })}
            {list.length > limit && (
              <li>
                <button type="button" onClick={() => setLimit((n) => n + PAGE * 2)} className="h-10 w-full text-[13px] text-sub transition-colors hover:bg-hover hover:text-ink">
                  {t`Show more (${list.length - limit} left)`}
                </button>
              </li>
            )}
          </ul>
        )}
      </section>

      <PlanDialog pool={editing} enabling={enabling} policy={policyOf(editing?.id ?? '')} onClose={() => setEditing(null)} />
      <CreateDialog open={creating} pools={usable} initial={only} onClose={() => setCreating(false)} />
      <RestoreDialog snap={restoring} pool={ps.find((p) => p.id === restoring?.pool)} policy={policyOf(restoring?.pool ?? '')} onClose={() => setRestoring(null)} />
    </div>
  )
}
