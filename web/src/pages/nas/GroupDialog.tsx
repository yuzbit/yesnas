import { Place } from '../../api/place'
import { useEffect, useState } from 'react'
import { change, groupMembers, PERM_NAME, type Group, type Perm, type Sharing } from '../../api/sharing'
import { Icon } from '../../components/Icon'
import { Field, Input, Select } from '../../components/form'
import { ICON } from '../../components/icons'
import { Dialog } from '../../components/overlay'
import { DialogActions, Tabs } from '../../components/ui'
import { full, NO_ACCESS, useFeatures, type Access } from '../../api/access'
import { cn } from '../../lib/cn'
import { isEn, t } from '../../lib/i18n'
import { PersonPick } from './People'
import { DataEditor, FeatureEditor, SafetyEditor } from './PermEditor'

type Perms = Record<string, Perm | 'none'>
const permsOf = (id: string, s: Sharing): Perms => Object.fromEntries(s.shares.map((x) => [x.id, x.acl.find((a) => a.kind === 'group' && a.id === id)?.perm ?? 'none']))

export function GroupDialog({ s, group, onClose }: { s: Sharing; group: Group | 'new' | null; onClose: () => void }) {
  const us = s.users
  const sh = s.shares
  const [f, setF] = useState({ name: '', desc: '', members: [] as number[], perms: {} as Perms, perm: NO_ACCESS as Access })
  const [tried, setTried] = useState(false)
  const features = useFeatures()
  const [tab, setTab] = useState<'members' | 'shares' | 'features' | 'data' | 'safety'>('members')
  const [busy, setBusy] = useState(false)
  const isNew = group === 'new'
  const g = group && group !== 'new' ? group : null

  useEffect(() => {
    if (!group) return
    setF(
      group === 'new'
        ? { name: '', desc: '', members: [], perms: {}, perm: NO_ACCESS }
        : { name: group.name, desc: group.desc, members: group.members, perms: permsOf(group.id, s), perm: group.perm ?? NO_ACCESS },
    )
    setTried(false)
    setTab('members')
  }, [group])

  const admins = g?.id === 'admins'
  const err = g?.builtin
    ? ''
    : !f.name.trim()
      ? t`Enter a group name`
      : f.name.trim().length > 20
        ? t`Use 20 characters or fewer`
        : !busy && ['All users', 'Admin', t`All users`, t`Admin`, ...s.groups.filter((x) => x.id !== g?.id).map((x) => x.name)].includes(f.name.trim()) // names of built-in groups, in either language
          ? t`A group with this name already exists`
          : ''
  const submit = async () => {
    setTried(true)
    if (err) setTab('members')
    if (err || busy) return
    if (admins) return onClose()
    setBusy(true)
    const ok = await change(
      'POST',
      'groups',
      { id: g?.id ?? '', name: f.name.trim(), desc: f.desc.trim(), members: f.members, perms: f.perms, perm: f.perm },
      isNew ? t`Created group ${f.name.trim()}` : t`Group saved`,
    )
    setBusy(false)
    if (ok) onClose()
  }
  const granted = sh.filter((x) => (f.perms[x.id] ?? 'none') !== 'none').length
  return (
    <Dialog
      open={!!group}
      onClose={onClose}
      title={isNew ? t`New group` : t`Edit group ${g?.name ?? ''}`}
      desc={isNew ? t`Put users in a group to give everyone in it access to shared folders at once.` : undefined}
      footer={
        <DialogActions onCancel={onClose} form="group-form" loading={busy}>
          {isNew ? t`Create` : t`Save`}
        </DialogActions>
      }
    >
      <form
        id="group-form"
        className="space-y-5"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <div>
          <Tabs
            label={t`Group settings`}
            value={tab}
            onChange={setTab}
            items={[
              { id: 'members', name: t`General`, count: (g?.builtin ? groupMembers(g, us).length : f.members.length) || undefined },
              { id: 'shares', name: t`Shared folders`, count: (admins ? sh.length : granted) || undefined },
              // Built-in groups get feature permissions from their role, not set here
              ...(g?.builtin
                ? []
                : [
                    { id: 'features' as const, name: t`Features`, count: features.filter((x) => (f.perm.apps[x.id] ?? 0) > 0).length || undefined },
                    { id: 'data' as const, name: t`Folders`, count: f.perm.data?.length || undefined },
                    { id: 'safety' as const, name: t`Security` },
                  ]),
            ]}
          />
          {/* Fixed height so the dialog does not jump when switching tabs; a new permission type only needs a new tab */}
          <div className="min-h-[380px] pt-5">
            {tab === 'members' && (
              <div className="space-y-6">
                <div className="grid gap-4 sm:grid-cols-[1fr_1.4fr]">
                  <Field label={t`Group name`} hint={g?.builtin ? t`Built-in groups can't be renamed` : undefined} error={tried && err}>
                    {(id) => (
                      <Input
                        id={id}
                        value={f.name}
                        disabled={g?.builtin}
                        onChange={(e) => setF({ ...f, name: e.target.value })}
                        placeholder={t`e.g. Kids`}
                        invalid={tried && !!err}
                        autoComplete="off"
                      />
                    )}
                  </Field>
                  <Field label={t`Description`}>
                    {(id) => (
                      <Input id={id} value={f.desc} disabled={g?.builtin} onChange={(e) => setF({ ...f, desc: e.target.value })} placeholder={t`Optional. What this group is for`} autoComplete="off" />
                    )}
                  </Field>
                </div>
                <div className="border-t border-edge pt-6">
                  <div className="mb-2 text-[13px] text-sub">
                    {t`Members`}
                    {g?.builtin && <span className="text-mute"> · {g.id === 'admins' ? t`Users with the admin role are added automatically` : t`All users are added automatically`}</span>}
                  </div>
                  <div className="flex flex-wrap gap-x-2 gap-y-1">
                    {(g?.builtin ? groupMembers(g, us) : us).map((u) => (
                      <PersonPick
                        key={u.id}
                        user={u}
                        on={!!g?.builtin || f.members.includes(u.id)}
                        disabled={g?.builtin}
                        onChange={(v) => setF({ ...f, members: v ? [...f.members, u.id] : f.members.filter((m) => m !== u.id) })}
                      />
                    ))}
                  </div>
                </div>
              </div>
            )}

            {tab === 'shares' &&
              (admins ? (
                <p className="py-8 text-center text-[13px] text-sub">{t`Admins can read and write all shared folders.`}</p>
              ) : !sh.length ? (
                <p className="py-8 text-center text-[13px] text-sub">{t`No shared folders yet.`}</p>
              ) : (
                <div>
                  {sh.map((x) => {
                    const p = f.perms[x.id] ?? 'none'
                    return (
                      <div key={x.id} className="flex items-center gap-3.5 border-t border-edge py-3 first:border-t-0 first:pt-0">
                        <span className={cn('flex size-9 shrink-0 items-center justify-center rounded-lg transition-colors', p !== 'none' ? 'bg-accent/10 text-accent' : 'bg-field text-mute')}>
                          <Icon d={ICON.folder} size={16} stroke={1.7} />
                        </span>
                        <div className="min-w-0 flex-1">
                          <div className="truncate text-sm font-medium">{x.name}</div>
                          <div className="mt-0.5 truncate text-xs text-mute">
                            <Place path={x.path} />
                          </div>
                        </div>
                        <Select<Perm | 'none'>
                          size="sm"
                          label={t`Permissions for ${x.name}`}
                          className={isEn ? 'w-40 shrink-0' : 'w-32 shrink-0'}
                          value={p}
                          onChange={(v) => setF({ ...f, perms: { ...f.perms, [x.id]: v } })}
                          options={[
                            { id: 'rw', name: PERM_NAME.rw },
                            { id: 'ro', name: PERM_NAME.ro },
                            { id: 'none', name: t`No access` },
                          ]}
                        />
                      </div>
                    )
                  })}
                </div>
              ))}
            {tab === 'features' && <FeatureEditor value={f.perm} onChange={(perm) => setF({ ...f, perm: full(perm) })} />}
            {tab === 'data' && <DataEditor value={f.perm} files={f.perm.apps.files} onChange={(perm) => setF({ ...f, perm: full(perm) })} />}
            {tab === 'safety' && <SafetyEditor value={f.perm} onChange={(perm) => setF({ ...f, perm: full(perm) })} />}
          </div>
        </div>
      </form>
    </Dialog>
  )
}
