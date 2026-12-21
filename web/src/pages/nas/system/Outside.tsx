import { useEffect, useState } from 'react'
import { loadSecurity, portChoices, security, type PortChoice } from '../../../api/security'
import { system } from '../../../api/system'
import { Checkbox, Input, Select } from '../../../components/form'
import { Button } from '../../../components/ui'
import { useStore } from '../../../lib/store'
import { t } from '../../../lib/i18n'

/** A port reachable from the internet; admin is the admin page and follows when the port changes. tcp and udp are the
 * protocols the router passes on to it */
export type Entry = { port: number; admin?: boolean; tcp: boolean; udp: boolean }

export const named = (e: { port: number; admin?: boolean }, choices: PortChoice[]) => (e.admin ? t`YesNAS admin page` : (choices.find((c) => c.port === e.port && !c.admin)?.name ?? t`Other`))

/** The ports open to the internet, each with its name, and the same as one line */
export function useOpenPorts() {
  const sec = useStore(security)
  // the admin port comes from the page settings, so a change shows at once instead of at the next refresh
  const https = useStore(system)?.web.https
  const x = sec && sec.admin > 0 && https ? { ...sec, admin: https } : sec // 0: HTTPS isn't running
  const [choices, setChoices] = useState<PortChoice[]>([])
  useEffect(() => {
    if (!security.get()) void loadSecurity()
    void portChoices().then(setChoices)
  }, [])
  const entries: Entry[] = !x
    ? []
    : [
        ...(x.adminOn && x.admin > 0 ? [{ port: x.admin, admin: true, tcp: true, udp: false }] : []),
        ...x.open.filter((p) => !(x.adminOn && p === x.admin)).map((port) => ({ port, tcp: !(x.noTcp ?? []).includes(port), udp: (x.udp ?? []).includes(port) })),
      ]
  return { ready: !!x, entries, choices, list: entries.map((e) => ({ name: named(e, choices), port: e.port })), summary: entries.map((e) => `${named(e, choices)} ${e.port}`).join(t`, `) }
}

/** The protocols of a port, as shown in the list */
const protos = (e: { tcp: boolean; udp: boolean }) => [e.tcp && 'TCP', e.udp && 'UDP'].filter(Boolean).join(' / ')

const OTHER = 'other'

/** Edit the list of ports open to the internet: remove one, or add one in the row below: pick what it is for, which
 * fills in its port and protocols, or pick Other and type them */
export function PortEditor({ list, setList, choices }: { list: Entry[]; setList: (l: Entry[]) => void; choices: PortChoice[] }) {
  const [pick, setPick] = useState(OTHER)
  const [text, setText] = useState('')
  const [tcp, setTcp] = useState(true)
  const [udp, setUdp] = useState(false)
  const has = (c: { port: number; admin?: boolean }) => list.some((e) => (c.admin ? e.admin : !e.admin && e.port === c.port))
  const key = (c: PortChoice) => `${c.admin ? 'a' : ''}${c.port}`
  const left = choices.filter((c) => !has(c))
  const chosen = left.find((c) => key(c) === pick)
  const n = Number(text)
  const bad = text !== '' && (!Number.isInteger(n) || n < 1 || n > 65535)
  const dup = !bad && text !== '' && !chosen?.admin && has({ port: n })
  const ready = (chosen || (text !== '' && !bad && !dup)) && (tcp || udp)
  const choose = (id: string) => {
    setPick(id)
    const c = left.find((x) => key(x) === id)
    if (c) (setText(String(c.port)), setTcp(c.tcp), setUdp(c.udp))
    else (setText(''), setTcp(true), setUdp(false))
  }
  const add = () => {
    if (!ready) return
    setList([...list, chosen ? { port: chosen.port, admin: chosen.admin, tcp: chosen.admin ? true : tcp, udp: chosen.admin ? false : udp } : { port: n, tcp, udp }])
    choose(OTHER)
  }
  return (
    <>
      <div className="divide-y divide-edge rounded-lg border border-edge">
        {list.map((e) => (
          <div key={`${e.admin ? 'a' : ''}${e.port}`} className="flex h-11 items-center gap-3 pr-2 pl-4 text-sm">
            <span className="min-w-0 flex-1 truncate">{named(e, choices)}</span>
            <span className="text-xs text-sub">{protos(e)}</span>
            <span className="w-14 text-right font-mono text-[13px] text-sub">{e.port}</span>
            <Button size="sm" variant="ghost" onClick={() => setList(list.filter((v) => v !== e))}>
              {t`Remove`}
            </Button>
          </div>
        ))}
        {!list.length && <div className="px-4 py-3 text-sm text-sub">{t`No ports allowed yet`}</div>}
      </div>

      <form
        className="mt-4 flex items-center gap-3"
        onSubmit={(e) => {
          e.preventDefault()
          add()
        }}
      >
        <Select
          label={t`What the port is for`}
          value={pick}
          onChange={choose}
          className="min-w-0 flex-1"
          options={[...left.map((c) => ({ id: key(c), name: c.name, sub: String(c.port), group: c.group })), { id: OTHER, name: t`Other`, group: t`Custom` }]}
        />
        <Input
          value={text}
          onChange={(e) => {
            setText(e.target.value.trim())
            if (chosen) setPick(OTHER) // a port typed by hand is a port of its own
          }}
          placeholder={t`Port`}
          aria-label={t`Port`}
          inputMode="numeric"
          invalid={bad || dup}
          className="w-24 text-right font-mono"
        />
        <span className="flex items-center gap-3">
          <Checkbox checked={chosen?.admin ? true : tcp} disabled={chosen?.admin} onChange={setTcp}>
            TCP
          </Checkbox>
          <Checkbox checked={chosen?.admin ? false : udp} disabled={chosen?.admin} onChange={setUdp}>
            UDP
          </Checkbox>
        </span>
        <Button type="submit" disabled={!ready}>
          {t`Add`}
        </Button>
      </form>
      {dup && <p className="mt-1.5 text-xs text-bad">{t`This port is already in the list`}</p>}
    </>
  )
}
