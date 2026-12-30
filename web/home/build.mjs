import {cp, mkdir, readFile, writeFile} from 'node:fs/promises'
import path from 'node:path'
import {fileURLToPath} from 'node:url'

const source = path.dirname(fileURLToPath(import.meta.url))
const dist = path.resolve(source, '../dist/home')
const entities = {'&':'&amp;', '<':'&lt;', '>':'&gt;', '"':'&quot;', "'":'&#39;'}
await mkdir(dist, {recursive:true})
const home = JSON.parse(await readFile(path.join(source, 'copy.json'), 'utf8'))
const studio = JSON.parse(await readFile(path.join(source, 'studio.json'), 'utf8'))
const flash = JSON.parse(await readFile(path.join(source, 'flash.json'), 'utf8'))
const pages = [
  {file:'flash.html', output:'flash-', copy:{en:{...home.en, ...flash.en}, uk:{...home.uk, ...flash.uk}}},
  {file:'home.html', output:'', copy:home},
  // The Studio page shares the header and footer words of the home page.
  {file:'studio.html', output:'studio-', copy:{en:{...home.en, ...studio.en}, uk:{...home.uk, ...studio.uk}}},
]
for (const {file, output, copy} of pages) for (const locale of ['en', 'uk']) {
  const page = (await readFile(path.join(source, file), 'utf8')).replace(/{{([a-zA-Z0-9]+)}}/g, (_, key) => {
    const value = copy[locale][key]
    if (typeof value !== 'string') throw Error('Missing copy: ' + file + ' ' + locale + '.' + key)
    return value.replace(/[&<>"']/g, char => entities[char])
  })
  if (page.includes('{{')) throw Error('Unresolved token in ' + file + ' for ' + locale)
  await writeFile(path.join(dist, output + locale + '.html'), page)
}
await cp(path.join(source, 'home.css'), path.join(dist, 'home.css'))
await cp(path.join(source, 'assets'), path.join(dist, 'assets'), {recursive:true})
