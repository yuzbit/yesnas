import { useState } from 'react'
import { host } from '../../../api/live'
import { shownInPage } from '../../../api/tasks'
import { checkRelease, installRelease, power, saveSystem, setAutoUpdate, setBeta } from '../../../api/system'
import { DialogRow, NavRow, SettingRow, SettingsPanel } from '../../../components/Settings'
import { Dialog } from '../../../components/overlay'
import { Badge, Button, DialogActions, Toggle } from '../../../components/ui'
import { confirm } from '../../../lib/confirm'
import { ago, bytes } from '../../../lib/format'
import { toast } from '../../../lib/toast'
import { useStore } from '../../../lib/store'
import type { Props } from './utils'
import { isEn, t } from '../../../lib/i18n'

/** Release notes list every item in Chinese and in English; show the lines in the page's language, or all of them when there are none */
function noteLines(notes: string) {
  const all = notes
    .split('\n')
    .map((l) => l.replace(/^\s*[-*•·]\s*/, '').trim())
    .filter(Boolean)
  const mine = all.filter((l) => /[\u3400-\u9fff]/.test(l) !== isEn)
  return mine.length ? mine : all
}

export function Updates({ s }: Props) {
  const os = useStore(host)?.os ?? ''
  const u = s.updates
  const r = s.release
  const next = r.latest
  const n = u.packages.length
  const safe = u.packages.filter((p) => p.security).length
  const [list, setList] = useState(false)
  const [notes, setNotes] = useState(false)
  const [checking, setChecking] = useState(false)
  const [autoOpen, setAutoOpen] = useState(false)
  const [updating, setUpdating] = useState(false)
  const last = Math.max(u.checkedAt, r.checkedAt)
  const docker = u.packages.some((p) => /^(docker|containerd)/.test(p.name))

  // Check two things at once: YesNAS itself and system packages
  const check = async () => {
    setChecking(true)
    shownInPage()
    await Promise.all([saveSystem('check-update', {}, t`Check complete`), r.can && checkRelease()])
    setChecking(false)
  }
  const install = async () => {
    const ok = await confirm({
      title: t`Install ${n} updates?`,
      desc: (docker ? t`Includes Docker, so all containers will restart briefly. ` : '') + t`Don't shut down while installing. This page shows the progress.`,
      confirmText: t`Install`,
    })
    if (ok) shownInPage()
    if (ok) void saveSystem('upgrade', {}, t`Installing updates`, { updates: { ...u, running: true } })
  }
  const update = async () => {
    if (!next) return
    const ok = await confirm({
      title: t`Update to YesNAS ${next.version}?`,
      desc: t`Downloads ${bytes(next.size)}. YesNAS restarts when done; this page reconnects and refreshes in a few seconds. Containers, shares and files are not affected.`,
      confirmText: t`Update`,
    })
    if (!ok) return
    shownInPage()
    setUpdating(true)
    if (!(await installRelease(r.build))) setUpdating(false) // On success, the whole page refreshes after the new version starts
  }
  return (
    <>
      <SettingsPanel id="sys-update" title={t`System update`}>
        <SettingRow
          title={
            <span className="flex items-center gap-2">
              YesNAS {r.version}
              {next && <Badge tone={next.required ? 'warn' : 'info'}>{next.required ? t`Update required` : t`New version available`}</Badge>}
            </span>
          }
          desc={
            updating || r.installing ? (
              t`Downloading and installing; this page refreshes when done`
            ) : next && r.can && !r.keeps ? (
              <span className="text-orange-300">{t`Running from memory; restarting goes back to the version on the USB drive`}</span>
            ) : next ? (
              t`Version ${next.version} · ${bytes(next.size)}`
            ) : !r.can ? (
              r.why
            ) : r.error ? (
              <span className="text-red-300">{r.error}</span>
            ) : (
              t`Up to date`
            )
          }
        >
          {next?.notes && (
            <Button size="sm" onClick={() => setNotes(true)}>
              {t`What's new`}
            </Button>
          )}
          {/* a check while installing clears the latest version; the button stays until the page refreshes */}
          {(next || updating || r.installing) && r.can && (
            <Button size="sm" variant="primary" loading={updating || r.installing} onClick={() => void update()}>
              {updating || r.installing ? t`Updating` : t`Update`}
            </Button>
          )}
        </SettingRow>
        <SettingRow
          id="row-update"
          title={
            <span className="flex items-center gap-2">
              {os || t`System packages`}
              {!u.running && safe > 0 && <Badge tone="warn">{t`${safe} security patches`}</Badge>}
            </span>
          }
          desc={
            u.running
              ? t`Installing updates. You can leave this page`
              : u.reboot
                ? t`Restart to finish updating`
                : n
                  ? `${t`${n} updates available`} · ${
                      n > 4
                        ? t`${u.packages
                            .slice(0, 4)
                            .map((p) => p.name)
                            .join(t`, `)}, and more`
                        : u.packages.map((p) => p.name).join(t`, `)
                    }`
                  : t`Up to date`
          }
        >
          {n > 0 && (
            <Button size="sm" onClick={() => setList(true)}>
              {t`What's new`}
            </Button>
          )}
          {u.reboot && !u.running && (
            <Button size="sm" variant={n ? 'secondary' : 'primary'} onClick={() => void power('reboot')}>
              {t`Restart now`}
            </Button>
          )}
          {(n > 0 || u.running) && (
            <Button size="sm" variant="primary" loading={u.running} onClick={() => void install()}>
              {u.running ? t`Installing` : t`Install updates`}
            </Button>
          )}
        </SettingRow>
      </SettingsPanel>
      <SettingsPanel id="sys-update-auto" title={t`Update settings`}>
        <SettingRow title={t`Check for updates`} desc={last ? t`Last checked ${ago(last)}` : t`Not checked yet`}>
          <Button size="sm" loading={checking} disabled={u.running || updating} onClick={() => void check()}>
            {t`Check now`}
          </Button>
        </SettingRow>
        <NavRow
          title={t`Automatic updates`}
          desc={`YesNAS: ${r.auto ? t`On@update` : t`Off@update`} · Ubuntu: ${u.all ? t`All updates` : u.security ? t`Security patches` : u.auto ? t`Check only` : t`Off@update`}`}
          dot={u.auto || r.auto ? 'ok' : 'mute'}
          value={u.auto || r.auto ? t`On@update` : t`Off@update`}
          onClick={() => setAutoOpen(true)}
        />
        <AutoDialog u={u} r={r} open={autoOpen} onClose={() => setAutoOpen(false)} />
        {r.can && (
          <SettingRow title={t`Get beta versions`} desc={t`Try new YesNAS features early. They may be less stable`}>
            <Toggle on={r.beta} label={t`Get beta versions`} onChange={(v) => void setBeta(v)} />
          </SettingRow>
        )}
      </SettingsPanel>

      <Dialog
        open={notes}
        onClose={() => setNotes(false)}
        size="sm"
        title={t`YesNAS ${next?.version ?? ''}`}
        desc={next?.publishedAt ? ago(Date.parse(next.publishedAt)) : undefined}
        footer={<Button variant="primary" onClick={() => setNotes(false)}>{t`Done`}</Button>}
      >
        <ul className="space-y-2 text-sm leading-6">
          {noteLines(next?.notes ?? '').map((l, i) => (
            <li key={i} className="flex gap-2">
              <span aria-hidden="true" className="mt-2.5 size-1 shrink-0 rounded-full bg-sub" />
              {l}
            </li>
          ))}
        </ul>
      </Dialog>

      <Dialog open={list} onClose={() => setList(false)} size="sm" title={t`What's new`} desc={t`${n} packages`} footer={<Button variant="primary" onClick={() => setList(false)}>{t`Done`}</Button>}>
        <ul className="divide-y divide-edge">
          {u.packages.map((p) => (
            <li key={p.name} className="py-2.5">
              <div className="flex items-center gap-2 text-sm font-medium">
                <span className="truncate">{p.name}</span>
                {p.security && <Badge tone="warn">{t`Security`}</Badge>}
              </div>
              <div className="mt-0.5 truncate font-mono text-xs text-sub">{p.from ? `${p.from} → ${p.to}` : t`New ${p.to}`}</div>
            </li>
          ))}
        </ul>
      </Dialog>
    </>
  )
}

type Upd = Props['s']['updates']

/** Automatic updates of YesNAS, and of Ubuntu: checking, security patches and regular updates, saved together; each needs the one above it */
function AutoDialog({ u, r, open, onClose }: { u: Upd; r: Props['s']['release']; open: boolean; onClose: () => void }) {
  const [v, setV] = useState({ auto: false, security: false, all: false })
  const [own, setOwn] = useState(false)
  const [last, setLast] = useState(false)
  if (open !== last) {
    setLast(open)
    if (open) {
      setV({ auto: u.auto, security: u.security, all: u.all })
      setOwn(r.auto)
    }
  }
  const kept = v.auto === u.auto && v.security === u.security && v.all === u.all
  const save = async () => {
    if (own !== r.auto && !(await setAutoUpdate(own))) return
    if (kept) {
      toast.ok(t`Update settings saved`)
      onClose()
    } else if (await saveSystem('auto-update', { check: v.auto, security: v.security, all: v.all }, t`Update settings saved`, { updates: { ...u, ...v } })) onClose()
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`Automatic updates`}
      footer={
        <DialogActions onCancel={onClose} disabled={kept && own === r.auto} onClick={save}>
          {t`Save`}
        </DialogActions>
      }
    >
      <div>
        {r.can && (
          <DialogRow
            label={t`Install YesNAS updates automatically`}
            desc={r.keeps ? t`Between 6 and 7 AM. Waits until the next day if a virtual machine or a task is running` : t`Not available while running from memory`}
            off={!r.keeps}
          >
            <Toggle on={own} label={t`Install YesNAS updates automatically`} onChange={setOwn} />
          </DialogRow>
        )}
        <DialogRow label={t`Check for Ubuntu updates automatically`} desc={t`Notifies you when updates are available`}>
          <Toggle on={v.auto} label={t`Check for Ubuntu updates automatically`} onChange={(auto) => setV({ auto, security: auto && v.security, all: auto && v.all })} />
        </DialogRow>
        <DialogRow label={t`Install security patches automatically`} desc={t`Every day between 6 and 7 AM. Won't restart automatically`} off={!v.auto}>
          <Toggle on={v.security} label={t`Install security patches automatically`} onChange={(security) => setV({ ...v, security, all: security && v.all })} />
        </DialogRow>
        <DialogRow label={t`Install regular updates automatically`} desc={t`Bug fixes and improvements to system software, installed at the same time`} off={!v.security}>
          <Toggle on={v.all} label={t`Install regular updates automatically`} onChange={(all) => setV({ ...v, all })} />
        </DialogRow>
      </div>
    </Dialog>
  )
}
