export const homePath='/'
export const storePath='/store/'
export const landingAnchors=new Set(['boards','developers','about','content'])

const gameID=/^[a-z0-9][a-z0-9_-]{0,26}$/
const validGame=(id:string|null)=>!!id&&gameID.test(id)

export function storeGamePath(id?:string) {
  return id&&validGame(id)?storePath+'#'+encodeURIComponent(id):storePath
}

export function storeInstallSignInPath(id:string) {
  return validGame(id)?'/id/?game='+encodeURIComponent(id):'/id/'
}

export function storeInstallReturn(pathname:string,search:string) {
  if(pathname!=='/id/')return undefined
  const id=new URLSearchParams(search).get('game')
  return id&&validGame(id)?id:undefined
}

// Browsers never send fragments to Go. Decode exactly once so old encoded
// links still match the catalog, without turning an arbitrary anchor into
// a URL or accepting a caller-supplied return destination.
export function storeFragmentID(hash:string) {
  if(!hash.startsWith('#'))return undefined
  try {
    const id=decodeURIComponent(hash.slice(1))
    return validGame(id)?id:undefined
  } catch {
    return undefined
  }
}

export function legacyStoreCandidate(hash:string,search:string) {
  const fragment=hash?storeFragmentID(hash):new URLSearchParams(search).get('game')
  return fragment&&validGame(fragment)&&!landingAnchors.has(fragment)?fragment:undefined
}
