import { useEffect } from 'react'
import { useCan } from '../api/access'
import { CheckupBack } from '../components/CheckupBack'
import { disks, volumes } from '../api/live'
import { usePhotos } from '../api/photos'
import { netMounts } from '../api/mounts'
import { listed } from '../api/usage'
import { loadSharing, sharing } from '../api/sharing'
import { EmptyState, PageHead, PhoneCard, Spinner, Tabs, UnderTitle } from '../components/ui'
import { cn } from '../lib/cn'
import { t } from '../lib/i18n'
import { usePhone } from '../lib/device'
import { disk } from '../lib/format'
import { navigate, replaceHash, useHashTab, useQueryParam } from '../lib/router'
import { useStore } from '../lib/store'
import { Disks } from './nas/Disks'
import { KindPage } from './nas/KindPage'
import { capacity, localPools } from './nas/localPools'
import { Pools } from './nas/Pools'
import { SpacePage } from './nas/SpacePage'
import { Setup } from './nas/Setup'
import { Shares } from './nas/Shares'
import { SystemSettings } from './nas/SystemSettings'
import { SECTION_NAME } from './nas/system/Summary'
import { SsoApps } from './nas/SsoApps'
import { Users } from './nas/Users'
import { SystemTabs } from '../components/SystemTabs'
import { PowerButtons } from './nas/system/General'

const TABS = ['pools', 'disks', 'snaps', 'shares', 'users', 'backup', 'engine', 'system'] as const

const NAMES = { pools: t`Storage pools`, disks: t`Drives`, snaps: t`Snapshots`, shares: t`Shared folders`, users: t`Users`, backup: t`Backup`, engine: 'Docker', system: t`Settings@system` }

/** The pages under Storage have tabs */
const STORAGE = ['pools', 'disks', 'shares', 'backup', 'snaps']

export function Nas() {
  // on mobile it starts as a list, tap an item to go in
  const phone = usePhone()
  const inside = !!useQueryParam('tab')
  const section = useQueryParam('go')
  const view = useQueryParam('view')
  const [tab, setTab] = useHashTab(TABS, 'pools')
  const storage = STORAGE.includes(tab)
  /** Shared folders are under Files; only those who may not open Files still find them here */
  const inFiles = useCan()('files')
  const layout = useStore(disks)

  const files = useStore(sharing)
  const photos = usePhotos()
  useEffect(() => void loadSharing(), [tab])
  // space= is an old address: switch to the matching storage pool page, 1 means the most used one
  const space = useQueryParam('space')
  const mounted = (layout?.pools ?? []).filter((p) => p.mount)
  const asked = useQueryParam('pool')
  const mounts = useStore(netMounts)
  const vols = useStore(volumes)
  // network storage also opens as a full page, like local storage pools
  const netOpen = !!asked && (mounts.some((m) => m.id === asked) || !!vols?.some((v) => v.network && v.id === asked))
  const pool = asked ?? (space ? (mounted.find((p) => p.mount === space) ?? [...mounted].sort((a, b) => b.used - a.used)[0])?.id : undefined)
  useEffect(() => void (phone && window.scrollTo(0, 0)), [phone, inside, tab, section, view])

  const loading = (
    <div className="flex justify-center py-24 text-sub">
      <Spinner />
    </div>
  )
  const body = () => {
    if (tab === 'system') return <SystemSettings />
    if (tab === 'engine') {
      // old address: container service has moved to "System"
      setTimeout(() => navigate('#/nas?tab=system&go=engine'), 0)
      return loading
    }
    if (tab === 'shares' && inFiles) {
      // old address: shared folders are managed under Files
      setTimeout(() => replaceHash('#/files?place=shared'), 0)
      return loading
    }
    if (tab === 'shares' || tab === 'users') {
      if (!files) return loading
      return (
        <div className="space-y-6">
          <Setup command={files.setup} />
          {tab === 'shares' ? <Shares s={files} /> : <Users s={files} />}
          {tab === 'users' && <SsoApps s={files} />}
        </div>
      )
    }
    if (tab === 'backup') {
      // old address: backup has moved under Files
      setTimeout(() => navigate('#/files?place=backup'), 0)
      return loading
    }
    if (!layout) return loading
    if (tab === 'snaps') {
      // snapshots have moved into each storage pool's page
      const to = pool ?? layout.pools.find((p) => !p.system && p.fs === 'btrfs')?.id
      setTimeout(() => navigate(`#/nas?tab=pools${to ? `&pool=${encodeURIComponent(to)}` : ''}`), 0)
      return loading
    }
    if (!layout.disks.length) return <EmptyState title={t`No drives found`} />
    return tab === 'pools' ? <Pools layout={layout} /> : <Disks layout={layout} />
  }

  if (tab === 'pools' && layout && pool && (netOpen || layout.pools.some((p) => p.id === pool)))
    return (
      <main className="page pb-16">
        <Pools layout={layout} page={pool} />
      </main>
    )

  if (tab === 'pools' && layout && (view === 'space' || listed(view)))
    return <main className="page pb-16">{listed(view) ? <KindPage layout={layout} kind={view} /> : <SpacePage layout={layout} />}</main>

  if (phone && !inside) {
    const warm = Math.max(0, ...(layout?.disks ?? []).map((d) => d.temp ?? 0))
    const local = layout ? localPools(layout) : []
    const { free, total: size } = capacity(local)
    const used = size ? (size - free) / size : 0
    const pools = local.length
    return (
      <main className="page pb-16">
        <PageHead title={t`Storage`} />
        <nav aria-label={t`Storage`} className="mt-5 grid grid-cols-2 gap-2.5">
          <PhoneCard
            wide
            href="#/nas?tab=pools"
            label={NAMES.pools}
            value={layout ? (size ? disk(free) : pools) : '—'}
            unit={layout ? (size ? t`free` : t('pools', pools)) : ''}
            sub={size ? t`${disk(size)} total · ${Math.round(used * 100)}% used` : undefined}
          >
            {size > 0 && (
              <div className="mt-3.5 h-[5px] overflow-hidden rounded-full bg-track">
                <div className={cn('h-full rounded-full', used >= 0.9 ? 'bg-orange-300' : 'bg-accent')} style={{ width: `${used * 100}%` }} />
              </div>
            )}
          </PhoneCard>
          <PhoneCard wide={inFiles} href="#/nas?tab=disks" label={NAMES.disks} value={layout ? layout.disks.length : '—'} sub={warm ? t`Max ${warm}°C` : undefined} />
          {!inFiles && <PhoneCard href="#/nas?tab=shares" label={NAMES.shares} value={files ? files.shares.length + files.manual.length : '—'} />}
        </nav>
      </main>
    )
  }

  return (
    <main className="page pb-16">
      {tab !== 'system' && <CheckupBack className="mt-2 md:mt-6" />}
      <PageHead
        title={
          phone
            ? (tab === 'system' && (section === 'photos' ? photos?.name : SECTION_NAME[(section === 'remote' || section === 'security' ? 'network' : section) as keyof typeof SECTION_NAME])) ||
              NAMES[tab]
            : storage
              ? t`Storage`
              : tab === 'users' || tab === 'system'
                ? t`System`
                : NAMES[tab]
        }
      >
        {tab === 'system' && !phone && <PowerButtons />}
      </PageHead>
      {storage && (
        <div className="mt-6 max-md:hidden">
          <Tabs
            label={t`Storage`}
            value={tab}
            onChange={setTab}
            items={[
              { id: 'pools', name: NAMES.pools, count: layout?.pools.length },
              { id: 'disks', name: NAMES.disks, count: layout?.disks.length },
              ...(inFiles ? [] : [{ id: 'shares' as const, name: NAMES.shares, count: files && files.shares.length + files.manual.length }]),
            ]}
          />
        </div>
      )}
      {(tab === 'system' || tab === 'users') && <SystemTabs at={tab} />}
      {['shares', 'users', 'backup'].includes(tab) ? <UnderTitle className="mt-4 md:mt-6">{body()}</UnderTitle> : <div className="mt-4 md:mt-6">{body()}</div>}
    </main>
  )
}
