import {useEffect,useRef,useState} from 'react'
import {GameIcon} from './cover'
import {iconPaths} from './store-media'
import {language,t} from './language'

export const mediaAccept='image/png,image/jpeg'
const badImage=t('Choose a valid PNG or JPEG up to 5 MiB and 4,096 pixels per side.','Виберіть дійсний PNG або JPEG до 5 МіБ і 4096 пікселів на бік.')
const jpegFrames=new Set([0xc0,0xc1,0xc2,0xc3,0xc5,0xc6,0xc7,0xc9,0xca,0xcb,0xcd,0xce,0xcf])

function rasterInfo(bytes:Uint8Array){
 const view=new DataView(bytes.buffer,bytes.byteOffset,bytes.byteLength)
 if(bytes.length>=24&&view.getUint32(0)===0x89504e47&&view.getUint32(4)===0x0d0a1a0a&&
  view.getUint32(8)===13&&view.getUint32(12)===0x49484452)
  return {type:'image/png',width:view.getUint32(16),height:view.getUint32(20)}
 if(bytes[0]!==0xff||bytes[1]!==0xd8)return
 for(let offset=2;offset+4<=bytes.length;){
  if(bytes[offset++]!==0xff)return
  while(bytes[offset]===0xff)offset++
  const marker=bytes[offset++]
  if(marker===0xda||marker===0xd9||offset+2>bytes.length)return
  if(marker===0x01||(marker>=0xd0&&marker<=0xd7))continue
  const length=view.getUint16(offset)
  if(length<2||offset+length>bytes.length)return
  if(jpegFrames.has(marker)&&length>=8)
   return {type:'image/jpeg',width:view.getUint16(offset+5),height:view.getUint16(offset+3)}
  offset+=length
 }
}

async function decode(blob:Blob){
 if(!blob.size||blob.size>5*1024*1024)throw Error(badImage)
 const bytes=new Uint8Array(await blob.arrayBuffer())
 const info=rasterInfo(bytes)
 if(!info||!info.width||!info.height||info.width>4096||info.height>4096||info.width*info.height>8*1024*1024)throw Error(badImage)
 try{return await createImageBitmap(new Blob([bytes],{type:info.type}))}
 catch{throw Error(badImage)}
}

function canvas(width:number,height:number){
 const node=document.createElement('canvas')
 node.width=width;node.height=height
 const ctx=node.getContext('2d',{alpha:false})
 if(!ctx)throw Error(badImage)
 return {node,ctx}
}

export async function importGameIcon(blob:Blob){
 const image=await decode(blob)
 try{
  const {ctx}=canvas(16,16)
  ctx.fillStyle='#000';ctx.fillRect(0,0,16,16)
  ctx.imageSmoothingQuality='high'
  const scale=16/Math.max(image.width,image.height), width=image.width*scale,height=image.height*scale
  ctx.drawImage(image,(16-width)/2,(16-height)/2,width,height)
  const pixels=ctx.getImageData(0,0,16,16).data, rgb=new Uint8Array(256)
  for(let i=0;i<256;i++)rgb[i]=(pixels[4*i]&224)|((pixels[4*i+1]&224)>>3)|(pixels[4*i+2]>>6)
  return rgb
 }finally{image.close()}
}

export async function importGameCover(blob:Blob){
 const image=await decode(blob)
 try{
  const scale=Math.min(1,512/Math.max(image.width,image.height))
  const width=Math.max(1,Math.round(image.width*scale)),height=Math.max(1,Math.round(image.height*scale))
  const {node,ctx}=canvas(width,height)
  ctx.fillStyle='#141b24';ctx.fillRect(0,0,width,height)
  ctx.imageSmoothingQuality='high'
  ctx.drawImage(image,0,0,width,height)
  for(const quality of [.84,.65,.45]){
   const file=await new Promise<Blob|null>(resolve=>node.toBlob(resolve,'image/jpeg',quality))
   if(file?.type==='image/jpeg'&&file.size<=256*1024)return {file,canvas:node}
  }
  throw Error(t('Could not compress the cover. Choose a smaller image.','Не вдалося стиснути обкладинку. Виберіть менше зображення.'))
 }finally{image.close()}
}

export type ImportedCover=Awaited<ReturnType<typeof importGameCover>>
export const encodedIcon=(value:Uint8Array)=>btoa(String.fromCharCode(...value))
const initials=(title:string)=>Array.from(title.trim()).slice(0,2).join('').toLocaleUpperCase(language)

// Same luma stretch as the Mono launcher. A flat icon falls back to initials.
function MonoIcon({value,title}:{value?:Uint8Array;title:string}){
 const levels=value&&Array.from(value,px=>{
  const r=((px>>5)&7)*255/7|0,g=((px>>2)&7)*255/7|0,b=(px&3)*85
  return (77*r+150*g+29*b)>>8
 })
 if(!levels)return initials(title)
 const lo=Math.min(...levels),hi=Math.max(...levels)
 if(lo===hi)return initials(title)
 const level=lo+((hi-lo)>>2)
 const path=levels.map((x,i)=>x>level?`M${i%16} ${i>>4}h1v1h-1z`:'').join('')
 return <svg viewBox="0 0 16 16" aria-hidden="true" fill="#fff" shapeRendering="crispEdges"><path d={path}/></svg>
}

export function JavaIconPreview({value,title}:{value?:Uint8Array;title:string}){
 return <div className="java-icon-previews">
  <div><span className="java-art-tile" aria-hidden="true">{value?<GameIcon icon={encodedIcon(value)}/>:initials(title)}</span>{t('Color','Колір')}</div>
  <div><span className="java-art-tile mono" aria-hidden="true"><MonoIcon value={value} title={title}/></span>{t('Mono','Моно')}</div>
 </div>
}

export function JavaArtwork({title,icon,cover,url}:{title:string;icon?:string;cover?:ImportedCover;url?:string}){
 const ref=useRef<HTMLCanvasElement>(null)
 const [failed,fail]=useState(false)
 useEffect(()=>{
  if(cover)ref.current?.getContext('2d')?.drawImage(cover.canvas,0,0)
 },[cover])
 return <div className="java-artwork" aria-hidden="true">
  {cover?<canvas ref={ref} width={cover.canvas.width} height={cover.canvas.height}/>:
   url&&!failed?<img src={url} alt="" decoding="async" loading="lazy" onError={()=>fail(true)}/>:
   <><span className="java-art-tile">{iconPaths(icon)?<GameIcon icon={icon}/>:initials(title)}</span><strong>{title}</strong></>}
 </div>
}
