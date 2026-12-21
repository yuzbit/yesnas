import { useEffect, type ReactNode } from 'react'
import { CheckupBack } from '../../components/CheckupBack'
import { ReadOnly } from '../../components/ui'
import { useCan, useEdit } from '../../api/access'
import { usePhotos } from '../../api/photos'
import { useRunning } from '../../api/tasks'
import { loadRemote } from '../../api/remote'
import { loadNotify } from '../../api/notify'
import { loadSecurity } from '../../api/security'
import { loadSystem, system } from '../../api/system'
import { Spinner, UnderTitle } from '../../components/ui'
import { usePhone } from '../../lib/device'
import { usePoll } from '../../lib/hooks'
import { navigate, useQueryParam } from '../../lib/router'
import { useStore } from '../../lib/store'
import { ContainerSettings } from './ContainerSettings'
import { Setup } from './Setup'
import { FileServices } from './system/FileServices'
import { General } from './system/General'
import { Network } from './system/Network'
import { Notify } from './system/Notify'
import { Photos } from './system/Photos'
import { PowerSettings } from './system/PowerSettings'
import { Remote } from './system/Remote'
import { SmartLook } from './system/SmartLook'
import { Security } from './system/Security'
import { Protect } from './system/Protect'
import { Summary, type SectionId } from './system/Summary'
import { Updates } from './system/Updates'
import { VmSettings } from './system/VmSettings'

/*
 * System tab: on a computer the menu is on the left and the right shows only the selected group; go in the URL is the selected group, so it can be opened directly and back works.
 * Items that need input are edited in a dialog; switches take effect immediately.
 */
export function SystemSettings() {
  const edit = useEdit()
  const photos = usePhotos()
  const admin = useCan()('admin')
  const s = useStore(system)
  const running = useRunning()
  // Also reload when a task starts or ends (checking, installing updates)
  usePoll(loadSystem, 60_000, running)
  usePoll(loadRemote, 60_000)
  usePoll(loadSecurity, 30_000)
  useEffect(() => void loadNotify(), [])
  // Which group was opened from search
  // Remote access and Access & security are now part of Network; old links still land there
  const go = useQueryParam('go')
  const target = go === 'remote' || go === 'security' ? 'network' : go
  const phone = usePhone()
  const ready = !!s
  // Return to the top when switching groups, or go straight to the card the link is about
  useEffect(() => {
    const card = go === 'security' && document.getElementById('sys-security')
    if (card) card.scrollIntoView({ block: 'start' })
    else if (!phone) window.scrollTo({ top: 0 })
  }, [go, target, phone, ready])
  if (!s)
    return (
      <div className="flex justify-center py-24 text-sub">
        <Spinner />
      </div>
    )
  const sections: Partial<Record<SectionId, ReactNode>> = {
    general: <General s={s} />,
    network: (
      <>
        <Network s={s} />
        <Security s={s} />
        <Remote s={s} />
      </>
    ),
    protect: <Protect s={s} />,
    files: <FileServices />,
    engine: <ContainerSettings />,
    vms: <VmSettings />,
    notify: <Notify />,
    update: <Updates s={s} />,
    power: <PowerSettings />,
    ...(admin && { ai: <SmartLook /> }),
    ...(photos && admin && { photos: <Photos /> }),
  }
  const active: SectionId = target && target in sections ? (target as SectionId) : 'general'
  const pick = (id: SectionId) => navigate(`#/nas?tab=system&go=${id}`)
  // On a phone it starts as a list; tap a group to see only that group
  if (phone)
    return (
      <UnderTitle className="space-y-6">
        <Setup command={s.setup} />
        {target && target in sections ? (
          <>
            <CheckupBack className="-mb-4" />
            <ReadOnly on={!edit}>{sections[target as SectionId]}</ReadOnly>
          </>
        ) : (
          <Summary s={s} onPick={pick} />
        )}
      </UnderTitle>
    )
  return (
    <div className="space-y-6">
      <Setup command={s.setup} />
      {/* Laid out like the Files page: the menu on the left, the selected group in cards on the right */}
      <div className="grid items-start gap-4 md:grid-cols-[208px_minmax(0,1fr)] lg:grid-cols-[220px_minmax(0,1fr)]">
        <Summary s={s} onPick={pick} active={active} />
        <div key={active} className="grid min-w-0 animate-fade-in grid-cols-[minmax(0,1fr)] gap-4">
          <CheckupBack className="-mb-2" />
          <ReadOnly on={!edit}>{sections[active]}</ReadOnly>
        </div>
      </div>
    </div>
  )
}
