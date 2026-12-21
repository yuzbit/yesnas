import { useSyncExternalStore } from 'react'

/** Devices operated by finger (phones, tablets) */
export const isTouch = () => matchMedia('(pointer: coarse)').matches

const coarse = matchMedia('(pointer: coarse)')
const watchTouch = (on: () => void) => (coarse.addEventListener('change', on), () => coarse.removeEventListener('change', on))
/** Like isTouch, and renders again when it changes */
export const useTouch = () => useSyncExternalStore(watchTouch, () => coarse.matches)

const small = matchMedia('(width < 48rem)')
const watch = (on: () => void) => (small.addEventListener('change', on), () => small.removeEventListener('change', on))
/** Phone-width screen: the page switches to the phone layout */
export const usePhone = () => useSyncExternalStore(watch, () => small.matches)

const notWide = matchMedia('(width < 64rem)')
const watchWide = (on: () => void) => (notWide.addEventListener('change', on), () => notWide.removeEventListener('change', on))
/** Screens narrower than a desktop (phones, tablets): the sidebar is collapsed */
export const useNarrow = () => useSyncExternalStore(watchWide, () => notWide.matches)
/** Safari on a Mac (Chrome, Edge and others also say Safari in their user agent) */
export const isSafari = () => /^((?!chrome|chromium|crios|edg|android).)*safari/i.test(navigator.userAgent)
