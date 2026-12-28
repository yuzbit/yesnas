import { qr } from '../lib/qr'

/** A QR code, always black on white so that cameras read it */
export function Qr({ text, className }: { text: string; className?: string }) {
  const path = qr(text)
    .flatMap((row, y) => row.map((on, x) => (on ? `M${x} ${y}h1v1h-1z` : '')))
    .join('')
  return (
    <svg viewBox="0 0 37 37" className={className} shapeRendering="crispEdges" aria-hidden="true">
      <path d={path} fill="#000" />
    </svg>
  )
}
