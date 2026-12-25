import {legacyStoreCandidate,storeGamePath} from '../site-route'
import {pageURL} from '../site-hosts'
import {readStoreCatalog,readStoreGame} from '../store-catalog-read'
import {localeRedirect,updateLanguageLink} from './locale'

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
  const {games,revision} = await readStoreCatalog(controller.signal)
  const game = games.get(target)
  if (game) await readStoreGame(revision,game,controller.signal)
  // Replace rather than push; Back should leave the old deep link instead
  // of landing in a redirect loop. Do not steal a newer landing anchor.
  if (!controller.signal.aborted && target === candidate() && game)
   location.replace(pageURL(storeGamePath(target)))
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
