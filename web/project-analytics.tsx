import {apiFetch} from './api'
import {useEffect,useState} from 'react'
import {AsyncState} from './async-state'
import {language,t} from './language'
import {Chart,chartPalette,versionSeries,type AnalyticsDay,type Series} from './store-charts'
import {formatGameVersion} from './game-version'
import {averageDuration,noPlayTime,playDuration,playTimeHelp,playTimeLabel,reportedMinutes,type TimedMetrics} from './play-time'
import './project-analytics.css'

type Period=7|30
type StoreVersion=TimedMetrics & {version:number;plays:number;installs:number;updates:number}
type StoreMetrics=TimedMetrics & {days:AnalyticsDay[];versions:StoreVersion[];game:string;installs:number;updates:number;active7:number;active30:number}
const fmt=(n:number)=>n.toLocaleString(language)
const sum=(values:number[])=>values.reduce((a,b)=>a+b,0)
const date=new Intl.DateTimeFormat(language,{month:'short',day:'numeric',timeZone:'UTC'})
const dayLabel=(day:string)=>date.format(new Date(day+'T00:00:00Z'))
const installs=t('Installs','Встановлення'), updates=t('Updates','Оновлення'), launches=t('Launches','Запуски')
const web=t('Web Store','Вебмагазин'), consoleLabel=t('Console','Консоль')
const versions=t('By version','За версіями'), average=t('Avg. session','Сер. сеанс')
const dailyDownloads=t('Daily downloads','Завантаження за день')
const players=t('Active players','Активні гравці')
const empty=t('No activity in this period','За цей період немає активності')
const title=t('Store analytics','Аналітика магазину')

function Toggle({labels,index,choose,name,className='overall-toggle'}:{labels:string[];index:number;choose:(n:number)=>void;name:string;className?:string}){
  return <div role="group" aria-label={name} className={className}>{labels.map((label,i)=><button type="button" key={label} aria-pressed={i===index} onClick={()=>choose(i)}>{label}</button>)}</div>
}
function Legend({series,source=false}:{series:Series[];source?:boolean}){
  const colors=source?['#bdfb73','#8cc9ef']:chartPalette
  return <div className="project-legend">{series.map((s,i)=><span key={s.key}><i aria-hidden="true" style={{background:colors[i%colors.length]}}/>{s.label}</span>)}</div>
}
type DownloadFilters={event:number;source:number;setEvent:(n:number)=>void;setSource:(n:number)=>void}
function Downloads({days,event,source,setEvent,setSource}:{days:AnalyticsDay[]}&DownloadFilters){
  const selected=event?'updates':'installs'
  const series=source?versionSeries(days.map(d=>Object.fromEntries(d.console.map(v=>[String(v.version),v[selected]])))):[
    {key:'web',label:web,values:days.map(d=>event?d.webUpdates:d.webInstalls)},
    {key:'console',label:consoleLabel,values:days.map(d=>sum(d.console.map(v=>v[selected])))}
  ]
  return <section className="release-card">
    <div className="project-stat-head"><h2>{t('Downloads','Завантаження')}</h2><Toggle name={t('Event','Подія')} index={event} choose={setEvent} labels={[installs,updates]}/></div>
    <div className="project-legend-row"><Legend series={series} source={!source}/>
      <button className="link" type="button" onClick={()=>setSource(1-source)}>{source?t('By source','За джерелами'):t('Console versions','Версії на консолі')} <span aria-hidden="true">⇄</span></button>
    </div>
    <Chart touch overview={!source} days={days} mode="bars" label={dailyDownloads} series={series} key={source+'-'+event}/>
  </section>
}
function Activity({days,metric,setMetric}:{days:AnalyticsDay[];metric:number;setMetric:(m:number)=>void}){
  const time=t('Daily play time','Час гри за день')
  const timed=days.map(reportedMinutes)
  const used=metric?versionSeries(days.map(d=>Object.fromEntries(d.active.map(v=>[v.version===null?'unknown':String(v.version),v.players])))):
    [{key:'time',label:time,values:timed}]
  return <section className="release-card">
    <div className="project-stat-head"><h2>{t('Activity','Активність')}</h2><Toggle name={t('Activity chart','Графік активності')} index={metric} choose={setMetric} labels={[playTimeLabel,t('Players','Гравці')]}/></div>
    <div className="project-legend-row"><Legend series={used}/><small>{metric?t('Trailing 7 days per date','За 7 днів на кожну дату'):t('By sync date · h:mm','За датою синхронізації · год:хв')}</small></div>
    {metric?<Chart touch key="players" days={days} mode="area" label={players} series={used}/>:
      timed.some(v=>v!==undefined)?<Chart key="time" overview days={days} mode="area" label={time} series={used}
        formatTick={v=>fmt(Math.floor(v/60))+':'+String(v%60).padStart(2,'0')} formatValue={playDuration}/>:
        <AsyncState className="overall-no-time" kind="empty">{noPlayTime}</AsyncState>}
  </section>
}
function VersionTable({rows,period}:{rows:StoreVersion[];period:Period}){
  const labels=[installs,updates,launches,playTimeLabel,average]
  return <section className="release-card project-versions">
    <div className="project-stat-head"><h2>{versions}</h2><span>{t('Last ','Останні ')}{period}{t(' days',' днів')} · UTC</span></div>
    <p>{t('Installs and updates are from consoles. Web Store does not report the game version.','Встановлення й оновлення з консолей. Вебмагазин не передає версію гри.')}</p>
    {!rows.length?<AsyncState kind="empty">{empty}</AsyncState>:
      <table className="project-version-table" aria-label={versions} role="table">
        <thead role="rowgroup"><tr role="row"><th scope="col" role="columnheader">{t('Version','Версія')}</th>{labels.map(label=><th key={label} scope="col" role="columnheader">{label}</th>)}</tr></thead>
        <tbody role="rowgroup">{rows.map(v=><tr key={v.version} role="row"><th scope="row" role="rowheader">v{formatGameVersion(v.version)}</th>
          {[fmt(v.installs),fmt(v.updates),fmt(v.plays),playDuration(reportedMinutes(v)),averageDuration(v)].map((value,k)=>
            <td role="cell" key={k}><small aria-hidden="true">{labels[k]}</small><b>{value}</b></td>)}
        </tr>)}</tbody>
      </table>}
  </section>
}
function Metrics({data:g,period,metric,setMetric,filters}:{data:StoreMetrics;period:Period;metric:number;setMetric:(m:number)=>void;filters:DownloadFilters}){
 const row=(field:'installs'|'updates')=>{
   const downloads=sum(g.days.map(d=>sum(d.console.map(v=>v[field]))))
   const viaWeb=field==='installs'?g.installs:g.updates
   return [fmt(viaWeb+downloads),t(`${fmt(viaWeb)} web · ${fmt(downloads)} console`,`${fmt(viaWeb)} з вебу · ${fmt(downloads)} з консолі`)]
 }
 const metrics=[
   [installs,...row('installs')],[updates,...row('updates')],
   [players,fmt(period===7?g.active7:g.active30),t('Unique Arclet IDs','Унікальні Arclet ID')],
   [playTimeLabel,playDuration(reportedMinutes(g)),reportedMinutes(g)===undefined?t('No synced sessions','Немає синхронізованих сеансів'):
    t(`Avg. ${averageDuration(g)} per session`,`У середньому ${averageDuration(g)} за сеанс`)]
 ]
 return <>
  <dl className="overall-totals">{metrics.map(([label,value,note],i)=><div className={'release-card'+(i===3?' play-time-total':'')} key={label}><dt>{label}</dt><dd>{value}</dd><dd>{note}</dd></div>)}</dl>
  <div className="overall-charts"><Downloads days={g.days} {...filters}/><Activity days={g.days} metric={metric} setMetric={setMetric}/></div>
  <VersionTable rows={g.versions} period={period}/>
  <details className="overall-help"><summary>{t('How metrics are counted','Як рахуються показники')}</summary>
    <p>{t('Active players count unique Arclet IDs with a reported launch. Each point covers the trailing 7 days and counts each player under their most recently launched version. Offline and hidden activity are excluded. The current UTC day is still in progress.','Активні гравці — унікальні Arclet ID із зареєстрованим запуском. Кожна точка охоплює останні 7 днів, а версія визначається за останнім запуском гравця в цьому вікні. Приховані й офлайн-запуски не враховуються. Поточний день за UTC ще триває.')}</p>
    <p>{playTimeHelp}</p>
  </details>
 </>
}

export function ProjectAnalytics({game}:{game:string}){
 const [period,setPeriod]=useState<Period>(30)
 const [revision,retry]=useState(0)
 const [state,setState]=useState<{status:'loading'|'unavailable'|'error'}|{status:'ready';data:StoreMetrics}>({status:'loading'})
 const [activity,setActivity]=useState<number>()
 const [event,setEvent]=useState(0),[source,setSource]=useState(0)
 useEffect(()=>{
   const ac=new AbortController()
   apiFetch('/api/v1/id/store-analytics',{method:'POST',headers:{'Content-Type':'application/json'},
     body:JSON.stringify(period===30?{game}:{game,period}),signal:ac.signal})
     .then(async r=>{
       if(!r.ok)throw Error()
       const json=await r.json()
       if(ac.signal.aborted)return
       const result=json.storeAnalytics
       if(result==null||(Array.isArray(result)&&result.length===0)){setState({status:'unavailable'});return}
       const found=result[0] as StoreMetrics
       if(!Array.isArray(result)||found?.game!==game||!Array.isArray(found.days)||found.days.length!==period||!Array.isArray(found.versions)||
          found.days.some(d=>!Number.isFinite(Date.parse(d.day+'T00:00:00Z'))||!Array.isArray(d.active)||!Array.isArray(d.console)))throw Error()
       setState({status:'ready',data:found})
     }).catch(()=>{if(!ac.signal.aborted)setState({status:'error'})})
   return ()=>ac.abort()
 },[game,period,revision])
 const data=state.status==='ready'?state.data:undefined
 function choose(i:number){
   const next=i?30:7
   if(next!==period){setState({status:'loading'});setPeriod(next)}
 }
 return <div className="analytics-overview project-stats" aria-label={title} role="region">
   <div className="overall-controls"><span>{data&&dayLabel(data.days[0].day)+' – '+dayLabel(data.days.at(-1)!.day)+' · UTC'}</span>
     <Toggle name={t('Period','Період')} className="project-period" labels={[t('7 days','7 днів'),t('30 days','30 днів')]} index={period===30?1:0} choose={choose}/>
   </div>
   {state.status==='error'?<AsyncState kind="error" className="release-card" retry={{className:'release-action',label:t('Retry','Повторити'),onClick:()=>{setState({status:'loading'});retry(n=>n+1)}}}>
      {t('Could not load analytics. Check your Arclet ID session and try again.','Не вдалося завантажити аналітику. Перевірте сеанс Arclet ID і спробуйте знову.')}
    </AsyncState>:state.status==='unavailable'?<AsyncState kind="empty" className="release-card">
      {t('This game is unavailable to your Arclet ID.','Ця гра недоступна для вашого Arclet ID.')}
    </AsyncState>:data?<Metrics data={data} period={period} metric={activity??(reportedMinutes(data)===undefined?1:0)} setMetric={setActivity} filters={{event,source,setEvent,setSource}}/>:
    <AsyncState kind="loading">{t('Loading analytics…','Завантаження аналітики…')}</AsyncState>}
 </div>
}
