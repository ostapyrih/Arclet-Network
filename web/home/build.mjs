import {cp, mkdir, readFile, writeFile} from 'node:fs/promises'
import path from 'node:path'
import {fileURLToPath} from 'node:url'

const source = path.dirname(fileURLToPath(import.meta.url))
const dist = path.resolve(source, '../dist/home')
const template = await readFile(path.join(source, 'home.html'), 'utf8')
const copy = JSON.parse(await readFile(path.join(source, 'copy.json'), 'utf8'))
const entities = {'&':'&amp;', '<':'&lt;', '>':'&gt;', '"':'&quot;', "'":'&#39;'}
await mkdir(dist, {recursive:true})
for (const locale of ['en', 'uk']) {
  const page = template.replace(/{{([a-zA-Z0-9]+)}}/g, (_, key) => {
    const value = copy[locale][key]
    if (typeof value !== 'string') throw Error('Missing landing copy: ' + locale + '.' + key)
    return value.replace(/[&<>"']/g, char => entities[char])
  })
  if (page.includes('{{')) throw Error('Unresolved landing template token for ' + locale)
  await writeFile(path.join(dist, locale + '.html'), page)
}
await cp(path.join(source, 'home.css'), path.join(dist, 'home.css'))
await cp(path.join(source, 'assets'), path.join(dist, 'assets'), {recursive:true})
