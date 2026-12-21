import en, { type Dict } from './en'
import zh from './zh'

// ?lang=zh picks a language when trying the page in a browser
const lang = (new URLSearchParams(location.search).get('lang') || navigator.language || 'en').toLowerCase()

const base: Dict = lang.startsWith('zh') ? zh : en

/** Windows draws its own title bar and names things differently (This PC, File Explorer). */
export const onWindows = navigator.userAgent.includes('Windows')

export const t: Dict = onWindows ? { ...base, ...base.win, ps: { ...base.ps, ...base.win.ps } } : base

export function fill(s: string, v: Record<string, string>) {
  return s.replace(/\{(\w+)\}/g, (_, k) => v[k] ?? '')
}

/** The code a call failed with: Wails hands a Go error to the page as an Error whose message is the code. */
export function codeOf(e: unknown) {
  const s = e instanceof Error ? e.message : String(e ?? '')
  return s.replace(/^Error:\s*/, '')
}

export function errText(code: unknown) {
  const c = codeOf(code) || 'failed'
  return t.err[c] ?? t.err.failed
}
export const locale = lang.startsWith('zh') ? 'zh-CN' : 'en-US'
