/** The print page: one file's content and a note on how to print it (see lib/print.ts) */
import './lib/i18n' // decide the language first
import './fonts.css'
import './index.css'
import { isSafari, isTouch } from './lib/device'
import { t } from './lib/i18n'
import { handedOver } from './lib/print'

const q = new URLSearchParams(location.search)
const title = q.get('title') ?? ''
document.title = title || 'YesNAS'
// paper is white whatever theme the app uses
document.documentElement.dataset.theme = 'light'

const css = (text: string) => {
  const s = document.createElement('style')
  s.textContent = text
  document.head.append(s)
}
css(
  'html,body{background:#fff!important;color:#000!important;color-scheme:light}@media print{#print-bar,.print-note{display:none!important}}' +
    '#print-bar{position:fixed;top:16px;right:16px;z-index:10;display:flex;align-items:center;gap:10px;padding:6px 14px;border-radius:10px;background:#1c1c1e;color:#fff;font:13px system-ui;box-shadow:0 2px 12px rgba(0,0,0,.25)}' +
    '#print-bar:has(button){padding-right:6px}#print-bar button{padding:6px 14px;border:0;border-radius:7px;background:#0a84ff;color:#fff;font:600 13px system-ui;cursor:pointer}' +
    '.print-note{display:grid;place-items:center;height:100vh;font:14px system-ui;color:#666}',
)

const mac = /Mac|iPhone|iPad/.test(navigator.userAgent)

/** How to print here, for this system; Safari printed blank from a button after the first time, so there only the keys */
function bar() {
  const b = document.createElement('div')
  b.id = 'print-bar'
  b.append(isTouch() ? t`Print from the browser's share menu` : mac ? t`Press ⌘P to print` : t`Press Ctrl+P to print`)
  if (!isSafari() && !isTouch()) {
    const go = document.createElement('button')
    go.type = 'button'
    go.textContent = t`Print`
    go.onclick = () => print()
    b.append(go)
  }
  document.body.append(b)
}

function note(text: string) {
  const p = document.createElement('div')
  p.className = 'print-note'
  p.textContent = text
  document.body.append(p)
  return p
}

async function pdf(src: string) {
  css(
    '@page{margin:8mm}html,body{margin:0;height:100%}.sheet{height:99.5%;display:flex;align-items:center;justify-content:center;break-after:page}.sheet:last-child{break-after:auto}.sheet img{display:block;max-width:100%;max-height:100%;object-fit:contain}@media screen{.sheet{height:auto;margin:16px 0}.sheet img{max-height:none;box-shadow:0 1px 6px rgba(0,0,0,.2)}}',
  )
  const wait = note(t`Preparing to print…`)
  const [pdfjs, worker] = await Promise.all([import('pdfjs-dist'), import('pdfjs-dist/build/pdf.worker.min.mjs?url')])
  pdfjs.GlobalWorkerOptions.workerSrc = worker.default
  const r = await fetch(src)
  if (!r.ok) throw new Error(t`Couldn't open the file`)
  const task = pdfjs.getDocument({ data: new Uint8Array(await r.arrayBuffer()) })
  try {
    const doc = await task.promise
    for (let n = 1; n <= doc.numPages; n++) {
      const page = await doc.getPage(n)
      const view = page.getViewport({ scale: 3 }) // about 216 dpi: sharp text without huge pictures
      const canvas = document.createElement('canvas')
      canvas.width = Math.ceil(view.width)
      canvas.height = Math.ceil(view.height)
      await page.render({ canvas, viewport: view }).promise
      const blob = await new Promise<Blob | null>((ok) => canvas.toBlob(ok, 'image/png'))
      canvas.width = canvas.height = 0 // give the drawing memory back at once
      page.cleanup()
      if (!blob) throw new Error(t`Couldn't open the file`)
      const box = document.createElement('div')
      box.className = 'sheet'
      const img = document.createElement('img')
      img.src = URL.createObjectURL(blob)
      box.append(img)
      document.body.append(box)
    }
  } finally {
    void task.destroy()
  }
  wait.remove()
}

function image(src: string) {
  // the page box sets the height, so the photo fits one sheet whatever paper and margins the browser uses
  css('@page{margin:10mm}html,body{margin:0;height:100%;overflow:hidden}.photo{display:block;margin:0 auto;max-width:100%;max-height:100%;object-fit:contain}')
  const img = document.createElement('img')
  img.className = 'photo'
  img.src = src
  document.body.append(img)
}

function text(body: string) {
  css(
    'body{margin:0}pre{margin:0;padding:16px;font:10pt/1.5 ui-monospace,Menlo,Consolas,monospace;white-space:pre-wrap;overflow-wrap:anywhere}@media print{pre{padding:0}}',
  )
  const pre = document.createElement('pre')
  pre.textContent = body
  document.body.append(pre)
}

/** A document as it looks on screen */
function html(body: string) {
  css(
    'html,body{height:auto!important;overflow:visible!important}.paper{height:auto!important;overflow:visible!important;background:#fff!important}@media print{.paper{padding:0!important}}',
  )
  const box = document.createElement('div')
  box.innerHTML = body
  document.body.append(...box.childNodes)
}

async function show() {
  bar()
  const kind = q.get('k')
  const src = q.get('src') ?? ''
  if (kind === 'pdf') return pdf(src)
  if (kind === 'image') return image(src)
  const body = handedOver(q.get('id') ?? '')
  if (body === null) return void note(t`Nothing to print. Print again from YesNAS.`)
  if (kind === 'text') text(body)
  else html(body)
}

show().catch((x: Error) => {
  document.querySelector('.print-note')?.remove()
  note(`${t`Couldn't print`}: ${x.message}`)
})
