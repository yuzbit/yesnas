import { useEffect, useState } from 'react'
import { account } from '../api/auth'
import { usePhotos } from '../api/photos'
import { loadSharing, sharing } from '../api/sharing'
import { Passkeys, PasswordDialog, TwoDialog } from '../components/Account'
import { Avatar } from '../components/Avatar'
import { AvatarDialog } from '../components/AvatarDialog'
import { Icon } from '../components/Icon'
import { ICON } from '../components/icons'
import { PhotoSources } from '../components/PhotoSources'
import { Menu } from '../components/overlay'
import { RowIndent, RowLink, Section, SectionRow } from '../components/Sections'
import { Button, EmptyState } from '../components/ui'
import { cn } from '../lib/cn'
import { attempt, request } from '../lib/http'
import { t } from '../lib/i18n'
import { hm, md, mdhm } from '../lib/format'
import { daysOff } from '../lib/clock'
import { useStore } from '../lib/store'

type Event = { id: number; t: number; level: string; source: string; kind?: string; msg: string }

/** What this user did, newest first; before is the id to continue after */
const logs = (name: string, limit: number, before = 0) => request<{ list: Event[]; total: number }>(`/api/v1/events?actor=${encodeURIComponent(name)}&limit=${limit}&before=${before}`)

/** The address goes in a column of its own, and the short word before it (from) is left out */
const ADDRESS = / (?:\p{Ll}{2,4}|\p{Lo}) ([\d.]{7,15}|[\da-f]*:[\da-f:]+)(?= |$)/u

/** Profile: avatar, password, two-step verification, own activity log */
export function Me() {
  const me = useStore(account)
  const all = useStore(sharing)
  const photos = usePhotos()
  const user = all?.users.find((u) => u.name === all.me)
  const name = me?.name ?? ''
  const [password, setPassword] = useState(false)
  const [two, setTwo] = useState(false)
  const [rebind, setRebind] = useState(false)
  const [avatar, setAvatar] = useState(false)
  const [log, setLog] = useState<Event[] | null>(null)
  const [total, setTotal] = useState(0)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    if (!name) return
    logs(name, 5).then(
      (p) => (setLog(p.list), setTotal(p.total)),
      () => setLog([]),
    )
  }, [name])
  const more = async () => {
    setBusy(true)
    const next = await attempt(logs(name, 20, log?.at(-1)?.id), '')
    if (next) setLog((l) => [...(l ?? []), ...next.list])
    setBusy(false)
  }
  // rebind: close first, and once closed successfully open the setup
  const closeTwo = async () => {
    setTwo(false)
    if (!rebind) return
    setRebind(false)
    await loadSharing()
    const s = sharing.get()
    if (!s?.users.find((u) => u.name === s.me)?.two) setTwo(true)
  }

  const day = log?.[0] ? daysOff(log[0].t) : 0
  return (
    <div className="page pb-16">
      <div className="mx-auto max-w-[1070px]">
        <div className="flex flex-wrap items-center gap-5 pt-2 pb-8 max-sm:gap-4 md:pt-6 md:pb-10">
          <Avatar value={me?.avatar} name={name} className="size-19 text-3xl max-sm:size-16" />
          <div className="min-w-0 flex-1">
            <h1 className="truncate text-[28px] leading-tight max-sm:text-[22px] font-semibold tracking-tight">{name}</h1>
            <p className="mt-1 text-sm text-sub">{me?.admin ? t`Admin` : t`Member`}</p>
          </div>
          <Button icon={ICON.camera} aria-label={t`Change avatar`} onClick={() => setAvatar(true)}>
            <span className="max-sm:hidden">{t`Change avatar`}</span>
          </Button>
        </div>

        <Section title={t`Account security`} desc={t`How you sign in`}>
          <SectionRow title={t`Password@sign-in`} desc={t`Also used for SMB, WebDAV and SSH`}>
            <RowLink onClick={() => setPassword(true)}>{t`Change`}</RowLink>
          </SectionRow>
          <SectionRow title={t`Two-factor authentication`} desc={t`Sign-in needs a code from your phone`}>
            {/* on: a menu to re-link or turn it off; off: straight to setting it up */}
            {user?.two ? (
              <Menu
                label={t`Two-factor authentication`}
                width={160}
                items={[
                  { label: t`Re-link`, icon: ICON.refresh, onSelect: () => (setRebind(true), setTwo(true)) },
                  { label: t`Turn off`, icon: ICON.close, danger: true, onSelect: () => (setRebind(false), setTwo(true)) },
                ]}
                trigger={(p) => (
                  <RowLink dot {...p}>
                    {t`On@two-factor`}
                  </RowLink>
                )}
              />
            ) : (
              <RowLink dot={false} onClick={() => (setRebind(false), setTwo(true))}>
                {t`Off@two-factor`}
              </RowLink>
            )}
          </SectionRow>
          <Passkeys />
        </Section>

        {photos && <PhotoSources />}

        <Section title={t`Activity@log`} desc={log?.[0] && md(log[0].t)}>
          {log && !log.length ? (
            <EmptyState title={t`No activity yet`} />
          ) : (
            <ul>
              {(log ?? []).map((e) => {
                const at = ADDRESS.exec(e.msg)
                return (
                  <li key={e.id} className="flex min-h-13 items-center gap-4 border-b border-edge py-3 text-sm last:border-b-0">
                    <span className={cn('shrink-0 text-[13px] text-sub tabular-nums', day === daysOff(log![log!.length - 1].t) ? 'w-12' : 'w-20')}>{daysOff(e.t) === day ? hm(e.t) : mdhm(e.t)}</span>
                    <span className="flex min-w-0 flex-1 gap-x-4 max-sm:flex-col">
                      <span title={e.msg} className={cn('min-w-0 truncate font-medium', at && 'sm:w-36 sm:shrink-0', e.level === 'error' && 'text-red-300', e.level === 'warn' && 'text-orange-300')}>
                        {at ? e.msg.replace(at[0], '') : e.msg}
                      </span>
                      {at && <span className="min-w-0 truncate text-[13px] text-sub tabular-nums">{at[1]}</span>}
                    </span>
                    <span className="shrink-0 text-[13px] text-sub max-sm:hidden">{e.source}</span>
                  </li>
                )
              })}
            </ul>
          )}
          {log && log.length < total && (
            <RowIndent>
              <button type="button" disabled={busy} onClick={() => void more()} className="inline-flex items-center gap-1.5 text-[13px] text-sub transition-colors hover:text-ink disabled:opacity-50">
                {t`More`}
                <Icon d={ICON.chevron} size={13} stroke={2} />
              </button>
            </RowIndent>
          )}
        </Section>
      </div>

      <AvatarDialog open={avatar} onClose={() => setAvatar(false)} />
      <PasswordDialog open={password} onClose={() => setPassword(false)} />
      <TwoDialog open={two} onClose={() => void closeTwo()} on={!!user?.two} />
    </div>
  )
}
