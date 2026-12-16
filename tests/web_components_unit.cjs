/* Run from repo root after npm ci in web. */
const assert=require('node:assert/strict')
const Module=require('node:module')
const {buildSync}=require('../web/node_modules/esbuild')
const run=(file)=>{
 const path=require.resolve('../web/'+file)
 const js=buildSync({entryPoints:[path],bundle:true,platform:'node',write:false}).outputFiles[0].text
 const module=new Module(path)
 module._compile(js,path)
 return module.exports
}
global.localStorage={getItem:()=>null}
const {parseGameVersion:v,formatGameVersion:f,hasGameUpdate:update}=run('game-version.ts')
assert.equal(v('255.255.255'),0xffffff)
assert.equal(v('0.0.0'),0)
assert.equal(v('001.02.003'),0x010203)
for(const invalid of ['1','1.2','1.2.3.4','-1.0.0','256.0.0','1.2.3rc1',' 1.2.3',42])assert.equal(v(invalid),undefined)
assert.equal(f(0xffffff),'255.255.255')
assert.equal(f(0),'0.0.0')
for(const invalid of [-1,0x1000000,1.5,null,NaN])assert.equal(f(invalid),'—')
assert(update(0x0000ff,v('0.1.0')))
for(const input of [[1,1],[2,1],[undefined,1],[1,undefined],[-1,1],[1,0x1000000]])assert(!update(...input))
const {utf8Bytes}=run('utf8-limit.tsx')
assert.equal(utf8Bytes('ї🙂'),6)
assert.equal(utf8Bytes('а'.repeat(24)),48)
assert.equal(utf8Bytes('а'.repeat(25)),50)
assert.equal(utf8Bytes('🙂'.repeat(36)),144)
assert.equal(utf8Bytes('🙂'.repeat(37)),148)
assert.equal(utf8Bytes('ї'.repeat(15)+'x'),31)
assert.equal(utf8Bytes('ї'.repeat(16)),32)
const {parseCatalog,refreshStoreCatalog}=run('store-catalog.ts')
const input={games:[null,[],{id:'sys',kind:'system'},{id:'/wrong'},{id:'valid',name:{en:'Valid',uk:5},version:'0.1.0',
 cover:'games/valid/cover.svg',icon_base64:Buffer.alloc(256).toString('base64'),screenshots:['games/valid/screen.png','https://example.com/image','games/valid/screen.png',4]},
 {id:'broken',version:'8.1.2555',icon_base64:'?',cover:'https://example.com/image',source_url:'javascript:alert(1)'},{id:'valid'}]}
const games=parseCatalog(input)
assert.equal(games.size,2)
assert.equal(games.get('valid').name.en,'Valid')
assert.equal(games.get('valid').versionCode,256)
assert.equal(games.get('valid').screenshots.length,1)
assert.ok(games.get('valid').icon_base64)
for(const field of ['version','icon_base64','cover','source_url'])assert.equal(games.get('broken')[field],undefined)
assert.throws(()=>parseCatalog({games:{}}))
;(async()=>{
 let reads=0,broken=false
 global.fetch=async (url,options)=>{
  reads++
  assert.equal(options.credentials,'omit')
  assert.equal(options.cache,'no-cache')
  if(url.endsWith('/v1/index.json'))return new Response(null,{status:404})
  assert.match(url,/\/catalog\.json$/)
  return broken?new Response(null,{status:503}):new Response(JSON.stringify(input))
 }
 const first=refreshStoreCatalog(false)
 assert.equal(first,refreshStoreCatalog(true))
 await first
 assert.equal(reads,2)
 await refreshStoreCatalog(false)
 assert.equal(reads,2)
 broken=true
 await refreshStoreCatalog()
 assert.equal(reads,4)
 broken=false
 await refreshStoreCatalog(false)
 assert.equal(reads,6)
 console.log('ok: packed versions, UTF-8 bytes, catalog parsing, in-flight dedupe, freshness and offline retry')
})().catch(error=>{console.error(error);process.exitCode=1})
