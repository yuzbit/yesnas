import { Tidy } from '../api/place'
import { toast, toasts, type ToastTone } from '../lib/toast'
import { useStore } from '../lib/store'
import { cn } from '../lib/cn'
import { Icon } from './Icon'
import { ICON } from './icons'
import { t } from '../lib/i18n'

const TONE: Record<ToastTone, { icon: string; color: string; bar: string }> = {
  ok: { icon: ICON.okCircle, color: 'text-ok', bar: 'bg-ok' },
  info: { icon: ICON.info, color: 'text-accent', bar: 'bg-accent' },
  warn: { icon: ICON.alert, color: 'text-warn', bar: 'bg-warn' },
  bad: { icon: ICON.x, color: 'text-red-400', bar: 'bg-bad' },
}

/** Global toast stack: bottom right, newest at the bottom */
export function Toaster() {
  const list = useStore(toasts)
  return (
    <div aria-live="polite" className="pointer-events-none fixed right-4 bottom-4 z-[80] flex w-[min(380px,calc(100vw-32px))] flex-col gap-2.5">
      {list.map((item) => {
        const tone = TONE[item.tone]
        return (
          <div
            key={item.id}
            role={item.tone === 'bad' ? 'alert' : 'status'}
            onMouseEnter={() => toast.hold(item.id)}
            onMouseLeave={() => toast.resume(item.id)}
            className={cn('panel pointer-events-auto relative overflow-hidden', item.leaving ? 'animate-toast-out' : 'animate-toast-in')}
          >
            <div className="flex items-start gap-3 py-3.5 pr-3 pl-4">
              <Icon
                d={item.progress != null ? ICON.refresh : tone.icon}
                size={18}
                stroke={1.8}
                className={cn('mt-[5px] shrink-0', item.progress != null ? 'animate-spin text-accent [animation-duration:1.4s]' : tone.color)}
              />
              <div className="min-w-0 flex-1">
                <div className="text-sm leading-7 font-medium">{item.title}</div>
                {item.desc && (
                  <div className="-mt-0.5 text-[13px] leading-5 text-sub">
                    <Tidy text={item.desc} />
                  </div>
                )}
                {item.progress != null && item.progress >= 0 && (
                  <div className="mt-2.5 flex items-center gap-3">
                    <div className="h-1 flex-1 overflow-hidden rounded-sm bg-track">
                      <div className="h-full rounded-sm bg-accent transition-[width] duration-300" style={{ width: `${item.progress}%` }} />
                    </div>
                    <span className="w-9 text-right font-mono text-[11px] text-sub">{Math.round(item.progress)}%</span>
                  </div>
                )}
              </div>
              {item.action && (
                <button
                  type="button"
                  onClick={() => {
                    item.action!.onClick()
                    toast.dismiss(item.id)
                  }}
                  className="h-7 shrink-0 rounded-md px-2.5 text-[13px] font-medium text-accent hover:bg-accent/10"
                >
                  {item.action.label}
                </button>
              )}
              <button
                type="button"
                aria-label={t`Dismiss`}
                onClick={() => toast.dismiss(item.id)}
                className="flex size-7 shrink-0 items-center justify-center rounded-md text-mute hover:bg-tint/[0.06] hover:text-ink"
              >
                <Icon d={ICON.close} size={12} stroke={2} />
              </button>
            </div>
          </div>
        )
      })}
    </div>
  )
}
