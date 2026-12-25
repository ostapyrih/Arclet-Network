import {savedLanguage,saveLanguage} from '../language-storage'
import {pageURL} from '../site-hosts'

const preference = new URLSearchParams(location.search).get('lang')
export let localeRedirect = false
// Static HTML still works if browser storage is unavailable or JS is disabled.
try {
 if (preference === 'en' || preference === 'uk') saveLanguage(preference)
 else if (savedLanguage() === 'uk') {
  const local = new URL(location.href)
  local.searchParams.set('lang', 'uk')
  location.replace(local)
  localeRedirect = true
 }
} catch {}

for (const link of document.querySelectorAll('a[href^="/"]')) link.setAttribute('href', pageURL(link.getAttribute('href')!))

const languageLink = document.querySelector<HTMLAnchorElement>('#lang')!
export function updateLanguageLink() {
 const local = new URL(location.href)
 local.searchParams.set('lang', document.documentElement.lang === 'uk' ? 'en' : 'uk')
 languageLink.href = local.pathname + local.search + local.hash
}
updateLanguageLink()
