import {useEffect,useId,useLayoutEffect,useRef,useState,type CSSProperties,type KeyboardEvent} from 'react'
import {createPortal} from 'react-dom'
import {language} from './language'

type Option={value:string; label:string; lang?:string}
type Props={
 label:string; value:string; options:Option[]; onChange:(value:string)=>void
 id?:string; disabled?:boolean; required?:boolean; className?:string; align?:'start'|'end'
}

export function Dropdown({label,value,options,onChange,disabled,required,className='',align='start',id:triggerId}:Props){
 const id=useId()
 const trigger=useRef<HTMLButtonElement>(null)
 const menu=useRef<HTMLDivElement>(null)
 const [active,setActive]=useState<number>()
 const [position,setPosition]=useState<CSSProperties>({})
 const typed=useRef({key:'',at:0})
 const found=options.findIndex(o=>o.value===value)
 const selected=Math.max(0,found)
 const inactive=disabled||!options.length
 const open=active!==undefined&&!inactive
 const index=Math.min(active??selected,Math.max(0,options.length-1))
 const optionId=(i:number)=>id+'-option-'+i
 const close=()=>{setActive(undefined);typed.current={key:'',at:0}}
 const choose=(i:number)=>{
  const next=options[i]
  close()
  trigger.current?.focus({preventScroll:true})
  if(next&&next.value!==value)onChange(next.value)
 }

 useEffect(()=>{
  if(inactive)setActive(undefined)
 },[inactive])

 useLayoutEffect(()=>{
  if(!open)return
  const place=(event?:Event)=>{
   if(!trigger.current||!menu.current||event?.target===menu.current)return
   const rect=trigger.current.getBoundingClientRect()
   const v=window.visualViewport
   const top=v?.offsetTop??0,left=v?.offsetLeft??0
   const width=v?.width??document.documentElement.clientWidth,height=v?.height??window.innerHeight
   const gap=6,edge=8
   if(rect.bottom<top||rect.top>top+height){setActive(undefined);return}
   const below=top+height-rect.bottom-gap-edge,above=rect.top-top-gap-edge
   const up=below<Math.min(menu.current.scrollHeight,220)&&above>below
   const w=Math.min(Math.max(rect.width,210),width-2*edge)
   const x=Math.max(left+edge,Math.min(align==='end'?rect.right-w:rect.left,left+width-w-edge))
   const maxHeight=Math.max(0,Math.min(288,up?above:below))
   setPosition({left:x,width:w,maxHeight,
    ...(up?{top:Math.max(top+edge,rect.top-gap-Math.min(maxHeight,menu.current.scrollHeight+2))}:{top:rect.bottom+gap})})
  }
  const outside=(e:PointerEvent)=>{
   if(!trigger.current?.contains(e.target as Node)&&!menu.current?.contains(e.target as Node))close()
  }
  place()
  window.addEventListener('resize',place)
  window.addEventListener('scroll',place,true)
  window.visualViewport?.addEventListener('resize',place)
  window.visualViewport?.addEventListener('scroll',place)
  document.addEventListener('pointerdown',outside,true)
  return ()=>{
   window.removeEventListener('resize',place)
   window.removeEventListener('scroll',place,true)
   window.visualViewport?.removeEventListener('resize',place)
   window.visualViewport?.removeEventListener('scroll',place)
   document.removeEventListener('pointerdown',outside,true)
  }
 },[open,align,options.length])

 useLayoutEffect(()=>{
  if(!open||!menu.current)return
  const el=document.getElementById(optionId(index))
  if(!el)return
  const start=el.offsetTop,end=start+el.offsetHeight
  const parent=menu.current
  if(start<parent.scrollTop)parent.scrollTop=start
  else if(end>parent.scrollTop+parent.clientHeight)parent.scrollTop=end-parent.clientHeight
 },[open,index,position.maxHeight])

 function onKey(e:KeyboardEvent<HTMLButtonElement>){
  if(e.key==='Escape'&&open){e.preventDefault();e.stopPropagation();close();return}
  if(e.key==='Tab'){close();return}
  if(e.altKey||e.ctrlKey||e.metaKey)return
  if(e.key==='Enter'||e.key===' '){
   e.preventDefault()
   if(open)choose(index)
   else setActive(selected)
   return
  }
  if(e.key==='ArrowDown'||e.key==='ArrowUp'){
   e.preventDefault()
   setActive(open?Math.max(0,Math.min(options.length-1,index+(e.key==='ArrowDown'?1:-1))):selected)
   return
  }
  if(e.key==='Home'||e.key==='End'){
   e.preventDefault();setActive(e.key==='Home'?0:options.length-1);return
  }
  if(e.key.length!==1)return
  const now=Date.now(),letter=e.key.toLocaleLowerCase(language)
  const prev=now-typed.current.at<600?typed.current.key:''
  const repeat=prev.length>0&&[...prev].every(c=>c===letter)
  const key=repeat?letter:prev+letter
  typed.current={key,at:now}
  for(let n=0;n<options.length;n++){
   const i=(index+(prev&&!repeat?0:1)+n)%options.length
   if(options[i].label.toLocaleLowerCase(options[i].lang||language).startsWith(key)){
    e.preventDefault();setActive(i);break
   }
  }
 }

 return <>
  <button id={triggerId} ref={trigger} type="button" className={`arc-dropdown ${className}`} role="combobox"
   aria-label={label} aria-required={required||undefined} aria-haspopup="listbox" aria-expanded={open} aria-controls={open?id:undefined}
   aria-activedescendant={open?optionId(index):undefined}
   disabled={inactive} onBlur={close} onClick={()=>open?close():setActive(selected)} onKeyDown={onKey}>
   <span lang={options[found]?.lang}>{options[found]?.label??label}</span>
   <svg aria-hidden="true" viewBox="0 0 20 20"><path d="m5 8 5 5 5-5"/></svg>
  </button>
  {open&&createPortal(<div ref={menu} className="arc-dropdown-menu" id={id} role="listbox" aria-label={label} style={position}>
   {options.map((o,i)=><div id={optionId(i)} key={o.value} role="option" aria-selected={o.value===value}
    className="arc-dropdown-option" data-active={index===i} lang={o.lang}
    onMouseDown={e=>e.preventDefault()} onClick={()=>choose(i)} onMouseMove={()=>setActive(i)}>
    <span>{o.label}</span>
    {o.value===value&&<svg aria-hidden="true" viewBox="0 0 20 20"><path d="m4 10 4 4 8-8"/></svg>}
   </div>)}
  </div>,trigger.current?.closest('dialog[open]')??document.body)}
 </>
}
