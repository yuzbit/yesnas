import { useEffect, useState } from 'react'
import {
  acceptAlert,
  alertDiff,
  dismissIncident,
  endAlert,
  fixCheck,
  loadSecurity,
  refuseAlert,
  releaseFile,
  restoreIncident,
  runCheck,
  scanVirus,
  security,
  setMonitor,
  setRansom,
  setScanPaths,
  setVirus,
  stopVirus,
  unban,
  undoAlert,
  unshut,
  type Alert,
  type Check,
  type Incident,
  type Infected,
  type Virus,
} from '../../../api/security'
import { saveSystem } from '../../../api/system'
import { DialogRow, NavRow, SettingRow, SettingsPanel } from '../../../components/Settings'
import { Segmented } from '../../../components/form'
import { Dialog } from '../../../components/overlay'
import { Button, DialogActions, Spinner, Toggle } from '../../../components/ui'
import { cn } from '../../../lib/cn'
import { confirm } from '../../../lib/confirm'
import { ago, mdhm } from '../../../lib/format'
import { useMinute } from '../../../lib/hooks'
import { useStore } from '../../../lib/store'
import { ScopeEditor } from './ScanScope'
import { loadSharing, sharing } from '../../../api/sharing'
import type { Props } from './utils'
import { t } from '../../../lib/i18n'

const DOT = { ok: 'bg-ok', warn: 'bg-orange-300', bad: 'bg-red-400' }

/** Security: checkup, ransomware protection, sign-in protection, bans, external access and intrusion detection */
/** the decoy files' name on disk, the same in every language (Chinese written as escapes) */
const DECOY = '\u8bf7\u52ff\u4fee\u6539-YesNAS \u9632\u52d2\u7d22'
/** the phase the server reports while the virus scanner is busy */
const PHASE: Record<string, string> = { download: t`Downloading ClamAV`, update: t`Updating virus definitions`, scan: t`Scanning…` }

export function Protect({ s }: Props) {
  const x = useStore(security)
  const [busy, setBusy] = useState('')
  const [all, setAll] = useState(false)
  const [bans, setBans] = useState(false)
  // Alerts: the latest few, the rest folded
  const [more, setMore] = useState(false)
  useMinute()
  const phase = x?.virus.phase
  // Refresh progress every few seconds while downloading or scanning
  useEffect(() => {
    if (!phase) return
    const t = setInterval(() => void loadSecurity(), 3000)
    return () => clearInterval(t)
  }, [phase])
  const run = async (id: string, work: () => Promise<unknown>) => {
    setBusy(id)
    await work()
    setBusy('')
  }
  if (!x)
    return (
      <SettingsPanel id="sys-protect" title={t`Protection`}>
        <div className="flex justify-center py-10 text-sub">
          <Spinner />
        </div>
      </SettingsPanel>
    )
  const c = x.check
  const todo = c?.items.filter((i) => i.level !== 'ok') ?? []
  const fine = c?.items.filter((i) => i.level === 'ok') ?? []
  const open = x.incidents.filter((i) => !i.done)
  const ransom = async (on: boolean) => {
    const ok =
      !on ||
      (await confirm({
        title: t`Turn on ransomware protection?`,
        desc: t`Two decoy files named "${DECOY}" will be placed in each shared folder. Please leave them alone. If files are being encrypted in bulk, the device doing it is blocked right away and the storage pool gets a snapshot.`,
        confirmText: t`Turn on`,
      }))
    if (ok) void run('ransom', () => setRansom(on))
  }
  const fix = async (i: Check) => {
    const ok =
      i.fix !== 'ssh-keys' ||
      (await confirm({
        title: t`Allow only key sign-in for SSH?`,
        desc: t`After this, SSH sign-in with a password is refused. The web page isn't affected. root can no longer sign in over SSH either.`,
        confirmText: t`Change`,
      }))
    if (ok) void run(i.id, () => fixCheck(i.fix!))
  }
  return (
    <SettingsPanel id="sys-protect" title={t`Protection`}>
      <SettingRow title={t`Security checkup`} desc={c ? t`Last checkup ${ago(c.at)}` : t`No checkup yet`}>
        <Button size="sm" loading={busy === 'check'} onClick={() => void run('check', runCheck)}>
          {c ? t`Check again` : t`Run checkup`}
        </Button>
      </SettingRow>
      {open.map((i) => (
        <IncidentRow key={i.id} i={i} busy={busy} run={run} />
      ))}
      {x.virus.found
        .filter((f) => f.held && !f.restored)
        .map((f) => (
          <InfectedRow key={f.id} f={f} />
        ))}
      {(more ? x.alerts : x.alerts.slice(0, FOLD)).map((a) => (
        <AlertRow key={a.id} a={a} />
      ))}
      {(x.alerts.length > FOLD || x.alerts.filter((a) => !a.done).length > 2) && (
        <div className="flex items-center justify-between gap-4 border-t border-edge px-5 py-2.5">
          {x.alerts.length > FOLD ? (
            <button type="button" onClick={() => setMore(!more)} className="text-xs text-sub transition-colors hover:text-ink">
              {more ? t`Show less` : t`${x.alerts.length - FOLD} more`}
            </button>
          ) : (
            <span />
          )}
          {x.alerts.filter((a) => !a.done).length > 2 && (
            <button type="button" onClick={() => void acceptAlert('all')} className="text-xs text-sub transition-colors hover:text-ink">
              {t`All of these were me`}
            </button>
          )}
        </div>
      )}

      {c && (
        <div className="border-t border-edge px-5 py-4 first:border-t-0">
          <div className="flex items-center gap-5">
            <ScoreRing score={c.score} />
            <div className="min-w-0">
              <div className="text-sm font-medium">{c.score >= 90 ? t`Looking good` : c.score >= 70 ? t`Room for improvement` : t`Security risks found`}</div>
              <div className="mt-1 text-xs text-sub">
                {t`Security score, out of 100`}
                {todo.length ? ` · ${t`${todo.length} to fix`}` : ''}
              </div>
            </div>
          </div>
          <ul className="mt-3">
            {[...todo, ...(all ? fine : [])].map((i) => (
              <CheckRow key={i.id + i.title} i={i} busy={busy === i.id} onFix={() => void fix(i)} />
            ))}
          </ul>
          {fine.length > 0 && (
            <button type="button" onClick={() => setAll(!all)} className="mt-1 text-xs text-sub transition-colors hover:text-ink">
              {all ? t`Show less` : t`${fine.length} other items OK`}
            </button>
          )}
        </div>
      )}

      <SettingRow
        title={t`Ransomware protection`}
        desc={
          x.problem ? (
            <span className="text-red-300">{x.problem}</span>
          ) : x.ransom ? (
            t`Watches shared files for bulk renames and changes to decoy files.`
          ) : (
            t`If shared files are encrypted in bulk, block that device right away and take a snapshot`
          )
        }
      >
        <Toggle on={x.ransom} label={t`Ransomware protection`} onChange={(v) => void ransom(v)} />
      </SettingRow>
      <SettingRow title={t`Sign-in protection`} desc={t`After 5 wrong passwords in a row, sign-in is paused for 30 minutes and the source internet IP is blocked by the firewall.`}>
        <Toggle
          on={s.loginGuard}
          label={t`Sign-in protection`}
          onChange={(v) => void saveSystem('login-guard', { on: v }, v ? t`Sign-in protection turned on` : t`Sign-in protection turned off`, { loginGuard: v })}
        />
      </SettingRow>
      <SettingRow
        title={t`Intrusion detection`}
        desc={x.monitor ? t`Checks every 10 minutes and alerts you to changes` : t`Alerts you if someone changes system settings, adds an account or runs malware`}
      >
        <Toggle on={x.monitor} label={t`Intrusion detection`} onChange={(v) => void run('monitor', () => setMonitor(v))} />
      </SettingRow>
      <VirusRow v={x.virus} />
      {x.bans.length + x.shut.length > 0 && (
        <SettingRow
          title={t`Blocked`}
          desc={[x.bans.length > 0 && t`${x.bans.length} IPs can't reach this NAS`, x.shut.length > 0 && t`Blocked ports: ${x.shut.join(t`, `)}`].filter(Boolean).join(' · ')}
        >
          <Button size="sm" onClick={() => setBans(true)}>
            {t`View`}
          </Button>
        </SettingRow>
      )}
      <Bans open={bans} onClose={() => setBans(false)} />
    </SettingsPanel>
  )
}

/** When the switch to fix is on this page the address would not change and the click would do nothing, so scroll to that row and flash it */
/** Where a Fix link in the security checkup goes: the page it names, marked so that page can lead back and point at the setting */
const fixLink = (go: string, id: string) => `${go}${go.includes('?') ? '&' : '?'}from=checkup&fix=${encodeURIComponent(id)}`

function jump(e: React.MouseEvent, id: string) {
  const row = document.getElementById(`row-${id}`)
  if (!row) return
  e.preventDefault()
  row.scrollIntoView({ behavior: 'smooth', block: 'center' })
  row.animate([{ backgroundColor: 'rgb(255 255 255 / 0.08)' }, { backgroundColor: 'transparent' }], { duration: 1600, easing: 'ease-out' })
}

/** Security score: the ring draws from 0 to the score while the number in the middle counts up */
function ScoreRing({ score }: { score: number }) {
  const [shown, setShown] = useState(0)
  useEffect(() => {
    // Users who prefer reduced motion see the result directly (duration 0, done on the first frame)
    const ms = matchMedia('(prefers-reduced-motion: reduce)').matches ? 0 : 900
    let raf = 0
    const start = performance.now()
    const tick = (t: number) => {
      const p = ms ? Math.min(1, (t - start) / ms) : 1
      setShown(Math.round(score * (1 - (1 - p) ** 3)))
      if (p < 1) raf = requestAnimationFrame(tick)
    }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [score])
  const r = 30
  const len = 2 * Math.PI * r
  const tone = score >= 90 ? 'text-ok' : score >= 70 ? 'text-orange-300' : 'text-red-400'
  return (
    <div className="relative size-[76px] shrink-0" role="img" aria-label={t`Security score ${score} out of 100`}>
      <svg viewBox="0 0 76 76" className="size-full -rotate-90">
        <circle cx="38" cy="38" r={r} fill="none" stroke="currentColor" strokeWidth="6" className="text-tint/[0.07]" />
        <circle cx="38" cy="38" r={r} fill="none" stroke="currentColor" strokeWidth="6" strokeLinecap="round" strokeDasharray={len} strokeDashoffset={len * (1 - shown / 100)} className={tone} />
      </svg>
      <span className="absolute inset-0 flex items-center justify-center text-[22px] font-light tabular-nums">{shown}</span>
    </div>
  )
}

function CheckRow({ i, busy, onFix }: { i: Check; busy: boolean; onFix: () => void }) {
  return (
    <li className="flex items-start gap-3 py-2">
      <span className={cn('mt-[7px] size-1.5 shrink-0 rounded-full', DOT[i.level])} />
      <span className="min-w-0 flex-1">
        <span className="block text-sm">{i.title}</span>
        {i.text && <span className="mt-0.5 block text-xs leading-5 text-sub">{i.text}</span>}
      </span>
      {i.fix ? (
        <Button size="sm" loading={busy} onClick={onFix}>
          {t`Fix`}
        </Button>
      ) : (
        i.go && (
          <a href={fixLink(i.go, i.id)} onClick={(e) => jump(e, i.id)} className="shrink-0 pt-0.5 text-xs text-sub transition-colors hover:text-ink">
            {t`Fix`}
          </a>
        )
      )}
    </li>
  )
}

function IncidentRow({ i, busy, run }: { i: Incident; busy: string; run: (id: string, work: () => Promise<unknown>) => Promise<void> }) {
  const did = [i.banned && t`The device was blocked`, i.snapped > 0 && t`a snapshot was taken`].filter(Boolean).join(t`, @clause`)
  const restore = async () => {
    const ok = await confirm({
      title: t`Restore ${i.count} files?`,
      desc: t`Brings back the damaged files from the latest snapshot before ${mdhm(i.at)}, then deletes the encrypted copies. A snapshot of the current state is taken first, so you can undo it if needed.`,
      confirmText: t`Resume`,
    })
    if (ok) void run(i.id, () => restoreIncident(i.id))
  }
  return (
    <div className="border-t border-edge bg-red-500/[0.06] px-5 py-4 first:border-t-0">
      <div className="text-sm font-medium text-red-300">{t`Possible ransomware · ${mdhm(i.found)}`}</div>
      <p className="mt-1 text-xs leading-5 text-sub">
        {t`${(i.ip || t`An unknown device`) + (i.user ? t` (${i.user})` : '')} in "${i.share}" ${i.why}, affecting ${i.count} files.`}
        {did && t` ${did}.`}
        {t` Disconnect that computer from the network and scan it for viruses first, then restore the files.`}
      </p>
      <div className="mt-3 flex gap-2">
        <Button size="sm" variant="primary" loading={busy === i.id} disabled={!i.count} onClick={() => void restore()}>
          {t`Restore files`}
        </Button>
        <Button size="sm" variant="ghost" onClick={() => void dismissIncident(i.id)}>
          {t`Not ransomware`}
        </Button>
      </div>
    </div>
  )
}

function Bans({ open, onClose }: { open: boolean; onClose: () => void }) {
  const x = useStore(security)
  return (
    <Dialog open={open} onClose={onClose} size="sm" title={t`Blocked`}>
      <ul>
        {x?.shut.map((p) => (
          <li key={p} className="flex items-center gap-3 border-t border-edge py-3 first:border-t-0">
            <span className="min-w-0 flex-1 text-sm">{t`Port ${p}`}</span>
            <Button size="sm" variant="ghost" onClick={() => void unshut(p)}>
              {t`Unblock`}
            </Button>
          </li>
        ))}
        {x?.bans.map((b) => (
          <li key={b.ip} className="flex items-center gap-3 border-t border-edge py-3 first:border-t-0">
            <span className="min-w-0 flex-1">
              <span className="block font-mono text-sm">{b.ip}</span>
              <span className="mt-0.5 block text-xs text-sub">
                {b.why} · {b.until ? t`Until ${mdhm(b.until)}` : t`Permanently`}
              </span>
            </span>
            <Button size="sm" variant="ghost" onClick={() => void unban(b.ip)}>
              {t`Unblock`}
            </Button>
          </li>
        ))}
      </ul>
    </Dialog>
  )
}

/** Dec 10 00:40 */
const cnTime = (ms: number) => {
  const d = new Date(ms)
  const p = (n: number) => String(n).padStart(2, '0')
  return t`${d.getMonth() + 1}/${d.getDate()} ${p(d.getHours())}:${p(d.getMinutes())}`
}

/** Explain what "Not me" will do before it is clicked; also show what changed in files when that can be seen */
async function askRefuse(a: Alert) {
  const name = a.subject ?? a.key
  const ask = {
    proc: { title: t`Pause this program?`, desc: t`It can't do anything while paused, and it'll be paused again if it restarts. You can undo this.`, confirmText: t`Pause` },
    port: { title: t`Block port ${a.port || a.title.replace(/\D/g, '')}?`, desc: t`Other devices won't be able to connect to this port. You can undo this.`, confirmText: t`Block` },
    account: { title: t`Disable the account ${name}?`, desc: t`It can't sign in anymore, and open sessions will end. Files are kept. You can undo this.`, confirmText: t`Disable` },
    login: {
      title: t`Wasn't it you?`,
      desc: t`This address will be blocked, and the account will be signed out on other devices. Change the password right after.`,
      confirmText: t`Block and sign out`,
    },
    file:
      a.how === 'new'
        ? {
            title: t`Remove this file?`,
            desc: a.key.startsWith('/etc/systemd/') ? t`The service will stop and won't start at boot. You can undo this.` : t`The file will be moved away and stop taking effect. You can undo this.`,
            confirmText: t`Remove@move`,
          }
        : { title: a.how === 'gone' ? t`Bring this file back?` : t`Revert this change?`, desc: a.key, confirmText: t`Revert` },
  }[a.kind]
  const code = a.kind === 'file' && a.how === 'changed' ? await alertDiff(a.id) : ''
  return confirm({ ...ask, code, danger: true })
}

const HANDLED = {
  proc: t`Paused. It'll be paused again if it restarts.`,
  port: t`Blocked. Other devices can't connect to this port.`,
  account: t`Disabled. It can't sign in.`,
  login: t`Address blocked and devices signed out. Change the password now.`,
}
const handled = (a: Alert) => (a.kind !== 'file' ? HANDLED[a.kind] : a.how === 'new' ? t`Removed. It no longer takes effect.` : t`Reverted.`)

/** How many alerts show before the rest are folded */
const FOLD = 3

function AlertRow({ a }: { a: Alert }) {
  const [busy, setBusy] = useState(false)
  const bad = a.level === 'bad'
  const info = a.level === 'info'
  const run = async (work: () => Promise<unknown>) => {
    setBusy(true)
    await work()
    setBusy(false)
  }
  const refuse = async () => {
    if (await askRefuse(a)) await run(() => refuseAlert(a.id))
  }
  return (
    <div className={cn('flex items-start gap-4 border-t border-edge px-5 py-3.5 first:border-t-0', a.done ? '' : bad ? 'bg-red-500/[0.06]' : !info && 'bg-orange-300/[0.05]')}>
      <span className="min-w-0 flex-1">
        {/* Title and time on one line, so each alert takes two lines */}
        <span className="flex min-w-0 flex-wrap items-baseline gap-x-2.5">
          <span className={cn('text-sm', a.done || info ? 'text-ink' : bad ? 'text-red-300' : 'text-orange-300')}>{a.title}</span>
          <span className="text-xs text-mute">
            {a.subject && <span className="text-ink-2">{a.subject} · </span>}
            {cnTime(a.at)}
          </span>
        </span>
        {a.done ? <span className="mt-1 block text-xs leading-5 text-ok">{handled(a)}</span> : <span className="mt-1 block text-xs leading-5 break-all text-sub">{a.text}</span>}
      </span>
      <span className="flex shrink-0 gap-1 max-sm:flex-col max-sm:items-end">
        {a.done ? (
          <>
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => void run(() => undoAlert(a.id))}>
              {t`Undo`}
            </Button>
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => void run(() => (a.kind === 'proc' ? endAlert(a.id) : acceptAlert(a.id)))}>
              {a.kind === 'proc' ? t`End program` : t`Got it`}
            </Button>
          </>
        ) : (
          <>
            {!info && (
              <Button size="sm" variant="ghost" loading={busy} onClick={() => void refuse()}>
                {t`It wasn't me`}
              </Button>
            )}
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => void acceptAlert(a.id)}>
              {info ? t`Got it` : a.kind === 'login' ? t`It was me` : t`I did this`}
            </Button>
          </>
        )}
      </span>
    </div>
  )
}

const EVERY = { week: t`Scans Sundays at 3 AM`, day: t`Scans daily at 3 AM`, manual: t`Scans only when you start it` }

const SCHEDULE = { week: t`Weekly`, day: t`Daily`, manual: t`Manual` }

/** Virus scanning: a row with what it's doing; the dialog holds on or off, the schedule, the scope and Scan now */
function VirusRow({ v }: { v: Virus }) {
  const [open, setOpen] = useState(false)
  const l = v.last
  const doing = PHASE[v.phase] ?? ''
  const scanning = v.phase === 'scan'
  const desc = v.phase ? (
    <span className="text-accent">
      {doing}
      {scanning && t`, ${v.files.toLocaleString()} files scanned`}
    </span>
  ) : !v.on ? (
    t`Scans all storage pools with ClamAV and quarantines malicious files automatically.`
  ) : (
    <>
      {EVERY[v.every]}
      {l && l.end > 0 && (
        <span className={cn(l.error && 'text-red-300')}>
          {' · '}
          {t`Last scan ${ago(l.start)}`}
          {t`, @clause`}
          {l.error ? l.error : t`${l.files.toLocaleString()} files` + t`, @clause` + (l.found ? t`${l.found} viruses found` : l.stopped ? t`not finished` : t`no viruses found`)}
        </span>
      )}
    </>
  )
  return (
    <>
      <NavRow id="row-virus" title={t`Virus scanning`} desc={desc} dot={v.on ? 'ok' : 'mute'} value={v.phase ? doing : v.on ? SCHEDULE[v.every] : t`Not enabled`} onClick={() => setOpen(true)} />
      <VirusDialog v={v} open={open} onClose={() => setOpen(false)} />
    </>
  )
}

function VirusDialog({ v, open, onClose }: { v: Virus; open: boolean; onClose: () => void }) {
  const vols = useStore(sharing)?.volumes ?? []
  const [on, setOn] = useState(false)
  const [every, setEvery] = useState<Virus['every']>('week')
  const [all, setAll] = useState(true)
  const [list, setList] = useState<string[]>([])
  const [last, setLast] = useState(false)
  useEffect(() => void loadSharing(), [])
  if (open !== last) {
    setLast(open)
    if (open) (setOn(v.on), setEvery(v.every || 'week'), setAll(!v.paths?.length), setList(v.paths ?? []))
  }
  const updating = v.phase === 'download' || v.phase === 'update'
  const paths = v.paths ?? []
  const scope = all ? [] : list
  const moved = scope.join() !== paths.join()
  const same = on === v.on && (!on || (every === v.every && !moved))
  const save = async () => {
    if (on !== v.on || every !== v.every) await setVirus(on, every)
    if (on && moved) await setScanPaths(scope)
    onClose()
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`Virus scanning`}
      footer={
        <DialogActions onCancel={onClose} disabled={same || updating || (on && !all && !list.length)} onClick={save}>
          {on && !v.on ? t`Download and turn on` : t`Save`}
        </DialogActions>
      }
    >
      <div>
        <DialogRow label={t`Turn on virus scanning`}>
          <Toggle on={on} label={t`Virus scanning`} disabled={updating} onChange={setOn} />
        </DialogRow>
        <DialogRow label={t`Scan schedule`} off={!on}>
          <Segmented size="sm" label={t`Scan schedule`} value={every} onChange={setEvery} options={(Object.keys(SCHEDULE) as Virus['every'][]).map((id) => ({ id, name: SCHEDULE[id] }))} />
        </DialogRow>
        <div className={cn('border-b border-edge py-2.5', !on && 'pointer-events-none opacity-45')}>
          <div className="flex min-h-8 items-center justify-between gap-4">
            <span className="text-sm">{t`Scan scope`}</span>
            <Segmented
              size="sm"
              label={t`Scan scope`}
              value={all ? 'all' : 'some'}
              onChange={(x) => setAll(x === 'all')}
              options={[
                { id: 'all', name: t`All storage pools` },
                { id: 'some', name: t`Selected locations` },
              ]}
            />
          </div>
          {!all && (
            <div className="mt-2.5">
              <ScopeEditor list={list} setList={setList} vols={vols} />
            </div>
          )}
        </div>
        <DialogRow label={v.phase === 'scan' ? t`Scanning…` : t`Scan now`} desc={v.on && v.phase === 'scan' ? t`${v.files.toLocaleString()} files` : undefined} off={!on || !v.on || updating}>
          <Button size="sm" onClick={() => (void (v.phase ? stopVirus() : scanVirus()), onClose())}>
            {v.phase ? t`Stop` : t`Scan now`}
          </Button>
        </DialogRow>
      </div>
      {on !== v.on && (
        <p className="mt-3 rounded-lg border border-warn/40 bg-warn/10 px-3 py-2 text-xs leading-5 text-warn">
          {on
            ? t`Downloads ClamAV and virus definitions (about 300 MB), then updates the definitions daily. Scans run in the background and stop when done. Infected files are moved to quarantine, never deleted.`
            : t`Deletes ClamAV and the virus definitions, freeing about 300 MB. Files in quarantine are kept.`}
        </p>
      )}
    </Dialog>
  )
}

function InfectedRow({ f }: { f: Infected }) {
  const release = async () => {
    const ok = await confirm({
      title: t`Restore to original location?`,
      desc: t`Only restore ${f.path.slice(f.path.lastIndexOf('/') + 1)} if you are sure it is a false positive. Future scans will skip it.`,
      confirmText: t`Restore@quarantine`,
    })
    if (ok) void releaseFile(f.id)
  }
  return (
    <div className="flex items-start gap-4 border-t border-edge bg-red-500/[0.06] px-5 py-3.5 first:border-t-0">
      <span className="min-w-0 flex-1">
        <span className="block text-sm text-red-300">
          {t`Virus found and quarantined: ${f.path.slice(f.path.lastIndexOf('/') + 1)}`}
          <span className="ml-2 text-xs text-mute">{mdhm(f.at)}</span>
        </span>
        <span className="mt-0.5 block text-xs leading-5 break-all text-sub">
          {f.path} · {f.sig}
        </span>
      </span>
      <Button size="sm" variant="ghost" onClick={() => void release()}>
        {t`Restore@quarantine`}
      </Button>
    </div>
  )
}
