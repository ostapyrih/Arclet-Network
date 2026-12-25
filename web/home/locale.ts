import {languageStorageKey} from '../language-storage'

const preference = new URLSearchParams(location.search).get('lang')
export let localeRedirect = false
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
export function updateLanguageLink() {
 const local = new URL(location.href)
 local.searchParams.set('lang', document.documentElement.lang === 'uk' ? 'en' : 'uk')
 languageLink.href = local.pathname + local.search + local.hash
}
updateLanguageLink()
