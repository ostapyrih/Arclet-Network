import {useSyncExternalStore, type MouseEvent} from 'react'
import {pagePath} from './site-hosts'

// The developer workspace owns these paths. Native links still work when
// copied, opened in another tab, or loaded directly from the server.
const route=()=>pagePath()+location.search
const changed='arclet:developer-navigation'
function subscribe(update:()=>void){
  window.addEventListener('popstate',update)
  window.addEventListener(changed,update)
  return ()=>{
    window.removeEventListener('popstate',update)
    window.removeEventListener(changed,update)
  }
}
export function useDeveloperRoute(){
  return useSyncExternalStore(subscribe,route)
}
export function openDeveloperPage(href:string){
  const previous=new URL(location.href)
  history.pushState(null,'',href)
  window.dispatchEvent(new Event(changed))
  if(pagePath(previous.pathname)+previous.search===route()&&previous.hash!==location.hash)
    window.dispatchEvent(new HashChangeEvent('hashchange',{oldURL:previous.href,newURL:location.href}))
  if(!location.hash)window.scrollTo(0,0)
}
export function followDeveloperLink(event:MouseEvent){
  if(event.defaultPrevented||event.button!==0||event.ctrlKey||event.metaKey||event.shiftKey||event.altKey)return
  const link=event.target instanceof Element?event.target.closest<HTMLAnchorElement>('a[href]'):null
  if(!link||link.hasAttribute('download')||link.target&&link.target!=='_self')return
  const next=new URL(link.href)
  if(next.origin!==location.origin||!pagePath(next.pathname).startsWith('/developer/'))return
  // Leave native in-page anchors (including Services) to hashchange.
  if(pagePath(next.pathname)+next.search===route()&&next.hash)return
  event.preventDefault()
  if(next.href!==location.href)openDeveloperPage(next.href)
}
