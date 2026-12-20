import {parseCatalog,type CatalogGame} from './store-catalog-data'
import {parseGameVersion} from './game-version'
import {storeBase} from './store-media'

export type CatalogProtocol=1|2
export type CatalogEdition={games:ReadonlyMap<string,CatalogGame>;revision:string;protocol:CatalogProtocol}
type Scope=Record<string,unknown>
const idPattern=/^[a-z0-9][a-z0-9_-]{0,26}$/
const revisionPattern=/^[a-f0-9]{64}$/
const legacyBase=storeBase+'v1/'
const modernBase='/api/v1/store/native-v2/'
const indexPath='index.json'
const invalid=()=>Error('Invalid Store catalog')
let choseModern=false
export class NativeCatalogUnavailable extends Error{}
const object=(value:unknown):Scope=>{
 if(!value||typeof value!=='object'||Array.isArray(value))throw invalid()
 return value as Scope
}

// v1 browser clients retain their original fixed HTTPS origin. v2 can only
// be read from our same-origin signature-validating Network route.
function request(base:string,path:string,signal:AbortSignal){
 return fetch(base+path,{
  credentials:'omit',cache:path===indexPath?'no-cache':'default',
  redirect:'error',signal,
 })
}
async function document(response:Response,limit:number,protocol:CatalogProtocol){
 if(response.status!==200||!response.body||
  (protocol===2&&response.headers.get('X-Arclet-Store-Protocol')!=='2'))throw Error('Store catalog unavailable')
 const length=Number(response.headers.get('Content-Length'))
 if(length>limit)throw invalid()
 // Bound decoded response bytes too; Content-Length can be missing or be for
 // compressed bytes. Release the reader immediately on malformed responses.
 const reader=response.body.getReader(),decoder=new TextDecoder('utf-8',{fatal:true})
 let count=0,text=''
 try{
  for(;;){
   const {done,value}=await reader.read()
   if(done)break
   count+=value.byteLength
   if(count>limit)throw invalid()
   text+=decoder.decode(value,{stream:true})
  }
  return object(JSON.parse(text+decoder.decode()))
 }finally{void reader.cancel().catch(()=>{});reader.releaseLock()}
}

async function requests<T>(signal:AbortSignal|undefined,callback:(local:AbortSignal)=>Promise<T>){
 const controller=new AbortController()
 const cancel=()=>controller.abort()
 signal?.addEventListener('abort',cancel,{once:true})
 if(signal?.aborted)cancel()
 const timer=setTimeout(cancel,15000)
 try{return await callback(controller.signal)}
 finally{clearTimeout(timer);signal?.removeEventListener('abort',cancel);cancel()}
}
function catalogScope(data:Scope,revision:string,protocol:CatalogProtocol):Scope{
 if(data.format!==protocol||data.revision!==revision)throw invalid()
 return data
}
const baseFor=(protocol:CatalogProtocol)=>protocol===2?modernBase:legacyBase
const kindOK=(data:Scope)=>data.kind==null||data.kind===''||data.kind==='game'
const nativeSizeOK=(value:unknown):value is number=>
 typeof value==='number'&&Number.isSafeInteger(value)&&value>0&&value<=128*1024*1024

async function loadEdition(local:AbortSignal,protocol:CatalogProtocol,response:Response):Promise<CatalogEdition>{
 const index=await document(response,1024,protocol)
 const {revision,pages,total}=index
 if(index.format!==protocol||typeof revision!=='string'||!revisionPattern.test(revision)||
     typeof pages!=='number'||typeof total!=='number'||!Number.isInteger(pages)||!Number.isInteger(total)||
     pages<0||total<pages||total>4096||total>pages*8)throw invalid()
 const rows:Scope[][]=[]
 let next=1,failed=false
 await Promise.all(Array.from({length:Math.min(pages,4)},async()=>{
  try{
   while(!failed&&!local.aborted){
    const n=next++
    if(n>pages)return
    const response=await request(baseFor(protocol),revision+'/pages/'+n+'.json',local)
    const {page,games}=catalogScope(await document(response,8192,protocol),revision,protocol)
    if(page!==n||!Array.isArray(games)||!games.length||games.length>8)throw invalid()
    rows[n-1]=games.map(object)
   }
  }catch(error){failed=true;throw error}
 }))
 const games=rows.flat()
 const seen=new Set<string>()
 for(const g of games){
  if(typeof g.id!=='string'||!idPattern.test(g.id)||seen.has(g.id)||parseGameVersion(g.version)===undefined||
     !kindOK(g)||(protocol===2&&!nativeSizeOK(g.size)))throw invalid()
  seen.add(g.id)
 }
 if(seen.size!==total)throw invalid()
 return {games:parseCatalog({games}),revision,protocol}
}

export function readStoreCatalog(signal?:AbortSignal):Promise<CatalogEdition>{
 return requests(signal,async local=>{
  // Only an explicit disabled response, or a clearly old deployment with
  // no optional route at all, can choose v1 before v2 has been selected.
  let response:Response
  try{response=await request(modernBase,indexPath,local)}
  catch{throw new NativeCatalogUnavailable()}
  if(!choseModern&&!response.headers.has('X-Arclet-Store-Protocol')&&
     (response.status===204||response.status===404)){
   return loadEdition(local,1,await request(legacyBase,indexPath,local))
  }
  choseModern=true
  try{return await loadEdition(local,2,response)}
  catch{throw new NativeCatalogUnavailable()}
 })
}
export function readStoreGame(revision:string,summary:CatalogGame,signal?:AbortSignal,protocol:CatalogProtocol=1):Promise<CatalogGame>{
 return requests(signal,async local=>{
  if(!revisionPattern.test(revision)||!idPattern.test(summary.id))throw invalid()
  const response=await request(baseFor(protocol),revision+'/games/'+summary.id+'.json',local)
  const {game}=catalogScope(await document(response,16384,protocol),revision,protocol)
  const data=object(game)
  if(data.id!==summary.id||data.version!==summary.version||!kindOK(data)||
     (protocol===2&&(!nativeSizeOK(data.size)||data.size!==summary.size)))throw invalid()
  const full=parseCatalog({games:[data]}).get(summary.id)
  if(!full)throw invalid()
  return full
 })
}
