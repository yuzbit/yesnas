import { account } from './auth'
import { createStore } from '../lib/store'
import { wizard } from './setup'

const KEY = 'nas.my'

/** The ID of the NAS to look for when arriving from go.yesnas.com */
export const wanted = createStore(take())

function take() {
  try {
    const u = new URL(location.href)
    const v = u.searchParams.get('my')
    if (v) {
      u.searchParams.delete('my')
      history.replaceState(null, '', u)
      sessionStorage.setItem(KEY, v)
    }
    return sessionStorage.getItem(KEY) ?? ''
  } catch {
    return ''
  }
}

const forget = () => (sessionStorage.removeItem(KEY), wanted.set(''))

/** Wrong jump: the LAN address was reassigned to a different NAS */
export const strayed = (tag: string, mine?: string) => !!tag && !!mine && tag !== mine

/** After sign-in, go back to go.yesnas.com so the browser remembers this device, then jump back; happens only the first time.
 * Never while the setup wizard is open: the admin is created halfway through it, before the server knows setup is under
 * way, and leaving the page then would drop the choices made so far (where to install, the apps) */
export function rememberMe() {
  const me = account.get()
  if (!wanted.get() || !me?.name || me.wizard || wizard.get() === 'open' || !me.my?.link) return
  const ok = wanted.get() === me.my.tag
  const { link } = me.my
  forget()
  if (ok) location.replace(link)
}
