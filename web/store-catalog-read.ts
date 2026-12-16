import {parseCatalog,type CatalogGame} from './store-catalog-data'
import {parseGameVersion} from './game-version'
import {storeBase} from './store-media'

export type CatalogEdition={games:ReadonlyMap<string,CatalogGame>;revision?:string}
type Scope=Record<string,unknown>
const idPattern=/^[a-z0-9][a-z0-9_-]{0,26}$/
const revisionPattern=/^[0-9a-f]{64}$/
const indexPath='v1/index.json'
const invalid=()=>Error('Invalid Store catalog')
const notFound=Symbol('missing Store index')
const object=(value:unknown):Scope=>{
 if(!value||typeof value!=='object'||Array.isArray(value))throw invalid()
 return value as Scope
}

// Browser trust remains the fixed HTTPS Store origin and the existing display
// parsers, not an Ed25519 verifier. Packages and server-side decisions are
// verified elsewhere; never follow a catalog-provided URL for JSON requests.
async function document(path:string,limit:number,signal:AbortSignal){
 const response=await fetch(storeBase+path,{
  credentials:'omit',cache:path.startsWith('v1/')&&path!==indexPath?'default':'no-cache',
  redirect:'error',signal,
 })
 if(path===indexPath&&response.status===404)return notFound
 if(response.status!==200||!response.body)throw Error('Store catalog unavailable')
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
function catalogScope(data:Scope|symbol,revision:string):Scope{
 if(typeof data==='symbol'||data.format!==1||data.revision!==revision)throw invalid()
 return data
}

export function readStoreCatalog(signal?:AbortSignal):Promise<CatalogEdition>{
 return requests(signal,async local=>{
  const index=await document(indexPath,1024,local)
  // Missing (during transition) is different from any damage to a v1 edition.
  if(index===notFound)return {games:parseCatalog(await document('catalog.json',512<<10,local))}
  const {revision,pages,total}=index
  if(index.format!==1||typeof revision!=='string'||!revisionPattern.test(revision)||
     typeof pages!=='number'||typeof total!=='number'||!Number.isInteger(pages)||!Number.isInteger(total)||
     pages<0||total<pages||total>4096||total>pages*8)throw invalid()
  const rows:Scope[][]=[]
  let next=1,failed=false
  await Promise.all(Array.from({length:Math.min(pages,4)},async()=>{
   try{
    while(!failed&&!local.aborted){
     const n=next++
     if(n>pages)return
     const {page,games}=catalogScope(await document('v1/'+revision+'/pages/'+n+'.json',8192,local),revision)
     if(page!==n||!Array.isArray(games)||!games.length||games.length>8)throw invalid()
     rows[n-1]=games.map(object)
    }
   }catch(error){failed=true;throw error}
  }))
  const games=rows.flat()
  const seen=new Set<string>()
  for(const g of games){
   if(typeof g.id!=='string'||!idPattern.test(g.id)||seen.has(g.id)||parseGameVersion(g.version)===undefined||
      (g.kind!=null&&g.kind!==''&&g.kind!=='game'))throw invalid()
   seen.add(g.id)
  }
  if(seen.size!==total)throw invalid()
  return {games:parseCatalog({games}),revision}
 })
}
export function readStoreGame(revision:string,summary:CatalogGame,signal?:AbortSignal):Promise<CatalogGame>{
 return requests(signal,async local=>{
  if(!revisionPattern.test(revision)||!idPattern.test(summary.id))throw invalid()
  const {game}=catalogScope(await document('v1/'+revision+'/games/'+summary.id+'.json',16384,local),revision)
  const data=object(game)
  if(data.id!==summary.id||data.version!==summary.version||
     (data.kind!=null&&data.kind!==''&&data.kind!=='game'))throw invalid()
  const full=parseCatalog({games:[data]}).get(summary.id)
  if(!full)throw invalid()
  return full
 })
}
