import {useEffect,useState,type ReactNode} from 'react'
import {AsyncState} from './async-state'
import {DeveloperWorkspaceLabel} from './developer-docs'
import {Dropdown} from './dropdown'
import {GameTitle} from './game-title'
import {language,localized,t} from './language'
import {useStoreCatalog} from './store-catalog'
import {Chart} from './store-charts'
import './analytics-overview.css'

type Period=7|30
type Totals={installs:number;updates:number;active_players:number}
type Game=Totals & {game:string;title:string}
type Day={date:string;web_installs:number;console_installs:number;active_players_7d:number}
type Overview=Totals & {days:Day[];games:Game[]}
const metrics=['installs','updates','active_players'] as const
const labels={
  installs:t('Installs','Встановлення'), updates:t('Updates','Оновлення'), active_players:t('Active players','Активні гравці')
}
const shortLabels={installs:t('installs','встановл.'),updates:t('updates','оновл.'),active_players:t('players','гравців')}
const number=(n:number)=>n.toLocaleString(language)
const date=new Intl.DateTimeFormat(language,{month:'short',day:'numeric',timeZone:'UTC'})
const dayLabel=(day:Day)=>date.format(new Date(day.date+'T00:00:00Z'))

function GameBreakdown({games,sort,setSort}:{games:Game[];sort:keyof Totals;setSort:(key:keyof Totals)=>void}){
  const catalog=useStoreCatalog()
  const rows=games.map(g=>{
    const published=catalog.games?.get(g.game)
    const name=localized(published?.name)
    return {...g,icon:published?.icon_base64,title:name&&name!==g.game?name:g.title||g.game}
  }).sort((a,b)=>b[sort]-a[sort]||a.title.localeCompare(b.title,language)||a.game.localeCompare(b.game))
  const sortLabel=t('Sort','Сортувати')
  return <section className="release-card overall-games" aria-labelledby="by-game">
    <header>
      <h2 id="by-game">{t('By game','За іграми')}</h2>
      <p>{t('Open a game for versions and more detail.','Відкрийте гру, щоб переглянути версії та подробиці.')}</p>
      <Dropdown className="overall-sort" label={t('Sort games by','Сортувати ігри за')} align="end"
        value={sort} options={metrics.map(value=>({value,label:sortLabel+': '+labels[value]+' ↓'}))}
        onChange={value=>setSort(value as keyof Totals)}/>
    </header>
    <div className="overall-columns" aria-hidden="true">
      <span>{t('Game','Гра')}</span>{metrics.map(key=><span key={key}>{labels[key]}</span>)}
    </div>
    {rows.map(g=><a key={g.game} className="overall-row" href={'/developer/games/'+encodeURIComponent(g.game)+'/?view=analytics'}>
      <GameTitle className="overall-name" title={<strong>{g.title}</strong>} icon={g.icon}
        initials={{className:'overall-icon',text:g.title.slice(0,2).toLocaleUpperCase(language)}}/>
      {metrics.map(key=><span key={key} className="overall-number">
        {number(g[key])} <small>{shortLabels[key]}</small>
      </span>)}
      <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2 8h12m-5-5 5 5-5 5"/></svg>
    </a>)}
  </section>
}

function Trends({days}:{days:Day[]}){
  const dates=days.map(d=>({day:d.date}))
  const installs=t('Installs over time','Динаміка встановлень')
  const web=t('Web Store','Вебмагазин'),consoleLabel=t('Console','Консоль')
  const unique=t('All games · deduplicated','Усі ігри · без повторів')
  return <div className="overall-charts">
    <section className="release-card">
      <h2>{installs}</h2>
      <p>{t('Daily installs by source','Щоденні встановлення за джерелами')}</p>
      <div className="overall-legend"><span>{web}</span><span>{consoleLabel}</span></div>
      <Chart overview mode="bars" days={dates} label={installs} series={[
        {key:'web',label:web,values:days.map(d=>d.web_installs)},
        {key:'console',label:consoleLabel,values:days.map(d=>d.console_installs)}
      ]}/>
    </section>
    <section className="release-card">
      <h2>{labels.active_players}</h2>
      <p>{t('Unique players in the trailing 7 days','Унікальні гравці за останні 7 днів на кожну дату')}</p>
      <div className="overall-legend"><span>{unique}</span></div>
      <Chart overview mode="area" days={dates} label={t('Weekly active players','Активні гравці за тиждень')}
        series={[{key:'players',label:unique,values:days.map(d=>d.active_players_7d)}]}/>
    </section>
  </div>
}

function MetricsHelp(){
  return <details className="overall-help">
    <summary>{t('How metrics are counted','Як рахуються показники')}</summary>
    <p>{t('Installs and updates combine confirmed Web Store downloads and direct downloads reported by compatible console firmware. The period includes today, which is still in progress (UTC).','Встановлення й оновлення включають підтверджені завантаження з вебмагазину та прямі завантаження, про які повідомила сумісна прошивка консолі. Поточний день за UTC ще триває й входить до періоду.')}</p>
    <p>{t('An active player is a unique Arclet ID with a reported launch. Offline and hidden activity is excluded. Each player counts once across all games for the selected period, but can appear in several game rows. Each point on the player chart covers the seven days ending on that date.','Активний гравець — це унікальний Arclet ID із зареєстрованим запуском. Офлайн-запуски та прихована активність не враховуються. За вибраний період гравець рахується один раз для всіх ігор, але може бути в кількох рядках. Кожна точка графіка охоплює сім днів до вказаної дати включно.')}</p>
  </details>
}

export function AnalyticsOverview({navigation}:{navigation:ReactNode}){
  const [period,setPeriod]=useState<Period>(30)
  const [sort,setSort]=useState<keyof Totals>('installs')
  const [revision,retry]=useState(0)
  const [data,setData]=useState<Overview>()
  const [error,setError]=useState(false)
  useEffect(()=>{
    const ac=new AbortController()
    fetch('/api/v1/id/store-analytics-overview',{method:'POST',headers:{'Content-Type':'application/json'},
      body:JSON.stringify({period}),signal:ac.signal})
      .then(async response=>{
        if(!response.ok)throw Error()
        const {overview}:{overview:Overview}=await response.json()
        if(!Array.isArray(overview?.games)||!Array.isArray(overview.days)||overview.days.length!==period||
          overview.days.some(d=>!Number.isFinite(Date.parse(d.date+'T00:00:00Z'))))throw Error()
        if(!ac.signal.aborted)setData(overview)
      })
      .catch(()=>{if(!ac.signal.aborted)setError(true)})
    return ()=>ac.abort()
  },[period,revision])
  function choose(next:Period){
    if(next===period)return
    setData(undefined)
    setError(false)
    setPeriod(next)
  }
  return <div className="analytics-overview">
    <header>
      <DeveloperWorkspaceLabel/>
      <h1>{t('Analytics','Аналітика')}</h1>
      <p>{t('Installs and player activity across your games.','Встановлення й активність гравців у ваших іграх.')}</p>
    </header>
    {navigation}
    <div className="overall-controls">
      <span>{data&&dayLabel(data.days[0])+' – '+dayLabel(data.days[period-1])+' · UTC'}</span>
      <div role="group" aria-label={t('Period','Період')}>
        {([7,30] as const).map(n=><button type="button" key={n} aria-pressed={period===n} onClick={()=>choose(n)}>
          {n}{t(' days',' днів')}
        </button>)}
      </div>
    </div>
    {error?<AsyncState kind="error" className="release-card" retry={{className:'release-action',label:t('Retry','Повторити'),onClick:()=>{setError(false);retry(n=>n+1)}}}>
      {t('Could not load analytics. Check your session and try again.','Не вдалося завантажити аналітику. Перевірте сеанс і спробуйте ще раз.')}
    </AsyncState>:!data?<AsyncState kind="loading">{t('Loading analytics…','Завантаження аналітики…')}</AsyncState>:
      !data.games.length?<AsyncState kind="empty" className="release-card">
        {t('No games are linked to your Arclet ID yet.','До вашого Arclet ID ще не прив’язано жодної гри.')}
      </AsyncState>:<>
        <dl className="overall-totals">{metrics.map(key=><div key={key} className="release-card">
          <dt>{labels[key]}</dt><dd>{number(data[key])}</dd>
          <dd>{key==='active_players'?t('Unique across all games','Без повторів між іграми'):t('Web Store + console','Вебмагазин + консоль')}</dd>
        </div>)}</dl>
        <Trends days={data.days}/>
        <GameBreakdown games={data.games} sort={sort} setSort={setSort}/>
        <MetricsHelp/>
      </>}
  </div>
}
