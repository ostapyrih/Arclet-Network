import {useLayoutEffect,useRef,type KeyboardEventHandler,type ReactNode} from 'react'

type Props={
 open:boolean; className:string; labelledBy?:string; label?:string
 opener?:HTMLElement|null; blockDismiss?:boolean; dismissBackdrop?:boolean
 onDismiss:()=>void; onKeyDown?:KeyboardEventHandler<HTMLDialogElement>
 children:(close:()=>void)=>ReactNode
}

export function ModalFrame({open,className,labelledBy,label,opener,blockDismiss,dismissBackdrop,onDismiss,onKeyDown,children}:Props){
 const node=useRef<HTMLDialogElement>(null)
 const returnFocus=useRef<HTMLElement|null>(null)
 const fromBackdrop=useRef(false)
 const restore=()=>{
  const element=returnFocus.current
  returnFocus.current=null
  if(element?.isConnected)element.focus({preventScroll:true})
 }
 useLayoutEffect(()=>{
  const dialog=node.current
  if(!dialog)return
  if(!open){
   if(dialog.open)dialog.close()
   return
  }
  if(dialog.open)return
  returnFocus.current=opener??(document.activeElement instanceof HTMLElement?document.activeElement:null)
  dialog.showModal()
  dialog.querySelector<HTMLElement>('[data-dialog-focus]')?.focus()
 },[open,opener])
 useLayoutEffect(()=>{
  const dialog=node.current
  return ()=>{
   if(dialog?.open)dialog.close()
   restore()
  }
 },[])
 const close=()=>{if(!blockDismiss&&node.current?.open)node.current.close()}
 return <dialog ref={node} className={className} aria-labelledby={labelledBy} aria-label={label}
  onKeyDown={onKeyDown}
  onCancel={e=>{if(blockDismiss)e.preventDefault()}}
  onClose={()=>{
   if(node.current?.open)return
   fromBackdrop.current=false
   restore()
   onDismiss()
  }}
  onPointerDown={dismissBackdrop?e=>{fromBackdrop.current=e.target===e.currentTarget}:undefined}
  onClick={dismissBackdrop?e=>{if(e.target===e.currentTarget&&fromBackdrop.current)close()}:undefined}>
  {children(close)}
 </dialog>
}
