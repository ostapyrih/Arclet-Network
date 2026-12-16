import {useEffect,useSyncExternalStore} from 'react'
import {parseCatalog,type CatalogGame} from './store-catalog-data'
import {storeBase} from './store-media'

export {parseCatalog,type CatalogGame} from './store-catalog-data'

type Snapshot={games?:ReadonlyMap<string,CatalogGame>;status:'loading'|'ready'|'error'}
let snapshot:Snapshot={status:'loading'}
let freshUntil=0
let pending:Promise<void>|undefined
const listeners=new Set<()=>void>()
function publish(next:Snapshot){snapshot=next;for(const listener of listeners)listener()}
const subscribe=(listener:()=>void)=>{listeners.add(listener);return()=>{listeners.delete(listener)}}
const getSnapshot=()=>snapshot

export function refreshStoreCatalog(force=true){
 if(pending)return pending
 if(!force&&Date.now()<freshUntil)return
 pending=Promise.resolve().then(async()=>{
  publish({...snapshot,status:'loading'})
  try{
   const response=await fetch(storeBase+'catalog.json',{credentials:'omit',cache:'no-cache'})
   if(!response.ok)throw Error('Store catalog unavailable')
   const games=parseCatalog(await response.json())
   freshUntil=Date.now()+30_000
   publish({games,status:'ready'})
  }catch{
   freshUntil=0
   publish({...snapshot,status:'error'})
  }finally{pending=undefined}
 })
 return pending
}

// A shared read cannot be aborted on one component's unmount: another
// subscriber may still need it. Nothing is written to browser storage.
export function useStoreCatalog(enabled=true,revision=0){
 const catalog=useSyncExternalStore(subscribe,getSnapshot)
 useEffect(()=>{if(enabled)void refreshStoreCatalog(revision!==0)},[enabled,revision])
 useEffect(()=>{
  if(!enabled)return
  const online=()=>{void refreshStoreCatalog(false)}
  window.addEventListener('online',online)
  return ()=>window.removeEventListener('online',online)
 },[enabled])
 return catalog
}
