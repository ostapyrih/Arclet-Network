// Pick only resources explicitly named by the MIDlet that Arclet runs (MIDlet-1).
// Identify a MIDlet archive and preview its optional media. The converter still
// validates the archive/classes. This reader never writes files or resolves URLs.
const manifestPath='META-INF/MANIFEST.MF'
const text=new TextDecoder('utf-8',{fatal:true})
const manifestLimit=32*1024
const autoIconLimit=1024*1024
type ZipEntry={flags:number;method:number;compressed:number;size:number;offset:number}

function centralDirectory(data:ArrayBuffer){
 const view=new DataView(data)
 let end=-1
 for(let at=data.byteLength-22;at>=Math.max(0,data.byteLength-65557);at--){
  if(view.getUint32(at,true)===0x06054b50&&at+22+view.getUint16(at+20,true)===data.byteLength){
   end=at;break
  }
 }
 if(end<0||view.getUint16(end+4,true)!==0||view.getUint16(end+6,true)!==0)return
 const count=view.getUint16(end+10,true)
 const offset=view.getUint32(end+16,true)
 const size=view.getUint32(end+12,true)
 if(count>4096||count!==view.getUint16(end+8,true)||size>4*1024*1024||offset+size>end)return
 let pos=offset
 const files=new Map<string,ZipEntry|null>()
 for(let i=0;i<count;i++){
  if(pos+46>offset+size||view.getUint32(pos,true)!==0x02014b50)return
  const nameLength=view.getUint16(pos+28,true)
  const next=pos+46+nameLength+view.getUint16(pos+30,true)+view.getUint16(pos+32,true)
  if(next>offset+size)return
  if(nameLength>0&&nameLength<=1024&&view.getUint16(pos+34,true)===0){
   let name=''
   try{name=text.decode(new Uint8Array(data,pos+46,nameLength))}catch{}
   if(name)files.set(name,files.has(name)?null:{
    flags:view.getUint16(pos+8,true),method:view.getUint16(pos+10,true),
    compressed:view.getUint32(pos+20,true),size:view.getUint32(pos+24,true),offset:view.getUint32(pos+42,true)
   })
  }
  pos=next
 }
 async function read(name:string,limit:number){
  const entry=files.get(name)
  if(!entry||!entry.size||entry.size>limit||entry.compressed>limit+65536||(entry.flags&1))return
  const at=entry.offset
  if(at+30>offset||view.getUint32(at,true)!==0x04034b50||
   view.getUint16(at+6,true)!==entry.flags||view.getUint16(at+8,true)!==entry.method)return
  const nameLength=view.getUint16(at+26,true)
  const start=at+30+nameLength+view.getUint16(at+28,true)
  if(start+entry.compressed>offset||text.decode(new Uint8Array(data,at+30,nameLength))!==name)return
  const packed=new Uint8Array(data,start,entry.compressed)
  if(entry.method===0)return entry.compressed===entry.size?packed.slice():undefined
  if(entry.method!==8||typeof DecompressionStream==='undefined')return
  const stream=new Blob([packed]).stream().pipeThrough(new DecompressionStream('deflate-raw'))
  const reader=stream.getReader(), out=new Uint8Array(entry.size)
  let written=0
  try{
   for(let result=await reader.read();!result.done;result=await reader.read()){
    if(written+result.value.length>out.length)return
    out.set(result.value,written);written+=result.value.length
   }
   if(written===out.length)return out
  }finally{await reader.cancel().catch(()=>{})}
 }
 return read
}

function manifestFields(value:string){
 const fields=new Map<string,string>()
 let key='', current=''
 const save=()=>{
  if(key&&!fields.has(key))fields.set(key,current.trim())
 }
 for(const line of value.split(/\r\n|\n|\r/)){
  if(!line){if(fields.size||key)break;continue}
  if(line.startsWith(' ')){if(key)current+=line.slice(1);continue}
  save()
  const colon=line.indexOf(':')
  key=colon>0?line.slice(0,colon).toLowerCase():''
  current=colon>0?line.slice(colon+1):''
 }
 save()
 return fields
}

function resource(value:string|undefined){
 if(!value)return
 const name=value.trim().replace(/^\//,'')
 if(!name||name.length>1024||/[\\:\x00-\x1f\x7f]/.test(name)||
  name.split('/').some(part=>!part||part==='.'||part==='..'))return
 return name
}

export async function inspectJarMedia(file:File){
 if(file.size>16*1024*1024)return
 const read=centralDirectory(await file.arrayBuffer())
 if(!read)return
 const manifest=await read(manifestPath,manifestLimit)
 if(!manifest)return
 const fields=manifestFields(text.decode(manifest))
 const parts=fields.get('midlet-1')?.split(',')??[]
 if(parts.length<3||!parts[parts.length-1]?.trim())return
 const title=(fields.get('midlet-name')||parts[0]?.trim())?.slice(0,120)
 const candidates=Array.from(new Set([resource(parts.length>=3?parts[1]:undefined),resource(fields.get('midlet-icon'))]))
 return {title,icons:async function*(){
  for(const name of candidates){
   if(!name)continue
   try{
    const bytes=await read(name,autoIconLimit)
    if(bytes)yield new Blob([bytes])
   }catch{}
  }
 }}
}
