import { useEffect, useRef, useState } from 'react'
import { nameError } from '../api/sharing'
import { changePassword, oidcNext, post, submit } from '../api/auth'
import { passkeySignIn, passkeyHere } from '../api/passkey'
import { Checkbox } from '../components/form'
import { strayed, wanted } from '../api/my'
import { account } from '../api/auth'
import { useStore } from '../lib/store'
import { cn } from '../lib/cn'
import { t } from '../lib/i18n'

const LAST = 'nas.lastUser'
const MIN = 8

/** Login page: minimal single column, no decoration. Used to create the admin on first open */
export function Login({ setup, fixed, temporary, recover }: { setup: boolean; fixed?: string; temporary?: boolean; recover?: boolean }) {
  const [name, setName] = useState(() => (setup ? (fixed ?? '') : (localStorage.getItem(LAST) ?? '')))
  const [pass, setPass] = useState('')
  const [again, setAgain] = useState('')
  const [remember, setRemember] = useState(true)
  const [show, setShow] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [tries, setTries] = useState(0) // add one on each error, so the form shakes again
  const [caps, setCaps] = useState(false)
  const [step, setStep] = useState<'code' | 'member' | 'forgot' | null>(null) // after the password is right, or when the password was forgotten
  // reset link from the email: #/reset?token=…
  const [token, setToken] = useState(() => /^#\/reset\?token=([^&]+)/.exec(location.hash)?.[1] ?? '')
  const stray = strayed(useStore(wanted), useStore(account)?.my?.tag)
  const nameRef = useRef<HTMLInputElement>(null)
  const passRef = useRef<HTMLInputElement>(null)
  // if the last username is remembered, put the cursor in the password box; after an error the form remounts and goes back to the password box too
  useEffect(() => (name ? passRef : nameRef).current?.focus(), [tries])

  const fail = (msg: string) => {
    setErr(msg)
    setTries((n) => n + 1)
  }
  const send = async () => {
    if (busy) return
    if (setup && nameError(name.trim())) return fail(nameError(name.trim()))
    if (setup && [...pass].length < MIN) return fail(t`Password must be at least ${MIN} characters`)
    if (setup && pass !== again) return fail(t`Passwords don't match`)
    setBusy(true)
    const r = await submit(setup ? 'setup' : 'login', { name: name.trim(), password: pass, remember })
    if (!r.error) localStorage.setItem(LAST, name.trim())
    if (!r.error && !r.next) return
    setBusy(false)
    if (r.next) return setStep(r.next)
    if (!setup) setPass('')
    fail(r.error!)
  }
  const back = (msg = '') => (setStep(null), setPass(''), setErr(msg), setTries((n) => n + 1))
  const withKey = async () => {
    if (busy) return
    setBusy(true)
    const r = await passkeySignIn(remember)
    if (r?.name) return localStorage.setItem(LAST, r.name)
    setBusy(false)
    if (r?.error) fail(r.error)
  }

  const type = show ? 'text' : 'password'
  if (step === 'code') return <Code login={{ name: name.trim(), password: pass, remember }} onBack={back} />
  if (step === 'member') return <MemberPage name={name.trim()} password={pass} onBack={back} />
  if (step === 'forgot') return <Forgot name={name.trim()} onBack={() => back()} />
  if (token)
    return (
      <Reset
        token={decodeURIComponent(token)}
        onDone={() => {
          history.replaceState(null, '', location.pathname)
          setToken('')
          back()
        }}
      />
    )
  return (
    <Page
      title={setup ? t`Create admin` : t`Sign in`}
      desc={
        setup ? (
          <>
            {t`First time here? Set up the account you'll sign in with.`}
            {temporary && <span className="mt-2 block text-orange-300">{t`Running in temporary mode. Choose to keep the system when you create a pool, or this account is lost on restart.`}</span>}
          </>
        ) : stray ? (
          <span className="text-orange-300">{t`This isn't the NAS you were looking for. Go back to go.yesnas.com and choose again.`}</span>
        ) : (
          oidcNext && (oidcNext.startsWith('/dav') ? t`Sign in to open the WebDAV folder.` : t`Sign in with your NAS account to return to the app.`)
        )
      }
    >
      <form
        key={tries}
        className={cn('mt-10', tries > 0 && 'animate-shake')}
        onSubmit={(e) => {
          e.preventDefault()
          send()
        }}
      >
        <Label htmlFor="login-name">{t`Username`}</Label>
        <input
          id="login-name"
          ref={nameRef}
          value={name}
          readOnly={busy || !!(setup && fixed)}
          maxLength={32}
          onChange={(e) => (setName(e.target.value), setErr(''))}
          autoComplete="username"
          autoCapitalize="off"
          spellCheck={false}
          className={fieldCls()}
        />
        <div className="mt-6">
          <Label htmlFor="login-pass">{t`Password`}</Label>
          <div className="relative">
            <input
              id="login-pass"
              ref={passRef}
              type={type}
              value={pass}
              readOnly={busy}
              onChange={(e) => (setPass(e.target.value), setErr(''))}
              onKeyUp={(e) => setCaps(e.getModifierState?.('CapsLock') ?? false)}
              autoComplete={setup ? 'new-password' : 'current-password'}
              placeholder={setup ? t`At least ${MIN} characters` : undefined}
              className={cn(fieldCls(!!err), 'pr-16')}
            />
            <button type="button" onClick={() => setShow((v) => !v)} className="absolute top-1/2 right-3 -translate-y-1/2 px-1.5 py-0.5 text-[13px] text-sub transition-colors hover:text-ink">
              {show ? t`Hide` : t`Show`}
            </button>
          </div>
        </div>
        {setup && (
          <div className="mt-6">
            <Label htmlFor="login-again">{t`Confirm password`}</Label>
            <input id="login-again" type={type} value={again} readOnly={busy} onChange={(e) => (setAgain(e.target.value), setErr(''))} autoComplete="new-password" className={fieldCls(!!err)} />
          </div>
        )}
        <Message err={err} hint={caps ? t`Caps Lock is on` : null} />
        <div className="flex items-center justify-between">
          <Checkbox checked={remember} onChange={setRemember}>
            <span className="text-sm text-ink-2">{t`Stay signed in`}</span>
          </Checkbox>
          {recover && !setup && (
            <button type="button" onClick={() => setStep('forgot')} className="text-[13px] text-sub transition-colors hover:text-ink">
              {t`Forgot password?`}
            </button>
          )}
        </div>
        <div className="mt-8">
          <Primary busy={busy} disabled={!name.trim() || !pass || (setup && !again)}>
            {setup ? t`Create and sign in` : t`Sign in`}
          </Primary>
          {!setup && passkeyHere() && (
            <button
              type="button"
              onClick={() => void withKey()}
              disabled={busy}
              className="mt-3 h-12 w-full rounded-md text-[15px] text-ink-2 transition-colors hover:bg-tint/[0.06] hover:text-ink disabled:cursor-default"
            >
              {t`Sign in with a passkey`}
            </button>
          )}
        </div>
      </form>
    </Page>
  )
}

/** Two-step verification: signs in automatically once 6 digits are entered */
function Code({ login, onBack }: { login: { name: string; password: string; remember: boolean }; onBack: (msg?: string) => void }) {
  const [code, setCode] = useState('')
  const [recover, setRecover] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [tries, setTries] = useState(0)
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => input.current?.focus(), [tries, recover])
  const send = async (code: string) => {
    if (busy || !code) return
    setBusy(true)
    const r = await submit('login', { ...login, code })
    if (!r.error) return
    setBusy(false)
    setCode('')
    setErr(r.error)
    setTries((n) => n + 1)
  }
  return (
    <Page
      title={t`Two-factor authentication`}
      desc={
        recover
          ? t`Enter a recovery code you saved when you turned it on. Once you use it, two-factor authentication turns off and you'll need to turn it on again.`
          : t`Enter the 6-digit code from your authenticator app.`
      }
    >
      <form
        key={tries}
        className={cn('mt-10', tries > 0 && 'animate-shake')}
        onSubmit={(e) => {
          e.preventDefault()
          void send(code)
        }}
      >
        <Label htmlFor="login-code">{recover ? t`Recovery code` : t`Verification code`}</Label>
        <input
          id="login-code"
          key={String(recover)}
          ref={input}
          value={code}
          readOnly={busy}
          inputMode={recover ? 'text' : 'numeric'}
          autoComplete={recover ? 'off' : 'one-time-code'}
          autoCapitalize="characters"
          spellCheck={false}
          maxLength={24}
          onChange={(e) => {
            const v = recover ? e.target.value : e.target.value.replace(/\D/g, '').slice(0, 6)
            setCode(v)
            setErr('')
            if (!recover && v.length === 6) void send(v)
          }}
          className={cn(fieldCls(!!err), 'font-mono', !recover && 'text-xl tracking-[0.4em]')}
        />
        <Message err={err} />
        <div className="mt-5">
          <Primary busy={busy} disabled={!code}>
            {t`Sign in`}
          </Primary>
        </div>
        <div className="mt-5 flex justify-between text-[13px] text-sub">
          <button type="button" onClick={() => onBack()} className="hover:text-ink">
            {t`Back`}
          </button>
          <button type="button" onClick={() => (setRecover(!recover), setCode(''), setErr(''))} className="hover:text-ink">
            {recover ? t`Use verification code` : t`Don't have your phone?`}
          </button>
        </div>
      </form>
    </Page>
  )
}

/** The password was right, but the account may only use shared folders: says so. Changing the password is up to them */
function MemberPage({ name, password, onBack }: { name: string; password: string; onBack: (msg?: string) => void }) {
  const [changing, setChanging] = useState(false)
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [done, setDone] = useState(false)
  const send = async () => {
    if (busy) return
    if ([...next].length < MIN) return setErr(t`Password must be at least ${MIN} characters`)
    if (next !== again) return setErr(t`Passwords don't match`)
    setBusy(true)
    const msg = await changePassword(name, password, next)
    setBusy(false)
    if (msg) setErr(msg)
    else setDone(true)
  }
  if (done)
    return (
      <Page title={t`Password changed`} desc={t`Use the new password when connecting to shared folders from your computer and phone.`}>
        <button type="button" onClick={() => onBack()} className="mt-10 text-[13px] text-sub hover:text-ink">
          {t`Back to sign in`}
        </button>
      </Page>
    )
  if (!changing)
    return (
      <Page
        title={t`No web access`}
        desc={
          <>
            {t`Your password is correct, but ${name} can only use shared folders. Open them from your computer or in the YesNAS app.`}
            <span className="mt-2 block">{t`To use the web page too, ask an admin to turn on features for this account.`}</span>
          </>
        }
      >
        <form className="mt-10" onSubmit={(e) => (e.preventDefault(), onBack())}>
          <Primary>{t`Back to sign in`}</Primary>
        </form>
        <button type="button" onClick={() => setChanging(true)} className="mt-5 text-[13px] text-sub hover:text-ink">
          {t`Change password`}
        </button>
      </Page>
    )
  return (
    <Page title={t`Change password`} desc={t`This is optional. The new password also applies to shared folders and the app.`}>
      <form
        className="mt-10"
        onSubmit={(e) => {
          e.preventDefault()
          void send()
        }}
      >
        <input type="text" name="username" autoComplete="username" value={name} readOnly hidden />
        <Label htmlFor="member-next">{t`New password`}</Label>
        <input
          id="member-next"
          type="password"
          autoFocus
          value={next}
          maxLength={128}
          readOnly={busy}
          placeholder={t`At least ${MIN} characters`}
          autoComplete="new-password"
          onChange={(e) => (setNext(e.target.value), setErr(''))}
          className={fieldCls(!!err)}
        />
        <div className="mt-6">
          <Label htmlFor="member-again">{t`Confirm`}</Label>
          <input
            id="member-again"
            type="password"
            value={again}
            maxLength={128}
            readOnly={busy}
            autoComplete="new-password"
            onChange={(e) => (setAgain(e.target.value), setErr(''))}
            className={fieldCls(!!err)}
          />
        </div>
        <Message err={err} />
        <div className="mt-5">
          <Primary busy={busy} disabled={!next || !again}>
            {t`Change`}
          </Primary>
        </div>
        <button type="button" onClick={() => (setChanging(false), setNext(''), setAgain(''), setErr(''))} className="mt-5 text-[13px] text-sub hover:text-ink">
          {t`Back`}
        </button>
      </form>
    </Page>
  )
}

/** Recover password: enter username or email, the reset link is sent to the email */
function Forgot({ name, onBack }: { name: string; onBack: () => void }) {
  const [who, setWho] = useState(name)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [sent, setSent] = useState(false)
  const send = async () => {
    if (busy || !who.trim()) return
    setBusy(true)
    const r = await post('forgot', { who: who.trim() })
    setBusy(false)
    if (typeof r === 'string') setErr(r)
    else setSent(true)
  }
  if (sent)
    return (
      <Page
        title={t`Check your email`}
        desc={t`If an email is linked to this account, we've sent a link to reset your password. It's valid for 30 minutes. Didn't get it? Check your spam folder or contact your admin.`}
      >
        <button type="button" onClick={onBack} className="mt-10 text-[13px] text-sub hover:text-ink">
          {t`Back to sign in`}
        </button>
      </Page>
    )
  return (
    <Page title={t`Reset password@forgot`} desc={t`Enter your username or the email linked to your account, and we'll email you a reset link.`}>
      <form
        className="mt-10"
        onSubmit={(e) => {
          e.preventDefault()
          void send()
        }}
      >
        <Label htmlFor="forgot-who">{t`Username or email`}</Label>
        <input
          id="forgot-who"
          autoFocus
          value={who}
          maxLength={128}
          readOnly={busy}
          onChange={(e) => (setWho(e.target.value), setErr(''))}
          autoComplete="username"
          autoCapitalize="off"
          spellCheck={false}
          className={fieldCls(!!err)}
        />
        <Message err={err} />
        <Primary busy={busy} disabled={!who.trim()}>
          {t`Send reset link`}
        </Primary>
        <button type="button" onClick={onBack} className="mt-5 text-[13px] text-sub hover:text-ink">
          {t`Back to sign in`}
        </button>
      </form>
    </Page>
  )
}

/** Set a new password after opening the link in the email */
function Reset({ token, onDone }: { token: string; onDone: () => void }) {
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [done, setDone] = useState(false)
  const send = async () => {
    if (busy) return
    if ([...next].length < MIN) return setErr(t`Password must be at least ${MIN} characters`)
    if (next !== again) return setErr(t`Passwords don't match`)
    setBusy(true)
    const r = await post('reset', { token, password: next })
    setBusy(false)
    if (typeof r === 'string') setErr(r)
    else setDone(true)
  }
  if (done)
    return (
      <Page title={t`Password reset`} desc={t`The new password works for web sign-in, shared folders and SSH password authentication. Sign in with your new password.`}>
        <div className="mt-10">
          <button type="button" onClick={onDone} className="flex h-12 w-full items-center justify-center rounded-md bg-accent text-[15px] font-medium text-white transition-colors hover:bg-[#3d7ef5]">
            {t`Sign in`}
          </button>
        </div>
      </Page>
    )
  return (
    <Page title={t`Set new password`} desc={t`The new password works for web sign-in, shared folders and SSH password authentication.`}>
      <form
        className="mt-10"
        onSubmit={(e) => {
          e.preventDefault()
          void send()
        }}
      >
        <Label htmlFor="reset-next">{t`New password`}</Label>
        <input
          id="reset-next"
          type="password"
          autoFocus
          value={next}
          maxLength={128}
          readOnly={busy}
          placeholder={t`At least ${MIN} characters`}
          autoComplete="new-password"
          onChange={(e) => (setNext(e.target.value), setErr(''))}
          className={fieldCls(!!err)}
        />
        <div className="mt-6">
          <Label htmlFor="reset-again">{t`Confirm`}</Label>
          <input
            id="reset-again"
            type="password"
            value={again}
            maxLength={128}
            readOnly={busy}
            autoComplete="new-password"
            onChange={(e) => (setAgain(e.target.value), setErr(''))}
            className={fieldCls(!!err)}
          />
        </div>
        <Message err={err} />
        <Primary busy={busy} disabled={!next || !again}>
          {t`Save new password`}
        </Primary>
        <button type="button" onClick={onDone} className="mt-5 text-[13px] text-sub hover:text-ink">
          {t`Back to sign in`}
        </button>
      </form>
    </Page>
  )
}

/* ——— Shared small widgets ——— */

function Page({ title, desc, children }: { title: string; desc?: React.ReactNode; children: React.ReactNode }) {
  return (
    <main className="flex min-h-svh flex-col bg-canvas">
      <header className="flex h-20 shrink-0 items-center px-6 sm:px-12">
        <span className="flex items-center gap-2.5 text-[15px] font-semibold tracking-wide text-ink">
          <img src="/brand/logo.svg" alt="" className="size-7" />
          YesNAS
        </span>
      </header>
      <div className="flex flex-1 justify-center px-6 pt-[clamp(24px,12vh,140px)] pb-10">
        <div key={title} className="w-full max-w-[400px] animate-rise">
          <h1 className="text-[40px] leading-tight font-medium tracking-tight text-ink">{title}</h1>
          {desc && <p className="mt-3 text-[15px] leading-6 text-sub">{desc}</p>}
          {children}
        </div>
      </div>
    </main>
  )
}

export const fieldCls = (bad?: boolean) =>
  cn(
    'h-12 w-full rounded-md border bg-tint/[0.06] px-4 text-[15px] text-ink transition-colors outline-none placeholder:text-mute focus:bg-tint/[0.08]',
    bad ? 'border-tint/30' : 'border-transparent focus:border-tint/25',
  )

export function Label({ htmlFor, children }: { htmlFor: string; children: React.ReactNode }) {
  return (
    <div className="mb-2.5 flex items-baseline justify-between">
      <label htmlFor={htmlFor} className="text-sm font-medium text-ink-2">
        {children}
      </label>
    </div>
  )
}

export function Primary({ busy, disabled, children }: { busy?: boolean; disabled?: boolean; children: React.ReactNode }) {
  return (
    <button
      type="submit"
      disabled={busy || disabled}
      className="flex h-12 w-full items-center justify-center rounded-md bg-accent text-[15px] font-medium text-white transition-colors hover:bg-[#3d7ef5] disabled:cursor-default disabled:bg-accent/40 disabled:text-white/70"
    >
      {busy ? <span className="size-4 animate-spin rounded-full border-2 border-white/30 border-t-white" /> : children}
    </button>
  )
}

export function Message({ err, hint }: { err?: string | null; hint?: string | null }) {
  return (
    <div className="mt-2 mb-3 min-h-5 text-[13px] leading-5" aria-live="polite">
      {err ? <span className="text-red-300">{err}</span> : hint ? <span className="text-orange-300">{hint}</span> : null}
    </div>
  )
}
