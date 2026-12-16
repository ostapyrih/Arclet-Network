import {Dropdown} from './dropdown'
import {useId,useState,type KeyboardEvent} from 'react'
import {language,t} from './language'

export type AnalyticsDay = {
  day:string; webInstalls:number; webUpdates:number
  console:{version:number; installs:number; updates:number}[]
  active:{version:number|null; players:number}[]
}

const palette=['#bcfa75','#69cafa','#b49aff','#ffbd69','#64e3c3','#f78fb2']
const number=(n:number)=>n.toLocaleString(language)
const dateLabel=(day:string, long=false)=>new Intl.DateTimeFormat(language,{
  month:'short',day:'numeric',year:long?'numeric':undefined,timeZone:'UTC'
}).format(new Date(day+'T00:00:00Z'))
const versionLabel=(v:string)=>{
  if(v==='unknown')return t('Unknown version','Невідома версія')
  if(v==='other')return t('Other versions','Інші версії')
  const n=Number(v)
  return [n>>16,n>>8&255,n&255].join('.')
}

type Series = {key:string; label:string; values:(number|undefined)[]}
function versions(rows:Record<string,number>[]):Series[]{
  const totals=new Map<string,number>()
  for(const row of rows)for(const [v,n] of Object.entries(row)) totals.set(v,(totals.get(v)||0)+n)
  const sorted=[...totals].filter(([,n])=>n>0).sort((a,b)=>b[1]-a[1]||Number(b[0])-Number(a[0]))
  const keys=sorted.slice(0,5).map(([v])=>v)
  return [
    ...keys.map(key=>({key,label:versionLabel(key),values:rows.map(r=>r[key]||0)})),
    ...(sorted.length>5?[{key:'other',label:versionLabel('other'),values:rows.map(r=>Object.entries(r).reduce((sum,[v,n])=>sum+(keys.includes(v)?0:n),0))}]:[])
  ]
}

export function Chart({days,series,mode,label,overview=false,formatTick=number,formatValue=(value)=>value===undefined?'—':number(value)}:{
  days:{day:string}[];series:Series[];mode:'bars'|'area';label:string;overview?:boolean
  formatTick?:(value:number)=>string;formatValue?:(value:number|undefined)=>string
}){
  const areaId=useId()
  const colors=overview?['#bdfb73','#8cc9ef']:palette
  const [offset,setOffset]=useState(0)
  const n=days.length, index=Math.max(0,n-1-offset)
  if(!n)return null
  const totals=days.map((_,i)=>series.reduce((sum,s)=>sum+(s.values[i]??0),0))
  const peak=Math.max(0,...totals)
  const scale=10**Math.floor(Math.log10(Math.max(1,peak/4)))
  const intervals=overview?[1,2,3,4,5,6,8,10]:[1,2,5,10]
  const step=Math.max(1,(intervals.find(v=>v*scale>=peak/4)||10)*scale)
  const maxY=Math.max(step,Math.ceil(peak/step)*step)
  const W=600,H=160, left=mode==='bars'?.5:0
  const x=(i:number)=>(i+left)*W/Math.max(1,n-1+left*2)
  const y=(v:number)=>H-(v/maxY)*H
  const ticks=Array.from({length:Math.round(maxY/step)+1},(_,i)=>i*step)
  const lower=Array(n).fill(0) as number[]
  const layers=series.map((s,i)=>{
    const from=[...lower]
    s.values.forEach((v,j)=>lower[j]+=v??0)
    return {from,to:[...lower],color:colors[i%colors.length],key:s.key,values:s.values}
  })
  const select=(next:number)=>setOffset(n-1-Math.max(0,Math.min(n-1,next)))
  const key=(e:KeyboardEvent)=>{
    const next={ArrowLeft:index-1,ArrowDown:index-1,ArrowRight:index+1,ArrowUp:index+1,Home:0,End:n-1}[e.key]
    if(next!==undefined){e.preventDefault();select(next)}
  }
  const picked=days[index].day
  const sumAt=series.some(s=>s.values[index]!==undefined)?totals[index]:undefined
  const ariaText=[dateLabel(picked,true),formatValue(sumAt),...series.map(s=>s.label+': '+formatValue(s.values[index]))].join(', ')
  // Missing reports are gaps, not zeros. Other charts pass a full series.
  function segments(values:Series['values']){
    const runs:number[][]=[]
    values.forEach((v,i)=>{
      if(v===undefined)return
      if(i===0||values[i-1]===undefined)runs.push([])
      runs.at(-1)?.push(i)
    })
    return runs
  }
  return <>
    <div className="analytics-graph">
      <div className="analytics-axis" style={{minWidth:Math.max(3,formatTick(maxY).length+1)+"ch"}} aria-hidden="true">
        {ticks.map(v=><span key={v} style={{top:(y(v)/H*100)+'%'}}>{formatTick(v)}</span>)}
      </div>
      <div className="analytics-plot" role="slider" aria-label={label} aria-valuemin={1} aria-valuemax={n}
        aria-valuenow={index+1} aria-valuetext={ariaText} tabIndex={0} onKeyDown={key} onPointerMove={e=>{
          if(e.pointerType==='touch'&&!overview)return
          const box=e.currentTarget.getBoundingClientRect()
          select(Math.round((e.clientX-box.left)/box.width*(n-1+left*2)-left))
        }} onPointerDown={e=>{
          if(overview&&e.pointerType==='touch')e.currentTarget.focus({preventScroll:true})
          const box=e.currentTarget.getBoundingClientRect()
          select(Math.round((e.clientX-box.left)/box.width*(n-1+left*2)-left))
        }} onPointerLeave={e=>{if(e.pointerType!=='touch'&&document.activeElement!==e.currentTarget)setOffset(0)}}>
        <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" aria-hidden="true">
          {overview&&mode==='area'&&<defs><linearGradient id={areaId} x1="0" x2="0" y1="0" y2="1">
            <stop stopColor={colors[0]} stopOpacity=".22"/><stop offset="1" stopColor={colors[0]} stopOpacity=".02"/>
          </linearGradient></defs>}
          {ticks.map(v=><line key={v} x1={0} x2={W} y1={y(v)} y2={y(v)} stroke="#3b4658" vectorEffect="non-scaling-stroke"/>)}
          {layers.map(({key,color,from,to,values})=>mode==='bars'
            ?<g key={key} fill={color}>{to.map((v,i)=>v>from[i]&&<rect key={i} x={x(i)-W/n*.36} width={W/n*.72}
              y={y(v)} height={y(from[i])-y(v)} opacity={overview||index===i?1:.75}/>)}</g>
            :<g key={key}>{segments(values).map(run=><g key={run[0]}>
              {run.length===1?<circle cx={x(run[0])} cy={y(to[run[0]])} r="2.5" fill={color}/>:<>
                <polygon points={[...run.map(i=>`${x(i)},${y(to[i])}`),...run.map(i=>`${x(i)},${y(from[i])}`).reverse()].join(' ')}
                  fill={overview?'url(#'+areaId+')':color} fillOpacity={overview?1:.5}/>
                <polyline points={run.map(i=>`${x(i)},${y(to[i])}`).join(' ')}
                  fill="none" stroke={color} strokeWidth={2} vectorEffect="non-scaling-stroke"/>
              </>}
            </g>)}</g>
          )}
          <line className="analytics-marker" x1={x(index)} x2={x(index)} y1={0} y2={H} stroke="#e8effa" strokeOpacity={.65} vectorEffect="non-scaling-stroke"/>
        </svg>
        {!peak&&formatTick===number&&<span className="analytics-no-data">{t('No activity in this period','За цей період немає активності')}</span>}
      </div>
      <div className="analytics-dates" aria-hidden="true">{(overview&&n===30?[0,7,14,21,29]:[0,Math.round((n-1)/2),n-1]).map(i=><span key={i}>{dateLabel(days[i].day)}</span>)}</div>
    </div>
    <div className="analytics-readout">
      <div><time dateTime={picked}>{dateLabel(picked,true)}</time><strong>{formatValue(sumAt)}</strong></div>
      <ul>{series.map((s,i)=><li key={s.key}><span className="analytics-dot" style={{background:colors[i%colors.length]}}/>
        {s.label}<b>{formatValue(s.values[index])}</b></li>)}</ul>
    </div>
  </>
}

export function StoreCharts({days,active7,active30}:{days:AnalyticsDay[];active7:number;active30:number}){
  const [period,setPeriod]=useState(30)
  const [source,setSource]=useState(days.some(d=>d.console.some(v=>v.installs||v.updates))?'console':'web')
  const [event,setEvent]=useState<'installs'|'updates'>('installs')
  const [group,setGroup]=useState('version')
  const shown=days.slice(-period)
  const eventLabel=event==='installs'?t('Installs','Встановлення'):t('Updates','Оновлення')
  const downloads=source==='console'
    ?versions(shown.map(d=>Object.fromEntries(d.console.map(v=>[String(v.version),v[event]]))))
    :[{key:'web',label:t('Web Store · version not reported','Вебмагазин · версія невідома'),
      values:shown.map(d=>event==='installs'?d.webInstalls:d.webUpdates)}]
  const players=group==='version'
    ?versions(shown.map(d=>Object.fromEntries(d.active.map(v=>[v.version===null?'unknown':String(v.version),v.players]))))
    :[{key:'unique',label:t('Unique players','Унікальні гравці'),values:shown.map(d=>d.active.reduce((sum,v)=>sum+v.players,0))}]
  const downloadTotal=downloads.reduce((sum,s)=>sum+s.values.reduce<number>((a,b)=>a+(b??0),0),0)
  const dailyDownloads=t('Daily downloads','Завантаження за день')
  const weeklyPlayers=t('Weekly active players','Активні гравці за тиждень')
  return <div className="analytics-timeseries">
    <div className="analytics-period">
      <label>{t('Chart period','Період графіків')}
        <Dropdown label={t('Chart period','Період графіків')} value={String(period)} onChange={v=>setPeriod(Number(v))} options={[
          {value:'30',label:t('Last 30 days','Останні 30 днів')},
          {value:'7',label:t('Last 7 days','Останні 7 днів')}]}/>
      </label>
      <small>{t('UTC · today is in progress','UTC · поточний день ще триває')}</small>
    </div>
    <section className="analytics-card">
      <header><div><h3>{dailyDownloads}</h3>
        <p>{t('Confirmed downloads, split by source','Підтверджені завантаження окремо за джерелами')}</p></div>
        <div className="analytics-metric"><strong>{number(downloadTotal)}</strong><small>{eventLabel}</small></div>
      </header>
      <div className="analytics-filters">
        <label>{t('Source','Джерело')}<Dropdown label={t('Source','Джерело')} value={source} onChange={setSource} options={[
          {value:'console',label:t('Console Store · by version','Магазин на консолі · за версією')},
          {value:'web',label:t('Web Store','Вебмагазин')}]}/></label>
        <label>{t('Event','Подія')}<Dropdown label={t('Event','Подія')} value={event} onChange={v=>setEvent(v==='updates'?'updates':'installs')} options={[
          {value:'installs',label:t('Installs','Встановлення')},
          {value:'updates',label:t('Updates','Оновлення')}]}/></label>
      </div>
      <Chart key={`${period}-${source}-${event}`} days={shown} series={downloads} mode="bars" label={dailyDownloads}/>
    </section>
    <section className="analytics-card">
      <header><div><h3>{weeklyPlayers}</h3>
        <p>{t('Unique Arclet IDs over the 7 days ending on each chart date','Унікальні Arclet ID за 7 днів до кожної дати включно')}</p></div>
        <div className="analytics-metric"><strong>{number(active7)}</strong><small>{t('Last 7 days','За 7 днів')}</small></div>
      </header>
      <div className="analytics-filters">
        <label>{t('Breakdown','Розбивка')}<Dropdown label={t('Breakdown','Розбивка')} value={group} onChange={setGroup} options={[
          {value:'version',label:t('By version','За версією')},
          {value:'total',label:t('All versions','Усі версії')}]}/></label>
        <small>{t('Unique players over 30 days:','Унікальні гравці за 30 днів:')} <b>{number(active30)}</b></small>
      </div>
      <Chart key={`${period}-${group}`} days={shown} series={players} mode="area" label={weeklyPlayers}/>
    </section>
  </div>
}
