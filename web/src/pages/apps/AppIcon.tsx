import { useState } from 'react'
import { cn } from '../../lib/cn'

/** App icon; slug is a built-in icon name or a URL; shows the first letter when there is no icon */
export function AppIcon({ slug, name, size = 40, className }: { slug?: string; name: string; size?: number; className?: string }) {
  // the icon that failed: a new one, e.g. found later, is tried again
  const [failed, setFailed] = useState<string>()
  return (
    <span
      style={{ width: size, height: size }}
      className={cn(
        'flex shrink-0 items-center justify-center overflow-hidden bg-gradient-to-br from-[#262a33] to-[#16181e] ring-1 ring-tint/[0.06] ring-inset',
        size >= 40 ? 'rounded-[10px]' : 'rounded-md',
        className,
      )}
    >
      {slug && failed !== slug ? (
        <img
          src={slug.startsWith('/') || slug.startsWith('data:') ? slug : `/icons/${slug}${slug.includes('.') ? '' : '.svg'}`}
          alt=""
          loading="lazy"
          draggable={false}
          onError={() => setFailed(slug)}
          style={{ width: size * 0.62, height: size * 0.62 }}
          className="object-contain"
        />
      ) : (
        <span style={{ fontSize: size * 0.4 }} className="font-semibold text-ink-2">
          {name.slice(0, 1).toUpperCase()}
        </span>
      )}
    </span>
  )
}
