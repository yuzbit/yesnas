import { useEffect, useState } from 'react'
import { listSettings, loadPerf, resetSetting, savePerf, saveSetting, usePhotos, type Perf, type Setting } from '../../../api/photos'
import { Input, Select } from '../../../components/form'
import { DialogRow, NavRow, SettingRow, SettingsPanel } from '../../../components/Settings'
import { Dialog } from '../../../components/overlay'
import { Button, DialogActions, Spinner, Toggle } from '../../../components/ui'
import { attempt } from '../../../lib/http'
import { t } from '../../../lib/i18n'

/** Our words for the app's settings; one that isn't here, from a newer app, shows the app's own */
const WORDS: Record<string, { name: string; desc?: string; choices?: Record<string, { name: string; sub?: string }> }> = {
  'faces.min_photos': {
    name: t`Photos needed to list a person`,
    desc: t`When raised, unnamed people with fewer photos are no longer listed`,
    choices: { 2: { name: t`${2} photos` }, 3: { name: t`${3} photos` }, 5: { name: t`${5} photos` }, 10: { name: t`${10} photos` } },
  },
  'auth.guest': { name: t`Guest browsing`, desc: t`Anyone can see shared photos without signing in. Not recommended when reachable from the internet` },
  'maps.online': { name: t`Online maps`, desc: t`Shows maps and place names. Photo locations are sent to the map service` },
}

/** The settings of the Photos app, for admins */
export function Photos() {
  const name = usePhotos()?.name ?? ''
  const [list, setList] = useState<Setting[] | null>(null)
  const [error, setError] = useState('')
  const load = () =>
    listSettings().then(
      (l) => (setList(l), setError('')),
      (e: Error) => setError(e.message),
    )
  useEffect(() => void load(), [])
  const save = async (work: Promise<unknown>) => {
    await attempt(work)
    await load()
  }
  const [text, setText] = useState<Setting | null>(null)

  const control = (s: Setting, label: string) => {
    const choices = s.choices ?? []
    if (choices.length === 2 && choices.every((c) => c.value === 'on' || c.value === 'off'))
      return <Toggle on={s.value === 'on'} label={label} onChange={(on) => void save(saveSetting(s.key, on ? 'on' : 'off'))} />
    return (
      <Select
        size="sm"
        label={label}
        value={String(s.value)}
        onChange={(v) => void save(saveSetting(s.key, v))}
        options={choices.map((c) => ({ id: c.value, ...(WORDS[s.key]?.choices?.[c.value] ?? { name: c.label }) }))}
        className="w-40"
      />
    )
  }

  return (
    <>
      <SettingsPanel title={name}>
        {list ? (
          list.map((s) => {
            const label = WORDS[s.key]?.name ?? s.label
            const desc = WORDS[s.key] ? WORDS[s.key].desc : s.description
            if (s.key === 'maps.source') return null
            if (s.kind !== 'choice') return <NavRow key={s.key} title={label} desc={desc} value={<span className="font-mono">{String(s.value)}</span>} onClick={() => setText(s)} />
            return (
              <SettingRow key={s.key} title={label} desc={desc}>
                {control(s, label)}
              </SettingRow>
            )
          })
        ) : error ? (
          <SettingRow title={t`Can't load`} desc={error}>
            <Button size="sm" onClick={() => void load()}>{t`Retry`}</Button>
          </SettingRow>
        ) : (
          <div className="flex justify-center py-10 text-sub">
            <Spinner />
          </div>
        )}
        {list && <Workers />}
      </SettingsPanel>
      <TextDialog s={text} onClose={() => setText(null)} save={save} />
    </>
  )
}

/** How many photos are read and given thumbnails at once */
function Workers() {
  const [perf, setPerf] = useState<Perf | null>(null)
  useEffect(() => void loadPerf().then(setPerf, () => {}), [])
  if (!perf) return null
  const change = async (workers: number) => {
    const out = await attempt(savePerf({ workers }))
    if (out) setPerf(out)
  }
  return (
    <SettingRow title={t`Photos processed at once`} desc={t`Reading details and creating thumbnails`}>
      <Select
        size="sm"
        label={t`Photos processed at once`}
        value={String(perf.settings.workers)}
        onChange={(v) => void change(+v)}
        options={[{ id: '0', name: t`Auto (${perf.workers_auto})` }, ...Array.from({ length: perf.workers_max }, (_, i) => String(i + 1))]}
        className="w-40"
      />
    </SettingRow>
  )
}

type Save = (work: Promise<unknown>) => Promise<void>

/** A setting that is typed in: the value, and a way back to the default */
function TextDialog({ s, onClose, save }: { s: Setting | null; onClose: () => void; save: Save }) {
  const [v, setV] = useState('')
  const [was, setWas] = useState<Setting | null>(null)
  if (s !== was) {
    setWas(s)
    if (s) setV(String(s.value))
  }
  const label = s ? (WORDS[s.key]?.name ?? s.label) : ''
  const go = async (work: Promise<unknown>) => (await save(work), onClose())
  return (
    <Dialog
      open={!!s}
      onClose={onClose}
      size="sm"
      title={label}
      footer={
        <DialogActions onCancel={onClose} disabled={!s || !v.trim() || v.trim() === String(s.value)} onClick={() => go(saveSetting(s!.key, v.trim()))}>
          {t`Save`}
        </DialogActions>
      }
    >
      <div>
        <DialogRow label={label}>
          <Input value={v} onChange={(e) => setV(e.target.value)} aria-label={label} className="w-44 font-mono" spellCheck={false} />
        </DialogRow>
        {s && !s.is_default && (
          <DialogRow label={t`Reset to default`}>
            <Button size="sm" variant="ghost" onClick={() => void go(resetSetting(s.key))}>
              {t`Reset@default`}
            </Button>
          </DialogRow>
        )}
      </div>
    </Dialog>
  )
}
