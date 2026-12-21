import { useState } from 'react'
import { account, loadAccount } from '../api/auth'
import { disks } from '../api/live'
import { manage } from '../api/pools'
import { power } from '../api/system'
import type { Pool } from '../api/types'
import { cn } from '../lib/cn'
import { Icon } from './Icon'
import { ICON } from './icons'
import { disk as size } from '../lib/format'
import { t } from '../lib/i18n'
import { useStore } from '../lib/store'
import { Dialog } from './overlay'
import { Button, DialogActions } from './ui'

/** Why a storage pool can't hold the USB stick system; empty when it can. Only Btrfs pools are searched at startup, and an encrypted one isn't unlocked yet */
const unfit = (p: Pool) => (p.doing ? t`Busy` : p.fs !== 'btrfs' ? t`Not Btrfs` : p.enc ? t`Encrypted` : !p.mount ? t`Not mounted` : '')

/** Show a notice at the top of the page when the USB stick system's changes aren't saved on a storage pool */
export function LiveStorage() {
  const state = useStore(account)?.storage
  const pools = (useStore(disks)?.pools ?? []).filter((p) => !p.system)
  const [open, setOpen] = useState(false)
  if (!state) return null
  if (state === 'pending')
    return (
      <Notice title={t`Restart to finish`} desc={t`System settings are saved to the pool. Restart to apply.`}>
        <Button variant="primary" onClick={() => void power('reboot')}>
          {t`Restart`}
        </Button>
      </Notice>
    )
  const lost = state === 'unavailable'
  return (
    <Notice
      red={lost}
      title={lost ? t`The system pool wasn't found` : t`No system pool set up yet`}
      desc={lost ? t`Changes made now are lost on restart.` : t`Choose a storage pool so accounts, settings and the database are kept after a restart.`}
    >
      <Button variant={pools.length ? 'secondary' : 'primary'} onClick={() => (location.hash = '#/nas?tab=disks')}>
        {t`Create storage pool`}
      </Button>
      {pools.length > 0 && (
        <Button variant="primary" onClick={() => setOpen(true)}>
          {t`Choose storage pool`}
        </Button>
      )}
      <KeepDialog open={open} pools={pools} onClose={() => setOpen(false)} />
    </Notice>
  )
}

/** A notice across the top of the page: an icon, what is wrong and what to do about it */
function Notice({ red, title, desc, children }: { red?: boolean; title: string; desc: string; children: React.ReactNode }) {
  return (
    <div className="page pt-3">
      <div
        role="alert"
        className={cn(
          'flex flex-wrap items-center gap-x-4 gap-y-3 rounded-xl border px-5 py-3.5 sm:flex-nowrap',
          red ? 'border-red-400/45 bg-red-400/[0.07]' : 'border-amber-300/45 bg-amber-300/[0.07]',
        )}
      >
        <Icon d={ICON.alert} size={24} className={cn('shrink-0', red ? 'text-red-300' : 'text-amber-300')} />
        <div className="min-w-0 flex-1">
          <p className="text-[15px] font-semibold">{title}</p>
          <p className="mt-0.5 text-[13px] text-sub">{desc}</p>
        </div>
        <div className="flex shrink-0 items-center gap-2">{children}</div>
      </div>
    </div>
  )
}

/** Pick the storage pool that keeps the system; pools that can't are listed with the reason */
function KeepDialog({ open, pools, onClose }: { open: boolean; pools: Pool[]; onClose: () => void }) {
  const fit = pools.filter((p) => !unfit(p))
  const [picked, setPicked] = useState('')
  const at = fit.some((p) => p.id === picked) ? picked : (fit[0]?.id ?? '')
  const save = async () => {
    if (await manage('system', '', { pool: at })) {
      onClose()
      void loadAccount()
    }
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t`Where should the system be kept?`}
      desc={t`Accounts, settings and the database are copied to this pool, and the database pauses for a few seconds. From then on the system starts from here and nothing is lost on restart.`}
      footer={fit.length ? <DialogActions onCancel={onClose} onClick={save}>{t`Save`}</DialogActions> : undefined}
    >
      <div role="radiogroup" aria-label={t`Storage pools`} className="space-y-2">
        {pools.map((p) => {
          const why = unfit(p)
          const on = !why && p.id === at
          return (
            <button
              key={p.id}
              type="button"
              role="radio"
              aria-checked={on}
              disabled={!!why}
              onClick={() => setPicked(p.id)}
              className={cn(
                'flex w-full items-center gap-3 rounded-lg border px-4 py-3 text-left transition-colors',
                on ? 'border-accent/55 bg-accent/[0.05]' : why ? 'cursor-not-allowed border-edge' : 'border-edge hover:border-dash',
              )}
            >
              <span className={cn('flex size-4 shrink-0 items-center justify-center rounded-full border', on ? 'border-accent' : 'border-dash', why && 'opacity-40')}>
                {on && <span className="size-2 rounded-full bg-accent" />}
              </span>
              <span className={cn('min-w-0 flex-1 truncate text-sm', why && 'text-sub')}>{p.name}</span>
              <span className={cn('shrink-0 text-xs', why ? 'text-orange-300' : 'text-sub tabular-nums')}>{why || t`${size(p.free)} free`}</span>
            </button>
          )
        })}
      </div>
      {!fit.length && <p className="mt-4 text-[13px] leading-5 text-sub">{t`The system can only be kept on a Btrfs pool that isn't encrypted. Create one on the Drives page.`}</p>}
    </Dialog>
  )
}
