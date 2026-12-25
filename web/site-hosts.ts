// On arcletos.com every section has a host of its own and a short address:
// /developer/games/x/ is developer.arcletos.com/games/x/. Everywhere else
// (arclet.ostapyrih.com, a local server) one host serves all of them. The code
// names pages by the long path; server/site_hosts.go has the same table.
const mainHost='arcletos.com'
const sections=['store','admin','id','developer']
const section=location.hostname.endsWith('.'+mainHost)?location.hostname.slice(0,-mainHost.length-1):''
export const splitSite=location.hostname===mainHost||sections.includes(section)

// The sections share the main host's API and so its sign-in.
export const apiOrigin=splitSite&&section?'https://'+mainHost:''

// The long path of an address on this host.
export function pagePath(pathname=location.pathname){
  if(!splitSite||!section||section==='id'&&/^\/(profile|social)\/$/.test(pathname))return pathname
  return '/'+section+pathname
}

// The link to a page named by its long path, which may have a query and fragment.
export function pageURL(path:string){
  if(!splitSite)return path
  const [,name,rest]=path.match(/^\/([a-z]+)(\/.*)$/)??[]
  const own=name==='profile'||name==='social'
  const target=own?'id':sections.includes(name)?name:''
  const short=target&&!own?rest:path
  return target===section?short:'https://'+(target&&target+'.')+mainHost+short
}
