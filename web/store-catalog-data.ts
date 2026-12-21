import {formatGameVersion,parseGameVersion} from './game-version'
import {iconPaths,mediaURL,screenshotURLs} from './store-media'

type Copy={en:string;uk:string}
export type CatalogGame={
 catalogRevision?:string; id:string; name:Copy;description:Copy;genre:string;author:string;size:number
 version?:string;versionCode?:number;cover?:string;icon_base64?:string;screenshots:string[]
 publisher?:string;license?:string;source_url?:string;systemVersion?:string
 display:string[];requires?:{axes?:number;features:string[]};match?:string
}

function record(value:unknown):Record<string,unknown>|undefined{
 return value&&typeof value==='object'&&!Array.isArray(value)?value as Record<string,unknown>:undefined
}
const str=(value:unknown)=>typeof value==='string'?value:undefined
const nums=(value:unknown)=>typeof value==='number'&&Number.isSafeInteger(value)&&value>=0?value:undefined
const strings=(value:unknown)=>Array.isArray(value)?value.filter((v):v is string=>typeof v==='string'):[]
const copy=(value:unknown):Copy=>({en:str(record(value)?.en)??'',uk:str(record(value)?.uk)??''})
function sourceURL(value:unknown){
 if(typeof value!=='string')return
 try{
  const url=new URL(value)
  if(url.protocol==='https:'&&!url.username&&!url.password)return url.href
 }catch{}
}
export function parseCatalog(payload:unknown,catalogRevision?:string):ReadonlyMap<string,CatalogGame>{
 const entries=record(payload)?.games
 if(!Array.isArray(entries))throw Error('Invalid Store catalog')
 const result=new Map<string,CatalogGame>()
 for(const entry of entries){
  const g=record(entry),id=str(g?.id)
  if(!g||!id||!/^[a-z0-9][a-z0-9_-]{0,26}$/.test(id)||g.kind==='system'||result.has(id))continue
  const requires=record(g.requires),system=parseGameVersion(g.min_system),versionCode=parseGameVersion(g.version),icon=str(g.icon_base64)
  const name=copy(g.name)
  result.set(id,{
   catalogRevision,id,name:name.en||name.uk?name:{en:id,uk:id},description:copy(g.description),systemVersion:system?formatGameVersion(system):undefined,
   genre:str(g.genre)??'',author:str(g.author)??'',size:Math.max(0,...Object.values(record(g.targets)??{}).map(p=>nums(record(p)?.size)??0)),
   version:versionCode===undefined?undefined:str(g.version),versionCode,
   cover:mediaURL(str(g.cover)),icon_base64:iconPaths(icon)?icon:undefined,screenshots:screenshotURLs(strings(g.screenshots)),
   publisher:str(g.publisher),license:str(g.license),source_url:sourceURL(g.source_url),
   display:strings(g.display),requires:requires&&{axes:nums(requires.axes),features:strings(requires.features)},
   match:str(g.match)
  })
 }
 return result
}
