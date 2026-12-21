// Thin line icons, drawn in currentColor.
const line = { fill: 'none', stroke: 'currentColor', strokeLinecap: 'round', strokeLinejoin: 'round' } as const

// the app icon in small: a USB stick carrying the YesNAS bars and dot (build/appicon.svg)
// the YesNAS logo, as on the web interface (web/public/brand/logo.svg)
export const logo = (
  <svg width="18" height="18" viewBox="0 0 64 64">
    <rect width="64" height="64" rx="15" fill="#EDEEF0" />
    <rect x="16" y="18" width="32" height="7" rx="3.5" fill="#0B0C0E" />
    <rect x="16" y="28.5" width="32" height="7" rx="3.5" fill="#0B0C0E" />
    <rect x="16" y="39" width="20" height="7" rx="3.5" fill="#0B0C0E" />
    <circle cx="44.5" cy="42.5" r="3.5" fill="#4C8DFF" />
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

export const wifi = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
    <path d="M2 8.8a15 15 0 0 1 20 0" />
    <path d="M5 12.6a10 10 0 0 1 14 0" />
    <path d="M8.5 16.4a5 5 0 0 1 7 0" />
    <circle cx="12" cy="20" r="0.9" fill="currentColor" />
  </svg>
)

export const folder = (
  <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinejoin="round">
    <path d="M3 6.5A1.5 1.5 0 0 1 4.5 5h4.2l2 2.2h8.8A1.5 1.5 0 0 1 21 8.7v9.8a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 18.5z" />
    <path d="M3 10h18" />
  </svg>
)
export const chev = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
    <path d="M9 5l7 7-7 7" />
  </svg>
)
export const arrow = (
  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
    <path d="M4 12h15M13 6l6 6-6 6" />
  </svg>
)
export const x = (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round">
    <path d="M6 6l12 12M18 6L6 18" />
  </svg>
)

// the YesNAS logo at list size, for YesNAS images
export const yesnas = (
  <svg width="24" height="24" viewBox="0 0 64 64">
    <rect width="64" height="64" rx="15" fill="#EDEEF0" />
    <rect x="16" y="18" width="32" height="7" rx="3.5" fill="#0B0C0E" />
    <rect x="16" y="28.5" width="32" height="7" rx="3.5" fill="#0B0C0E" />
    <rect x="16" y="39" width="20" height="7" rx="3.5" fill="#0B0C0E" />
    <circle cx="44.5" cy="42.5" r="3.5" fill="#4C8DFF" />
  </svg>
)
