import type { AppId } from './apps'
import { APP_WORDS as APP_WORDS_ZH, MENU_WORDS } from '../i18n/zh/keywords'
import { t } from './i18n'

/** Pages and settings in global search; more is other words that find it, English here plus the Chinese from i18n/zh/keywords.ts, not translated */
export type MenuItem = { title: string; at: string; href: string; more?: string }

const nas = (tab: string) => `#/nas?tab=${tab}`
const sys = (section: string) => `#/nas?tab=system&go=${section}`

export const MENUS: MenuItem[] = [
  { title: t`Storage pools`, at: t`Settings@system`, href: nas('pools'), more: `raid raid array expand capacity space storage create repair scrub ${MENU_WORDS['Storage pools']}` },
  {
    title: t`Space analysis`,
    at: t`Storage pools`,
    href: '#/nas?tab=pools&space=1',
    more: `docker space usage growth why full duplicate files duplicate photos logs cleanup ${MENU_WORDS['Space analysis']}`,
  },
  {
    title: t`Network storage`,
    at: t`Storage pools`,
    href: nas('pools'),
    more: `onedrive google drive dropbox smb nfs webdav ftp sftp s3 115 mount cloud drive remote folder ${MENU_WORDS['Network storage']}`,
  },
  { title: t`Drives`, at: t`Settings@system`, href: nas('disks'), more: `smart disk drive health temperature lifespan speed test format replace bad sectors power-on hours ${MENU_WORDS.Drives}` },
  { title: t`Snapshots`, at: t`Settings@system`, href: nas('snaps'), more: `restore history versions scheduled snapshots recover ${MENU_WORDS.Snapshots}` },
  { title: t`Shared folders`, at: t`Settings@system`, href: nas('shares'), more: `smb nfs share permissions local network ${MENU_WORDS['Shared folders']}` },
  { title: t`Users`, at: t`Settings@system`, href: nas('users'), more: `groups password account permissions members admin ${MENU_WORDS.Users}` },
  { title: 'Docker', at: t`System`, href: sys('engine'), more: `docker hub ipv6 registry mirror storage location data folder logs prune images default subnet ${MENU_WORDS.Docker}` },
  { title: t`Device name`, at: t`General`, href: sys('general'), more: `hostname device name ${MENU_WORDS['Device name']}` },
  { title: t`Time zone`, at: t`General`, href: sys('general'), more: `time zone date ${MENU_WORDS['Time zone']}` },
  { title: t`Time server`, at: t`General`, href: sys('general'), more: `ntp time sync clock ${MENU_WORDS['Time server']}` },
  { title: t`Network`, at: t`System`, href: sys('network'), more: `ip dhcp address gateway ethernet static nic ${MENU_WORDS.Network}` },
  { title: 'Wi-Fi', at: t`Network`, href: sys('network'), more: `wifi wireless ${MENU_WORDS['Wi-Fi']}` },
  { title: t`DNS servers`, at: t`Network`, href: sys('network'), more: `name server resolver ${MENU_WORDS['DNS servers']}` },
  { title: t`Remote access`, at: t`Network`, href: sys('network'), more: `vpn remote internet public ${MENU_WORDS['Remote access']}` },
  { title: 'Tailscale', at: t`Network`, href: sys('network'), more: `vpn tunnel exit node ${MENU_WORDS.Tailscale}` },
  { title: 'DDNS', at: t`Network`, href: sys('network'), more: `cloudflare https ssl dynamic dns certificate ${MENU_WORDS.DDNS}` },
  { title: t`UPnP port mapping`, at: t`Network`, href: sys('network'), more: `router port forwarding ${MENU_WORDS['UPnP port mapping']}` },
  { title: t`Admin page port`, at: t`Network`, href: sys('security'), more: 'http https admin port web' },
  { title: t`Require HTTPS`, at: t`Network`, href: sys('security'), more: `ssl certificate encryption ${MENU_WORDS['Require HTTPS']}` },
  { title: 'SSH', at: t`Network`, href: sys('security'), more: `command line remote login keys terminal ${MENU_WORDS.SSH}` },
  { title: t`Sign-in protection`, at: t`Protection`, href: sys('protect'), more: `ip block ban wrong password security sign-in ${MENU_WORDS['Sign-in protection']}` },
  {
    title: t`Two-factor authentication`,
    at: t`Account security`,
    href: '#/me',
    more: `2fa totp two-factor verification code otp sign-in security recovery codes ${MENU_WORDS['Two-factor authentication']}`,
  },
  { title: t`File services`, at: t`System`, href: sys('files'), more: `smb nfs ftp sftp rsync webdav time machine file sharing ${MENU_WORDS['File services']}` },
  { title: t`Notifications`, at: t`System`, href: sys('notify'), more: `telegram bark notifications push email wechat do not disturb alerts ${MENU_WORDS.Notifications}` },
  { title: t`System update`, at: t`System`, href: sys('update'), more: `update upgrade security patch version ${MENU_WORDS['System update']}` },
  { title: t`Power management`, at: t`System`, href: sys('power'), more: `ups power outage drive sleep spindown auto power on ${MENU_WORDS['Power management']}` },
  { title: t`Smart recognition`, at: t`System`, href: sys('ai'), more: `ai ocr recognition image search models pause night idle ${MENU_WORDS['Smart recognition']}` },
  { title: t`Images`, at: t`Containers`, href: '#/apps?tab=images', more: `docker image images prune ${MENU_WORDS.Images}` },
  { title: t`Volumes`, at: t`Containers`, href: '#/apps?tab=volumes', more: `docker volume volumes bind mount ${MENU_WORDS.Volumes}` },
  { title: t`Container networks`, at: t`Containers`, href: '#/apps?tab=networks', more: `docker network macvlan networks bridge ${MENU_WORDS['Container networks']}` },
  { title: t`Recents`, at: t`Files`, href: '#/files?place=recent', more: 'recent' },
  { title: t`Favorites`, at: t`Files`, href: '#/files?place=starred', more: 'favorites starred' },
  { title: t`Trash`, at: t`Files`, href: '#/files?place=trash', more: `trash deleted restore ${MENU_WORDS.Trash}` },
  { title: t`Scheduled tasks`, at: t`Background tasks`, href: '#/tasks?tab=plan', more: `scheduled tasks schedule ${MENU_WORDS['Scheduled tasks']}` },
  { title: t`Failed tasks`, at: t`Background tasks`, href: '#/tasks?tab=fail', more: `failed errors ${MENU_WORDS['Failed tasks']}` },
]

/** Other words that find an app; search keywords in both languages, not translated */
export const APP_WORDS: Partial<Record<AppId, string>> = {
  backup: `restore schedule versions ${APP_WORDS_ZH.backup}`,
  settings: `system restart reboot shut down serial number ${APP_WORDS_ZH.settings}`,
  docker: 'compose',
  vm: 'windows linux',
  term: 'ssh shell',
}
