import type { Dict } from '../../lib/i18n'

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
/** n may be a number already formatted with toLocaleString */
const plural = (n: number | string, one: string, many: string) => `${n} ${String(n) === '1' ? one : many}`

/** System settings */
export default {
  '{0} channels': (n: number) => plural(n, 'channel', 'channels'),
  '{0} updates available': (n: number) => `${plural(n, 'update', 'updates')} available`,
  '{0} cores': (n: number) => plural(n, 'core', 'cores'),
  'Signal: {0} of 4 bars': (n: number) => `Signal: ${n} of 4 bars`,
  '{0} to fix': (n: number) => `${n} to fix`,
  '{0} other items OK': (n: number) => `${plural(n, 'other item', 'other items')} OK`,
  "{0} IPs can't reach this NAS": (n: number) => `${plural(n, 'IP', 'IPs')} can't reach this NAS`,
  'Restore {0} files?': (n: number) => `Restore ${plural(n, 'file', 'files')}?`,
  '{0} in "{1}" {2}, affecting {3} files.': (who: string, share: string, why: string, n: number) => `${who} ${why} in "${share}", affecting ${plural(n, 'file', 'files')}.`,
  '{0}/{1} {2}:{3}': (m: number, d: number, h: string, min: string) => `${MONTHS[m - 1]} ${d}, ${h}:${min}`,
  ', {0} files scanned': (n: string) => `, ${plural(n, 'file', 'files')} scanned`,
  '{0} files': (n: string) => plural(n, 'file', 'files'),
  '{0} viruses found': (n: number) => `${plural(n, 'virus', 'viruses')} found`,
  '{0} items': (n: number) => plural(n, 'item', 'items'),
  '{0} channels on': (n: number) => `${plural(n, 'channel', 'channels')} on`,
  '{0} photos and videos recognized': (n: string) => `${plural(n, 'photo or video', 'photos and videos')} recognized`,
  'Install {0} updates?': (n: number) => `Install ${plural(n, 'update', 'updates')}?`,
  '{0} security patches': (n: number) => plural(n, 'security patch', 'security patches'),
} satisfies Dict
