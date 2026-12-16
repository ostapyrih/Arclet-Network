import {useEffect,useRef,type ReactNode} from 'react'

// Disclosure, not an ARIA menu: controls retain normal Tab/Shift+Tab behavior.
export function Actions({label,trigger,children}:{label:string,trigger?:ReactNode,children:ReactNode}){
 const ref=useRef<HTMLDetailsElement>(null)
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
   e.currentTarget.open=false;e.currentTarget.querySelector('summary')?.focus()
  }
 }}>
  <summary aria-label={label}>{trigger??'⋯'}</summary>
  <div className="arc-actions-popup" onClick={e=>{
   if((e.target as Element).closest('button:not(.arc-dropdown)')){
    ref.current!.open=false;ref.current!.querySelector('summary')?.focus()
   }
  }}>{children}</div>
 </details>
}
