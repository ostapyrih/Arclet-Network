import type {BuildCompatibility} from './build-compatibility'
import {storeSystemVersion} from './store-system-version'
import {parseGameVersion} from './game-version'
import {useEffect,useSyncExternalStore} from 'react'
import {iconPaths,mediaURL,screenshotURLs,storeBase} from './store-media'

type Copy={en:string;uk:string}
export type CatalogGame={
 id:string; name:Copy;description:Copy;genre:string;author:string;size:number
 version?:string;versionCode?:number;cover?:string;icon_base64?:string;screenshots:string[]
 publisher?:string;license?:string;source_url?:string;systemVersion?:string;compatibility?:BuildCompatibility
 display:string[];requires?:{axes?:number;features:string[]};uses?:{features:string[]};match?:string
}

function record(value:unknown):Record<string,unknown>|undefined{
 return value&&typeof value==='object'&&!Array.isArray(value)?value as Record<string,unknown>:undefined
}
const str=(value:unknown)=>typeof value==='string'?value:undefined
const nums=(value:unknown)=>typeof value==='number'&&Number.isSafeInteger(value)&&value>=0?value:undefined
const strings=(value:unknown)=>Array.isArray(value)?value.filter((v):v is string=>typeof v==='string'):[]
const copy=(value:unknown):Copy=>({en:str(record(value)?.en)??'',uk:str(record(value)?.uk)??''})
function buildCompatibility(value:unknown,minimum:unknown):BuildCompatibility|undefined{
 const data=record(value)
 const sdk=str(data?.sdk_version)
 const min=parseGameVersion(data?.min_system)
 const floor=parseGameVersion(data?.min_system_floor)
 if(!data||!sdk||!/^\d{1,5}\.\d{1,5}\.\d{1,5}$/.test(sdk))return
 const parts=sdk.split('.').map(Number)
 if(!parts.some(Boolean)||parts.some(part=>part>65535)||!min||!floor||floor>min||min!==parseGameVersion(minimum))return
 const modes=strings(data.display)
 if(!modes.length||modes.some(x=>x!=='mono'&&x!=='color'))return
 function caps(value:unknown){
  const payload=record(value)
  if(!payload||!Array.isArray(payload.buttons)||!Array.isArray(payload.features))return
  const axes=nums(payload.axes)
  if(axes!==0&&axes!==2&&axes!==4)return
  return {axes,buttons:strings(payload.buttons),features:strings(payload.features)}
 }
 const requires=caps(data.requires), uses=caps(data.uses)
 if(requires&&uses)return {sdk_version:sdk,min_system:str(data.min_system)!,min_system_floor:str(data.min_system_floor)!,display:modes,requires,uses}
}
function sourceURL(value:unknown){
 if(typeof value!=='string')return
 try{
  const url=new URL(value)
  if(url.protocol==='https:'&&!url.username&&!url.password)return url.href
 }catch{}
}
export function parseCatalog(payload:unknown):ReadonlyMap<string,CatalogGame>{
 const entries=record(payload)?.games
 if(!Array.isArray(entries))throw Error('Invalid Store catalog')
 const result=new Map<string,CatalogGame>()
 for(const entry of entries){
  const g=record(entry),id=str(g?.id)
  if(!g||!id||!/^[a-z0-9][a-z0-9_-]{0,26}$/.test(id)||g.kind==='system'||result.has(id))continue
  const requires=record(g.requires),uses=record(g.uses),versionCode=parseGameVersion(g.version),icon=str(g.icon_base64)
  const name=copy(g.name)
  result.set(id,{
   id,name:name.en||name.uk?name:{en:id,uk:id},...storeSystemVersion(g,copy(g.description)),
   genre:str(g.genre)??'',author:str(g.author)??'',size:nums(g.size)??0,
   version:versionCode===undefined?undefined:str(g.version),versionCode,
   cover:mediaURL(str(g.cover)),icon_base64:iconPaths(icon)?icon:undefined,screenshots:screenshotURLs(strings(g.screenshots)),
   compatibility:buildCompatibility(g.compatibility,g.min_system),publisher:str(g.publisher),license:str(g.license),source_url:sourceURL(g.source_url),
   display:strings(g.display),requires:requires&&{axes:nums(requires.axes),features:strings(requires.features)},
   uses:uses&&{features:strings(uses.features)},match:str(g.match)
  })
 }
 return result
}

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
