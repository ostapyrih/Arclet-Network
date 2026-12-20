import {inspectJarMedia} from './java-import-archive'

export const javaInputLimit=16*1024*1024
export const javaPackageLimit=4*1024*1024+4096

type ImportSource={
 kind:'jar'|'j2p'
 label:string
 extension:string
 packageLimit:number
 detect:(file:File,header:Uint8Array)=>Promise<ImportPreview|undefined>
 prepare:(file:File,screen:string)=>Promise<Blob>
}
type ImportPreview={title?:string;icons?:()=>AsyncIterable<Blob>}
const javaConverter='/id/java/prepare.js'

// This is a source detector, not a trust decision. The server validates the
// resulting package independently and decides which runtime belongs to it.
const importSources:ImportSource[]=[
 {
  kind:'j2p',label:'J2P',extension:'j2p',packageLimit:javaPackageLimit,
  async detect(_file,header){
   if(header.length===64&&String.fromCharCode(...header.slice(0,4))==='J2PK'){
    return {title:new TextDecoder().decode(header.slice(32)).split('\x00',1)[0].trim()}
   }
  },
  async prepare(file){return file}
 },
 {
  kind:'jar',label:'JAR',extension:'j2p',packageLimit:javaPackageLimit,
  async detect(file,header){
   if(header.length>=4&&header[0]===0x50&&header[1]===0x4b&&header[2]===3&&header[3]===4)return inspectJarMedia(file)
  },
  async prepare(file,screen){return (await import(javaConverter)).prepareJar(file,screen)}
 }
]

export async function inspectImportSource(file:File){
 const header=new Uint8Array(await file.slice(0,64).arrayBuffer())
 for(const source of importSources){
  const preview=await source.detect(file,header)
  if(preview)return {file,source,preview}
 }
}
