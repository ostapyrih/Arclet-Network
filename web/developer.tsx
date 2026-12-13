import {useEffect, useState} from 'react'
import {DeveloperProjects} from './developer-projects'

type Usage = {
  Game:string; Minutes:number; AvgCCU:number; Peak:number
  Ingress:number; Egress:number; Calls:number; ComputeSeconds:number
  Reads:number; Writes:number; Stored:number
}
const format=(n:number)=>n>0&&n<0.001?'< 0.001':n.toLocaleString('en',{maximumFractionDigits:3})
function size(n:number){
  const i=n>=2**30?3:n>=2**20?2:n>=1024?1:0
  return format(n/1024**i)+' '+['B','KiB','MiB','GiB'][i]
}
function Metrics({usage:g}:{usage:Usage}){
  const groups=[
    ['Connections',['Average CCU',format(g.AvgCCU)],['Peak CCU',format(g.Peak)],['Connected minutes',format(g.Minutes)]],
    ['Game traffic',['Inbound',size(g.Ingress)],['Outbound',size(g.Egress)],['Total',size(g.Ingress+g.Egress)]],
    ['Server logic',['WASM calls',format(g.Calls)],['Compute time',format(g.ComputeSeconds)+' s']],
    ['Game storage',['Reads',format(g.Reads)],['Writes',format(g.Writes)],['Current usage',size(g.Stored)]]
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
    <div className="usage-tools"><h2>Service usage</h2>
      <input aria-label="Month (UTC)" type="month" min="2000-01" max={current} value={month}
        onChange={e=>{const m=e.target.value;if(m&&m<=current&&m>='2000-01')setMonth(m)}}/>
      <button className="link" onClick={()=>refresh(revision+1)}>Refresh</button></div>
    {error?<p role="alert">Could not load usage. Check your Arclet ID session and try again.</p>:
     !data?<p>Loading…</p>:!data.length?<p>{game?'This game is unavailable to your Arclet ID.':'No games are linked to your Arclet ID yet.'}</p>:
     game?<Metrics usage={data[0]}/>:data.map(g=>
       <a className="usage-game" href={'/developer/games/'+encodeURIComponent(g.Game)+'/?view=usage'} key={g.Game}>
         <strong>{g.Game}</strong><span>{format(g.Minutes)} connected min</span><span>{size(g.Ingress+g.Egress)} of traffic</span><span>Details →</span></a>)}
    <p>Periods are in UTC. Usage updates every 10 seconds. CCU measures concurrent connections; the average covers the entire elapsed month, including hours without players.</p>
    <p>Traffic covers game UDP packets. Storage covers saved state for shared games. Metrics include all versions of the game.</p>
  </div>
}
