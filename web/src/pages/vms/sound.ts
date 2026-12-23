import { useEffect, useState } from 'react'

const KEY = 'yesnas.vm.sound'
const RATE = 48000
// Seconds of sound kept ready: enough to cover an uneven network, short enough not to lag behind the picture
const READY = 0.08
const LATE = 0.35

/** Plays 16-bit stereo sound from a VM. AudioWorklet needs HTTPS and a NAS is often opened over HTTP, so each piece is scheduled after the last */
function listen(id: string) {
  const ctx = new AudioContext({ sampleRate: RATE, latencyHint: 'interactive' })
  const ws = new WebSocket(`${location.origin.replace(/^http/, 'ws')}/api/v1/vms/${id}/sound`)
  ws.binaryType = 'arraybuffer'
  let next = 0
  ws.onmessage = (e: MessageEvent<ArrayBuffer>) => {
    // Browsers hold sound back until the page has been clicked; drop it instead of playing it all later
    if (ctx.state !== 'running') return
    const pcm = new Int16Array(e.data, 0, (e.data.byteLength >> 2) * 2)
    const n = pcm.length / 2
    const now = ctx.currentTime
    if (!n || next > now + LATE) return
    if (next < now) next = now + READY
    const buf = ctx.createBuffer(2, n, RATE)
    for (let c = 0; c < 2; c++) {
      const out = buf.getChannelData(c)
      for (let i = 0; i < n; i++) out[i] = pcm[i * 2 + c] / 32768
    }
    const src = ctx.createBufferSource()
    src.buffer = buf
    src.connect(ctx.destination)
    src.start(next)
    next += buf.duration
  }
  const wake = () => void (ctx.state !== 'running' && ctx.resume().catch(() => {}))
  wake()
  // The screen keeps its own clicks and keys to itself, so listen before it does
  const on = ['pointerup', 'touchend', 'keydown'] as const
  for (const k of on) window.addEventListener(k, wake, true)
  return () => {
    for (const k of on) window.removeEventListener(k, wake, true)
    ws.close()
    void ctx.close()
  }
}

/** Plays the VM's sound while `id` is set, unless turned off; the choice is remembered on this device */
export function useSound(id: string): [boolean, (on: boolean) => void] {
  const [on, setOn] = useState(() => localStorage.getItem(KEY) !== 'off')
  useEffect(() => (id && on ? listen(id) : undefined), [id, on])
  return [
    on,
    (v) => {
      localStorage.setItem(KEY, v ? 'on' : 'off')
      setOn(v)
    },
  ]
}
