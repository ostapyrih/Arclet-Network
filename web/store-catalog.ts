import {useEffect,useState,useSyncExternalStore} from 'react'
import type {CatalogGame} from './store-catalog-data'
import {readStoreCatalog,readStoreGame,type CatalogEdition} from './store-catalog-read'

export {parseCatalog,type CatalogGame} from './store-catalog-data'

type Snapshot=Partial<CatalogEdition>&{status:'loading'|'ready'|'error'}
let snapshot:Snapshot={status:'loading'}
let freshUntil=0
let pending:Promise<void>|undefined
const listeners=new Set<()=>void>()
function publish(next:Snapshot){snapshot=next;for(const listener of listeners)listener()}
const subscribe=(listener:()=>void)=>{listeners.add(listener);return()=>{listeners.delete(listener)}}
const getSnapshot=()=>snapshot

// A modal or a pending device refresh can survive a catalog revision change.
export function canQueueStoreGame(game:Pick<CatalogGame,'id'|'versionCode'|'catalogRevision'>){
 return snapshot.status==='ready'&&!!snapshot.revision&&snapshot.revision===game.catalogRevision&&
  game.versionCode!==undefined&&snapshot.games?.get(game.id)?.versionCode===game.versionCode
}

export function refreshStoreCatalog(force=true){
 if(pending)return pending
 if(!force&&Date.now()<freshUntil)return
 pending=Promise.resolve().then(async()=>{
  publish({...snapshot,status:'loading'})
  try{
   const edition=await readStoreCatalog()
   freshUntil=Date.now()+30_000
   publish({...edition,status:'ready'})
  }catch{
   freshUntil=0
   publish({status:'error'})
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

// The list, developer console and profile need only summaries. Fetch the
// complete listing for the game being shown, never one request per card.
export function useStoreGame(revision:string|undefined,summary:CatalogGame|undefined){
 const [attempt,retry]=useState(0)
 const [result,set]=useState<{revision:string;summary:CatalogGame;attempt:number;game?:CatalogGame}>()
 useEffect(()=>{
  if(!revision||!summary)return
  const controller=new AbortController()
  readStoreGame(revision,summary,controller.signal).then(game=>{
   if(!controller.signal.aborted)set({revision,summary,attempt,game})
  }).catch(()=>{
   if(!controller.signal.aborted){
    set({revision,summary,attempt})
    if(snapshot.status==='ready'&&snapshot.revision===revision&&snapshot.games?.get(summary.id)===summary){
     publish({status:'error'});freshUntil=0
    }
   }
  })
  return ()=>controller.abort()
 },[revision,summary,attempt])
 const selected=result?.revision===revision&&result?.summary===summary&&result?.attempt===attempt?result:undefined
 return {game:selected?.game,failed:!!selected&&!selected.game,retry:()=>retry(n=>n+1)}
}
