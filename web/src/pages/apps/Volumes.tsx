import { place } from '../../api/place'
import { useEdit } from '../../api/access'
import { useEffect, useState } from 'react'
import { change, loadBinds, loadSpace, SELF, space, type Sizes } from '../../api/docker'
import { sharing, volumeOf } from '../../api/sharing'
import type { Container, DockerVolume } from '../../api/types'
import { DataTable, type Column } from '../../components/DataTable'
import { Field, Input, SearchInput } from '../../components/form'
import { ICON } from '../../components/icons'
import { Dialog, Menu, type MenuItem } from '../../components/overlay'
import { Badge, Button, CardTitle, DialogActions, EmptyState } from '../../components/ui'
import { confirm } from '../../lib/confirm'
import { copyText } from '../../lib/copy'
import { t } from '../../lib/i18n'
import { ago, bytes } from '../../lib/format'
import { useStore } from '../../lib/store'
import { ContainerChips } from './ContainerChips'
import { NameCell } from './NameCell'

type User = { c: Container; sub: string }
type Bind = { path: string; users: User[] }

/** Volumes without a name are named by Docker with a 64-character random string */
const anonymous = (name: string) => /^[0-9a-f]{64}$/.test(name)
const short = (name: string) => (anonymous(name) ? name.slice(0, 12) : name)

export function Volumes({ volumes, cts, creating, onCreated }: { volumes: DockerVolume[]; cts: Container[]; creating: boolean; onCreated: () => void }) {
  const del = useEdit(3)
  const sizes = useStore(space)?.volumes
  const places = useStore(sharing)?.volumes ?? []
  const [q, setQ] = useState('')
  const needle = q.trim().toLowerCase()
  const hit = (text: string, of: User[]) => [text, ...of.map((u) => u.c.name)].join('\n').toLowerCase().includes(needle)
  const none = <EmptyState icon={ICON.search} title={t`No results for "${q.trim()}"`} />
  useEffect(() => void loadSpace(), [volumes])

  const users: Record<string, User[]> = {}
  for (const c of cts) for (const m of c.mounts) (users[`${m.type}:${m.source}`] ??= []).push({ c, sub: m.target })
  const binds: Bind[] = Object.keys(users)
    .filter((k) => k.startsWith('bind:'))
    .sort()
    .map((k) => ({ path: k.slice(5), users: users[k] }))
  // undefined means counting, null means unreadable
  const [dirs, setDirs] = useState<Sizes | null>()
  const paths = binds.map((b) => b.path).join('\n')
  useEffect(() => {
    let on = true
    if (paths)
      loadBinds().then(
        (v) => on && setDirs(v),
        () => on && setDirs(null),
      )
    return () => void (on = false)
  }, [paths])
  const usersOf = (v: DockerVolume) => users[`volume:${v.name}`] ?? []
  const unused = volumes.filter((v) => !usersOf(v).length && v.project !== SELF)
  const total = unused.reduce((a, v) => a + (sizes?.[v.name] ?? 0), 0)

  const remove = async (list: DockerVolume[]) => {
    const one = list.length === 1 ? short(list[0].name) : ''
    const size = list.reduce((a, v) => a + (sizes?.[v.name] ?? 0), 0)
    const ok = await confirm({
      title: one ? t`Delete volume ${one}?` : t`Clean up ${list.length} unused volumes?`,
      desc: size
        ? t`Data in ${list.map((v) => short(v.name)).join(t`, `)} (${bytes(size)}) will be permanently deleted and can't be recovered.`
        : t`Data in ${list.map((v) => short(v.name)).join(t`, `)} will be permanently deleted and can't be recovered.`,
      confirmText: one ? t`Delete` : t`Clean up`,
      danger: true,
      requireText: one || t`Clean up`,
    })
    if (ok) await change('POST', 'docker/volumes/remove', { names: list.map((v) => v.name) }, one ? t`Deleted volume ${one}` : t`Cleaned up ${list.length} volumes`)
  }

  const bindMenu = (b: Bind): MenuItem[] => [{ label: t`Copy path`, icon: ICON.copy, onSelect: () => copyText(b.path, t`Path copied`) }]
  const volMenu = (v: DockerVolume): MenuItem[] => {
    const n = usersOf(v).length
    const own = v.project === SELF
    return [
      { label: t`Copy mount point`, icon: ICON.copy, onSelect: () => copyText(v.path, t`Path copied`) },
      { divider: true },
      { label: own ? t`Delete (system database)` : n ? t`Delete (used by ${n} containers)` : t`Delete volume`, icon: ICON.trash, danger: true, disabled: own || !!n, onSelect: () => remove([v]) },
    ]
  }

  const bindCols: Column<Bind>[] = [
    {
      key: 'path',
      header: t`Host folder`,
      width: 'minmax(0,1.1fr)',
      cell: (b) => <NameCell q={q} icon={ICON.folder} tone="bg-accent/10 text-accent" name={place(b.path)} sub={volumeOf(b.path, places)?.name ?? t`System folder`} />,
    },
    { key: 'users', header: t`Mounted by`, width: 'minmax(0,1.6fr)', show: 'sm', cell: (b) => <ContainerChips items={b.users} /> },
    {
      key: 'size',
      header: t`Size`,
      width: '80px',
      align: 'right',
      cell: (b) => <span className="font-mono text-xs text-sub">{dirs === undefined ? t`Calculating…` : dirs?.each[b.path] == null ? '—' : bytes(dirs.each[b.path])}</span>,
    },
    { key: 'act', header: <span className="sr-only">{t`Actions`}</span>, width: '32px', align: 'right', cell: (b) => <Menu label={t`More actions for ${b.path}`} items={bindMenu(b)} /> },
  ]
  const volCols: Column<DockerVolume>[] = [
    {
      key: 'name',
      header: t`Name`,
      width: 'minmax(0,1.1fr)',
      cell: (v) => <NameCell q={q} icon={ICON.disk} name={short(v.name)} tag={anonymous(v.name) && t`Anonymous`} project={v.project} sub={v.path} />,
    },
    { key: 'users', header: t`Used by`, width: 'minmax(0,1fr)', show: 'md', cell: (v) => <ContainerChips items={usersOf(v).map(({ c }) => ({ c }))} /> },
    {
      key: 'size',
      header: t`Size`,
      width: '80px',
      align: 'right',
      show: 'sm',
      cell: (v) => <span className="font-mono text-xs text-sub">{sizes?.[v.name] == null ? '—' : bytes(sizes[v.name])}</span>,
    },
    { key: 'created', header: t`Created`, width: '80px', align: 'right', show: 'lg', cell: (v) => <span className="text-xs text-sub">{ago(v.createdAt)}</span> },
    { key: 'act', header: <span className="sr-only">{t`Actions`}</span>, width: '32px', align: 'right', cell: (v) => <Menu label={t`More actions for ${short(v.name)}`} items={volMenu(v)} /> },
  ]

  return (
    <div className="space-y-6">
      <SearchInput value={q} onChange={setQ} placeholder={t`Search folders, volumes or containers`} className="w-full sm:w-72" />
      <section className="card">
        <CardTitle title={t`Folder mounts`} meta={`${t`${binds.length} folders`} · ${t`Containers read and write NAS folders directly`}${dirs?.total ? ` · ${t`${bytes(dirs.total)} total`}` : ''}`} />
        <DataTable
          columns={bindCols}
          rows={binds.filter((b) => hit(b.path, b.users))}
          rowKey={(b) => b.path}
          rowMenu={bindMenu}
          empty={
            needle ? (
              none
            ) : (
              <EmptyState icon={ICON.folder} title={t`No containers mount NAS folders yet`} desc={t`When you create a container or install an app, you can mount folders from a storage pool.`} />
            )
          }
        />
      </section>
      <section className="card">
        <CardTitle title={t`Named volumes`} meta={t`${volumes.length} · Data managed by Docker`}>
          {del && unused.length > 0 && (
            <Button size="sm" onClick={() => void remove(unused)}>
              {t`Clean up unused`}
              {total ? ` · ${bytes(total)}` : ''}
            </Button>
          )}
        </CardTitle>
        <DataTable
          columns={volCols}
          rows={volumes.filter((v) => hit(`${v.name} ${v.project}`, usersOf(v)))}
          rowKey={(v) => v.name}
          rowMenu={volMenu}
          empty={needle ? none : <EmptyState icon={ICON.disk} title={t`No named volumes yet`} desc={t`Named volumes suit data you don't need to access directly, like databases.`} />}
        />
        {unused.length > 0 && (
          <div className="flex items-center gap-2 border-t border-edge px-5 py-3 text-xs text-sub">
            <Badge tone="warn">{t`${unused.length} unused`}</Badge>
            {t`Volumes are kept when you delete a container. Clean them up to free space once you're sure they're no longer needed.`}
          </div>
        )}
      </section>
      <CreateVolume open={creating} taken={volumes.map((v) => v.name)} onClose={onCreated} />
    </div>
  )
}

function CreateVolume({ open, taken, onClose }: { open: boolean; taken: string[]; onClose: () => void }) {
  const [name, setName] = useState('')
  const [tried, setTried] = useState(false)
  useEffect(() => {
    if (open) (setName(''), setTried(false))
  }, [open])
  const err = !/^[a-zA-Z0-9][\w.-]{1,62}$/.test(name) ? t`Start with a letter or number. Can include _ . -, 2–63 characters` : taken.includes(name) ? t`A volume with this name already exists` : ''
  const submit = async () => {
    setTried(true)
    if (!err && (await change('POST', 'docker/volumes', { name }, t`Created volume ${name}`))) onClose()
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`New volume`}
      desc={t`To use it, enter the volume name in a container's storage mounts.`}
      footer={
        <DialogActions onCancel={onClose} form="create-vol">
          {t`Create`}
        </DialogActions>
      }
    >
      <form id="create-vol" onSubmit={(e) => (e.preventDefault(), void submit())}>
        <Field label={t`Volume name`} error={tried && err}>
          {(id) => (
            <Input
              id={id}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={t`e.g. postgres-data`}
              className="font-mono"
              autoComplete="off"
              spellCheck={false}
              invalid={tried && !!err}
              autoFocus
            />
          )}
        </Field>
      </form>
    </Dialog>
  )
}
