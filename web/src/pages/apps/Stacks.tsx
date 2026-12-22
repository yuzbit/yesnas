import { Place } from '../../api/place'
import { useEdit } from '../../api/access'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { adopt, checkYaml, deploy, engine, isUp, loadYaml, openWeb, pending, projectStatus, SELF, statusOf, updating, upgradeProject, upgrading, versionOf, webPort, type Checked } from '../../api/docker'
import { deploys } from '../../api/live'
import type { Container, Deploy, Project } from '../../api/types'
import { Field, Input } from '../../components/form'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Dialog, Menu, Sheet } from '../../components/overlay'
import { Badge, Bar, Blank, Button, KeyValues, List } from '../../components/ui'
import { YamlEditor } from '../../components/Yaml'
import { iconOf, ownIcon, projectIcon } from '../../lib/catalog'
import { useOwnIcons } from '../../api/setup'
import { cn } from '../../lib/cn'
import { formatCompose } from '../../lib/compose'
import { confirm } from '../../lib/confirm'
import { ago, hms } from '../../lib/format'
import { useLast } from '../../lib/hooks'
import { t } from '../../lib/i18n'
import { navigate } from '../../lib/router'
import { useStore } from '../../lib/store'
import { toast } from '../../lib/toast'
import { projectTarget, run } from './actions'
import { AppIcon } from './AppIcon'
import { AutoUpdate } from './AutoUpdate'
import { DeployTrouble } from './Trouble'
import { projectMenu } from './menus'

const WORDS = { deploy: [t`Deploy output`, t`Deployed`, t`Deploying…`], update: [t`Update output`, t`Updated`, t`Updating…`], install: [t`Install output`, t`Installed@done`, t`Installing…`] }

/** Output of a deploy or update */
export function DeployLog({ d, what = 'deploy' }: { d: Deploy; what?: 'deploy' | 'update' | 'install' }) {
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => {
    box.current?.scrollTo({ top: box.current.scrollHeight })
  }, [d.lines.at(-1)?.t])
  return (
    <div className="overflow-hidden rounded-lg border border-edge bg-canvas">
      <div className="flex h-9 items-center gap-3 border-b border-edge px-3.5 text-xs">
        <span className="text-sub">{WORDS[what][d.error ? 0 : d.done ? 1 : 2]}</span>
        <Bar pct={d.pct} tone={d.error ? 'bg-bad' : d.done ? 'bg-ok' : 'bg-accent'} className="flex-1" thin />
        <span className="w-9 text-right font-mono text-sub">{d.pct}%</span>
      </div>
      <div ref={box} className="max-h-56 overflow-y-auto px-3.5 py-2.5 font-mono text-[11.5px] leading-[1.7]">
        {d.lines.map((l, i) => (
          <div key={i} className="flex gap-3 break-all whitespace-pre-wrap">
            <span className="shrink-0 text-mute">{hms(l.t)}</span>
            <span className={l.tone === 'ok' ? 'text-ok' : l.tone === 'err' ? 'text-red-300' : l.tone === 'dim' ? 'text-sub' : 'text-ink-2'}>{l.s}</span>
          </div>
        ))}
        {!d.done && <span className="inline-block h-3.5 w-1.5 translate-y-0.5 animate-pulse bg-ink-2" />}
      </div>
    </div>
  )
}

const endOf = (d: Deploy) => d.lines.at(-1)?.t ?? 0

/** Output to show in the drawer: always shown while running; a finished one only when it failed (progress and success are in Background tasks), kept for 5 minutes until viewed and closed */
export function useLog(key: string, open: boolean) {
  const d = useStore(deploys)[key]
  useEffect(() => {
    if (!open) return
    return () => {
      const last = deploys.get()[key]
      if (last?.done) sessionStorage.setItem(`log:${key}`, String(endOf(last)))
    }
  }, [key, open])
  if (!d?.done) return d
  if (!d.error) return undefined
  return Date.now() - endOf(d) < 5 * 60_000 && sessionStorage.getItem(`log:${key}`) !== String(endOf(d)) ? d : undefined
}

async function takeOver(p: Project) {
  const ok = await confirm({
    title: t`Let YesNAS manage ${p.name}?`,
    desc: t`YesNAS will take the Compose file from ${p.keeper} and rebuild the containers with the same settings. Services will be briefly interrupted. Data isn't affected. Edit it here from now on, and don't deploy it from ${p.keeper} again.`,
    confirmText: t`Take over`,
  })
  if (ok) await adopt(p.name)
}

export function ProjectSheet({ p, cts, onClose, onEdit }: { p: Project | null; cts: Container[]; onClose: () => void; onEdit: (name: string) => void }) {
  useOwnIcons()
  const edit = useEdit()
  const shown = useLast(p)
  const doing = useStore(pending)
  const deps = useStore(deploys)
  useStore(upgrading) // redraw while an update is being checked
  const log = useLog(shown?.name ?? '', !!p)
  if (!shown) return null

  const cs = cts.filter((c) => c.project === shown.name)
  const d = deps[shown.name]
  const deploying = !!d && !d.done
  const busy = deploying || !!doing[shown.name]
  const st = projectStatus(cs, doing[shown.name], d)
  const up = cs.some(isUp)
  const port = cs.map(webPort).find(Boolean)
  const target = projectTarget(shown.name)
  return (
    <Sheet
      open={!!p}
      onClose={onClose}
      width={480}
      title={
        <span className="flex items-center gap-3">
          {projectIcon(cs) ? <AppIcon key={shown.name} slug={projectIcon(cs)} name={shown.name} size={32} /> : <Icon d={ICON.layers} size={20} stroke={1.6} className="text-sub" />}
          {shown.name}
          <Badge tone={st.tone}>{st.label}</Badge>
        </span>
      }
      meta={
        <span className="font-mono">
          <Place path={shown.file || shown.dir} />
        </span>
      }
      actions={<Menu label={t`More actions`} items={projectMenu(shown, onEdit)} />}
    >
      <div className="space-y-6 px-6 py-5">
        <div className="flex flex-wrap gap-2">
          {!edit ? null : !cs.length && !busy ? (
            <Button size="sm" icon={ICON.refresh} disabled={!!shown.reason} onClick={() => deploy(shown.name)}>
              {t`Deploy`}
            </Button>
          ) : up ? (
            <Button size="sm" icon={ICON.stop} disabled={busy} onClick={() => run(target, 'stop')}>
              {t`Stop`}
            </Button>
          ) : (
            <Button size="sm" icon={ICON.play} variant="primary" loading={busy} onClick={() => run(target, 'start')}>
              {t`Start`}
            </Button>
          )}
          {port && (
            <Button size="sm" icon={ICON.external} onClick={() => openWeb(port)}>
              {t`Open`}
            </Button>
          )}
          {edit && !shown.reason && cs.some((c) => c.newer) && (
            <Button size="sm" icon={ICON.download} variant="primary" loading={updating(shown.name)} disabled={busy || updating(shown.name)} onClick={() => void upgradeProject(shown.name)}>
              {t`Update@upgrade`}
            </Button>
          )}
        </div>

        {d && <DeployTrouble name={shown.name} d={d} />}
        {log && <DeployLog d={log} />}

        <div>
          <div className="mb-2 text-xs text-sub">{t`Services`}</div>
          {cs.length ? (
            <List>
              {cs.map((c) => (
                <li key={c.id}>
                  <button
                    type="button"
                    onClick={() => navigate(`#/apps?tab=containers&id=${c.id}`)}
                    className="flex w-full items-center gap-3 px-3.5 py-2.5 text-left transition-colors hover:bg-hover"
                  >
                    <AppIcon slug={ownIcon(c.project) ?? iconOf(c.image)} name={c.name} size={28} />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2 text-[13px] font-medium">
                        <span className="truncate" title={c.name}>
                          {c.service || c.name}
                        </span>
                        {c.newer && <span className="shrink-0 rounded bg-accent/15 px-1.5 py-px text-[10.5px] text-blue-300">{t`New version`}</span>}
                      </div>
                      <div className="truncate font-mono text-[11px] text-mute">
                        {c.image}
                        {versionOf(c) && <span className="text-sub"> · {versionOf(c)}</span>}
                      </div>
                    </div>
                    <span className="hidden font-mono text-[11px] text-sub sm:block">{c.ports[0] && `${c.ports[0].host}:${c.ports[0].container}`}</span>
                    <Badge tone={statusOf(c).tone}>{statusOf(c).label}</Badge>
                    <Icon d={ICON.chevronRight} size={13} stroke={2} className="text-mute" />
                  </button>
                </li>
              ))}
            </List>
          ) : (
            <Blank>{t`This project has no containers yet`}</Blank>
          )}
        </div>

        <KeyValues
          items={[
            [
              t`Project folder`,
              <span title={shown.dir} className="font-mono text-xs break-all whitespace-normal">
                <Place path={shown.dir || '—'} />
              </span>,
            ],
            [t`Services@count`, t`${cs.length}@count`],
            [t`Created`, cs.length ? ago(Math.min(...cs.map((c) => c.createdAt))) : '—'],
            [t`Last modified`, shown.updated ? ago(shown.updated) : '—'],
            ...(shown.name === SELF ? [] : [[t`Auto-update`, <AutoUpdate kind="project" name={shown.name} path={`projects/${encodeURIComponent(shown.name)}`} />] as [ReactNode, ReactNode]]),
          ]}
        />

        {shown.reason.trim() && (
          <div className="flex items-center justify-between gap-4 rounded-lg border border-dashed border-edge px-3.5 py-3 text-xs leading-5 text-sub">
            {shown.reason}
            {edit && shown.keeper && (
              <Button size="sm" className="shrink-0" disabled={busy} onClick={() => void takeOver(shown)}>
                {t`Let YesNAS manage`}
              </Button>
            )}
          </div>
        )}
      </div>
    </Sheet>
  )
}

/* —— New / edit —— */

const TEMPLATES = [
  {
    name: t`Nginx static site`,
    yaml: `services:
  web:
    image: nginx:alpine
    ports:
      - "8090:80"
    volumes:
      - ./site:/usr/share/nginx/html
    restart: unless-stopped
`,
  },
  {
    name: 'WordPress + MariaDB',
    yaml: `services:
  wordpress:
    image: wordpress:6
    ports:
      - "8089:80"
    volumes:
      - ./html:/var/www/html
    environment:
      WORDPRESS_DB_HOST: db
      WORDPRESS_DB_USER: wp
      WORDPRESS_DB_PASSWORD: ${t`change-this-password`}
      WORDPRESS_DB_NAME: wp
    restart: unless-stopped

  db:
    image: mariadb:11
    volumes:
      - ./db:/var/lib/mysql
    environment:
      MARIADB_DATABASE: wp
      MARIADB_USER: wp
      MARIADB_PASSWORD: ${t`change-this-password`}
      MARIADB_RANDOM_ROOT_PASSWORD: "1"
    restart: unless-stopped
`,
  },
  {
    name: 'Prometheus + Grafana',
    yaml: `services:
  prometheus:
    image: prom/prometheus:v3
    ports:
      - "9090:9090"
    volumes:
      - prometheus:/prometheus
    restart: unless-stopped

  grafana:
    image: grafana/grafana:latest
    ports:
      - "3004:3000"
    volumes:
      - grafana:/var/lib/grafana
    restart: unless-stopped

volumes:
  prometheus:
  grafana:
`,
  },
]

const NAME = /^[a-z0-9][a-z0-9_-]{0,62}$/

/** name: '' for new, a project name for edit, null for closed */
export function StackEditor({ name, onClose }: { name: string | null; onClose: () => void }) {
  const open = name != null
  const docker = useStore(engine)
  const [n, setN] = useState('')
  const [yaml, setYaml] = useState('')
  const [res, setRes] = useState<Checked | null>(null)
  const [tried, setTried] = useState(false)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    if (name == null) return
    setN(name)
    setTried(false)
    setBusy(false)
    setYaml(name ? '' : TEMPLATES[0].yaml)
    if (name)
      loadYaml(name).then(setYaml, (e: Error) => {
        toast.error(t`Couldn't open the Compose file`, { desc: e.message })
        onClose()
      })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [name])

  const taken = !name && !!docker?.projects.some((p) => p.name === n)
  const nameError = !NAME.test(n) ? t`Project names can only contain lowercase letters, numbers, - and _` : taken && !busy ? t`Project ${n} already exists` : ''
  // While the name is not filled in, check only the content
  const as = nameError ? 'untitled' : n

  // After typing stops, hand over to docker compose on the server to check
  useEffect(() => {
    setRes(null)
    if (!open || !yaml.trim()) return
    let on = true
    const t = setTimeout(
      () =>
        checkYaml(as, yaml).then(
          (r) => on && setRes(r),
          () => {},
        ),
      400,
    )
    return () => {
      on = false
      clearTimeout(t)
    }
  }, [open, as, yaml])

  const error = !yaml.trim() ? (name && !tried ? '' : t`Enter a Compose file`) : (res?.error ?? '')

  const format = async () => {
    const next = formatCompose(yaml)
    if (next === yaml) return void toast(t`Already formatted`)
    const [a, b] = await Promise.all([checkYaml(as, yaml), checkYaml(as, next)]).catch(() => [])
    // Layout changes only: what docker compose reads back must be the same as before
    if (b?.digest && (!a?.digest || a.digest === b.digest)) setYaml(next)
    else toast.warn(t`Not formatted`, { desc: t`Formatting could change what this file means, so it was left as is.` })
  }

  const submit = async () => {
    setTried(true)
    if (nameError || error || !yaml.trim()) return
    setBusy(true)
    const ok = await deploy(n, yaml)
    setBusy(false)
    if (!ok) return
    onClose()
    navigate(`#/apps?tab=containers&stack=${n}`)
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="xl"
      title={name ? t`Edit ${name}` : t`New Compose project`}
      desc={name ? t`Saving rebuilds the project's containers with the new settings. Data folders aren't affected.` : t`Project files are saved to ${docker?.root ?? ''}/<project>/compose.yaml`}
      footer={
        <>
          {!name && (
            <div className="mr-auto flex items-center gap-1.5 max-sm:hidden">
              <span className="text-xs text-sub">{t`Templates`}</span>
              {TEMPLATES.map((t) => (
                <button key={t.name} type="button" onClick={() => setYaml(t.yaml)} className="h-7 rounded-md bg-field px-2.5 text-xs text-sub transition-colors hover:text-ink">
                  {t.name}
                </button>
              ))}
            </div>
          )}
          <Button onClick={onClose}>{t`Cancel`}</Button>
          <Button variant="primary" icon={ICON.play} type="submit" form="stack-form" loading={busy}>
            {name ? t`Save and redeploy` : t`Deploy`}
          </Button>
        </>
      }
    >
      <form id="stack-form" onSubmit={(e) => (e.preventDefault(), void submit())} className="space-y-4">
        <Field label={t`Project name`} error={tried && nameError}>
          {(id) => (
            <Input
              id={id}
              value={n}
              onChange={(e) => setN(e.target.value.toLowerCase())}
              disabled={!!name}
              placeholder={t`e.g. wordpress`}
              className="font-mono"
              autoComplete="off"
              spellCheck={false}
              invalid={tried && !!nameError}
            />
          )}
        </Field>
        <div>
          <div className="mb-1.5 flex items-center justify-between">
            <label htmlFor="compose-yaml" className="text-[13px] font-medium">
              compose.yaml
            </label>
            <button
              type="button"
              onClick={() => void format()}
              disabled={!yaml.trim()}
              className="flex h-7 items-center gap-1.5 rounded-md px-2 text-xs text-sub transition-colors hover:bg-tint/[0.06] hover:text-ink disabled:opacity-40"
            >
              <Icon d={ICON.wand} size={13} stroke={1.8} />
              {t`Format`}
              <kbd className="ml-0.5 font-sans text-[10.5px] text-mute">⇧⌥F</kbd>
            </button>
          </div>
          <YamlEditor id="compose-yaml" value={yaml} onChange={setYaml} onFormat={() => void format()} invalid={!!error} errorLine={res?.line} />
          <div className={cn('mt-2 flex min-h-5 items-center gap-1.5 text-xs', error ? 'text-red-300' : 'text-sub')} aria-live="polite">
            <Icon d={error ? ICON.alert : ICON.check} size={13} stroke={2} className={error ? '' : res ? 'text-ok' : 'text-mute'} />
            <span className="min-w-0 flex-1 truncate" title={error}>
              {error || (res ? t`${res.services.length} services: ${res.services.join(t`, `)}` : t`Checking…`)}
            </span>
            <span className="shrink-0 font-mono text-[11px] text-mute">{t`${yaml.split('\n').length} lines`}</span>
          </div>
        </div>
      </form>
    </Dialog>
  )
}
