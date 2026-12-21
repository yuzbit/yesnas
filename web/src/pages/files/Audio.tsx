import { useRef, useState } from 'react'
import { Icon } from '../../components/Icon'
import { ICON } from '../../components/icons'
import { t } from '../../lib/i18n'
import { useAutoPlay } from '../../lib/media'

const clock = (s: number) => `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, '0')}`

/** Music playback: play button, progress and time */
export function Audio({ src, onError }: { src: string; onError: () => void }) {
  const ref = useRef<HTMLAudioElement>(null)
  const [on, setOn] = useState(false)
  const [at, setAt] = useState(0)
  const [total, setTotal] = useState(0)
  const length = (m: HTMLAudioElement) => setTotal(Number.isFinite(m.duration) ? m.duration : 0)
  useAutoPlay(ref, length)
  const pct = total ? (at / total) * 100 : 0
  return (
    <div className="flex items-center gap-4 px-5 py-6">
      <audio
        ref={ref}
        src={src}
        onPlay={() => setOn(true)}
        onPause={() => setOn(false)}
        onTimeUpdate={(e) => setAt(e.currentTarget.currentTime)}
        onDurationChange={(e) => length(e.currentTarget)}
        onError={onError}
      />
      <button
        type="button"
        aria-label={on ? t`Pause` : t`Play`}
        onClick={() => void (on ? ref.current?.pause() : ref.current?.play().catch(() => {}))}
        className="flex size-11 shrink-0 items-center justify-center rounded-full bg-white text-black transition-opacity hover:opacity-90"
      >
        <Icon d={on ? ICON.pause : ICON.play} size={18} fill />
      </button>
      <div className="min-w-0 flex-1">
        <input
          type="range"
          aria-label={t`Progress`}
          min={0}
          max={total || 1}
          step={0.1}
          value={at}
          disabled={!total}
          onChange={(e) => {
            if (ref.current) ref.current.currentTime = +e.target.value
            setAt(+e.target.value)
          }}
          className="seek block w-full"
          style={{ background: `linear-gradient(to right, #fff ${pct}%, rgb(255 255 255 / 0.16) ${pct}%) center / 100% 4px no-repeat` }}
        />
        <div className="mt-1 flex justify-between text-xs text-sub tabular-nums">
          <span>{clock(at)}</span>
          <span>{clock(total)}</span>
        </div>
      </div>
    </div>
  )
}
