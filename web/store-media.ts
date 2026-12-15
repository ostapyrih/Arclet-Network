export const storeBase='https://ostapyrih.github.io/Arclet-Store/'

const iconCache=new Map<string,string|null>()

// Decode the catalog's optional 16x16 RGB332 base64 icon into a scalable image.
export function iconURL(base64?:string){
 if(!base64)return undefined
 const cached=iconCache.get(base64)
 if(cached!==undefined)return cached??undefined
 let url:string|undefined
 try{
  const raw=atob(base64)
  if(raw.length!==256)throw Error('invalid icon length')
  const canvas=document.createElement('canvas')
  canvas.width=16; canvas.height=16
  const context=canvas.getContext('2d')
  if(!context)throw Error('canvas unavailable')
  const pixels=context.createImageData(16,16)
  for(let i=0;i<256;i++){
   const value=raw.charCodeAt(i)
   pixels.data[i*4]=value&0xe0
   pixels.data[i*4+1]=(value&0x1c)<<3
   pixels.data[i*4+2]=(value&3)<<6
   pixels.data[i*4+3]=255
  }
  context.putImageData(pixels,0,0)
  url=canvas.toDataURL('image/png')
 }catch{
  url=undefined
 }
 iconCache.set(base64,url??null)
 return url
}

export function mediaURL(path?:string){
 if(!path)return undefined
 try{
  const url=new URL(path,storeBase)
  if(url.href.startsWith(storeBase))return url.href
 }catch{
  // Ignore malformed catalog paths.
 }
}

export function screenshotURLs(paths?:string[]){
 return Array.from(new Set(paths?.map(mediaURL).filter((url):url is string=>!!url))).slice(0,6)
}
