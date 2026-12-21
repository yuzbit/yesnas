// IPv4 helpers for the fixed address form: tell each kind of mistake apart, and work out the network an address is on.

/** What is wrong with an address: '' when fine, 'parts' when it is not four numbers, 'range' when one is over 255. */
export function ipProblem(s: string): '' | 'parts' | 'range' {
  const p = s.split('.')
  if (p.length !== 4 || p.some((x) => !/^\d{1,3}$/.test(x))) return 'parts'
  if (p.some((x) => Number(x) > 255)) return 'range'
  return ''
}

function toNum(s: string) {
  return s.split('.').reduce((n, x) => n * 256 + Number(x), 0)
}

function toIp(n: number) {
  return [24, 16, 8, 0].map((b) => Math.floor(n / 2 ** b) % 256).join('.')
}

/** An address with an optional /prefix, read as 24 when the prefix is left out. */
export function splitCidr(s: string): { ip: string; prefix: number; given: boolean } {
  const [ip, pre] = s.split('/')
  return { ip, prefix: pre === undefined ? 24 : /^\d{1,2}$/.test(pre) ? Number(pre) : NaN, given: pre !== undefined }
}

/** The first and last address of the network, and the first usable one (usually the router). */
export function network(ip: string, prefix: number) {
  const size = 2 ** (32 - prefix)
  const base = Math.floor(toNum(ip) / size) * size
  return { base: toIp(base), first: toIp(base + 1), last: toIp(base + size - 1), contains: (o: string) => Math.floor(toNum(o) / size) * size === base }
}
