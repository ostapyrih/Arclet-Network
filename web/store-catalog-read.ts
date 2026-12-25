import {apiFetch} from './api'
import {parseCatalog,type CatalogGame} from './store-catalog-data'
import {parseGameVersion} from './game-version'

export type CatalogEdition={games:ReadonlyMap<string,CatalogGame>;revision:string}
type Scope=Record<string,unknown>
const idPattern=/^[a-z0-9][a-z0-9_-]{0,26}$/
const revisionPattern=/^[a-f0-9]{64}$/
const base='/api/v1/store/catalog/v1/'
const arcPackageMaxBytes=0xffffffff // ARC on-disk unsigned size, not a Store quota
const schema='arclet-store-v1'
const indexPath='index.json'
const invalid=()=>Error('Invalid Store catalog')
const object=(value:unknown):Scope=>{
 if(!value||typeof value!=='object'||Array.isArray(value))throw invalid()
 return value as Scope
}

// The same-origin Network route validates each Store-certified document.
function request(path:string,signal:AbortSignal){
 return apiFetch(base+path,{
  credentials:'omit',cache:path===indexPath?'no-cache':'default',
  redirect:'error',signal,
 })
}
async function document(response:Response,limit:number){
 if(response.status!==200||!response.body||
  response.headers.get('X-Arclet-Store-Protocol')!=='1')throw Error('Store catalog unavailable')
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
function catalogScope(data:Scope,revision:string):Scope{
 if(data.format!==1||data.revision!==revision)throw invalid()
 return data
}
const kindOK=(data:Scope)=>data.kind==null||data.kind===''||data.kind==='game'
// Consoles differ in what they download; the page shows the largest package.
function targetSizes(value:unknown):Record<string,number>{
 const sizes=Object.entries(object(value)).map(([target,p])=>[target,object(p).size] as const)
 if(!sizes.length||sizes.length>8||!sizes.every(([target,size])=>idPattern.test(target)&&nativeSizeOK(size)))throw invalid()
 return Object.fromEntries(sizes) as Record<string,number>
}
const nativeSizeOK=(value:unknown):value is number=>
 typeof value==='number'&&Number.isSafeInteger(value)&&value>0&&value<=arcPackageMaxBytes

async function loadEdition(local:AbortSignal,response:Response):Promise<CatalogEdition>{
 const index=await document(response,1024)
 const {revision,pages,total}=index
 if(index.format!==1||index.schema!==schema||typeof revision!=='string'||!revisionPattern.test(revision)||
     typeof pages!=='number'||typeof total!=='number'||!Number.isInteger(pages)||!Number.isInteger(total)||
     pages<0||total<pages||total>4096||total>pages*8)throw invalid()
 const rows:Scope[][]=[]
 let next=1,failed=false
 await Promise.all(Array.from({length:Math.min(pages,4)},async()=>{
  try{
   while(!failed&&!local.aborted){
    const n=next++
    if(n>pages)return
    const response=await request(revision+'/pages/'+n+'.json',local)
    const {page,games}=catalogScope(await document(response,8192),revision)
    if(page!==n||!Array.isArray(games)||!games.length||games.length>8)throw invalid()
    rows[n-1]=games.map(object)
   }
  }catch(error){failed=true;throw error}
 }))
 const games=rows.flat()
 const seen=new Set<string>()
 for(const g of games){
  if(typeof g.id!=='string'||!idPattern.test(g.id)||seen.has(g.id)||parseGameVersion(g.version)===undefined||
     !kindOK(g)||!targetSizes(g.targets))throw invalid()
  seen.add(g.id)
 }
 if(seen.size!==total)throw invalid()
 return {games:parseCatalog({games},revision),revision}
}

export function readStoreCatalog(signal?:AbortSignal):Promise<CatalogEdition>{
 return requests(signal,async local=>loadEdition(local,await request(indexPath,local)))
}
export function readStoreGame(revision:string,summary:CatalogGame,signal?:AbortSignal):Promise<CatalogGame>{
 return requests(signal,async local=>{
  if(!revisionPattern.test(revision)||!idPattern.test(summary.id))throw invalid()
  const response=await request(revision+'/games/'+summary.id+'.json',local)
  const {game}=catalogScope(await document(response,16384),revision)
  const data=object(game)
  if(data.id!==summary.id||data.version!==summary.version||!kindOK(data)||
     Math.max(...Object.values(targetSizes(data.targets)))!==summary.size)throw invalid()
  const full=parseCatalog({games:[data]},revision).get(summary.id)
  if(!full)throw invalid()
  return full
 })
}
