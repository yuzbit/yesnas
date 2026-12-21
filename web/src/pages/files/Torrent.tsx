import { useState } from 'react'
import { viewUrl, type Entry } from '../../api/files'
import { appHref, webApps } from '../../api/webapps'
import { Button } from '../../components/ui'
import { t } from '../../lib/i18n'
import { useStore } from '../../lib/store'
import { toast } from '../../lib/toast'

export const isTorrent = (name: string) => /\.torrent$/i.test(name)

/** The downloads app, when it is installed: it takes .torrent files */
export const useDownloads = () => useStore(webApps).some((a) => a.id === 'downloads')

/** Ask the downloads app (it answers under /apps/downloads/ with the session it keeps for this person) */
async function call<T>(path: string, body?: unknown): Promise<T> {
  const res = await fetch(`/apps/downloads/api/${path}`, {
    method: body ? 'POST' : 'GET',
    headers: body ? { 'Content-Type': 'application/json' } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  })
  const out = (await res.json().catch(() => ({}))) as T & { error?: string }
  if (!res.ok) throw Object.assign(new Error(out.error || res.statusText), { status: res.status })
  return out
}

const base64 = (b: Blob) =>
  new Promise<string>((ok, no) => {
    const r = new FileReader()
    r.onload = () => ok(String(r.result).split(',')[1] ?? '')
    r.onerror = () => no(r.error)
    r.readAsDataURL(b)
  })

/** Shown in place of a preview for a .torrent file: offers to start it in the downloads app, saving to the person's usual folder */
export function AddTorrent({ e }: { e: Entry }) {
  const [busy, setBusy] = useState(false)
  const open = () => (window.location.hash = appHref('downloads'))
  const add = async () => {
    setBusy(true)
    try {
      const me = await call<{ dir: string }>('me')
      const file = await fetch(viewUrl(e.path))
      if (!file.ok) throw new Error(file.statusText)
      await call('torrent', { data: await base64(await file.blob()), dir: me.dir, at: 0 })
      toast.ok(t`Added to downloads`, { desc: me.dir, action: { label: t`View@downloads`, onClick: open } })
    } catch (x) {
      if ((x as { status?: number }).status === 401)
        toast.error(t`Open Downloads once to sign in, then try again`, { action: { label: t`Open Downloads`, onClick: open } })
      else toast.error(t`Couldn't add to downloads`, { desc: (x as Error).message })
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <p>{t`This is a torrent file. Add it to downloads?`}</p>
      <Button size="sm" variant="primary" disabled={busy} onClick={() => void add()}>
        {t`Add to downloads`}
      </Button>
    </>
  )
}
