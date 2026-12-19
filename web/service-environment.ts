import {useLayoutEffect,useRef} from 'react'

export type ServiceRealm='development'|'testers'|'production'
export const serviceRealms:readonly ServiceRealm[]=['development','testers','production']
export const isServiceRealm=(v:unknown):v is ServiceRealm=>serviceRealms.some(realm=>realm===v)
export const realmLabel=(realm:ServiceRealm)=>realm==='development'?'Development':realm==='testers'?'Testers':'Production (Store)'

// Mutations remain bound to the scope captured when submitted; unmount also
// cancels the client request, if it has not already reached the server.
export function useServiceSignal(){
  const controller=useRef<AbortController|null>(null)
  useLayoutEffect(()=>{
    const next=new AbortController()
    controller.current=next
    return ()=>{next.abort();controller.current=null}
  },[])
  return ()=>controller.current?.signal??AbortSignal.abort()
}

export const isBuildDigest=(v:unknown):v is string=>typeof v==='string'&&/^[a-f0-9]{128}$/.test(v)
