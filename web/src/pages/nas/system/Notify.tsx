import { useState, type ReactNode } from 'react'
import { channelCount, CHANNELS, notify, PUSH_KINDS, pushKey, saveNotify, testNotify, type Channel, type MailSettings, type Notify as Config, type PushKind } from '../../../api/notify'
import { Checkbox, Field, Input, Select } from '../../../components/form'
import { Dialog } from '../../../components/overlay'
import { Button, Callout, Toggle } from '../../../components/ui'
import { NavRow, SettingRow, SettingsPanel } from '../../../components/Settings'
import { prompt } from '../../../lib/confirm'
import { emailError } from '../../../lib/net'
import { useStore } from '../../../lib/store'
import { t } from '../../../lib/i18n'
import { cn } from '../../../lib/cn'

/** A phone, for push services */

export function Notify() {
  const n = useStore(notify)
  const [push, setPush] = useState(false)
  const [mail, setMail] = useState(false)
  const [testing, setTesting] = useState(false)
  if (!n) return null
  const channels = channelCount(n)
  const test = async () => {
    setTesting(true)
    await testNotify()
    setTesting(false)
  }
  type Kind = keyof typeof n.events
  const kind = PUSH_KINDS.find((k) => k.id === n.push.kind)!
  const chan = { push: n.push, mail: n.mail, webhook: n.webhook }
  const ready = { push: n.push.saved, mail: n.mail.saved, webhook: !!n.webhook.url }
  const off = n.off ?? {}
  const on = (k: Kind, c: Channel) => n.events[k] && chan[c].enabled && !off[k]?.includes(c)
  // Ticking a box turns that event on for that channel only; a channel that was off is turned on for this event alone
  const flip = (k: Kind, c: Channel, v: boolean, title: string) => {
    const events = { ...n.events }
    const next = { ...off }
    const patch: Partial<Config> = {}
    if (v) {
      next[k] = events[k] ? (next[k] ?? []).filter((x) => x !== c) : CHANNELS.filter((x) => x !== c)
      events[k] = true
      if (!chan[c].enabled) {
        Object.assign(patch, { [c]: { ...chan[c], enabled: true } })
        for (const o of Object.keys(events) as Kind[]) if (o !== k && events[o] && !next[o]?.includes(c)) next[o] = [...(next[o] ?? []), c]
      }
    } else {
      next[k] = [...new Set([...(next[k] ?? []), c])]
      // nothing left gets it: the event is off
      if (CHANNELS.every((x) => !chan[x].enabled || next[k]!.includes(x))) {
        events[k] = false
        delete next[k]
      }
    }
    void saveNotify({ ...patch, events, off: next }, v ? t`${title} turned on` : t`${title} turned off`)
  }
  const columns: { id: Channel; name: string; detail: ReactNode; edit: () => void }[] = [
    { id: 'push', name: t`Push services`, detail: n.push.saved && kind.name, edit: () => setPush(true) },
    { id: 'mail', name: t`Email@channel`, detail: n.mail.saved && (n.mail.to || n.mail.from || n.mail.user), edit: () => setMail(true) },
    { id: 'webhook', name: 'Webhook', detail: n.webhook.url && new URL(n.webhook.url).host, edit: () => void editWebhook() },
  ]
  const errorKey = { push: 'Push service', mail: 'Email', webhook: 'Webhook' }
  const groups: { title: string; rows: { k?: Kind; title: string; desc: string }[] }[] = [
    {
      title: t`Storage and backups`,
      rows: [
        { k: 'disk', title: t`Drive and pool problems`, desc: t`Declining health, degraded arrays, low space` },
        { k: 'backup', title: t`Backups`, desc: t`When a backup starts, finishes or fails, with times and sizes, and when an automatic snapshot fails` },
      ],
    },
    {
      title: t`Security`,
      rows: [
        { k: 'security', title: t`Security alerts`, desc: t`Intrusion detection changes, viruses found, possible ransomware, blocked IPs` },
        { k: 'login', title: t`Sign-ins from new devices`, desc: t`When the web page or SSH is signed in from a new address` },
        { title: t`Critical alerts`, desc: t`Drive failures, pool errors and serious security events. Always sent, even during Do Not Disturb` },
      ],
    },
    {
      title: t`System and apps`,
      rows: [
        { k: 'apps', title: t`Container and VM problems`, desc: t`Unexpected stops, failures to start` },
        { k: 'remote', title: t`Remote access problems`, desc: t`Failed DDNS updates, certificate renewals or port mappings` },
        { k: 'update', title: t`Updates and restarts`, desc: t`New updates, updates installed, NAS restarted` },
      ],
    },
  ]
  const editWebhook = async () => {
    const v = await prompt({
      title: 'Webhook',
      desc: t`Events are sent to this address as a JSON POST.`,
      label: t`Address`,
      value: n.webhook.url || 'https://',
      confirmText: t`Save`,
      validate: (x) => (/^https?:\/\/[\w.-]+/.test(x.trim()) ? '' : t`Must start with http:// or https://`),
    })
    if (v) void saveNotify({ webhook: { enabled: true, url: v.trim() } }, t`Webhook saved`)
  }

  return (
    // One card for the settings: the channels and Do Not Disturb; one for the switches, each group's events with a checkbox per channel
    <div id="sys-notify" className="grid scroll-mt-20 gap-4">
      {/* Settings read like the other settings pages: what is set on the left, the change on the right */}
      <SettingsPanel
        title={t`Notification settings`}
        actions={
          <Button size="sm" disabled={!channels} loading={testing} onClick={() => void test()}>
            {testing ? t`Sending@busy` : t`Send test`}
          </Button>
        }
      >
        {columns.map((c) => {
          const err = n.errors[errorKey[c.id]]
          return (
            <NavRow
              key={c.id}
              title={c.name}
              desc={err ? <span className="text-red-300">{t`Couldn't send: ${err}`}</span> : undefined}
              dot={err ? 'bad' : c.detail ? 'ok' : 'mute'}
              value={c.detail || t`Not configured@status`}
              onClick={c.edit}
            />
          )
        })}
        <SettingRow title={t`Do Not Disturb`} desc={t`23:00 to 07:00 the next day, only critical alerts are sent. The rest are sent together as a summary at 07:00`}>
          <Toggle on={n.quiet} label={t`Do Not Disturb`} onChange={(v) => void saveNotify({ quiet: v }, v ? t`Do Not Disturb turned on` : t`Do Not Disturb turned off`)} />
        </SettingRow>
      </SettingsPanel>
      {/* one card per group, like the other settings cards; its own heading so the group name stays on phones, where settings card titles are hidden */}
      {groups.map((g) => (
        <section key={g.title} className="card">
          <h3 className="flex min-h-[64px] items-center border-b border-edge px-5 py-3 text-base font-medium max-md:min-h-0">{g.title}</h3>
          {g.rows.map((r) => (
            <div key={r.title} className="flex flex-wrap items-center gap-x-8 gap-y-3 border-t border-edge px-5 py-4 first:border-t-0">
              <div className="min-w-0 flex-1 basis-64">
                <div className="text-sm font-medium">{r.title}</div>
                <div className="mt-0.5 text-xs text-sub">{r.desc}</div>
              </div>
              {/* the channel names never change, so the boxes line up from row to row on the right */}
              <div className="flex shrink-0 items-center gap-6">
                {CHANNELS.map((c) => (
                  <div key={c}>
                    {/* a checkbox named for its channel; greyed out until the channel is set up, and always ticked for critical alerts */}
                    <Checkbox checked={!!ready[c] && (r.k ? on(r.k, c) : chan[c].enabled)} disabled={!ready[c] || !r.k} onChange={(v) => r.k && flip(r.k, c, v, r.title)}>
                      <span className={cn('text-[13px]', ready[c] ? 'text-ink-2' : 'text-mute')}>{columns.find((x) => x.id === c)!.name}</span>
                    </Checkbox>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </section>
      ))}
      <PushDialog n={n} open={push} onClose={() => setPush(false)} />
      <MailDialog n={n} open={mail} onClose={() => setMail(false)} />
    </div>
  )
}

function PushDialog({ n, open, onClose }: { n: Config; open: boolean; onClose: () => void }) {
  const [busy, setBusy] = useState(false)
  const [kind, setKind] = useState<PushKind>(n.push.kind)
  const [key, setKey] = useState('')
  const [tried, setTried] = useState(false)
  const [last, setLast] = useState(open)
  if (open !== last) {
    setLast(open)
    if (open) (setKind(n.push.kind), setKey(''), setTried(false))
  }
  const k = PUSH_KINDS.find((x) => x.id === kind)!
  const keep = n.push.saved && kind === n.push.kind
  const err = !key && !keep ? t`Enter ${k.field}` : ''
  const push = { enabled: true, kind, key, saved: false }
  const save = async () => {
    setTried(true)
    if (!err && (await saveNotify({ push }, t`${k.name} push turned on`))) onClose()
  }
  const test = async () => {
    setBusy(true)
    await testNotify({ push })
    setBusy(false)
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={t`Push services`}
      footer={
        <>
          <Button className="mr-auto" disabled={!!err} loading={busy} onClick={() => void test()}>
            {t`Send test`}
          </Button>
          <Button onClick={onClose}>{t`Cancel`}</Button>
          <Button variant="primary" onClick={() => void save()}>
            {t`Save`}
          </Button>
        </>
      }
    >
      <div className="space-y-5">
        <Field label={t`Service`}>{(id) => <Select id={id} value={kind} onChange={(v) => (setKind(v), setKey(''))} options={PUSH_KINDS} />}</Field>
        <div className="flex items-center gap-4 rounded-lg border border-edge p-4">
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-3">
              <img src={`/push/${k.icon}`} alt="" className="size-10 shrink-0 rounded-[9px]" />
              <div className="min-w-0">
                <div className="text-sm font-medium">{k.app}</div>
                <div className="text-xs text-sub">{k.note}</div>
              </div>
            </div>
            <ol className="mt-3 space-y-1 text-[13px] leading-5 text-sub">
              {k.steps.map((s, i) => (
                <li key={s} className="flex gap-2">
                  <span className="w-2 shrink-0 text-mute tabular-nums">{i + 1}</span>
                  {s}
                </li>
              ))}
            </ol>
          </div>
          <a href={k.url} target="_blank" rel="noreferrer" className="shrink-0 text-center text-xs text-sub hover:text-ink">
            <img src={`/push/${k.id}-qr.svg`} alt={t`${k.app} QR code`} className="mb-1.5 size-24 rounded-md" />
            {k.scan}
          </a>
        </div>
        <Field label={k.field} hint={keep ? t`Leave blank to keep the current setting` : undefined} error={tried && err}>
          {(id) => (
            <Input
              id={id}
              type={kind === 'wecom' ? 'url' : 'password'}
              value={key}
              onChange={(e) => setKey(pushKey(kind, e.target.value))}
              placeholder={keep ? '••••••••' : k.placeholder}
              className="font-mono"
              autoComplete="off"
              invalid={tried && !!err}
              spellCheck={false}
            />
          )}
        </Field>
      </div>
    </Dialog>
  )
}

const MAIL_PRESETS: Record<string, { port: number; security: MailSettings['security'] }> = {
  'smtp.qq.com': { port: 465, security: 'ssl' },
  'smtp.163.com': { port: 465, security: 'ssl' },
  'smtp.gmail.com': { port: 587, security: 'starttls' },
  'smtp.office365.com': { port: 587, security: 'starttls' },
}

/** sender: only set up the sender email, without turning on email notifications */
export function MailDialog({ n, open, onClose, sender }: { n: Config; open: boolean; onClose: () => void; sender?: boolean }) {
  const [busy, setBusy] = useState(false)
  const [m, setM] = useState<MailSettings>(n.mail)
  const [pass, setPass] = useState('')
  const [tried, setTried] = useState(false)
  const [last, setLast] = useState(open)
  if (open !== last) {
    setLast(open)
    if (open) (setM(n.mail), setPass(''), setTried(false))
  }
  const set = (p: Partial<MailSettings>) => setM((x) => ({ ...x, ...p }))
  // Changing the server or account requires entering the password again
  const hadPass = n.mail.saved && m.host === n.mail.host && m.user === n.mail.user && (m.security !== 'none' || n.mail.security === 'none')
  const errs = {
    host: /^[\w.-]+\.[a-z]{2,}$/i.test(m.host) ? '' : t`Enter a server address`,
    port: m.port > 0 && m.port < 65536 ? '' : t`Port must be 1–65535`,
    user: m.user ? '' : t`Enter an account`,
    pass: pass || hadPass ? '' : t`Enter a password or app password`,
    to: m.to ? emailError(m.to) : '',
  }
  const bad = Object.values(errs).some(Boolean)
  const next = { ...m, enabled: true, pass }
  const save = async () => {
    setTried(true)
    if (
      !bad &&
      (await (sender
        ? saveNotify({ mail: { ...next, enabled: n.mail.enabled } }, t`Sender email saved`)
        : saveNotify({ mail: next }, t`Email notifications turned on`, t`Sending to ${m.to || m.from || m.user}`)))
    )
      onClose()
  }
  const test = async () => {
    setTried(true)
    if (bad) return
    setBusy(true)
    await testNotify({ mail: next })
    setBusy(false)
  }
  // Clear the sender email, which turns off email notifications and sending by email
  const remove = async () => {
    if (await saveNotify({ mail: { ...n.mail, enabled: false, host: '', user: '', pass: '', from: '', to: '', port: 465, security: 'ssl' } }, t`Sender email deleted`)) onClose()
  }
  const e = (k: keyof typeof errs) => (tried ? errs[k] : '')
  return (
    <Dialog
      open={open}
      onClose={onClose}
      size="sm"
      title={sender ? t`Set up sender email` : t`Email notifications`}
      footer={
        <>
          <div className="mr-auto flex gap-2">
            <Button loading={busy} onClick={() => void test()}>
              {t`Send test email`}
            </Button>
            {n.mail.saved && (
              <Button variant="ghost" className="text-red-300 hover:text-red-300" onClick={() => void remove()}>
                {t`Delete`}
              </Button>
            )}
          </div>
          <Button onClick={onClose}>{t`Cancel`}</Button>
          <Button variant="primary" onClick={() => void save()}>
            {t`Save`}
          </Button>
        </>
      }
    >
      <div className="grid grid-cols-[96px_minmax(0,1fr)] gap-5">
        <Field label={t`SMTP server`} error={e('host')} className="col-span-2">
          {(id) => (
            <Input
              id={id}
              value={m.host}
              onChange={(ev) => {
                const host = ev.target.value.trim()
                set({ host, ...(MAIL_PRESETS[host] ?? {}) })
              }}
              list="smtp-hosts"
              placeholder="smtp.example.com"
              className="font-mono"
              invalid={!!e('host')}
              spellCheck={false}
            />
          )}
        </Field>
        <Field label={t`Port`} error={e('port')}>
          {(id) => <Input id={id} type="number" value={m.port} onChange={(ev) => set({ port: +ev.target.value })} className="font-mono" invalid={!!e('port')} />}
        </Field>
        <Field label={t`Security@encryption`}>
          {(id) => (
            <Select<MailSettings['security']>
              id={id}
              value={m.security}
              onChange={(security) => set({ security })}
              options={[
                { id: 'ssl', name: 'SSL/TLS' },
                { id: 'starttls', name: 'STARTTLS' },
                { id: 'none', name: t`None@encryption` },
              ]}
            />
          )}
        </Field>
        <datalist id="smtp-hosts">
          {Object.keys(MAIL_PRESETS).map((h) => (
            <option key={h} value={h} />
          ))}
        </datalist>
      </div>
      <div className="mt-5 grid gap-5">
        <Field label={t`Account`} error={e('user')}>
          {(id) => <Input id={id} value={m.user} onChange={(ev) => set({ user: ev.target.value.trim() })} placeholder="name@example.com" autoComplete="off" invalid={!!e('user')} spellCheck={false} />}
        </Field>
        <Field label={t`Password or app password`} hint={hadPass ? t`Leave blank to keep the current password` : undefined} error={e('pass')}>
          {(id) => <Input id={id} type="password" value={pass} onChange={(ev) => setPass(ev.target.value)} placeholder={hadPass ? '••••••••' : ''} autoComplete="new-password" invalid={!!e('pass')} />}
        </Field>
        <Field label={t`From`} hint={t`Leave blank to use the account`}>
          {(id) => <Input id={id} value={m.from} onChange={(ev) => set({ from: ev.target.value.trim() })} placeholder={m.user || 'nas@example.com'} spellCheck={false} />}
        </Field>
        {!sender && (
          <Field label={t`To`} hint={t`Leave blank to send to yourself`} error={e('to')}>
            {(id) => <Input id={id} value={m.to} onChange={(ev) => set({ to: ev.target.value.trim() })} placeholder={m.from || m.user || 'you@example.com'} invalid={!!e('to')} spellCheck={false} />}
          </Field>
        )}
      </div>
      {m.security === 'none' && (
        <div className="mt-5">
          <Callout tone="warn" title={t`Without encryption, the password is sent in plain text`}>
            {t`Choose SSL/TLS or STARTTLS unless the mail server is on your local network.`}
          </Callout>
        </div>
      )}
    </Dialog>
  )
}
