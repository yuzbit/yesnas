/*
 * Every print opens a page of its own (print.html), where the person prints with the browser's own command. A print a
 * script started reached the printer blank in Safari once the first was done, until the page was reloaded, though its
 * preview and Save as PDF were right; printing by hand always worked. The page opens like a link, so the browser
 * shows it at once.
 */

const SLOT = 'yesnas.print'

/** pdf and image come from an address; text and html are handed over through this browser's storage, as they can be
 *  too large for an address. Only the latest one is kept. */
export type PrintKind = 'pdf' | 'image' | 'text' | 'html'

export function openPrint(kind: PrintKind, title: string, data: { src?: string; body?: string }) {
  const id = Math.random().toString(36).slice(2)
  const q = new URLSearchParams({ k: kind, title, id })
  if (data.src) q.set('src', data.src)
  if (data.body !== undefined) localStorage.setItem(SLOT, JSON.stringify({ id, body: data.body }))
  window.open(`/print.html?${q}`, '_blank', 'noopener')
}

/** What openPrint handed over for this print, if it is still the latest */
export function handedOver(id: string): string | null {
  try {
    const v = JSON.parse(localStorage.getItem(SLOT) ?? 'null') as { id: string; body: string } | null
    return v?.id === id ? v.body : null
  } catch {
    return null
  }
}
