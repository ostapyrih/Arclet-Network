import type {ReactNode} from 'react'

type AsyncStateProps={
 kind:'loading'|'empty'|'error'; children:ReactNode; className?:string
 as?:'p'|'div'|'section'; retry?:{label:string; onClick:()=>void; className?:string}
}

export function AsyncState({kind,children,className,as:Tag='p',retry}:AsyncStateProps){
 const status=kind==='error'?'alert':'status'
 // Keep interactive controls out of the announcement where a panel is used.
 return <Tag className={className} role={retry?undefined:status}>
  {retry?<><span role={status}>{children}</span>{' '}<button type="button" className={retry.className} onClick={retry.onClick}>{retry.label}</button></>:children}
 </Tag>
}
