import {apiFetch} from './api'
import type {ServiceRealm} from './service-environment'
import {useEffect,useId,useState} from 'react'
import {language,t} from './language'

export type AnalyticsWindow='24h'|'7d'
type Outcomes={matched:number;cancelled:number;expired:number}
type Bucket=Outcomes&{start:string}
type Analytics=Outcomes&{environment:ServiceRealm;available:boolean;build_sha512:string;window:AnalyticsWindow;coverage_start:string|null;p90_wait_ms:number|null;buckets:Bucket[]}
const hour=3600000,day=24*hour
const count=(n:number)=>n.toLocaleString(language)
export const wait=(ms:number|null|undefined)=>ms==null?'—':(ms/1000).toLocaleString(language,{maximumFractionDigits:1})+' '+t('s','с')
const outcomes=[
  ['matched','#abea75',t('Matched','Підібрано')],
  ['expired','#eeb77b',t('Expired','Сплив строк')],
  ['cancelled','#7d91a9',t('Cancelled','Скасовано')],
] as const
const total=(o:Outcomes)=>o.matched+o.expired+o.cancelled
const isCount=(n:unknown):n is number=>typeof n==='number'&&Number.isSafeInteger(n)&&n>=0
const isUTC=(value:unknown):value is string=>typeof value==='string'&&value.endsWith('Z')&&Number.isFinite(Date.parse(value))
const utcTime=new Intl.DateTimeFormat(language,{timeZone:'UTC',hour:'2-digit',minute:'2-digit',hourCycle:'h23'})
const utcDay=new Intl.DateTimeFormat(language,{timeZone:'UTC',day:'numeric',month:'short'})
const utcStamp=new Intl.DateTimeFormat(language,{timeZone:'UTC',year:'numeric',month:'short',day:'numeric',hour:'2-digit',minute:'2-digit',hourCycle:'h23'})
const axisCount=new Intl.NumberFormat(language,{notation:'compact',maximumFractionDigits:1})
const bucketLabel=(window:AnalyticsWindow,at:number)=>window==='24h'?utcTime.format(at):utcDay.format(at)
function validate(input:unknown,window:AnalyticsWindow,realm:ServiceRealm,digest:string):input is Analytics{
  if(!input||typeof input!=='object')return false
  const data=input as Partial<Analytics>
  const hasCounts=(o:unknown):boolean=>!!o&&typeof o==='object'&&outcomes.every(([key])=>isCount((o as Partial<Outcomes>)[key]))
  if(data.environment!==realm||data.build_sha512!==digest||typeof data.available!=='boolean'||data.window!==window||!hasCounts(data)||!(data.coverage_start===null||isUTC(data.coverage_start))||
    !(data.p90_wait_ms===null||isCount(data.p90_wait_ms))||!Array.isArray(data.buckets)||
    data.buckets.length>(window==='24h'?24:7)||
    !data.buckets.every(b=>hasCounts(b)&&isUTC((b as Bucket).start)))return false
  return true
}

export function MatchmakingAnalytics({game,realm,version,digest,window,choose,revision}:{game:string;realm:ServiceRealm;version:number;digest:string;window:AnalyticsWindow;choose:(w:AnalyticsWindow)=>void;revision:number}){
  const key=JSON.stringify([game,realm,version,digest,window])
  const [snapshot,save]=useState<{key:string;data:Analytics;at:number}>()
  const [status,setStatus]=useState<{key:string;revision:number;state:'loading'|'ready'|'failed'}>()
  const heading=useId()
  const current=snapshot?.key===key?snapshot:undefined
  const state=status?.key===key&&status.revision===revision?status.state:'loading'
  useEffect(()=>{
    const abort=new AbortController()
    setStatus({key,revision,state:'loading'})
    async function read(){
      try{
        const r=await apiFetch('/api/v1/developer/matchmaking/'+encodeURIComponent(game)+'/analytics?'+new URLSearchParams({version:String(version),buildSHA512:digest,window,environment:realm}),
          {signal:abort.signal,cache:'no-store'})
        if(!r.ok)throw Error()
        const data:unknown=await r.json()
        if(!validate(data,window,realm,digest))throw Error()
        if(!abort.signal.aborted){
          save({key,data,at:Date.now()})
          setStatus({key,revision,state:'ready'})
        }
      }catch{if(!abort.signal.aborted)setStatus({key,revision,state:'failed'})}
    }
    void read()
    return()=>abort.abort()
  },[game,realm,version,digest,window,key,revision])
  const analytics=current?.data
  const terminal=analytics?total(analytics):0
  return <div className="svc-match-quality" role="region" aria-labelledby={heading}>
    <header className="svc-toolbar"><h3 id={heading}>{t('Matchmaking quality','Якість підбору')}</h3>
      <div className="svc-match-period" role="group" aria-label={t('Analytics period','Період аналітики')}>
        {([['24h',t('24 h','24 год')],['7d',t('7 days','7 днів')]] as const).map(([id,title])=><button type="button" key={id}
          aria-pressed={window===id} onClick={()=>choose(id)}>{title}</button>)}
      </div>
    </header>
    {state==='failed'&&<p className="svc-match-notice" role="alert">{current?
      t('Could not refresh analytics. Showing the last loaded results.','Не вдалося оновити аналітику. Показано останні завантажені дані.'):
      t('Could not load analytics. Select Refresh to try again.','Не вдалося завантажити аналітику. Натисни «Оновити», щоб повторити.')}</p>}
    {state==='loading'&&<p className={current?'svc-match-refreshing':'svc-match-notice'} role="status">{t('Loading analytics…','Завантажуємо аналітику…')}</p>}
    <div aria-busy={state==='loading'}>
      {analytics?.available===false&&<p className="svc-match-notice">{t('Search analytics are unavailable in this environment.','Аналітика пошуків недоступна в цьому середовищі.')}</p>}
      {!!current&&analytics?.available&&<div className="svc-match-detail">
        <dl className="svc-match-metrics">
          <Metric label={t('Successful searches','Успішні пошуки')} value={terminal?(analytics.matched/terminal).toLocaleString(language,{style:'percent',maximumFractionDigits:0}):'—'}
            note={terminal?t(count(analytics.matched)+' of '+count(terminal)+' completed searches',count(analytics.matched)+' із '+count(terminal)+' завершених пошуків'):
              t('No completed searches in this period','За цей період немає завершених пошуків')}/>
          <Metric label={t('Match wait · P90','Час підбору · P90')} value={wait(analytics.matched?analytics.p90_wait_ms:null)}
            note={analytics.matched&&analytics.p90_wait_ms!==null?t('90% of matched players waited no longer','90% підібраних чекали не довше'):
              t('No matched wait times in this period','За цей період немає часу очікування для підібраних')}/>
        </dl>
        <OutcomeChart analytics={analytics} at={current.at}/>
      </div>}
    </div>
  </div>
}

export function Metric({label,value,note,featured=false}:{label:string;value:string;note:string;featured?:boolean}){
  return <div className="svc-match-metric" data-featured={featured||undefined}>
    <dt>{label}</dt><dd>{value}<small>{note}</small></dd>
  </div>
}

function OutcomeChart({analytics,at}:{analytics:Analytics;at:number}){
  const chartName=useId(),chartDescription=useId()
  const {window,buckets,coverage_start}=analytics
  const chartTitle=window==='24h'?t('Search outcomes · last 24 hours','Пошуки за 24 години'):
    t('Search outcomes · last 7 days','Пошуки за 7 днів')
  const interval=window==='24h'?hour:day
  const groupsCount=window==='24h'?24:7
  const first=(Math.floor(at/interval)-(groupsCount-1))*interval
  const tracked=coverage_start?Date.parse(coverage_start):null
  const partial=tracked!==null&&tracked>first
  // Buckets are aligned to UTC and exclude all events before coverage_start.
  const groups=buckets.filter(b=>Date.parse(b.start)>=first&&Date.parse(b.start)<=at)
    .filter(b=>tracked===null||Date.parse(b.start)+interval>tracked)
  const max=Math.max(0,...groups.flatMap(b=>outcomes.map(([key])=>b[key])))
  const step=Math.max(1,Math.ceil(max/3))
  const extent=groupsCount*interval
  const position=(date:number)=>100*(date-first)/extent

  const dims=[0,1,2,3]
  const labels=window==='24h'?[0,6,12,18]:[0,2,4,6]
  return <div className="svc-match-chart" role="region" aria-labelledby={chartName}>
    <header><h4 id={chartName}>{chartTitle}</h4>
      <ul className="svc-match-legend">{outcomes.map(([key,color,label])=><li key={key}><span style={{background:color}} aria-hidden="true"/>{label}</li>)}</ul>
    </header>
    <p className="svc-match-coverage" id={chartDescription}>{tracked===null?
      t('Search analytics have not started for this build.','Збір статистики пошуків для цієї збірки ще не почався.'):
      partial?t('Tracking from ','Облік з ')+utcStamp.format(tracked)+' UTC':
      t('All times in UTC.','Час указано в UTC.')}</p>
    {tracked!==null&&(!total(analytics)?<p className="svc-match-chart-empty">{t('No completed searches in the tracked time.','За час обліку немає завершених пошуків.')}</p>:
      <>
        <div className="svc-match-plot">
          <div className="svc-match-y" aria-hidden="true">{dims.map(i=><span key={i} style={{top:(100*(1-i/3))+'%'}}>{axisCount.format(i*step)}</span>)}</div>
          <svg viewBox="0 0 100 100" preserveAspectRatio="none" role="img" aria-labelledby={chartName} aria-describedby={chartDescription}>
            {partial&&<rect x="0" y="0" height="100" width={Math.min(100,position(tracked))} fill="#354054" opacity=".42"/>}
            {dims.map(i=><path key={i} d={'M0 '+(100*(1-i/3))+' H100'} vectorEffect="non-scaling-stroke" stroke="#394655"/>)}
            {groups.flatMap(b=>outcomes.map(([key,color,label],i)=>{
              if(!b[key])return null
              const height=100*b[key]/(step*3)
              const start=Date.parse(b.start)
              const coveredStart=Math.max(start,tracked)
              // Do not place bars in the pre-tracking part of a partial bin.
              const band=(position(start+interval)-position(coveredStart))/5
              return <rect key={b.start+key} x={position(coveredStart)+band*(1+i)} y={100-height} width={band*.86} height={height} rx=".35" fill={color}>
                <title>{utcStamp.format(start)} UTC · {label}: {count(b[key])}</title></rect>
            }))}
          </svg>
          <div className="svc-match-x" aria-hidden="true">{labels.map(i=><span key={i} style={{left:position(first+i*interval)+'%'}}>{bucketLabel(window,first+i*interval)}</span>)}</div>
        </div>
        <details className="svc-match-chart-data"><summary>{t('View data','Переглянути дані')}</summary>
          <div className="svc-match-table"><table><thead><tr><th scope="col">UTC</th>{outcomes.map(([key,,label])=><th key={key} scope="col">{label}</th>)}</tr></thead>
          <tbody>{groups.map(b=><tr key={b.start}><th scope="row"><time dateTime={b.start}>{utcStamp.format(Date.parse(b.start))}</time></th>
            {outcomes.map(([key])=><td key={key}>{count(b[key])}</td>)}</tr>)}</tbody></table></div>
        </details>
      </>)}
  </div>
}
