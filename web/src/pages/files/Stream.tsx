import { useEffect, useRef, useState } from 'react'
import { playUrl, streamUrl, subtitleUrl, thumbUrl, type Entry } from '../../api/files'
import { request } from '../../lib/http'
import { useAutoPlay } from '../../lib/media'
import { Player } from './Player'

/** What the server says about a video it plays through ffmpeg */
type Playing = { duration: number; copy: string; encode: string; subs: { i: number; name: string; lang: string; on: boolean }[] }

/** Videos the browser can't open as they are, such as mkv */
export const needsStream = (name: string) => /\.(mkv|avi|wmv|flv|m2ts|ts)$/i.test(name)

const Media = (window as unknown as { ManagedMediaSource?: typeof MediaSource }).ManagedMediaSource ?? window.MediaSource

const AHEAD = 90 // seconds kept ready ahead of the playing point
const BEHIND = 30 // seconds kept behind it; older ones are dropped to stay within the browser's memory

/** Plays a video through the server: it moves the picture and sound into MP4 (or re-encodes them when this browser
 * can't play the codec) and the page feeds that to Media Source. Seeking past what is loaded asks for a new stream
 * from that point; the stream keeps the file's own timestamps, so the timeline is the whole video from the start. */
export function StreamVideo({ e, onError }: { e: Entry; onError: () => void }) {
  const ref = useRef<HTMLVideoElement>(null)
  const [info, setInfo] = useState<Playing | null>(null)
  const [ratio, setRatio] = useState(16 / 9)
  const shape = (v: HTMLVideoElement) => v.videoHeight && setRatio(v.videoWidth / v.videoHeight)
  useAutoPlay(ref, shape)
  const fail = useRef(onError)
  fail.current = onError

  useEffect(() => {
    let gone = false
    request<Playing>(playUrl(e.path))
      .then((p) => !gone && setInfo(p))
      .catch(() => !gone && fail.current())
    return () => {
      gone = true
    }
  }, [e.path])

  useEffect(() => {
    const v = ref.current
    if (!info || !v || !Media) {
      if (info && !Media) fail.current()
      return
    }
    const copy = !!info.copy && Media.isTypeSupported(info.copy)
    const type = copy ? info.copy : info.encode
    if (!Media.isTypeSupported(type)) return fail.current()
    const ms = new Media()
    v.disableRemotePlayback = true // needed by Safari's ManagedMediaSource
    const url = URL.createObjectURL(ms)
    v.src = url
    let sb: SourceBuffer | null = null
    let run: AbortController | null = null
    let closed = false

    const idle = () => new Promise<void>((ok) => (sb && sb.updating ? sb.addEventListener('updateend', () => ok(), { once: true }) : ok()))
    const ahead = () => {
      const b = sb?.buffered
      for (let i = 0; b && i < b.length; i++) if (b.start(i) <= v.currentTime + 0.5 && v.currentTime < b.end(i)) return b.end(i) - v.currentTime
      return 0
    }
    const loaded = (t: number) => {
      const b = sb?.buffered
      for (let i = 0; b && i < b.length; i++) if (b.start(i) <= t && t < b.end(i) - 1) return true
      return false
    }
    const drop = async (from: number, to: number) => {
      if (!sb || to <= from) return
      await idle()
      sb.remove(from, to)
      await idle()
    }
    const append = async (chunk: Uint8Array) => {
      for (let tries = 0; sb && tries < 3; tries++) {
        await idle()
        try {
          sb.appendBuffer(chunk as BufferSource)
          return await idle()
        } catch (err) {
          if ((err as DOMException).name !== 'QuotaExceededError') throw err
          await drop(0, Math.max(0, v.currentTime - 5)) // full: let go of what was already watched
        }
      }
    }
    const start = async (t: number) => {
      run?.abort()
      const me = (run = new AbortController())
      await idle()
      if (sb && ms.readyState === 'open') sb.abort() // the new stream starts with its own header
      await drop(0, Infinity)
      try {
        const res = await fetch(streamUrl(e.path, Math.max(0, t), copy), { signal: me.signal })
        if (!res.ok || !res.body) throw new Error(String(res.status))
        const reader = res.body.getReader()
        for (;;) {
          while (ahead() > AHEAD && !me.signal.aborted) await new Promise((ok) => setTimeout(ok, 1000))
          if (me.signal.aborted) return reader.cancel()
          const { done, value } = await reader.read()
          if (me.signal.aborted) return
          if (done) break
          await append(value)
          if (v.currentTime > BEHIND + 10 && sb && sb.buffered.length && sb.buffered.start(0) < v.currentTime - BEHIND - 10) await drop(0, v.currentTime - BEHIND)
        }
        if (!me.signal.aborted && ms.readyState === 'open') ms.endOfStream()
      } catch (err) {
        if (me.signal.aborted || closed) return
        console.warn('Video stream stopped at', t, err, v.error) // what went wrong, for the browser's console
        fail.current()
      }
    }
    // jumping somewhere not loaded yet starts the stream again from there
    const seek = () => !loaded(v.currentTime) && void start(v.currentTime)
    ms.addEventListener(
      'sourceopen',
      () => {
        if (closed) return
        ms.duration = info.duration || Infinity
        sb = ms.addSourceBuffer(type)
        void start(0)
      },
      { once: true },
    )
    v.addEventListener('seeking', seek)
    const broke = () => console.warn('Video error', v.error?.code, v.error?.message)
    v.addEventListener('error', broke)
    return () => {
      v.removeEventListener('error', broke)
      closed = true
      run?.abort()
      v.removeEventListener('seeking', seek)
      v.removeAttribute('src')
      v.load()
      URL.revokeObjectURL(url)
    }
  }, [info, e.path])

  const on = info?.subs.find((s) => s.on) ?? info?.subs[0]
  return (
    <Player video={ref} ratio={ratio}>
      <video
        ref={ref}
        poster={thumbUrl(e.path, 'l')}
        playsInline
        onLoadedMetadata={(x) => shape(x.currentTarget)}
        className="block max-h-[calc(100dvh-48px)] min-h-0 w-full bg-black"
      >
        {info?.subs.map((s) => (
          <track key={s.i} kind="subtitles" src={subtitleUrl(e.path, s.i)} label={s.name || s.lang || `#${s.i + 1}`} srcLang={s.lang || undefined} default={s === on} />
        ))}
      </video>
    </Player>
  )
}
