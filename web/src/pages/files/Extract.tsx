import { useEffect, useState } from 'react'
import { act, type Entry } from '../../api/files'
import { Field, Input } from '../../components/form'
import { Dialog } from '../../components/overlay'
import { DialogActions } from '../../components/ui'
import { t } from '../../lib/i18n'
import { useLast } from '../../lib/hooks'
import { createStore, useStore } from '../../lib/store'
import { toast } from '../../lib/toast'

/** Archives the server can unpack; of a split one, only the first part */
export const canExtract = (e: Pick<Entry, 'name' | 'dir'>) => {
  const part = /\.part(\d+)\.rar$/i.exec(e.name)
  return !e.dir && (part ? Number(part[1]) === 1 : /\.((zip|7z|rar)(\.001)?|tar|t?gz|t?xz|tbz2?|bz2|t?zst)$/i.test(e.name))
}

/** The archive waiting for its password */
const locked = createStore<Pick<Entry, 'path' | 'name'> | null>(null)

/** Unpack next to the archive. True once it is done or on its way, 'wrong' when the password isn't right */
export async function extract(e: Pick<Entry, 'path' | 'name'>, password = ''): Promise<boolean | 'wrong'> {
  const r = await act<{ later: boolean; path: string; locked?: boolean; wrong?: boolean }>('extract', { path: e.path, password })
  if (!r) return false
  if (r.locked) {
    locked.set({ path: e.path, name: e.name })
    return r.wrong ? 'wrong' : false
  }
  if (r.later) toast(t`Extracting…`, { desc: t`Running in the background. See progress in Tasks` })
  else toast.ok(t`Extracted`, { desc: r.path.split('/').pop() })
  return true
}

export function ExtractDialog() {
  const now = useStore(locked)
  const e = useLast(now)
  const [pass, setPass] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (!now) return
    setPass('')
    setError('')
  }, [now?.path]) // eslint-disable-line react-hooks/exhaustive-deps
  const close = () => locked.set(null)
  const go = async () => {
    if (!e || busy) return
    if (!pass) return setError(t`Enter the password`)
    setBusy(true)
    const r = await extract(e, pass)
    setBusy(false)
    if (r === 'wrong') setError(t`Wrong password`)
    else if (r) close()
  }
  return (
    <Dialog
      open={!!now}
      onClose={close}
      size="sm"
      title={t`This archive needs a password`}
      desc={e?.name}
      footer={
        <DialogActions onCancel={close} form="extract-form" loading={busy}>
          {t`Extract`}
        </DialogActions>
      }
    >
      <form
        id="extract-form"
        onSubmit={(x) => {
          x.preventDefault()
          void go()
        }}
      >
        <Field label={t`Password`} error={error}>
          {(id) => <Input id={id} type="password" value={pass} autoFocus autoComplete="off" onChange={(x) => (setPass(x.target.value), setError(''))} invalid={!!error} />}
        </Field>
      </form>
    </Dialog>
  )
}
