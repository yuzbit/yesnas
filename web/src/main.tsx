import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './lib/i18n' // decide language and theme first
import './fonts.css'
import './index.css'
import { loadAccount } from './api/auth'
import App, { preload } from './App.tsx'
import { restore } from './lib/snapshot'
import { followLinks } from './lib/router'
import { watchErrors } from './lib/report'
import { cutTips } from './lib/cutTips'

watchErrors()
followLinks()
cutTips()
// fetch login state and the current page's code at the same time, not one after the other
void loadAccount()
const page = preload().catch(() => {}) // on failure the page shows a notice
const show = () =>
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <App />
    </StrictMode>,
  )
// when there is previous content, wait for the page code and draw everything at once; can't use top-level await, as the page code references this file
if (restore()) void page.then(show)
else show()
