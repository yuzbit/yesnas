// Thin line icons, drawn in currentColor.
const line = { fill: 'none', stroke: 'currentColor', strokeLinecap: 'round', strokeLinejoin: 'round' } as const

// the app icon in small: a USB stick carrying the YesNAS bars and dot (build/appicon.svg)
export const logo = (
  <svg width="18" height="18" viewBox="0 0 24 24">
    <rect width="24" height="24" rx="5.5" fill="currentColor" opacity=".14" />
    <rect x="9.6" y="3.4" width="4.8" height="3.6" rx=".6" fill="none" stroke="currentColor" strokeWidth="1" />
    <rect x="7" y="6.6" width="10" height="14" rx="2" fill="currentColor" />
    <rect x="9" y="10" width="6" height="1.5" rx=".75" fill="#0b0c0e" />
    <rect x="9" y="12.6" width="6" height="1.5" rx=".75" fill="#0b0c0e" />
    <rect x="9" y="15.2" width="3.4" height="1.5" rx=".75" fill="#0b0c0e" />
    <circle cx="14.2" cy="15.95" r=".85" fill="#4c8dff" />
  </svg>
)
export const sys = (
  <svg width="30" height="30" viewBox="0 0 24 24" {...line} strokeWidth="1.2">
    <path d="M12 3 4 7.5v9L12 21l8-4.5v-9z" />
    <path d="M4 7.5 12 12l8-4.5M12 12v9" />
  </svg>
)
export const usb = (
  <svg width="30" height="30" viewBox="0 0 24 24" {...line} strokeWidth="1.2">
    <rect x="7" y="9" width="10" height="13" rx="2" />
    <path d="M9 9V3h6v6" />
  </svg>
)
export const bolt = (
  <svg width="30" height="30" viewBox="0 0 24 24" {...line} strokeWidth="1.2">
    <path d="M13 2 4 14h7l-1 8 9-12h-7z" />
  </svg>
)
export const tick = (
  <svg width="11" height="11" viewBox="0 0 24 24" {...line} strokeWidth="3.5">
    <path d="M5 12.5l4.5 4.5L19 7.5" />
  </svg>
)
export const check = (
  <svg width="15" height="15" viewBox="0 0 24 24" {...line} strokeWidth="2.6">
    <path d="M5 12.5l4.5 4.5L19 7.5" />
  </svg>
)
export const okBig = (
  <svg width="34" height="34" viewBox="0 0 24 24" {...line} strokeWidth="2.2">
    <path d="M5 12.5l4.5 4.5L19 7.5" />
  </svg>
)
export const xBig = (
  <svg width="30" height="30" viewBox="0 0 24 24" {...line} strokeWidth="2">
    <path d="M7 7l10 10M17 7 7 17" />
  </svg>
)
export const warn = (
  <svg width="22" height="22" viewBox="0 0 24 24" {...line} strokeWidth="1.8">
    <path d="M12 4 2.5 20h19z" />
    <path d="M12 10v4M12 17h.01" />
  </svg>
)
export const usbBig = (
  <svg width="44" height="44" viewBox="0 0 24 24" {...line} strokeWidth="1">
    <rect x="7" y="9" width="10" height="13" rx="2" />
    <path d="M9 9V3h6v6" />
  </svg>
)
export const usbSmall = (
  <svg width="20" height="20" viewBox="0 0 24 24" {...line} strokeWidth="1.4">
    <rect x="7" y="9" width="10" height="13" rx="2" />
    <path d="M9 9V3h6v6" />
  </svg>
)
// the USB trident
export const usbMark = (
  <svg width="26" height="26" viewBox="0 0 24 24" {...line} strokeWidth="1.6">
    <path d="M12 2.5v17" />
    <path d="M9.8 5 12 2.5 14.2 5" />
    <path d="M12 15.5 7 12.5V9.5" />
    <path d="M12 13.5l5-3V8" />
    <circle cx="7" cy="8.6" r="1" fill="currentColor" />
    <rect x="16" y="6.4" width="2" height="2" fill="currentColor" stroke="none" />
    <circle cx="12" cy="20.5" r="1.6" fill="currentColor" />
  </svg>
)
export const sd = (
  <svg width="20" height="20" viewBox="0 0 24 24" {...line} strokeWidth="1.4">
    <path d="M6 3h9l4 4v14H6z" />
  </svg>
)
