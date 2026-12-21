import { usePhone } from '../../lib/device'
import { Highlight } from '../../components/Highlight'
import { useEdit } from '../../api/access'
import { useEffect, useState } from 'react'
import { change, pullImage, searchHub, type Found } from '../../api/docker'
import type { Container, Image } from '../../api/types'
import { DataTable, type Column } from '../../components/DataTable'
import { SearchInput } from '../../components/form'
import { ICON } from '../../components/icons'
import { Dialog, Menu, type MenuItem } from '../../components/overlay'
import { Badge, Button, CardTitle, DialogActions, EmptyState, Spinner } from '../../components/ui'
import { confirm } from '../../lib/confirm'
import { cn } from '../../lib/cn'
import { ago, bytes } from '../../lib/format'
import { toast } from '../../lib/toast'
import { t } from '../../lib/i18n'
import { NameCell } from './NameCell'

const shortId = (id: string) => id.replace('sha256:', '').slice(0, 12)

/** Image source: if the first segment contains a dot, it is a registry address */
function registry(repo: string) {
  const host = repo.split('/')[0]
  if (host === 'ghcr.io') return t`GitHub Container Registry`
  if (host === 'lscr.io') return 'LinuxServer.io'
  if (host.includes('.') && repo.includes('/')) return host
  return repo.includes('/') ? 'Docker Hub' : t`Docker Hub official image`
}

/** One row per tag; untagged ones are old versions left after an update */
type Row = { i: Image; ref: string; repo: string; tag: string }

/** busy is told when the cleanup itself runs, after the question, so a button can show it */
export async function pruneImages(size: number, busy?: (on: boolean) => void) {
  const ok = await confirm({
    title: t`Clean up unused images?`,
    desc: size
      ? t`Images not used by any container will be deleted, freeing up to ${bytes(size)}. You can pull them again when needed. Containers and volumes aren't affected.`
      : t`Images not used by any container will be deleted. You can pull them again when needed. Containers and volumes aren't affected.`,
    confirmText: t`Clean up`,
  })
  if (!ok) return
  busy?.(true)
  const r = await change<{ freed: number }>('POST', 'images/prune', {}, '')
  busy?.(false)
  if (r) toast.ok(t`Cleanup complete`, { desc: r.freed ? t`Freed ${bytes(r.freed)}` : t`No images to clean up` })
}

export function Images({ images, cts, onCreate, onPull }: { images: Image[]; cts: Container[]; onCreate: (ref: string) => void; onPull: (q: string) => void }) {
  const del = useEdit(3)
  const [q, setQ] = useState('')
  const phone = usePhone()
  const needle = q.trim().toLowerCase()
  const used = new Set(cts.map((c) => c.imageId))
  const unused = images.filter((i) => !used.has(i.id))
  const rows = images.flatMap((i): Row[] =>
    i.tags.length
      ? i.tags.map((ref) => {
          const at = ref.lastIndexOf(':')
          return { i, ref, repo: ref.slice(0, at), tag: ref.slice(at + 1) }
        })
      : [{ i, ref: i.id, repo: shortId(i.id), tag: '' }],
  )

  const shown = rows.filter((r) => `${r.ref} ${registry(r.repo)}`.toLowerCase().includes(needle))

  const menuOf = (r: Row): MenuItem[] => [
    { label: t`Create container from image`, icon: ICON.plus, disabled: !r.tag, onSelect: () => onCreate(r.ref) },
    { label: t`Check for updates`, icon: ICON.refresh, disabled: !r.tag, onSelect: () => pullImage(r.ref) },
    { divider: true },
    {
      label: used.has(r.i.id) ? t`Delete (in use by a container)` : t`Delete image`,
      icon: ICON.trash,
      danger: true,
      disabled: used.has(r.i.id),
      onSelect: async () => {
        if (await confirm({ title: t`Delete image?`, desc: t`${r.tag ? r.ref : r.repo} will be removed from this NAS.`, confirmText: t`Delete`, danger: true }))
          await change('POST', 'images/remove', { ref: r.ref }, t`Image deleted`)
      },
    },
  ]

  const columns: Column<Row>[] = [
    {
      key: 'repo',
      header: t`Images`,
      width: 'minmax(0,2fr)',
      cell: (r) => <NameCell q={q} icon={ICON.layers} name={r.repo} sub={r.tag ? `${phone ? `${r.tag} · ` : ''}${registry(r.repo)}` : t`No tag. Usually an old version left after an update`} />,
    },
    { key: 'tag', header: t`Tag`, width: 'minmax(0,1fr)', show: 'sm', cell: (r) => <span className="truncate font-mono text-xs text-sub">{r.tag || '—'}</span> },
    { key: 'use', header: t`Status`, width: '80px', show: 'sm', cell: (r) => (used.has(r.i.id) ? <Badge tone="ok">{t`In use`}</Badge> : <Badge>{t`Unused`}</Badge>) },
    { key: 'size', header: t`Size`, width: '80px', align: 'right', show: 'md', cell: (r) => <span className="font-mono text-xs text-sub">{bytes(r.i.size)}</span> },
    { key: 'created', header: t`Built`, width: '104px', align: 'right', show: 'lg', cell: (r) => <span className="text-xs text-sub">{ago(r.i.createdAt)}</span> },
    { key: 'act', header: <span className="sr-only">{t`Actions`}</span>, width: '32px', align: 'right', cell: (r) => <Menu label={t`More actions for ${r.repo}`} items={menuOf(r)} /> },
  ]

  return (
    <section className="card">
      <CardTitle title={t`Images`} meta={t`${images.length} · ${unused.length} unused`}>
        <SearchInput value={q} onChange={setQ} placeholder={t`Search local images`} className="w-full sm:w-52" />
        {del && unused.length > 0 && (
          <Button size="sm" onClick={() => void pruneImages(unused.reduce((a, i) => a + i.size, 0))}>
            {t`Clean up unused`}
          </Button>
        )}
      </CardTitle>
      <DataTable
        columns={columns}
        rows={shown}
        rowKey={(r) => r.ref}
        rowMenu={menuOf}
        empty={
          needle ? (
            <EmptyState icon={ICON.search} title={t`No local image matches "${q.trim()}"`} action={<Button icon={ICON.search} onClick={() => onPull(q.trim())}>{t`Search Docker Hub`}</Button>} />
          ) : (
            <EmptyState icon={ICON.layers} title={t`No images`} desc={t`Pull an image to get started.`} />
          )
        }
      />
    </section>
  )
}

const POPULAR = ['nginx:alpine', 'mariadb:11', 'grafana/grafana', 'prom/prometheus', 'linuxserver/sonarr']

/** An image name and its tag or digest: nginx:alpine is nginx and :alpine */
const split = (q: string) => {
  const at = q.search(/[:@]/)
  return at < 0 ? { name: q, tag: '' } : { name: q.slice(0, at), tag: q.slice(at) }
}

/** Docker Hub names are searched, also with a tag; one with a registry address (ghcr.io/...) is pulled as typed */
const searchable = (q: string) => split(q).name.length > 1 && !/^[^/]*\.[^/]*\//.test(q)

/** Search Docker Hub after typing pauses; undefined means searching, null means the search failed */
function useHub(q: string) {
  const [got, setGot] = useState<{ q: string; list: Found[] | null }>({ q: '', list: [] })
  useEffect(() => {
    if (!searchable(q)) return
    let on = true
    const t = setTimeout(() => {
      const done = (list: Found[] | null) => on && setGot({ q, list })
      searchHub(q).then(done, () => done(null))
    }, 400)
    return () => {
      on = false
      clearTimeout(t)
    }
  }, [q])
  return got.q === q ? got.list : undefined
}

export function PullDialog({ at, images, onClose }: { at: string | null; images: Image[]; onClose: () => void }) {
  const [q, setQ] = useState('')
  /** Image chosen from the results */
  const [pick, setPick] = useState('')
  const [tried, setTried] = useState(false)
  const type = (v: string) => (setQ(v), setPick(''), setTried(false))
  useEffect(() => {
    if (at != null) type(at)
  }, [at])
  const term = q.trim()
  const { name, tag } = split(term)
  const found = useHub(at == null ? '' : name)
  /** A result chosen keeps the tag typed */
  const ref = pick ? pick + tag : term
  /** Still searching, or results found but none chosen */
  const choosing = searchable(term) && (found === undefined || (!!found?.length && !found.some((f) => f.name + tag === ref)))
  const error = !ref ? t`Enter an image name` : !/^[a-z0-9][a-z0-9._/:-]*?(:[\w.-]+)?$/.test(ref) ? t`Image names can only use lowercase letters, numbers and . _ / : -` : ''
  const local = new Set(images.flatMap((i) => i.tags.map((t) => t.slice(0, t.lastIndexOf(':')))))
  const submit = async () => {
    setTried(true)
    if (!error && (await pullImage(ref))) onClose()
  }
  return (
    <Dialog
      open={at != null}
      onClose={onClose}
      title={t`Pull image`}
      desc={t`Search Docker Hub, or enter a full image name.`}
      footer={
        <DialogActions onCancel={onClose} form="pull-img" disabled={!ref || choosing}>
          {t`Pull`}
        </DialogActions>
      }
    >
      <form id="pull-img" onSubmit={(e) => (e.preventDefault(), void submit())}>
        <SearchInput size="md" value={q} onChange={type} placeholder={t`jellyfin or ghcr.io/repo/name:tag`} aria-label={t`Search images`} autoFocus />
        {tried && error && <p className="mt-2 text-xs text-red-300">{error}</p>}
        <div className="mt-4 h-[300px] overflow-y-auto">
          {!term ? (
            <>
              <div className="text-xs text-sub">{t`Popular`}</div>
              <div className="mt-2 flex flex-wrap gap-1.5">
                {POPULAR.map((p) => (
                  <button key={p} type="button" onClick={() => type(p)} className="h-7 rounded-md bg-field px-2.5 font-mono text-xs text-sub transition-colors hover:text-ink">
                    {p}
                  </button>
                ))}
              </div>
            </>
          ) : !searchable(term) ? (
            <p className="py-24 text-center text-sm text-sub">{term.length > 1 ? t`Will pull ${term} directly` : t`Type one more character`}</p>
          ) : found === undefined ? (
            <div className="flex justify-center py-24 text-sub">
              <Spinner />
            </div>
          ) : !found?.length ? (
            <p className="py-24 text-center text-sm text-sub">{found ? t`Nothing on Docker Hub matches "${term}"` : t`Can't reach Docker Hub. You can enter a full image name instead`}</p>
          ) : (
            <div role="radiogroup" aria-label={t`Search results`} className="space-y-0.5">
              {found.map((f) => (
                <button
                  key={f.name}
                  type="button"
                  role="radio"
                  aria-checked={ref === f.name + tag}
                  onClick={() => setPick(f.name)}
                  className={cn(
                    'flex w-full items-center gap-3 rounded-md px-3 py-2.5 text-left transition-colors hover:bg-tint/[0.04]',
                    ref === f.name + tag && 'bg-tint/[0.08] hover:bg-tint/[0.08]',
                  )}
                >
                  <span className="min-w-0 flex-1">
                    <span className="flex items-center gap-2">
                      <span className="truncate font-mono text-[13px]">
                        <Highlight text={f.name} q={name} />
                        {tag && <span className="text-sub">{tag}</span>}
                      </span>
                      {f.official && <Badge tone="info">{t`Official`}</Badge>}
                      {local.has(f.name) && <Badge>{t`Downloaded`}</Badge>}
                    </span>
                    <span className="mt-0.5 block truncate text-xs text-sub">{f.desc ? <Highlight text={f.desc} q={name} /> : t`No description`}</span>
                  </span>
                  <span className="shrink-0 text-xs text-sub tabular-nums">★ {f.stars >= 1000 ? `${+(f.stars / 1000).toFixed(1)}k` : f.stars}</span>
                </button>
              ))}
            </div>
          )}
        </div>
      </form>
    </Dialog>
  )
}
