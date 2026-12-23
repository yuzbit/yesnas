import { useEffect, useRef, useState } from 'react'
import { kindOf, thumbUrl, type Entry } from '../api/files'
import { cn } from '../lib/cn'

/** File icon: a sheet of paper with a folded corner and the file type's mark; a folder is a solid folder */

const GLYPH = {
  text: <path d="M9 18h14M9 22.5h14M9 27h9" strokeWidth="1.8" />,
  image: <path d="M8.5 28l5-6 3.5 3.6 2.4-2.6 4.1 5zM20.5 18.2a1.3 1.3 0 1 0 0 .1z" fill="currentColor" stroke="none" />,
  video: <path d="M12.5 17.5v10l8.5-5z" fill="currentColor" stroke="none" />,
  audio: <path d="M13.5 27V17.5l7-1.6v9.4M13.5 27a2 2 0 1 1-4 0 2 2 0 0 1 4 0zM20.5 25.3a2 2 0 1 1-4 0 2 2 0 0 1 4 0z" strokeWidth="1.7" />,
  zip: <path d="M16 4v2.5M16 9v2.5M16 14v2.5M13.8 20h4.4v6h-4.4z" strokeWidth="2" />,
  disc: <path d="M16 15.5a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM16 21a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3z" strokeWidth="1.7" />,
  code: <path d="M12.5 18l-4.5 4.5 4.5 4.5M19.5 18l4.5 4.5-4.5 4.5" strokeWidth="2" />,
  conf: <path d="M8.5 18.5h15M8.5 26.5h15M13 16.2v4.6M19 24.2v4.6" strokeWidth="1.9" />,
  blank: null,
}

const TYPES: [RegExp, string, keyof typeof GLYPH | { text: string }][] = [
  [/\.pdf$/i, '#d64541', { text: 'PDF' }],
  [/\.(docx?|pages|odt|rtf)$/i, '#2f6fd6', { text: 'W' }],
  [/\.(xlsx?|csv|numbers|ods)$/i, '#1f8f5a', { text: 'X' }],
  [/\.(pptx?|key|odp)$/i, '#c9593a', { text: 'P' }],
  [/\.(md|markdown)$/i, '#5b6472', { text: 'MD' }],
  [/\.(iso|img|dmg|qcow2?|vmdk|vdi|vhdx?)$/i, '#5b6472', 'disc'],
  [/\.jsonc?$/i, '#8a6d1f', { text: '{ }' }],
  [/\.(m?[jt]sx?|cjs|go|c|h|cc|cpp|hpp|cs|java|kts?|swift|rs|php|dart|py|rb|sh|bash|zsh|pl|lua|sql|css|scss|less|html?|xml|vue|svelte|ps1|vbs|bat)$/i, '#6a54c9', 'code'],
  [/\.(ya?ml|toml|ini|conf|cfg|cnf|config|env|properties|service|plist|inf|reg|mod)$/i, '#3a7d8c', 'conf'],
  [/\.(txt|log|srt|nfo|lrc)$/i, '#5b6472', 'text'],
]
const BY_KIND = {
  image: ['#1f8f7a', 'image'],
  video: ['#6a54c9', 'video'],
  audio: ['#c04a7c', 'audio'],
  zip: ['#8a6d1f', 'zip'],
  disc: ['#5b6472', 'disc'],
  doc: ['#5b6472', 'text'],
  file: ['#5b6472', 'blank'],
  folder: ['', 'blank'],
} as const

export function FileIcon({ e, className }: { e: { name: string; dir?: boolean; size?: number }; className?: string }) {
  if (e.dir)
    return (
      <svg viewBox="0 0 40 36" aria-hidden="true" className={className}>
        <path d="M3 8a4 4 0 0 1 4-4h8.2a4 4 0 0 1 2.9 1.2L20.6 8H33a4 4 0 0 1 4 4v3H3z" fill="#3f79c9" />
        <rect x="3" y="11" width="34" height="22" rx="4" fill="#5b9bea" />
      </svg>
    )
  const kind = kindOf(e)
  // A small .ts is code, a large one is video
  const found = kind === 'video' || kind === 'audio' || kind === 'image' ? undefined : TYPES.find(([re]) => re.test(e.name))
  const [color, mark] = found ? [found[1], found[2]] : BY_KIND[kind]
  return (
    <svg viewBox="0 0 32 36" aria-hidden="true" className={className} style={{ color }} fill="none" stroke="currentColor" strokeLinecap="round" strokeLinejoin="round">
      <path d="M4 5a3 3 0 0 1 3-3h12l9 9v20a3 3 0 0 1-3 3H7a3 3 0 0 1-3-3z" fill="#e6e8ec" stroke="none" />
      <path d="M19 2l9 9h-6a3 3 0 0 1-3-3z" fill="#b4bac5" stroke="none" />
      {typeof mark === 'string' ? (
        GLYPH[mark]
      ) : (
        <text
          x="16"
          y={mark.text.length > 2 ? 26.5 : 28}
          textAnchor="middle"
          fill="currentColor"
          stroke="none"
          fontWeight="700"
          fontSize={mark.text.length > 2 ? 9.5 : mark.text.length > 1 ? 11 : 15}
          style={{ fontFamily: 'var(--font-sans)' }}
        >
          {mark.text}
        </text>
      )}
    </svg>
  )
}

// The browser sends only 6 requests at once: thumbnails take at most 4, otherwise search and other operations queue up in folders with many photos
let busy = 0
const queue = new Set<() => void>()
const loaded = new Set<string>()
const next = () => {
  for (const start of queue) {
    if (busy >= 4) return
    queue.delete(start)
    busy++
    start()
  }
}

/** Load only when about to scroll into view; ones scrolled past before starting are not loaded */
function Picture({ src, className, onError }: { src: string; className: string; onError: () => void }) {
  const [on, setOn] = useState(() => loaded.has(src))
  const img = useRef<HTMLImageElement>(null)
  const holds = useRef(false)
  const free = () => {
    if (!holds.current) return
    holds.current = false
    busy--
    next()
  }
  useEffect(() => {
    if (on) return
    const start = () => ((holds.current = true), setOn(true))
    const o = new IntersectionObserver((e) => (e.at(-1)!.isIntersecting ? (queue.add(start), next()) : queue.delete(start)), { rootMargin: '300px' })
    o.observe(img.current!)
    return () => (o.disconnect(), void queue.delete(start))
  }, [on])
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => free, [])
  return <img ref={img} src={on ? src : undefined} alt="" decoding="async" onLoad={() => (loaded.add(src), free())} onError={() => (free(), onError())} className={className} />
}

/** Images and videos show thumbnails, others show icons. When live is false (in the trash) only icons */
export function FileThumb({ e, live, small }: { e: Entry; live: boolean; small?: boolean }) {
  const [bad, setBad] = useState(false)
  const kind = kindOf(e)
  if (!live || bad || (kind !== 'image' && kind !== 'video')) return <FileIcon e={e} className={small ? 'size-full' : 'h-16 w-16'} />
  return <Picture src={`${thumbUrl(e.path)}&v=${e.modified}`} onError={() => setBad(true)} className={cn('size-full object-cover', small && 'rounded-[5px]')} />
}
