import {legacyStoreCandidate,storeGamePath} from '../site-route'
import {parseCatalog} from '../store-catalog-data'
import {storeBase} from '../store-media'
import {languageStorageKey} from '../language-storage'

const preference = new URLSearchParams(location.search).get('lang')
let localeRedirect = false
// Static HTML still works if browser storage is unavailable or JS is disabled.
try {
 if (preference === 'en' || preference === 'uk') localStorage.setItem(languageStorageKey, preference)
 else if (localStorage.getItem(languageStorageKey) === 'uk') {
  const local = new URL(location.href)
  local.searchParams.set('lang', 'uk')
  location.replace(local)
  localeRedirect = true
 }
} catch {}

const languageLink = document.querySelector<HTMLAnchorElement>('#lang')!
function updateLanguageLink() {
 const local = new URL(location.href)
 local.searchParams.set('lang', document.documentElement.lang === 'uk' ? 'en' : 'uk')
 languageLink.href = local.pathname + local.search + local.hash
}
updateLanguageLink()

const notice = document.querySelector<HTMLElement>('#legacy-link')!
const retry = document.querySelector<HTMLButtonElement>('#retry-legacy')!
let request: AbortController | undefined
const candidate = () => legacyStoreCandidate(location.hash, location.search)

async function checkOldLink() {
 request?.abort()
 notice.hidden = true
 const target = candidate()
 if (!target) return
 const controller = new AbortController()
 request = controller
 const expiry = setTimeout(() => controller.abort('timeout'), 8000)
 try {
  const response = await fetch(storeBase + 'catalog.json', {credentials:'omit',cache:'no-cache',signal:controller.signal})
  if (!response.ok) throw Error('Store catalog unavailable')
  const games = parseCatalog(await response.json())
  // Replace rather than push; Back should leave the old deep link instead
  // of landing in a redirect loop. Do not steal a newer landing anchor.
  if (!controller.signal.aborted && target === candidate() && games.has(target))
   location.replace(storeGamePath(target))
 } catch {
  if (request === controller && target === candidate() &&
      (!controller.signal.aborted || controller.signal.reason === 'timeout')) notice.hidden = false
 } finally {
  clearTimeout(expiry)
  if (request === controller) request = undefined
 }
}

function handleLocation() {
 updateLanguageLink()
 // The next page will check the legacy link after setting the locale.
 if (localeRedirect) return
 void checkOldLink()
}
window.addEventListener('hashchange', handleLocation)
window.addEventListener('popstate', handleLocation)
window.addEventListener('online', handleLocation)
retry.addEventListener('click', () => void checkOldLink())
handleLocation()
