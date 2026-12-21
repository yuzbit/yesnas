import { useEffect, useState, type ReactNode } from 'react'
import { navigate } from '../../lib/router'
import { backups, inside } from '../../api/backups'
import { backupOnly, isCloud, lastSpeeds, loadAccount, NET_KINDS, speedStep, speedTest, type NetMount, type Speed } from '../../api/mounts'
import type { Volume } from '../../api/types'
import { Amount } from '../../components/Amount'
import { Ring } from '../../components/charts'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { Menu, type MenuItem } from '../../components/overlay'
import { Button, Dot, IconButton, Knock } from '../../components/ui'
import { cn } from '../../lib/cn'
import { copyText } from '../../lib/copy'
import { t } from '../../lib/i18n'
import { ago, disk as size, diskUsed, ymdhm } from '../../lib/format'
import { useStore } from '../../lib/store'
import { toast } from '../../lib/toast'
import { AddMountDialog } from './AddMountDialog'
import { linkWord, mountItems, netKind, netStatus, switchMount } from './mountUtils'
import { Card } from './PoolPage'
import { isFull, TONE_TEXT } from './poolUtils'
import { folderLink } from './SpaceParts'

/** //server/share or server:/path */
const split = (source: string) => /^\/\/([^/]+)\/(.*)$/.exec(source)?.slice(1) ?? /^([^:/]+):(\/.*)$/.exec(source)?.slice(1)

const rate = (n: number) => (n ? (n >= 1e9 ? [(n / 1e9).toFixed(1), 'GB/s'] : [(n / 1e6).toFixed(n < 10e6 ? 1 : 0), 'MB/s']) : ['—', ''])

/** Full network storage page: capacity and speed on top, connection editing directly below. m is mounted here, v already existed in the system (display only) */
export function NetPage({ m, v, items }: { m?: NetMount; v?: Volume; items: MenuItem[] }) {
  const ask = m && isCloud(m.kind) && !m.account ? m.id : ''
  useEffect(() => {
    if (ask) void loadAccount(ask)
  }, [ask])
  const all = useStore(backups)
  const at = m?.mount ?? v!.id
  const jobs = all.filter((j) => j.dests.some((d) => d.vol === m?.id) || j.srcs.some((s) => inside(s, at)))
  const [form, setForm] = useState(0) // Use a different key on restore to reload

  const name = m?.name ?? v!.name
  const only = !!m && backupOnly(m)
  const on = m ? m.status === 'on' : v!.online
  const total = m ? m.total : v!.used + v!.free
  const used = m?.used ?? v!.used
  const free = m?.free ?? v!.free
  const unit = m?.kind
  const full = on && total > 0 && isFull(used, total)
  const st = m ? netStatus(m) : v!.online ? { tone: 'ok' as const, text: t`Connected` } : { tone: 'bad' as const, text: t`Offline` }
  const tone = full ? ('warn' as const) : st.tone
  const src = v && split(v.source)
  const where = m ? (isCloud(m.kind) ? m.account : [m.port ? `${m.host}:${m.port}` : m.host, m.path].filter(Boolean).join(' / ')) : src ? src.join(' / ') : v!.source
  const kind = m ? NET_KINDS[m.kind].name : netKind(v!)
  const pct = total ? (used / total) * 100 : 0
  const toForm = () => document.getElementById('net-edit')?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  // The page already has connect buttons and an edit form, so the menu does not repeat them
  const menu = m ? mountItems(m, toForm).filter((x) => !('label' in x) || (x.label !== t`Edit` && x.label !== linkWord(m))) : items

  const facts: [string, ReactNode][] = []
  if (!only)
    facts.push([
      t`Mounted at`,
      <span key="at" className="flex min-w-0 items-center gap-1.5">
        <span className="truncate font-mono text-xs">{at}</span>
        <IconButton d={ICON.copy} label={t`Copy mount path`} size="sm" onClick={() => copyText(at, t`Path copied`)} />
      </span>,
    ])
  if (m && isCloud(m.kind)) facts.push([t`Account`, m.account || '—'])
  if (v)
    facts.push(
      [t`Type`, kind],
      ...((src
        ? [
            [t`Server`, src[0]],
            [t`Shared folder`, src[1]],
          ]
        : [[t`Source`, v.source]]) as [string, string][]),
    )
  facts.push([t`Backup tasks`, jobs.length ? jobs.map((j) => j.name).join(t`, `) : t`None`])
  if (m?.created) facts.push([t`Added@time`, ymdhm(m.created)])

  return (
    <>
      <div className="pt-1 md:pt-8">
        <a href="#/nas?tab=pools" className="-ml-1 inline-flex h-8 items-center gap-1 text-[13px] text-sub transition-colors hover:text-ink max-md:hidden">
          <Icon d={ICON.arrowLeft} size={14} stroke={1.8} />
          {t`Storage pools`}
        </a>
        <div className="mt-1 flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
          <div className="min-w-0">
            <h1 className="flex items-center gap-3 text-[28px] font-semibold tracking-tight">
              {name}
              <span className={cn('flex items-center gap-1.5 text-[13px] font-normal', TONE_TEXT[tone])}>
                <Dot tone={tone} />
                {full ? t`Low on space` : st.text}
              </span>
            </h1>
            <p className="mt-1 truncate text-[13px] text-sub">{[kind, where].filter(Boolean).join(' · ')}</p>
          </div>
          <div className="flex items-center gap-2">
            {on && !only && (
              <Button size="sm" icon={ICON.folder} onClick={() => navigate(folderLink(at))}>
                {t`Browse files`}
              </Button>
            )}
            {m && (
              <Button size="sm" icon={m.status === 'off' ? ICON.link : ICON.stop} onClick={() => void switchMount(m)}>
                {linkWord(m)}
              </Button>
            )}
            {menu.length > 0 && <Menu label={t`More actions for ${name}`} items={menu} />}
          </div>
        </div>
        {m?.error && <p className="mt-2 text-xs text-red-300">{t`${m.error}. Retrying automatically`}</p>}
      </div>

      <div className="mt-8 grid gap-4 lg:grid-cols-2">
        <Card title={t`Capacity`}>
          {on && total ? (
            <div className="flex items-center gap-6">
              <Ring pct={pct} color={pct >= 90 ? 'var(--color-orange-300)' : 'var(--color-accent)'} size={84}>
                <span className="text-lg tabular-nums">{Math.round(pct)}%</span>
              </Ring>
              <Figure label={t`Used`} value={<Amount text={diskUsed(used, unit)} />} sub={t`${size(total, unit)} total`} />
              <Figure label={t`Free@space`} value={<Amount text={size(free, unit)} />} tone={full ? 'text-orange-300' : undefined} sub={full ? t`Almost full` : ' '} />
            </div>
          ) : (
            <p className="flex h-[84px] items-center text-[13px] text-sub">
              {on ? t`This server doesn't report capacity` : only ? t`Capacity appears after mounting` : t`Capacity appears after connecting`}
            </p>
          )}
        </Card>
        <SpeedCard key={at} at={at} ready={on && !only} cloud={!!m && isCloud(m.kind)} />
      </div>

      <div className={cn('mt-4 grid gap-4', m && 'lg:grid-cols-[minmax(0,1fr)_340px]')}>
        {m && (
          <section id="net-edit" className="card card-pad min-w-0 scroll-mt-6">
            <h3 className="mb-5 text-[13px] font-medium text-sub">{t`Connection settings`}</h3>
            <AddMountDialog key={`${m.id}-${form}`} open inline edit={m} onClose={() => setForm((n) => n + 1)} />
          </section>
        )}
        <Card title={t`Details`}>
          <dl className="space-y-3.5 text-[13px]">
            {facts.map(([k, x]) => (
              <div key={k} className="flex items-center gap-4">
                <dt className="w-16 shrink-0 text-sub">{k}</dt>
                <dd className="min-w-0 flex-1 break-all">{x}</dd>
              </div>
            ))}
          </dl>
        </Card>
      </div>
    </>
  )
}

function Figure({ label, value, sub, tone }: { label: string; value: ReactNode; sub: string; tone?: string }) {
  return (
    <div className="min-w-0 flex-1">
      <div className="text-xs text-sub">{label}</div>
      <div className={cn('mt-1 text-2xl font-light whitespace-nowrap tabular-nums', tone)}>{value}</div>
      <div className="mt-0.5 text-xs whitespace-pre text-mute">{sub}</div>
    </div>
  )
}

/** Speed test: latency, write, read. Write a temporary file and read it back, then delete it when done */
function SpeedCard({ at, ready, cloud }: { at: string; ready: boolean; cloud: boolean }) {
  const [last, setLast] = useState<Speed>()
  const [busy, setBusy] = useState(false)
  const [step, setStep] = useState('')
  // During the test, ask the server how far it got, to mark whether it is uploading or downloading
  useEffect(() => {
    if (!busy) return
    const timer = setInterval(
      () =>
        void speedStep(at).then(
          (r) => setStep(r.step),
          () => {},
        ),
      400,
    )
    return () => clearInterval(timer)
  }, [busy, at])
  // The last result is stored on the server, so it persists across refreshes and devices
  useEffect(() => {
    lastSpeeds().then(
      (all) => setLast((x) => x ?? all[at]),
      () => {},
    )
  }, [at])
  const run = async () => {
    setBusy(true)
    setStep('ping')
    try {
      setLast(await speedTest(at))
    } catch (e) {
      toast.error((e as Error).message)
    }
    setBusy(false)
    setStep('')
  }
  const s = last
  const cells: [string, string, string[]][] = [
    ['ping', t`Latency`, s ? [s.ping < 0.1 ? '<0.1' : s.ping < 10 ? s.ping.toFixed(1) : Math.round(s.ping).toString(), 'ms'] : ['—', '']],
    // For cloud drives, upload a temporary file and download it back
    ['write', cloud ? t`Upload` : t`Write`, rate(s?.write ?? 0)],
    ['read', cloud ? t`Download` : t`Read`, rate(s?.read ?? 0)],
  ]
  return (
    <Card
      title={t`Speed`}
      aside={
        ready && (
          <button
            type="button"
            onClick={() => void run()}
            disabled={busy}
            aria-label={busy ? t`Testing speed…` : undefined}
            className="flex items-center gap-1.5 text-sub transition-colors hover:text-ink disabled:opacity-60"
          >
            {busy ? (
              <Knock className="px-2" />
            ) : (
              <>
                <Icon d={ICON.bolt} size={13} stroke={1.8} />
                {last ? t`Test again` : t`Test speed`}
              </>
            )}
          </button>
        )
      }
    >
      <div className="grid grid-cols-3 gap-4">
        {cells.map(([id, k, [n, u]]) => {
          const now = busy && step === id
          return (
            <div key={id} className={cn('min-w-0 transition-opacity', busy && !now && 'opacity-30')}>
              <div className={cn('flex h-4 items-center gap-1 text-xs', now ? 'text-ink' : 'text-sub')}>
                {k}
                {now && id !== 'ping' && (
                  <Icon
                    d={id === 'write' ? ICON.upload : ICON.download}
                    size={12}
                    stroke={2}
                    className={cn('text-accent', id === 'write' ? 'animate-[flow-up_0.9s_ease-in-out_infinite]' : 'animate-[flow-down_0.9s_ease-in-out_infinite]')}
                  />
                )}
              </div>
              {now ? (
                <div className="mt-[18px] mb-[11px] h-[3px] w-20 overflow-hidden rounded-full bg-tint/[0.08]">
                  <div className="h-full w-1/3 rounded-full bg-accent animate-[slide_1.1s_ease-in-out_infinite]" />
                </div>
              ) : (
                <div className="mt-1 text-2xl font-light whitespace-nowrap tabular-nums">
                  {n}
                  {u && <span className="ml-1 text-xs text-sub">{u}</span>}
                </div>
              )}
            </div>
          )
        })}
      </div>
      <p className="mt-4 text-xs text-mute">{busy ? '\u00a0' : !ready ? t`Connect to test speed` : s?.note ? s.note : last ? t`Last tested ${ago(last.at)}` : t`Check read and write speed`}</p>
    </Card>
  )
}
