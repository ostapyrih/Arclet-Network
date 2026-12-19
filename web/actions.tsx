import {createContext,useContext,useEffect,useRef,type ReactNode,type RefObject} from 'react'

const ActionsTrigger=createContext<RefObject<HTMLElement|null>|null>(null)

export function ActionButton({children,icon,disabled,danger,onSelect}:{
 children:ReactNode;icon?:ReactNode;disabled?:boolean;danger?:boolean;onSelect:(trigger:HTMLElement|null)=>void
}){
 const trigger=useContext(ActionsTrigger)
 return <button type="button" className={'arc-action'+(danger?' danger':'')} disabled={disabled}
  onClick={()=>onSelect(trigger?.current??null)}>
  {icon&&<span className="arc-action-icon" aria-hidden="true">{icon}</span>}
  <span>{children}</span>
 </button>
}

// Disclosure, not an ARIA menu: controls retain normal Tab/Shift+Tab behavior.
export function Actions({label,trigger,children}:{label:string,trigger?:ReactNode,children:ReactNode}){
 const ref=useRef<HTMLDetailsElement>(null)
 const summary=useRef<HTMLElement>(null)
 useEffect(()=>{
  const el=ref.current!
  const outside=(e:Event)=>{
   if(!el.contains(e.target as Node)&&!(e.target as Element).closest?.('.arc-dropdown-menu'))el.open=false
  }
  const listen=()=>{
   for(const event of ['pointerdown','focusin']){
    if(el.open)document.addEventListener(event,outside)
    else document.removeEventListener(event,outside)
   }
  }
  el.addEventListener('toggle',listen)
  return ()=>{
   el.removeEventListener('toggle',listen)
   document.removeEventListener('pointerdown',outside)
   document.removeEventListener('focusin',outside)
  }
 },[])
 return <details className="arc-actions" ref={ref} onKeyDown={e=>{
  if(e.key==='Escape'&&e.currentTarget.open){
   e.currentTarget.open=false;summary.current?.focus()
  }
 }}>
  <summary ref={summary} aria-label={label}>{trigger??'⋯'}</summary>
  <div className="arc-actions-popup" onClick={e=>{
   if((e.target as Element).closest('button:not(.arc-dropdown)')){
    ref.current!.open=false;summary.current?.focus()
   }
  }}><ActionsTrigger.Provider value={summary}>{children}</ActionsTrigger.Provider></div>
 </details>
}
