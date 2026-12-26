import { change, checkContainer, checkProject, isUp, loadLeftovers, openWeb, pending, pendingOf, SELF, updating, upgradeContainer, upgradeProject, webPort } from '../../api/docker'
import { containers, deploys } from '../../api/live'
import type { Container, Project } from '../../api/types'
import { ICON } from '../../components/icons'
import type { MenuItem } from '../../components/overlay'
import { choose } from '../../lib/confirm'
import { copyText } from '../../lib/copy'
import { t } from '../../lib/i18n'
import { navigate } from '../../lib/router'
import { toast } from '../../lib/toast'
import { projectTarget, run, targetOf } from './actions'

/** First see what can be deleted together, then confirm */
async function removeWith(path: string, name: string, desc: string, project = false) {
  const left = await loadLeftovers(path).catch((e: Error) => void toast.error(t`Something went wrong`, { desc: e.message }))
  if (!left) return false
  const data = [...left.dirs.map((d) => t`Folder ${d}`), ...left.volumes.map((v) => (/^[0-9a-f]{64}$/.test(v) ? t`Anonymous volume ${v.slice(0, 12)}` : t`Volume ${v}`))]
  const picked = await choose({
    title: project ? t`Delete project ${name}?` : t`Delete container ${name}?`,
    desc,
    confirmText: t`Delete`,
    danger: true,
    requireText: name,
    options: [
      {
        id: 'data',
        label: t`Also delete data`,
        disabled: !data.length,
        hint: data.length ? `${data.join('\n')}\n${t`Everything in it will be deleted and can't be recovered.`}` : t`No data used only by it`,
      },
      ...(project ? [] : [{ id: 'network', label: t`Also delete networks`, disabled: !left.networks.length, hint: left.networks.join(t`, `) || t`No networks used only by it` }]),
      {
        id: 'image',
        label: left.images.length > 1 ? t`Also delete images` : t`Also delete image`,
        disabled: !left.images.length,
        hint: left.images.length ? `${left.images.join(t`, `)}\n${t`Download it again to use it later.`}` : t`Other containers still use its image`,
      },
    ],
  })
  if (!picked) return false
  const query = picked.map((k) => `${k}=1`).join('&')
  // deleting data or images can take a while: it goes on without holding anything open, shown in Background tasks
  const done = project ? t`Deleted project ${name}` : t`Deleted container ${name}`
  void change('DELETE', path + (query && `?${query}`), undefined, done)
  return true
}

/** Uninstall an app from the store: its Compose project when it has one, else its container. True once confirmed; the deleting goes on in Background tasks */
export function uninstall(c: Container) {
  return c.project
    ? removeWith(`projects/${encodeURIComponent(c.project)}`, c.project, t`The project's containers and networks will be removed. This can't be undone.`, true)
    : removeWith(`containers/${c.id}`, c.name, t`The container will be stopped and removed. This can't be undone.`)
}

// inSheet: the details panel already has an Open button, so the menu leaves it out
export function containerMenu(c: Container, onShell: () => void, onEdit: () => void, inSheet = false): MenuItem[] {
  const busy = !!pendingOf(pending.get(), c)
  const own = c.project === SELF
  const port = webPort(c)
  const upgrade = async () => void ((await upgradeContainer(c)) && navigate(`#/apps?tab=containers&id=${c.id}`))
  return [
    { label: t`Edit settings`, icon: ICON.edit, disabled: busy || own, onSelect: onEdit },
    { label: t`Open Terminal`, icon: ICON.terminal, disabled: c.state !== 'running', onSelect: onShell },
    ...(port && !inSheet ? [{ label: t`Open web UI`, icon: ICON.external, onSelect: () => openWeb(port) }] : []),
    { divider: true },
    { label: t`Restart`, icon: ICON.refresh, disabled: busy || !isUp(c), onSelect: () => run(targetOf(c), 'restart') },
    {
      label: c.newer ? t`Update@upgrade` : t`Check for updates`,
      icon: c.newer ? ICON.download : ICON.search,
      disabled: busy || own || updating(`container:${c.name}`) || (!!c.project && updating(c.project)),
      onSelect: () => void (c.newer ? upgrade() : checkContainer(c, upgrade)),
    },
    { label: t`Copy container ID`, icon: ICON.copy, onSelect: () => copyText(c.id.slice(0, 12), t`Container ID copied`) },
    { divider: true },
    {
      label: own ? t`Delete (system database)` : t`Delete container`,
      icon: ICON.trash,
      danger: true,
      disabled: busy || own,
      onSelect: () =>
        removeWith(
          `containers/${c.id}`,
          c.name,
          c.project
            ? t`This container belongs to the Compose project ${c.project} and will be recreated when the project is redeployed.`
            : t`The container will be stopped and removed. This can't be undone.`,
        ),
    },
  ]
}

/** Compose project menu, shared by list rows and the details drawer */
export function projectMenu(p: Project, onEdit: (name: string) => void): MenuItem[] {
  const cs = (containers.get() ?? []).filter((c) => c.project === p.name)
  const d = deploys.get()[p.name]
  const busy = !!pending.get()[p.name] || (!!d && !d.done)
  const up = cs.some(isUp)
  const newer = cs.some((c) => c.newer)
  return [
    { label: t`Edit Compose file`, icon: ICON.edit, disabled: busy || !!p.reason, onSelect: () => onEdit(p.name) },
    // A partly running project can also start the rest
    ...(up && !cs.every(isUp) ? [{ label: t`Start all services`, icon: ICON.play, disabled: busy, onSelect: () => run(projectTarget(p.name), 'start') }] : []),
    { label: t`Restart all services`, icon: ICON.refresh, disabled: busy || !up, onSelect: () => run(projectTarget(p.name), 'restart') },
    {
      label: newer ? t`Update@upgrade` : t`Check for updates`,
      icon: newer ? ICON.download : ICON.search,
      disabled: busy || !!p.reason || updating(p.name),
      onSelect: () => void (newer ? upgradeProject(p.name) : checkProject(p.name)),
    },
    { label: t`Copy project path`, icon: ICON.copy, disabled: !p.dir, onSelect: () => copyText(p.dir, t`Path copied`) },
    { divider: true },
    {
      label: p.name === SELF ? t`Delete (system database)` : t`Delete project`,
      icon: ICON.trash,
      danger: true,
      disabled: busy || p.name === SELF,
      onSelect: () => removeWith(`projects/${encodeURIComponent(p.name)}`, p.name, t`The project's containers and networks will be removed. This can't be undone.`, true),
    },
  ]
}
