import {useEffect, useState} from 'react'
import {DeveloperProjects} from './developer-projects'
import {language,t} from './language'

type Usage = {
  Game:string; Minutes:number; AvgCCU:number; Peak:number
  Ingress:number; Egress:number; Calls:number; ComputeSeconds:number
  Reads:number; Writes:number; Stored:number
}
const format=(n:number)=>n>0&&n<0.001?`< ${(0.001).toLocaleString(language)}`:n.toLocaleString(language,{maximumFractionDigits:3})
function size(n:number){
  const i=n>=2**30?3:n>=2**20?2:n>=1024?1:0
  return format(n/1024**i)+' '+['B','KiB','MiB','GiB'][i]
}
function Metrics({usage:g}:{usage:Usage}){
  const groups=[
    [t('Connections','Підключення'),[t('Average CCU','Середній CCU'),format(g.AvgCCU)],[t('Peak CCU','Піковий CCU'),format(g.Peak)],[t('Connected minutes','Хвилини підключення'),format(g.Minutes)]],
    [t('Game traffic','Ігровий трафік'),[t('Inbound','Вхідний'),size(g.Ingress)],[t('Outbound','Вихідний'),size(g.Egress)],[t('Total','Загалом'),size(g.Ingress+g.Egress)]],
    [t('Server logic','Серверна логіка'),[t('WASM calls','Виклики WASM'),format(g.Calls)],[t('Compute time','Час обчислень'),format(g.ComputeSeconds)+t(' s',' с')]],
    [t('Game storage','Ігрове сховище'),[t('Reads','Читання'),format(g.Reads)],[t('Writes','Записи'),format(g.Writes)],[t('Current usage','Зайнято зараз'),size(g.Stored)]]
  ] as const
  return <div className="usage-grid">{groups.map(([name,...rows])=>
    <section key={name}><h2>{name}</h2><dl>{rows.map(([label,value])=>
      <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl></section>)}</div>
}

export function Developer(){
  const game=location.pathname.match(/^\/developer\/games\/([\w.-]+)\/?$/)?.[1]||''
  return <div className="developer">
    <DeveloperProjects game={game} usage={<DeveloperUsage game={game}/>}/>
  </div>
}

function DeveloperUsage({game}:{game:string}){
  const current=new Date().toISOString().slice(0,7)
  const [month,setMonth]=useState(current)
  const [data,setData]=useState<Usage[]>()
  const [error,setError]=useState(false)
  const [revision,refresh]=useState(0)
  useEffect(()=>{
    const ac=new AbortController()
    setData(undefined)
    setError(false)
    fetch('/api/v1/id/usage',{method:'POST',headers:{'Content-Type':'application/json'},
      body:JSON.stringify({game,code:month}),signal:ac.signal})
      .then(r=>{if(!r.ok)throw Error();return r.json()})
      .then(r=>{if(!ac.signal.aborted)setData(r.usage||[])})
      .catch(()=>{if(!ac.signal.aborted)setError(true)})
    return ()=>ac.abort()
  },[month,revision])
  return <div className="dev-panel">
    <div className="usage-tools"><h2>{t('Service usage','Використання сервісів')}</h2>
      <input aria-label={t('Month (UTC)','Місяць (UTC)')} type="month" min="2000-01" max={current} value={month}
        onChange={e=>{const m=e.target.value;if(m&&m<=current&&m>='2000-01')setMonth(m)}}/>
      <button className="link" onClick={()=>refresh(revision+1)}>{t('Refresh','Оновити')}</button></div>
    {error?<p role="alert">{t('Could not load usage. Check your Arclet ID session and try again.','Не вдалося завантажити статистику. Перевірте сеанс Arclet ID і спробуйте знову.')}</p>:
     !data?<p>{t('Loading…','Завантаження…')}</p>:!data.length?<p>{game?t('This game is unavailable to your Arclet ID.','Ця гра недоступна для вашого Arclet ID.'):t('No games are linked to your Arclet ID yet.','До вашого Arclet ID ще не прив’язано жодної гри.')}</p>:
     game?<Metrics usage={data[0]}/>:data.map(g=>
       <a className="usage-game" href={'/developer/games/'+encodeURIComponent(g.Game)+'/?view=usage'} key={g.Game}>
         <strong>{g.Game}</strong><span>{format(g.Minutes)} {t('connected min','хв підключення')}</span><span>{size(g.Ingress+g.Egress)} {t('of traffic','трафіку')}</span><span>{t('Details','Докладніше')} →</span></a>)}
    <p>{t('Periods are in UTC. Usage updates every 10 seconds. CCU measures concurrent connections; the average covers the entire elapsed month, including hours without players.','Періоди наведено в UTC. Статистика оновлюється кожні 10 секунд. CCU — кількість одночасних підключень; середнє враховує весь минулий період місяця, зокрема години без гравців.')}</p>
    <p>{t('Traffic covers game UDP packets. Storage covers saved state for shared games. Metrics include all versions of the game.','Трафік включає ігрові UDP-пакети. Сховище містить збережений стан спільних ігор. Показники охоплюють усі версії гри.')}</p>
  </div>
}
