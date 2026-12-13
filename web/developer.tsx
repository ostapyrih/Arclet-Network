import {useEffect, useState} from 'react'
import {DeveloperProjects} from './developer-projects'

type Usage = {
  Game:string; Minutes:number; AvgCCU:number; Peak:number
  Ingress:number; Egress:number; Calls:number; ComputeSeconds:number
  Reads:number; Writes:number; Stored:number
}
const format=(n:number)=>n>0&&n<0.001?'< 0,001':n.toLocaleString('uk-UA',{maximumFractionDigits:3})
function size(n:number){
  const i=n>=2**30?3:n>=2**20?2:n>=1024?1:0
  return format(n/1024**i)+' '+['Б','KiB','MiB','GiB'][i]
}
function Metrics({usage:g}:{usage:Usage}){
  const groups=[
    ['Підключення',['Середній CCU',format(g.AvgCCU)],['Піковий CCU',format(g.Peak)],['Хвилини підключення',format(g.Minutes)]],
    ['Трафік гри',['Вхідний',size(g.Ingress)],['Вихідний',size(g.Egress)],['Разом',size(g.Ingress+g.Egress)]],
    ['Серверна логіка',['Виклики WASM',format(g.Calls)],['Час обчислень',format(g.ComputeSeconds)+' с']],
    ['Сховище гри',['Читання',format(g.Reads)],['Записи',format(g.Writes)],['Зайнято зараз',size(g.Stored)]]
  ] as const
  return <div className="usage-grid">{groups.map(([name,...rows])=>
    <section key={name}><h2>{name}</h2><dl>{rows.map(([label,value])=>
      <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl></section>)}</div>
}

export function Developer(){
  const game=location.pathname.match(/^\/developer\/games\/([\w.-]+)\/?$/)?.[1]||''
  const review=location.pathname==='/developer/review/'
  return <div className="developer">
    <DeveloperProjects game={game}/>
    {!review&&<DeveloperUsage game={game}/>}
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
  return <div className="developer">
    {game&&<a href="/developer/">← Мої ігри</a>}
    <div className="usage-tools"><h2>Використання</h2>
      <input aria-label="Місяць UTC" type="month" min="2000-01" max={current} value={month}
        onChange={e=>{const m=e.target.value;if(m&&m<=current&&m>='2000-01')setMonth(m)}}/>
      <button className="link" onClick={()=>refresh(revision+1)}>Оновити</button></div>
    {error?<p role="alert">Не вдалося завантажити дані. Перевір вхід в Arclet ID і повтори спробу.</p>:
     !data?<p>Завантаження…</p>:!data.length?<p>{game?'Гра недоступна для цього Arclet ID.':'До цього Arclet ID ще не прив’язано жодної гри.'}</p>:
     game?<Metrics usage={data[0]}/>:data.map(g=>
       <a className="usage-game" href={'/developer/games/'+encodeURIComponent(g.Game)+'/'} key={g.Game}>
         <strong>{g.Game}</strong><span>{format(g.Minutes)} хв підключення</span><span>{size(g.Ingress+g.Egress)} трафіку</span><span>Деталі →</span></a>)}
    <p>Період за UTC. Облік оновлюється кожні 10 секунд. CCU показує одночасні підключення. Середнє враховує весь час від початку місяця, включно з годинами без гравців.</p>
    <p>Трафік охоплює UDP-пакети гри. Сховище враховує збережений стан спільних ігор. Показники об’єднують усі версії гри.</p>
  </div>
}
