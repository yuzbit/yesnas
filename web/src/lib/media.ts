import { useEffect, useRef, type RefObject } from 'react'

/**
 * Start playing once the player is on the page, and stop when it goes away. Used instead of the autoPlay attribute:
 * React may build an element and throw it away before it is ever shown, and with autoPlay that one plays unseen, with nothing to stop it.
 * The length and size can be known before the page listens for them, so they are also handed to known at the start.
 */
export function useAutoPlay<T extends HTMLMediaElement>(ref: RefObject<T | null>, known: (m: T) => void) {
  const tell = useRef(known)
  tell.current = known
  useEffect(() => {
    const m = ref.current
    if (m?.readyState) tell.current(m)
    m?.play().catch(() => {}) // the browser may want a click first
    return () => m?.pause()
  }, [ref])
}
