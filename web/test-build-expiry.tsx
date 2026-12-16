import {useEffect,useState} from 'react'
import type {Build} from './developer-releases'
import {language,t} from './language'

export type TestBuildAccess='published'|'active'|'expired'|'unavailable'

export function testBuildAccess(build:Build,now:number):TestBuildAccess{
 if(build.published)return 'published'
 if(build.test_expired)return 'expired'
 const at=Date.parse(build.test_expires_at??'')
 return !Number.isFinite(at)?'unavailable':at<=now?'expired':'active'
}

export function useTestBuildClock(builds?:Build[]){
 const [now,setNow]=useState(()=>Date.now())
 useEffect(()=>{
  let timer:number|undefined
  function check(){
   window.clearTimeout(timer)
   const current=Date.now()
   setNow(current)
   const next=builds?.reduce((soonest,b)=>{
    const at=Date.parse(b.test_expires_at??'')
    return !b.published&&!b.test_expired&&at>current?Math.min(soonest,at):soonest
   },Infinity)
   // setTimeout cannot hold the full span of a new 28-day signature.
   if(next!==undefined&&Number.isFinite(next))timer=window.setTimeout(check,Math.min(next-current+1,2_000_000_000))
  }
  check()
  document.addEventListener('visibilitychange',check)
  return ()=>{window.clearTimeout(timer);document.removeEventListener('visibilitychange',check)}
 },[builds])
 return now
}

const utc=new Intl.DateTimeFormat(language,{timeZone:'UTC',year:'numeric',month:'short',day:'numeric',hour:'2-digit',minute:'2-digit'})

export function TestBuildDeadline({build,now}:{build:Build;now:number}){
 const access=testBuildAccess(build,now)
 if(access==='published')return null
 const at=Date.parse(build.test_expires_at??'')
 if(access==='unavailable')return <p className="release-info test-build-expiry">
  {t('Test signature unavailable. A newly signed build is needed for testing.','Тестовий підпис недоступний. Для тестування потрібна нова підписана збірка.')}
 </p>
 return <p className="release-info test-build-expiry" data-expired={access==='expired'}>
  <strong>{access==='expired'?t('Test signature expired','Строк дії тестового підпису минув'):t('Test signature valid until','Тестовий підпис дійсний до')}</strong>
  {Number.isFinite(at)&&<> · <time dateTime={build.test_expires_at!}>{utc.format(at)} UTC</time></>}
 </p>
}
