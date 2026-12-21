import en, { type Dict } from './en'
import zh from './zh'

// ?lang=zh picks a language when trying the page in a browser
const lang = (new URLSearchParams(location.search).get('lang') || navigator.language || 'en').toLowerCase()

export const t: Dict = lang.startsWith('zh') ? zh : en

export function fill(s: string, v: Record<string, string>) {
  return s.replace(/\{(\w+)\}/g, (_, k) => v[k] ?? '')
}

export function errText(code: unknown) {
  const c = String(code ?? 'failed')
  return t.err[c] ?? t.err.failed
}
export const locale = lang.startsWith('zh') ? 'zh-CN' : 'en-US'
