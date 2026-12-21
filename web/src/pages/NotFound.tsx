import { useEffect } from 'react'
import { Button } from '../components/ui'
import { t } from '../lib/i18n'
import { report } from '../lib/report'
import { navigate } from '../lib/router'

/** Shown for an address that leads nowhere: a magnifying glass looking around an empty folder */
export function NotFound({ title = t`Page not found`, desc = t`The address may be wrong, or the page is no longer there.` }: { title?: string; desc?: string }) {
  useEffect(() => report({ kind: '404', message: 'Page not found', status: 404 }), [])
  return (
    <main className="page flex min-h-[calc(100svh-3.5rem-1px)] flex-col items-center justify-center pt-8 pb-28 text-center">
      <Search />
      <h1 className="mt-7 text-xl font-semibold">{title}</h1>
      <p className="mt-2 max-w-sm text-sm leading-6 text-balance text-sub">{desc}</p>
      <Button className="mt-7" onClick={() => navigate('#/')}>
        {t`Back to home`}
      </Button>
    </main>
  )
}

function Search() {
  return (
    <svg viewBox="0 0 120 92" fill="none" stroke="currentColor" strokeWidth={2.5} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" className="w-[118px] overflow-visible text-mute">
      <path d="M8 78V18a6 6 0 0 1 6-6h24a6 6 0 0 1 4.6 2.2L49 22h47a6 6 0 0 1 6 6v50a6 6 0 0 1-6 6H14a6 6 0 0 1-6-6z" />
      <path d="M8 36h94" opacity={0.6} />
      <g className="look-around text-accent" strokeWidth={3}>
        <circle cx={80} cy={60} r={13} className="fill-canvas" />
        <path d="m90 70 11 11" />
      </g>
    </svg>
  )
}
