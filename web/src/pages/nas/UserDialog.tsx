import { useEffect, useState } from 'react'
import { loadNotify, notify } from '../../api/notify'
import { attempt, request } from '../../lib/http'
import { emailError } from '../../lib/net'
import { useStore } from '../../lib/store'
import { MailDialog } from './system/Notify'
import { accessText, merge, NO_ACCESS, over, useFeatures, type Access, type Own } from '../../api/access'
import { change, nameError, newPassword, ROLE_NAME, sharing, type Role, type Sharing, type User } from '../../api/sharing'
import { Field, Input, Segmented } from '../../components/form'
import { checkBox } from '../../lib/checkbox'
import { cn } from '../../lib/cn'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Dialog } from '../../components/overlay'
import { Button, DialogActions, Tabs } from '../../components/ui'
import { copyText } from '../../lib/copy'
import { t } from '../../lib/i18n'
import { DataEditor, FeatureEditor, SafetyEditor } from './PermEditor'

const ROLES = (['member', 'admin'] as const).map((id) => ({ id, name: ROLE_NAME[id] }))

type Tab = 'account' | 'features' | 'data' | 'safety'

export function UserDialog({ s, user, onClose }: { s: Sharing; user: User | 'new' | null; onClose: () => void }) {
  const [f, setF] = useState({ id: 0, name: '', fullName: '', email: '', role: 'member' as Role, on: true, groups: [] as string[], password: '', perm: {} as Own })
  const [tab, setTab] = useState<Tab>('account')
  const all = useFeatures()
  const [tried, setTried] = useState(false)
  const [busy, setBusy] = useState(false)
  const isNew = user === 'new'

  useEffect(() => {
    if (!user) return
    setF(
      user === 'new'
        ? { id: 0, name: '', fullName: '', email: '', role: 'member', on: true, groups: [], password: newPassword(), perm: {} }
        : {
            id: user.id,
            name: user.name,
            fullName: user.fullName ?? '',
            email: user.email ?? '',
            role: user.role,
            on: user.on,
            groups: s.groups.filter((g) => g.members.includes(user.id)).map((g) => g.id),
            password: '',
            perm: user.perm ?? {},
          },
    )
    setTried(false)
    setTab('account')
    void loadNotify()
  }, [user]) // Fill in only once on open, so editing is not overwritten by refreshes

  // Permissions granted by the selected user groups
  const from = s.groups.filter((g) => f.groups.includes(g.id)).reduce<Access>((a, g) => merge(a, g.perm), NO_ACCESS)
  const admin = f.role === 'admin'
  const name = f.name.trim()
  const errors = {
    name: !name
      ? t`Enter a username`
      : typeof user === 'object' && user?.name === name
        ? ''
        : nameError(name)
          ? nameError(name)
          : !busy && s.users.some((u) => u.id !== f.id && u.name.toLowerCase() === name.toLowerCase())
            ? t`This username is already taken`
            : '',
    password: isNew && [...f.password].length < 8 ? t`Use at least 8 characters` : '',
    email: f.email.trim() ? emailError(f.email.trim()) : '',
  }
  const submit = async () => {
    setTried(true)
    if (errors.name || errors.password || errors.email) setTab('account')
    if (errors.name || errors.password || errors.email || busy) return
    setBusy(true)
    const email = f.email.trim()
    const body = { name, fullName: f.fullName.trim(), email, role: f.role, on: f.on, groups: f.groups, password: f.password, perm: f.perm }
    // With an email and the ability to send mail, the account info is sent to their email, and the notices are combined into one
    const mail = isNew && !!email && mailReady
    const ok = isNew ? await change('POST', 'users', body, mail ? '' : t`Added user ${name}`) : await change('PUT', `users/${f.id}`, body, t`User saved`)
    if (ok && mail) {
      const id = sharing.get()?.users.find((u) => u.name.toLowerCase() === name.toLowerCase())?.id
      if (id)
        await attempt(
          request(`/api/v1/users/${id}/welcome`, 'POST', { password: f.password, url: location.origin }),
          t`Added ${name}. Account details were sent to ${email}`,
          undefined,
          t`User added, but the email couldn't be sent`,
        )
    }
    setBusy(false)
    if (ok) onClose()
  }
  // System account name: not shown if the username was changed and not saved yet, so they do not mismatch
  const n = useStore(notify)
  const mailReady = !!n?.mail.saved
  const [mailSetup, setMailSetup] = useState(false)
  const willMail = isNew && mailReady && !!f.email.trim() && !errors.email
  // Hint while typing if the username is wrong; an unchanged old name gets no hint
  const nameShown = tried || !!(name && nameError(name) && !(typeof user === 'object' && user?.name === name))
  const sysName = typeof user === 'object' && user?.name === name ? user.account : undefined
  const got = over(f.perm, from).apps
  const features = all.filter((x) => admin || (got[x.id] ?? 0) > 0).length
  return (
    <>
      <Dialog
        open={!!user}
        onClose={onClose}
        title={isNew ? t`Add user` : t`Edit ${typeof user === 'object' && user ? user.name : ''}`}
        footer={
          <DialogActions onCancel={onClose} form="user-form" loading={busy}>
            {isNew ? t`Add` : t`Save`}
          </DialogActions>
        }
      >
        <form
          id="user-form"
          onSubmit={(e) => {
            e.preventDefault()
            void submit()
          }}
        >
          <Tabs<Tab>
            label={t`User settings`}
            value={tab}
            onChange={setTab}
            items={[
              { id: 'account', name: t`Account` },
              { id: 'features', name: t`Features`, count: features || undefined },
              { id: 'data', name: t`Folders`, count: (admin ? 0 : over(f.perm, from).data?.length) || undefined },
              { id: 'safety', name: t`Security` },
            ]}
          />
          {/* Fixed height: the dialog does not jump when switching tabs */}
          <div className="min-h-[340px] pt-5">
            {tab === 'account' && (
              <div className="space-y-5">
                {/* Avatars are set by each user themself, so none here */}
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label={t`Username`} error={nameShown && errors.name}>
                    {(id) => (
                      <Input
                        id={id}
                        value={f.name}
                        disabled={typeof user === 'object' && !!user?.fixed}
                        onChange={(e) => setF({ ...f, name: e.target.value })}
                        invalid={!!(nameShown && errors.name)}
                        autoComplete="off"
                        spellCheck={false}
                      />
                    )}
                  </Field>
                  <Field label={t`Full name`}>
                    {(id) => <Input id={id} value={f.fullName} onChange={(e) => setF({ ...f, fullName: e.target.value })} placeholder={t`Optional`} maxLength={32} autoComplete="off" />}
                  </Field>
                  {/* The username description takes a full row instead of wrapping in a half column; when the username is wrong, the red text above replaces it */}
                  {!(nameShown && errors.name) && (
                    <p className="-mt-2 text-xs leading-5 text-sub sm:col-span-2">
                      {sysName && sysName !== name ? t`System account ${sysName}. ` : ''}
                      {t`Used to sign in to YesNAS, connect over SSH and access shared folders.`}
                    </p>
                  )}
                </div>
                <Field label={t`Email`} error={tried && errors.email}>
                  {(id) => (
                    <Input
                      id={id}
                      inputMode="email"
                      value={f.email}
                      onChange={(e) => setF({ ...f, email: e.target.value })}
                      placeholder={t`Optional, for account notifications`}
                      autoCapitalize="off"
                      spellCheck={false}
                      autoComplete="off"
                      invalid={tried && !!errors.email}
                    />
                  )}
                </Field>
                {/* Settings: name on the left, choice on the right, one line each */}
                <div className="divide-y divide-edge border-y border-edge">
                  <div className="flex min-h-14 items-center justify-between gap-4 py-2.5">
                    <span className="text-[13px] font-medium">{t`Role`}</span>
                    <Segmented<Role> size="sm" label={t`Role`} value={f.role} onChange={(role) => setF({ ...f, role })} options={ROLES} />
                  </div>
                  {s.groups.length ? (
                    <div className="py-3.5">
                      <div className="mb-2.5 text-[13px] font-medium">{t`Groups`}</div>
                      <div className="grid gap-2 sm:grid-cols-2">
                        {s.groups.map((g) => {
                          const on = f.groups.includes(g.id)
                          // Member count follows the current ticks: ticking yourself adds one
                          const count = g.members.filter((m) => m !== f.id).length + (on ? 1 : 0)
                          return (
                            <button
                              key={g.id}
                              type="button"
                              role="checkbox"
                              aria-checked={on}
                              onClick={() => setF({ ...f, groups: on ? f.groups.filter((x) => x !== g.id) : [...f.groups, g.id] })}
                              className={cn(
                                'flex min-w-0 items-start gap-3 rounded-lg border px-3.5 py-3 text-left transition-colors',
                                on ? 'border-accent/60 bg-accent/[0.08]' : 'border-edge hover:bg-tint/[0.03]',
                              )}
                            >
                              <span className="min-w-0 flex-1">
                                <span className="flex items-baseline gap-2">
                                  <span className="truncate text-sm font-medium">{g.name}</span>
                                  <span className="shrink-0 text-xs text-mute tabular-nums">{t`${count} people`}</span>
                                </span>
                                {g.desc && <span className="mt-0.5 block truncate text-xs text-sub">{g.desc}</span>}
                                <span className="mt-1 block truncate text-xs text-mute">{accessText(g.perm ?? NO_ACCESS, false)}</span>
                              </span>
                              <span className={cn(checkBox(on), 'mt-px')}>{on && <Icon d={ICON.check} size={12} stroke={3} />}</span>
                            </button>
                          )
                        })}
                      </div>
                    </div>
                  ) : (
                    <div className="flex min-h-14 items-center justify-between gap-4 py-2.5">
                      <span className="text-[13px] font-medium">{t`Groups`}</span>
                      <span className="text-[13px] text-mute">{t`No custom groups yet`}</span>
                    </div>
                  )}
                </div>
                {isNew && (
                  <Field
                    label={t`Password`}
                    hint={
                      n && !mailReady ? (
                        <span className="text-orange-300">
                          {t`No sender email is set up, so account details can't be emailed. You'll need to give them the password yourself.`}
                          <button type="button" onClick={() => setMailSetup(true)} className="ml-1 text-accent hover:underline">
                            {t`Set up sender email`}
                          </button>
                        </span>
                      ) : willMail ? (
                        t`Used for web sign-in, shared folders and SSH password login. It'll be emailed to them`
                      ) : (
                        t`Used for web sign-in, shared folders and SSH password login. Write it down and give it to them`
                      )
                    }
                    error={tried && errors.password}
                  >
                    {(id) => (
                      <div className="flex gap-2">
                        <Input
                          id={id}
                          value={f.password}
                          onChange={(e) => setF({ ...f, password: e.target.value })}
                          className="min-w-0 flex-1 font-mono"
                          invalid={tried && !!errors.password}
                          autoComplete="off"
                          spellCheck={false}
                        />
                        <Button icon={ICON.copy} onClick={() => void copyText(f.password, t`Password copied`, '')}>
                          {t`Copy`}
                        </Button>
                      </div>
                    )}
                  </Field>
                )}
              </div>
            )}
            {tab === 'features' && (
              <div>
                <FeatureEditor admin={admin} value={f.perm} from={from} onChange={(perm) => setF({ ...f, perm })} />
              </div>
            )}
            {tab === 'data' && <DataEditor admin={admin} value={f.perm} from={from} files={over(f.perm, from).apps.files} onChange={(perm) => setF({ ...f, perm })} />}
            {tab === 'safety' && (
              <SafetyEditor
                admin={admin}
                value={f.perm}
                from={from}
                name={f.name}
                account={typeof user === 'object' && user?.name.trim().toLowerCase() === name.toLowerCase() ? user?.account : undefined}
                onChange={(perm) => setF({ ...f, perm })}
              />
            )}
          </div>
        </form>
      </Dialog>
      {n && <MailDialog n={n} open={mailSetup} onClose={() => setMailSetup(false)} sender />}
    </>
  )
}
