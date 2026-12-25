import {apiFetch,apiURL} from './api'
import {useEffect,useState} from 'react'
import {localized,t} from './language'

type Text={en?:string;uk?:string}
type Award={state:'secret'}|{state:'earned'|'locked';code:string;name:Text;description:Text;goal:number;progress:number;has_icon:boolean}
export type Presentation={total:number;earned:number;achievements:Award[];previously_earned?:{title:string;code:string;goal:number}[]}

const endpoint=(game:string)=>'/api/v1/id/game-achievements/'+encodeURIComponent(game)

export function useAchievementPresentation(game:string, open:boolean){
 const [data,setData]=useState<Presentation>()
 const [error,setError]=useState(false)
 useEffect(()=>{
  setData(undefined);setError(false)
  if(!open)return
  const controller=new AbortController()
  apiFetch(endpoint(game),{signal:controller.signal}).then(async response=>{
   if(!response.ok)throw Error()
   const next:Presentation=await response.json()
   if(!Array.isArray(next.achievements)||!(next.total>0))throw Error()
   if(!controller.signal.aborted)setData(next)
  }).catch(()=>{if(!controller.signal.aborted)setError(true)})
  return ()=>controller.abort()
 },[game,open])
 return {data,error}
}

export function PlayerAchievementPresentation({data,game}:{data:Presentation;game:string}){
 return <><ul className="activity-achievement-presentation">{data.achievements.map((a,i)=>a.state==='secret'?
  <li key={'secret-'+i}><span>◈ {t('Secret achievement','Секретне досягнення')}</span></li>:
  <li key={a.code} data-state={a.state}><div>
    {a.has_icon&&<img src={apiURL(endpoint(game))+'/'+encodeURIComponent(a.code)+'/icon'} alt="" loading="lazy"/>}
    <span>{localized(a.name)}{localized(a.description)&&<small>{localized(a.description)}</small>}</span>
   </div><small>{a.progress} / {a.goal}</small></li>)}</ul>
  {!!data.previously_earned?.length&&<div className="activity-achievement-history">
   <strong>{t('Previously earned','Здобуто раніше')}</strong>
   <ul>{data.previously_earned.map(a=><li key={a.code}><span>{a.title}</span><small>{a.goal} / {a.goal}</small></li>)}</ul>
  </div>}
 </>
}
