/* Run from repo root after npm ci in web. */
const assert=require('node:assert/strict')
const Module=require('node:module')
const {buildSync}=require('../web/node_modules/esbuild')
const path=require.resolve('../web/store-catalog-read.ts')
const compiled=new Module(path)
compiled._compile(buildSync({entryPoints:[path],bundle:true,platform:'node',write:false}).outputFiles[0].text,path)
const {readStoreCatalog,readStoreGame}=compiled.exports
const root='https://ostapyrih.github.io/Arclet-Store/'
const revision='1'.repeat(64),other='2'.repeat(64),indexPath='v1/index.json',prefix='v1/'+revision
const first=prefix+'/pages/1.json',second=prefix+'/pages/2.json',full=prefix+'/games/orbit.json'
const scope={format:1,revision}
const orbit={id:'orbit',version:'1.2.3',name:{en:'Orbit',uk:'Орбіта'},icon_base64:Buffer.alloc(256).toString('base64')}
const docs={
 [indexPath]:{...scope,date:'2026-12-16',pages:2,total:9},
 [first]:{...scope,page:1,games:Array.from({length:8},(_,i)=>({id:'lab'+i,version:'1.0.0'}))},
 [second]:{...scope,page:2,games:[orbit]},
 [full]:{...scope,game:{...orbit,description:{uk:'Довгий опис повної версії гри'},cover:'games/orbit/cover.png',
                       screenshots:['games/orbit/shot.png'],source_url:'https://example.com/arclet-demo'}},
 'catalog.json':{games:[{id:'legacy',version:'0.0.1'}]},
}
let reads=[],edits={}
global.fetch=async (url,options)=>{
 assert.ok(url.startsWith(root))
 assert.equal(options.credentials,'omit')
 assert.equal(options.redirect,'error')
 assert.equal(options.cache,url.startsWith(root+prefix+'/')?'default':'no-cache')
 const key=url.slice(root.length)
 reads.push(key)
 const doc=Object.hasOwn(edits,key)?edits[key]:docs[key]
 return typeof doc==='number'||doc===undefined?new Response(null,{status:doc??404}):
  new Response(typeof doc==='string'?doc:JSON.stringify(doc),{status:200})
}
;(async()=>{
 const catalog=await readStoreCatalog()
 assert.deepEqual(reads,[indexPath,first,second])
 assert.deepEqual([...catalog.games.keys()],Array.from({length:8},(_,i)=>'lab'+i).concat('orbit'))
 assert.equal(catalog.revision,revision)
 assert.equal(catalog.games.get('orbit').versionCode,0x010203)
 const game=await readStoreGame(revision,catalog.games.get('orbit'))
 assert.equal(reads.at(-1),full)
 assert.equal(game.icon_base64,orbit.icon_base64)
 assert.equal(game.description.uk,docs[full].game.description.uk)
 assert.equal(game.screenshots[0],root+'games/orbit/shot.png')
 assert.equal(game.cover,root+'games/orbit/cover.png')
 assert.equal(game.source_url,'https://example.com/arclet-demo')
 for(const patch of [
  {[indexPath]:503},{[indexPath]:'no JSON'},{[indexPath]:JSON.stringify(docs[indexPath])+' '.repeat(1024)},
  {[indexPath]:{...docs[indexPath],total:4097}},{[indexPath]:{...docs[indexPath],total:8}},
  {[second]:404},{[second]:{...docs[second],revision:other}},{[second]:{...docs[second],page:1}},
  {[second]:{...docs[second],games:[docs[first].games[0]]}},
 ]){
  reads=[];edits=patch
  await assert.rejects(readStoreCatalog())
  assert.ok(!reads.includes('catalog.json'))
 }
 for(const body of [404,{...docs[full],revision:other},{...docs[full],game:{...orbit,version:'1.2.4'}}]){
  reads=[];edits={[full]:body}
  await assert.rejects(readStoreGame(revision,catalog.games.get('orbit')))
  assert.deepEqual(reads,[full])
 }
 reads=[];edits={[indexPath]:404}
 assert.deepEqual([...(await readStoreCatalog()).games.keys()],['legacy'])
 assert.deepEqual(reads,[indexPath,'catalog.json'])
 reads=[];edits={[indexPath]:{...scope,pages:0,total:0}}
 assert.equal((await readStoreCatalog()).games.size,0)
 assert.deepEqual(reads,[indexPath])
 console.log('ok: v1 wire shape, ordered summaries, lazy full details, limits, edition consistency and 404-only fallback')
})().catch(error=>{console.error(error);process.exitCode=1})
