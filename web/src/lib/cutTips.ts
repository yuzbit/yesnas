/** Text cut off with an ellipsis shows all of it in a tooltip on hover, everywhere, so no truncated text needs its own title.
 * Only when it really is cut, and never over a title set by hand. */
const AUTO = 'data-cut-tip'

/** The truncated element the pointer is over: itself or a few levels up, so a cut line with an icon or highlight inside counts too */
function cutAt(el: Element | null): HTMLElement | null {
  for (let i = 0; el instanceof HTMLElement && i < 4; i++, el = el.parentElement) {
    const s = getComputedStyle(el)
    if (s.textOverflow === 'ellipsis' || (s.webkitLineClamp && s.webkitLineClamp !== 'none')) return el
  }
  return null
}

export function cutTips() {
  if (!matchMedia('(hover: hover)').matches) return // touch screens show no tooltips
  document.addEventListener(
    'pointerover',
    (e) => {
      const el = cutAt(e.target as Element)
      if (!el || (el.hasAttribute('title') && !el.hasAttribute(AUTO))) return
      const cut = el.scrollWidth > el.clientWidth + 1 || el.scrollHeight > el.clientHeight + 1
      const text = el.textContent?.replace(/\s+/g, ' ').trim() ?? ''
      if (cut && text) {
        el.title = text
        el.setAttribute(AUTO, '')
      } else if (el.hasAttribute(AUTO)) {
        el.removeAttribute('title')
        el.removeAttribute(AUTO)
      }
    },
    { passive: true },
  )
}
