import {useState} from 'react'
import {iconPaths} from './store-media'

// Optional 16x16 RGB332 catalog icon.
export function GameIcon({icon}:{icon?:string}){
 const pixels=iconPaths(icon)
 return pixels?<svg className="game-icon" aria-hidden="true" viewBox="0 0 16 16" width={16} height={16} shapeRendering="crispEdges">
  {pixels.map(({fill,d})=><path key={fill} fill={fill} d={d}/>)}
 </svg>:null
}

// Decorative pixel art. Game screenshots, when published, appear separately.
export function Cover({src}:{src?:string}){
 const [failed,setFailed]=useState(false)
 if(src&&!failed)return <img className="cover" src={src} alt="" onError={()=>setFailed(true)}/>
 const n=(count:number)=>Array.from({length:count},(_,i)=>i)
 return <svg className="cover" aria-hidden="true" viewBox="0 0 160 80" preserveAspectRatio="xMidYMid slice" shapeRendering="crispEdges">
  <rect width="160" height="80" fill="#483477"/>
  {['#77529a','#b96298','#f58280','#ffad73','#ffda86'].map((fill,i)=>
   <rect key={fill} y={14+i*9} width="160" height="10" fill={fill}/>)}
  <circle cx="105" cy="36" r="18" fill="#fff3ac"/>
  <path fill="#feaa76" d="M66 33h31v2H66zM118 39h30v2h-30zM80 44h53v2H80z"/>
  {n(35).map(i=><rect key={i} x={i*37%160} y={i*17%23} width="1" height="1" fill="#ffeac5"/>)}
  {['#b06085','#613e79','#342859'].map((fill,i)=><g key={fill} fill={fill}>
   {n(80).map(x=><rect key={x} x={2*x} y={Math.floor(43+9*i+8*Math.sin(x*.18+i*4)+3*Math.cos(.48*x+i))} width="2" height="52"/>)}
  </g>)}
  <path fill="#161834" d="M0 64h35v-4h34v9h34v-6h13v-4h44v21H0z"/>
  {[4,17,28,49,60,125,133,144,153].map((x,i)=><path key={x} fill="#161834" transform={'translate('+x+' 67) scale('+(1+i%3*.45)+')'} d="M-1 0v-5h-5l4-6h-3l4-6h-2l3-7 3 7H1l4 6H2l4 6H1v5z"/>)}
  <path fill="#171530" d="M102 63v-6h2v-5h-1v-5h2v-2h6v2h2v5h-2v5h2v6h-4v-3h-3v3z"/>
  <path fill="#ffb16d" d="M104 48h4v3h-4z"/>
  <path fill="#e54857" d="M103 52h10v-2h6v-2h4v3h-3v2h-5v2h-4v4h-7z"/>
 </svg>
}
