import { useState } from 'react'
import { appById } from '../../lib/apps'
import { isApp, LEVEL_NAME, useFeatures, type Access, type Feature, type Folder, type Own } from '../../api/access'
import { Place } from '../../api/place'
import { sharing } from '../../api/sharing'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { PathPicker } from '../../components/PathPicker'
import { Button } from '../../components/ui'
import { useStore } from '../../lib/store'
import { Select } from '../../components/form'
import { Toggle } from '../../components/ui'
import { cn } from '../../lib/cn'
import { isEn, t } from '../../lib/i18n'

// When editing a user, pass from (the permissions combined from their groups): each item can be "follow group", and individually set ones take the user's value. Not passed when editing a group.

// Files are only read-only or read-write; web and SSH are the same
const FILE_RIGHT = [t`Files is set to No access in Features, so these folders can't be used yet`, t`View-only in Files and over SSH`, '', t`Can upload, edit and delete in Files and over SSH`]

const levelName = (f: Feature, l: number) => (isApp(f) && l > 0 ? t`Can use` : LEVEL_NAME[l])
// All are none, read-only, read-write; overview has nothing to change, and the terminal can operate the system directly, so it has no read-only
const LEVELS: Partial<Record<Feature, number[]>> = { home: [0, 1], terminal: [0, 3], photos: [0, 3], downloads: [0, 3] }
// These reach much further than their names suggest. Apps can't escalate to root, but can still run any program on the network
const REACH: Partial<Record<Feature, string>> = {
  terminal: t`Can take full control of the NAS`,
  system: t`Can take full control of the NAS`,
  apps: t`Can run any program in a container on your network`,
}

/** Feature permissions: the level chosen for each feature */
export function FeatureEditor({ value, onChange, from, admin }: { value: Own; onChange: (v: Own) => void; from?: Access; admin?: boolean }) {
  const features = useFeatures()
  if (admin) return <p className="py-6 text-center text-[13px] text-sub">{t`Admins can use all features.`}</p>
  const set = (f: Feature, v: string) => {
    const apps = { ...value.apps }
    if (v === 'group') delete apps[f]
    else apps[f] = Number(v)
    onChange({ ...value, apps })
  }
  return (
    <div>
      {features.map((f) => {
        const own = value.apps?.[f.id]
        const got = from?.apps[f.id] ?? 0
        const levels = LEVELS[f.id] ?? [0, 1, 3]
        const inherit = !!from && own === undefined
        return (
          <div key={f.id} className="flex items-center gap-3.5 border-t border-edge py-3 first:border-t-0 first:pt-0">
            <span className={cn('flex size-9 shrink-0 items-center justify-center rounded-lg transition-colors', (inherit ? got : (own ?? 0)) > 0 ? 'bg-accent/10 text-accent' : 'bg-field text-mute')}>
              <Icon d={FEATURE_ICON[f.id]} size={16} stroke={1.7} />
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-1.5 text-sm font-medium">
                {f.name}
                {/* Mark individually set ones with a dot so you can see at a glance which do not follow the group */}
                {from && !inherit && <span title={t`Custom@perm`} className="size-1.5 rounded-full bg-accent" />}
              </div>
              <div className="mt-0.5 text-xs leading-[18px] text-mute">{f.desc}</div>
              {REACH[f.id] && <div className="text-xs leading-[18px] text-orange-300">{REACH[f.id]}</div>}
            </div>
            {/* One dropdown instead of a row of buttons, so the current choice is clear at a glance */}
            <Select<string>
              size="sm"
              label={t`Permissions for ${f.name}`}
              className={isEn ? 'w-56 shrink-0' : 'w-40 shrink-0'}
              value={inherit ? 'group' : String(own ?? 0)}
              onChange={(v) => set(f.id, v)}
              options={[...(from ? [{ id: 'group', name: t`Same as group (${levelName(f.id, got)})` }] : []), ...levels.map((l) => ({ id: String(l), name: levelName(f.id, l) }))]}
            />
          </div>
        )
      })}
    </div>
  )
}

// Same icons as the top menu and quick menu
const FEATURE_ICON: Record<Feature, string> = {
  home: ICON.grid,
  files: appById('files').icon,
  photos: 'M4 6a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2zM4 16l4.5-4.5 4 4 2.5-2.5L20 18M15.5 9.5h.01',
  downloads: 'M12 4v11M7.5 10.5 12 15l4.5-4.5M5 20h14',
  storage: appById('nas').icon,
  apps: appById('docker').icon,
  vm: appById('vm').icon,
  terminal: appById('term').icon,
  system: ICON.gear,
}

/** Security: SSH and remote login */
export function SafetyEditor({ value, onChange, from, name, account, admin }: { value: Own; onChange: (v: Own) => void; from?: Access; name?: string; account?: string; admin?: boolean }) {
  const login = (name ?? '').trim().toLowerCase()
  // SSH works only if the system account equals the web username; it cannot be used with a Chinese name or a name that clashes with a system account
  const valid = /^[a-z_][a-z0-9_-]{0,31}$/.test(login) && !/^nas-\d+$/.test(login)
  const sshDesc = admin
    ? t`Admins can always sign in over SSH and use sudo, with the web password`
    : !login
      ? t`Sign in to the server command line with the web username and password`
      : !valid
        ? t`SSH needs an English username. Change the username to use it`
        : account?.startsWith('nas-')
          ? t`${login} is already used by the system. Choose another username to use SSH`
          : t`Sign in to the server command line as ${login} with the web password`
  const rows = [
    { key: 'ssh' as const, name: t`SSH access`, desc: sshDesc, icon: appById('term').icon },
    { key: 'remote' as const, name: t`Remote access`, desc: t`When off, sign-in works only on the local network or over Tailscale`, icon: ICON.globe },
  ]
  const set = (key: 'ssh' | 'remote', v: boolean | undefined) => {
    const next = { ...value }
    if (v === undefined) delete next[key]
    else next[key] = v
    onChange(next)
  }
  return (
    <div>
      {rows.map((r) => {
        const own = value[r.key]
        const fixed = admin && r.key === 'ssh'
        const inherit = !!from && own === undefined
        const on = fixed || (inherit ? !!from[r.key] : !!own)
        return (
          <div key={r.key} className="flex items-center gap-3.5 border-t border-edge py-3 first:border-t-0 first:pt-0">
            <span className={cn('flex size-9 shrink-0 items-center justify-center rounded-lg transition-colors', on ? 'bg-accent/10 text-accent' : 'bg-field text-mute')}>
              <Icon d={r.icon} size={16} stroke={1.7} />
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-1.5 text-sm font-medium">
                {r.name}
                {from && !inherit && !fixed && <span title={t`Custom@perm`} className="size-1.5 rounded-full bg-accent" />}
              </div>
              <div className="mt-0.5 text-xs leading-[18px] text-mute">{r.desc}</div>
            </div>
            {fixed ? null : from ? (
              <Select<string>
                size="sm"
                label={r.name}
                className={isEn ? 'w-48 shrink-0' : 'w-32 shrink-0'}
                value={inherit ? 'group' : own ? 'on' : 'off'}
                onChange={(v) => set(r.key, v === 'group' ? undefined : v === 'on')}
                options={[
                  { id: 'group', name: t`Same as group (${from[r.key] ? t`Allow` : t`Deny`})` },
                  { id: 'on', name: t`Allow` },
                  { id: 'off', name: t`Deny` },
                ]}
              />
            ) : (
              <Toggle label={r.name} on={!!own} onChange={(v) => set(r.key, v)} />
            )}
          </div>
        )
      })}
    </div>
  )
}

/** Data: which folders can be browsed in My files, each read-only or read-write */
export function DataEditor({ value, onChange, from, admin, files = 0 }: { value: Own; onChange: (v: Own) => void; from?: Access; admin?: boolean; files?: number }) {
  const [picking, setPicking] = useState(false)
  const vols = useStore(sharing)?.volumes ?? []
  if (admin) return <p className="py-6 text-center text-[13px] text-sub">{t`Admins can browse all files.`}</p>
  const inherit = !!from && value.data === undefined
  const list: Folder[] = inherit ? (from?.data ?? []) : (value.data ?? [])
  const set = (data: Folder[] | undefined) => {
    const next = { ...value }
    if (data === undefined) delete next.data
    else next.data = data
    onChange(next)
  }
  return (
    <div>
      {from && (
        <div className="flex items-center gap-3.5 border-b border-edge pb-3">
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-1.5 text-sm font-medium">
              {t`Folders they can browse`}
              {!inherit && <span title={t`Custom@perm`} className="size-1.5 rounded-full bg-accent" />}
            </div>
            <div className="mt-0.5 text-xs text-mute">{inherit ? t`Same as their groups` : t`Only these, regardless of their groups`}</div>
          </div>
          <Select<string>
            size="sm"
            label={t`Folder source`}
            className={isEn ? 'w-48 shrink-0' : 'w-32 shrink-0'}
            value={inherit ? 'group' : 'own'}
            onChange={(v) => set(v === 'group' ? undefined : [...(from.data ?? [])])}
            options={[
              { id: 'group', name: t`Same as group (${from.data?.length ?? 0})@count` },
              { id: 'own', name: t`Custom@perm` },
            ]}
          />
        </div>
      )}
      {list.length > 0 ? (
        <div>
          {list.map((f) => (
            <div key={f.path} className={cn('flex items-center gap-3.5 border-t border-edge py-2.5 first:border-t-0', !from && 'first:pt-0')}>
              <span className={cn('flex size-9 shrink-0 items-center justify-center rounded-lg', files ? 'bg-accent/10 text-accent' : 'bg-field text-mute')}>
                <Icon d={ICON.folder} size={16} stroke={1.7} />
              </span>
              <span className={cn('min-w-0 flex-1 truncate text-sm font-medium', inherit && 'text-sub')}>
                <Place path={f.path} />
              </span>
              {!inherit && (
                <button
                  type="button"
                  aria-label={t`Remove ${f.path}`}
                  onClick={() => set(list.filter((x) => x.path !== f.path))}
                  className="flex size-8 shrink-0 items-center justify-center rounded-md text-sub hover:bg-hover hover:text-ink"
                >
                  <Icon d={ICON.x} size={14} />
                </button>
              )}
            </div>
          ))}
        </div>
      ) : (
        <p className="py-8 text-center text-[13px] text-sub">{inherit ? t`Their groups don't include any folders, so Files will be empty.` : t`No folders yet, so Files will be empty.`}</p>
      )}
      <div className="mt-3 flex min-h-9 items-center justify-between gap-3 border-t border-edge pt-3">
        {!inherit ? (
          <Button icon={ICON.plus} onClick={() => setPicking(true)}>
            {t`Add folder`}
          </Button>
        ) : (
          <span />
        )}
        {/* Whether upload and edit are allowed matches "Files" under "Features" */}
        {list.length > 0 && <span className={cn('text-xs', files ? 'text-mute' : 'text-orange-300')}>{FILE_RIGHT[files]}</span>}
      </div>
      <PathPicker
        open={picking}
        vols={vols}
        title={t`Choose a folder they can browse`}
        onClose={() => setPicking(false)}
        onPick={(path) => {
          setPicking(false)
          if (!list.some((x) => x.path === path)) set([...list, { path, write: false }])
        }}
      />
    </div>
  )
}
