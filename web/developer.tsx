import {useEffect, useState} from 'react'
import {DeveloperProjects} from './developer-projects'
import {language,t} from './language'
import {StoreCharts,type AnalyticsDay} from './store-charts'

type StoreMetrics = {days?:AnalyticsDay[];versions?:{version:number;plays:number;completed:number;avg_seconds:number|null;installs:number;updates:number}[];game:string; installs:number; updates:number; active7:number; active30:number}
const format=(n:number)=>n.toLocaleString(language)

function Metrics({game:g}:{game:StoreMetrics}){
  const groups=[
    [t('Web Store · 30 days','Вебмагазин · 30 днів'),[t('Installs','Встановлення'),g.installs],[t('Updates','Оновлення'),g.updates]],
    [t('Active players','Активні гравці'),[t('Last 7 days','Останні 7 днів'),g.active7],[t('Last 30 days','Останні 30 днів'),g.active30]]
  ] as const
  return <>{g.days?.length?<StoreCharts days={g.days} active7={g.active7} active30={g.active30}/>:<div className="usage-grid">{groups.map(([name,...rows])=>
    <section key={name}><h3>{name}</h3><dl>{rows.map(([label,value])=>
      <div key={label}><dt>{label}</dt><dd>{format(value)}</dd></div>)}</dl></section>)}</div>}
    {!!g.versions?.length&&<section><h3>{t('Console activity by version · 30 days','Активність консолей за версіями · 30 днів')}</h3>
      {g.versions.map(v=><div key={v.version} className="svc-line"><strong>{[v.version>>16,v.version>>8&255,v.version&255].join('.')}</strong>
        <span>{t('Direct installs','Прямі встановлення')} {v.installs}</span><span>{t('Updates','Оновлення')} {v.updates}</span>
        <span>{t('Launches','Запуски')} {v.plays}</span><span>{t('Average duration','Середня тривалість')} {v.avg_seconds===null?'—':v.avg_seconds+t(' s',' с')} ({v.completed})</span></div>)}
    </section>}</>
}

export function Developer(){
  const game=location.pathname.match(/^\/developer\/games\/([\w.-]+)\/?$/)?.[1]||''
  return <div className="developer">
    <DeveloperProjects game={game} analytics={<StoreAnalytics game={game}/>}/>
  </div>
}

function StoreAnalytics({game}:{game:string}){
  const [data,setData]=useState<StoreMetrics[]>()
  const [error,setError]=useState(false)
  const [revision,refresh]=useState(0)
  useEffect(()=>{
    const ac=new AbortController()
    setData(undefined)
    setError(false)
    fetch('/api/v1/id/store-analytics',{method:'POST',headers:{'Content-Type':'application/json'},
      body:JSON.stringify({game}),signal:ac.signal})
      .then(r=>{if(!r.ok)throw Error();return r.json()})
      .then(r=>{if(!ac.signal.aborted)setData(r.storeAnalytics||[])})
      .catch(()=>{if(!ac.signal.aborted)setError(true)})
    return ()=>ac.abort()
  },[game,revision])
  return <div className="dev-panel">
    <div className="usage-tools"><h2>{t('Store analytics','Аналітика магазину')}</h2>
      <button className="link" onClick={()=>refresh(n=>n+1)}>{t('Refresh','Оновити')}</button></div>
    {error?<p role="alert">{t('Could not load analytics. Check your Arclet ID session and try again.','Не вдалося завантажити аналітику. Перевірте сеанс Arclet ID і спробуйте знову.')}</p>:
     !data?<p>{t('Loading…','Завантаження…')}</p>:!data.length?<p>{game?t('This game is unavailable to your Arclet ID.','Ця гра недоступна для вашого Arclet ID.'):t('No games are linked to your Arclet ID yet.','До вашого Arclet ID ще не прив’язано жодної гри.')}</p>:
     game?<Metrics game={data[0]}/>:data.map(g=>
       <a className="usage-game" href={'/developer/games/'+encodeURIComponent(g.game)+'/?view=analytics'} key={g.game}>
         <strong>{g.game}</strong><span>{t('Installs · 30 days','Встановлення · 30 днів')}: {format(g.installs)}</span>
         <span>{t('Active players · 30 days','Активні гравці · 30 днів')}: {format(g.active30)}</span><span>{t('Details','Докладніше')} →</span></a>)}
    {!!data?.length&&<>
      <p>{t('Web and console downloads are reported separately. Only compatible console firmware reports the downloaded game version.','Вебмагазин і консоль звітують про завантаження окремо. Версію завантаженої гри повідомляють лише сумісні прошивки консолі.')}</p>
      <p>{t('Active players are unique Arclet IDs with a reported game launch. Offline and hidden activity is not counted. In a version breakdown, each player is counted under their latest launch in that 7-day window. Periods include today and use UTC.','Активні гравці — унікальні Arclet ID, для яких отримано подію запуску гри. Офлайн-запуски й прихована активність не враховуються. У розбивці за версіями гравця зараховуємо за останнім запуском у 7-денному вікні. Періоди включають поточний день і рахуються за UTC.')}</p>
    </>}
  </div>
}
