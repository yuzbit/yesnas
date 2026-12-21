import { useState } from 'react'
import { type Volume } from '../../../api/sharing'
import { PathPicker } from '../../../components/PathPicker'
import { Button } from '../../../components/ui'
import { t } from '../../../lib/i18n'

/** Show a path as "Storage pool 1/Photos" */
export const scopeLabel = (p: string, vols: Volume[]) => {
  const v = vols.filter((x) => p === x.path || p.startsWith(`${x.path}/`)).sort((a, b) => b.path.length - a.path.length)[0]
  return v ? v.name + p.slice(v.path.length) : p
}

/** The chosen scan locations, with buttons to add a storage pool or a folder; edited inside the virus scanning dialog */
export function ScopeEditor({ list, setList, vols }: { list: string[]; setList: (l: string[]) => void; vols: Volume[] }) {
  const [picking, setPicking] = useState(false)
  const add = (p: string) => !list.includes(p) && setList([...list, p])
  const left = vols.filter((x) => !list.includes(x.path) && !x.kind)
  const chip = 'inline-flex h-7 items-center rounded-md border border-edge bg-field px-2.5 text-xs transition-colors hover:border-ink/30'
  return (
    <>
      <div className="divide-y divide-edge rounded-lg border border-edge">
        {list.map((p) => (
          <div key={p} className="flex h-10 items-center gap-3 pr-1.5 pl-3 text-[13px]">
            <span className="min-w-0 flex-1 truncate">{scopeLabel(p, vols)}</span>
            <Button size="sm" variant="ghost" onClick={() => setList(list.filter((x) => x !== p))}>
              {t`Remove`}
            </Button>
          </div>
        ))}
        {!list.length && <div className="px-3 py-2.5 text-[13px] text-sub">{t`Nothing added yet`}</div>}
      </div>
      <div className="mt-2.5 flex flex-wrap gap-1.5">
        {left.map((x) => (
          <button key={x.path} type="button" onClick={() => add(x.path)} className={chip}>
            + {x.name}
          </button>
        ))}
        <button type="button" onClick={() => setPicking(true)} className={chip}>
          + {t`Choose folder`}
        </button>
      </div>
      <PathPicker vols={vols.filter((x) => !x.kind)} open={picking} title={t`Choose a folder to scan`} onClose={() => setPicking(false)} onPick={(p) => (add(p), setPicking(false))} />
    </>
  )
}
