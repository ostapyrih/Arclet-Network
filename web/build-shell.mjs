import {createHash} from 'node:crypto'
import {readFileSync, writeFileSync} from 'node:fs'

// The HTML is always served afresh. Version its assets so the CDN cannot
// serve a previous bundle (or a cached 404 during a container restart).
let html = readFileSync(new URL('./index.html', import.meta.url), 'utf8')
for (const name of ['app.js', 'app.css']){
  const asset = new URL('./dist/'+name, import.meta.url)
  const version = createHash('sha256').update(readFileSync(asset)).digest('hex').slice(0,16)
  const reference = '/id/'+name+'"'
  if (!html.includes(reference)) throw new Error('Missing Arclet shell asset: '+name)
  html = html.replace(reference, '/id/'+name+'?v='+version+'"')
}
writeFileSync(new URL('./dist/index.html', import.meta.url), html)
