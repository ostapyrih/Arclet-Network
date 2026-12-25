import {splitSite} from './site-hosts'

const key='arclet-language'

// The hosts of arcletos.com do not share localStorage, so there the choice is a
// cookie of the whole site. Reading may throw when a browser disables storage.
export function savedLanguage():string|null|undefined{
  if(splitSite){
    const saved=document.cookie.match(/(?:^|; )arclet-language=(en|uk)(?:;|$)/)?.[1]
    if(saved)return saved
    const here=localStorage.getItem(key) // chosen before the sections had hosts
    if(here==='en'||here==='uk')saveLanguage(here)
    return here
  }
  return localStorage.getItem(key)
}
export function saveLanguage(value:string){
  if(splitSite)document.cookie=key+'='+value+'; Domain=arcletos.com; Path=/; Max-Age=31536000; Secure; SameSite=Lax'
  localStorage.setItem(key,value)
}
