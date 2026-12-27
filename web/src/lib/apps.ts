import type { Need } from '../api/access'
import { ICON } from '../components/icons'
import { t } from './i18n'

export type AppId = 'nas' | 'docker' | 'vm' | 'files' | 'backup' | 'market' | 'term' | 'logs' | 'tasks' | 'settings' | 'disks' | 'shares' | 'users'

type AppDef = { id: AppId; name: string; meta: string; icon: string; href: string; need?: Need }

/** Same order as the top bar */
export const APPS: AppDef[] = [
  { id: 'files', name: t`Files`, meta: t`Browse, upload and share`, icon: 'M3 6a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z', href: '#/files', need: 'files' },
  { id: 'nas', name: t`Storage pools`, meta: t`Space, snapshots, speed`, icon: 'M4 4h16v6H4zM4 14h16v6H4zM8 7h.01M8 17h.01', href: '#/nas', need: 'storage' },
  { id: 'disks', name: t`Drives`, meta: t`Health and temperature`, icon: ICON.disk, href: '#/nas?tab=disks', need: 'storage' },
  { id: 'shares', name: t`Shared folders`, meta: t`SMB, NFS and permissions`, icon: ICON.share, href: '#/files?place=shared', need: 'storage' },
  { id: 'backup', name: t`Backup`, meta: t`Scheduled folder backups`, icon: 'M12 3a9 9 0 1 0 9 9M12 7v5l3 2M16 3h5v5', href: '#/files?place=backup', need: 'storage' },
  { id: 'docker', name: t`Containers`, meta: t`Docker containers and images`, icon: 'M12 3l8 4.5v9L12 21l-8-4.5v-9zM12 12l8-4.5M12 12v9M12 12L4 7.5', href: '#/apps', need: 'apps' },
  {
    id: 'market',
    name: t`App Center`,
    meta: t`One-click app installs`,
    icon: 'M4 8l2-4h12l2 4v1a3 3 0 0 1-5.3 1.9A3 3 0 0 1 12 12a3 3 0 0 1-2.7-1.1A3 3 0 0 1 4 9zM5 12v8h14v-8',
    href: '#/apps?tab=store',
    need: 'apps',
  },
  { id: 'vm', name: t`Virtual machines`, meta: t`Run other operating systems`, icon: 'M3 4h18v12H3zM8 20h8M12 16v4', href: '#/vm', need: 'vm' },
  { id: 'term', name: t`Terminal`, meta: t`Web command line`, icon: 'M4 5h16v14H4zM8 10l3 2-3 2M13 14h3', href: '#/terminal', need: 'terminal' },
  {
    id: 'tasks',
    name: t`Background tasks`,
    meta: t`Sync, scrub and checks`,
    icon: 'M4 6l1.5 1.5L8 5M4 12.5L5.5 14 8 11.5M4 19l1.5 1.5L8 18M12 6.5h8M12 13h8M12 19.5h8',
    href: '#/tasks',
    need: 'system',
  },
  { id: 'logs', name: t`Logs`, meta: t`System activity`, icon: 'M6 3h9l3 3v15H6zM9 9h6M9 13h6M9 17h4', href: '#/logs', need: 'system' },
  { id: 'users', name: t`Users`, meta: t`Accounts and groups`, icon: ICON.user, href: '#/nas?tab=users', need: 'admin' },
  {
    id: 'settings',
    name: t`Settings`,
    meta: t`About this NAS`,
    icon: 'M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M5 19l2-2M17 7l2-2',
    href: '#/nas?tab=system',
    need: 'system',
  },
]

/** Apps already connected to the backend */
export const READY: AppId[] = ['docker', 'vm', 'nas', 'disks', 'shares', 'users', 'files', 'market', 'term', 'backup', 'tasks', 'logs', 'settings']

export const appById = (id: AppId) => APPS.find((a) => a.id === id)!
