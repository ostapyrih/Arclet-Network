import {useEffect,useRef} from 'react'
import {t} from './language'

export const hasPixelAvatar=(code?:string)=>!!code&&/^(?:[0-5]|[a-f0-9]{144})$/i.test(code)
export const avatarPalette=['#000000','#1d2b53','#7e2553','#008751','#ab5236','#5f574f','#c2c3c7','#fff1e8','#ff004d','#ffa300','#ffec27','#00e436','#29adff','#83769c','#ff77a8','#ffccaa']
export function PixelAvatar({code,decorative=false}:{code:string;decorative?:boolean}){
 const ref=useRef<HTMLCanvasElement>(null)
 useEffect(()=>{
  const ctx=ref.current?.getContext('2d')
  if(!ctx)return
  const custom=/^[a-f0-9]{144}$/i.test(code)
  const seed=/^[0-5]$/.test(code)?Number(code):0
  for(let i=0;i<144;i++){
   const x=i%12,y=Math.floor(i/12)
   const bit=((Math.min(x,11-x)+1)*13+(y+1)*7+seed*3)%11
   const color=custom?parseInt(code[i],16):x>0&&x<11&&y>0&&y<11&&bit<6?8+seed:1
   ctx.fillStyle=avatarPalette[color];ctx.fillRect(x,y,1,1)
  }
 },[code])
 return <canvas aria-hidden={decorative||undefined} aria-label={decorative?undefined:t('Avatar','Аватар')} width="12" height="12" ref={ref}/>
}
