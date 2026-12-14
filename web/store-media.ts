export const storeBase='https://ostapyrih.github.io/Arclet-Store/'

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
