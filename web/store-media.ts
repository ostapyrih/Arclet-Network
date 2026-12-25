import {apiURL} from './api'

export const storeBase='https://ostapyrih.github.io/Arclet-Store/'

type IconPath={fill:string,d:string}
const iconCache=new Map<string,IconPath[]>()

// Paint the catalog's RGB332 pixels in inline SVG. No data: image URL,
// so production can keep its existing image Content Security Policy.
export function iconPaths(base64?:string){
 if(!base64||base64.length<342||base64.length>344)return undefined
 const cached=iconCache.get(base64)
 if(cached)return cached
 try{
  const raw=atob(base64)
  if(raw.length!==256)return undefined
  const paths=new Map<number,string>()
  for(let i=0;i<256;i++){
   const value=raw.charCodeAt(i)
   paths.set(value,(paths.get(value)??'')+`M${i%16} ${i>>4}h1v1h-1z`)
  }
  const pixels=Array.from(paths,([value,d])=>({
   fill:`rgb(${value&0xe0} ${(value&0x1c)<<3} ${(value&3)<<6})`,d
  }))
  if(iconCache.size>=128)iconCache.clear()
  iconCache.set(base64,pixels)
  return pixels
 }catch{
  return undefined
 }
}

export function mediaURL(path?:string){
 if(!path)return undefined
 try{
  const url=new URL(path,storeBase)
  // The server's own copy of the Store has the same paths.
  if(url.href.startsWith(storeBase))return apiURL('/store/files/'+url.href.slice(storeBase.length))
 }catch{
  // Ignore malformed catalog paths.
 }
}

export function screenshotURLs(paths?:string[]){
 return Array.from(new Set(paths?.map(mediaURL).filter((url):url is string=>!!url))).slice(0,6)
}
