import {pageURL} from './site-hosts'
import {apiFetch} from './api'
import {PlayerAchievementPresentation,useAchievementPresentation} from './player-achievement-presentation'
import {storeGamePath} from './site-route'
import {useEffect,useState,type ReactNode} from 'react'
import {AsyncState} from './async-state'
import {GameIcon} from './cover'
import {language,localized,t} from './language'
import {playDuration} from './play-time'
import {useStoreCatalog,type CatalogGame} from './store-catalog'
import './profile-activity.css'

type Achievement={code:string;title:string;goal:number;progress:number}
type Game={
 game:string;title?:string;last_played:string|null;play_minutes:number|null;
 achievements:Achievement[];unlocked_count?:number;declared_count?:number;declared_earned?:number
}
type Result={recent:Game[];has_older_achievements?:boolean}
type Response={data:Result}|{unavailable:true}|{error:true}
const url='/api/v1/id/profile-activity'
const count=(value:number)=>value.toLocaleString(language)

function LastPlayed({value}:{value:string|null}){
 if(!value)return <span>{t('Last played date unavailable','Дата останнього запуску невідома')}</span>
 const date=new Date(value), today=new Date()
 if(!Number.isFinite(date.valueOf()))return <span>{t('Last played date unavailable','Дата останнього запуску невідома')}</span>
 const yesterday=new Date(today)
 yesterday.setDate(yesterday.getDate()-1)
 const day=date.toDateString()
 const label=day===today.toDateString()?t('Played today','Грав сьогодні'):
  day===yesterday.toDateString()?t('Played yesterday','Грав учора'):
  t('Played ','Грав ')+date.toLocaleDateString(language,{day:'numeric',month:'long',year:date.getFullYear()===today.getFullYear()?undefined:'numeric'})
 return <time dateTime={value} title={date.toLocaleString(language,{dateStyle:'medium',timeStyle:'short'})}>{label}</time>
}

function CoverArt({title,published}:{title:string;published?:CatalogGame}){
 const [failed,fail]=useState(false)
 const initials=Array.from(title.trim()).slice(0,2).join('').toLocaleUpperCase(language)
 return <div className="activity-art" aria-hidden="true">
  {published?.cover&&!failed?<img src={published.cover} alt="" loading="lazy" decoding="async" onError={()=>fail(true)}/>:
   published?.icon_base64?<GameIcon icon={published.icon_base64}/>:initials}
 </div>
}

const marks=['✦','◆','◈']
function Achievements({game}:{game:Game}){
 const [open,setOpen]=useState(false)
 const {data:presentation,error}=useAchievementPresentation(game.game,open&&!!game.declared_count)
 const total=presentation?.total??game.declared_count
 const earned=game.achievements.filter(a=>a.progress>=a.goal&&a.goal>0)
 const unlocked=game.unlocked_count??earned.length
 if(game.unlocked_count===undefined&&!game.achievements.length&&!total)return null
 const label=t('Achievements','Досягнення')
 return <details className="activity-awards" onToggle={e=>setOpen(e.currentTarget.open)}>
  <summary>
   <span>{label}{total?<> · <strong>{count(presentation?.earned??game.declared_earned??0)} / {count(total)}</strong></>:game.unlocked_count!==undefined?<> · <strong>{count(unlocked)} {t('unlocked','здобуто')}</strong></>:null}</span>
   {earned.length>0&&<span className="activity-badges" aria-hidden="true">{earned.slice(0,3).map((a,i)=>
    <span key={a.code} title={a.title}>{marks[i]}</span>)}</span>}
  </summary>
  {error?<p role="alert">{t('Could not load achievements. Reopen to retry.','Не вдалося завантажити досягнення. Відкрийте ще раз.')}</p>:
    total&&!presentation?<p>{t('Loading achievements…','Завантажуємо досягнення…')}</p>:
    presentation?<PlayerAchievementPresentation data={presentation} game={game.game}/>:game.achievements.length>0?<ul>
   {game.achievements.map(a=><li key={a.code}><span>{a.title}</span><small>{count(a.progress)} / {count(a.goal)}</small></li>)}
  </ul>:<p>{t('No achievements unlocked yet.','Ще немає здобутих досягнень.')}</p>}
 </details>
}

function GameEntry({game,published}:{game:Game;published?:CatalogGame}){
 const name=localized(published?.name)
 const title=name&&name!==game.game?name:game.title||game.game
 const minutes=typeof game.play_minutes==='number'&&Number.isSafeInteger(game.play_minutes)&&game.play_minutes>=0?game.play_minutes:undefined
 return <article className="activity-game">
  <div className="activity-game-summary">
   <CoverArt key={published?.cover} title={title} published={published}/>
   <div className="activity-game-name">
    <h3>{published?<a href={pageURL(storeGamePath(game.game))}>{title}</a>:title}</h3>
    <small><LastPlayed value={game.last_played}/></small>
   </div>
   <div className="activity-game-total" data-missing={minutes===undefined}>
    <strong>{playDuration(minutes)}</strong>
    <small>{minutes===undefined?t('No data','Немає даних'):t('Total play time','Усього у грі')}</small>
   </div>
  </div>
  <Achievements game={game}/>
 </article>
}

export function ProfileActivity({olderAchievements}:{olderAchievements:()=>ReactNode}){
 const [response,setResponse]=useState<Response>()
 const [revision,retry]=useState(0)
 const [archive,setArchive]=useState(false)
 useEffect(()=>{
  const ctrl=new AbortController()
  apiFetch(url,{method:'POST',headers:{'Content-Type':'application/json'},body:'{}',signal:ctrl.signal})
   .then(async r=>{
    if(r.status===404){if(!ctrl.signal.aborted)setResponse({unavailable:true});return}
    if(!r.ok)throw Error()
    const result:Result=await r.json()
    if(!Array.isArray(result.recent))throw Error()
    if(!ctrl.signal.aborted)setResponse({data:result})
   })
   .catch(()=>{if(!ctrl.signal.aborted)setResponse({error:true})})
  return ()=>ctrl.abort()
 },[revision])
 const data=response&&'data' in response?response.data:undefined
 const unavailable=response&&'unavailable' in response
 const catalog=useStoreCatalog(!!data?.recent.length)
 return <section className="profile-recent" aria-labelledby="profile-recent-heading">
  <header>
   <h2 id="profile-recent-heading">{t('Recent activity','Нещодавня активність')}</h2>
   <p>{t('Games you played most recently','Ігри, які ти запускав останніми')}</p>
  </header>
  {!response?<AsyncState kind="loading">{t('Loading activity…','Завантажуємо активність…')}</AsyncState>:
   'error' in response?<AsyncState kind="error" retry={{label:t('Try again','Спробувати ще раз'),className:'id-btn',onClick:()=>{setResponse(undefined);retry(v=>v+1)}}}>
    {t('Could not load recent activity.','Не вдалося завантажити нещодавню активність.')}
   </AsyncState>:
   unavailable?<p>{t('Recent activity is currently unavailable.','Нещодавня активність наразі недоступна.')}</p>:
   !data?.recent.length?<AsyncState kind="empty">{t('No activity yet.','Активності ще немає.')}</AsyncState>:
   data.recent.map(g=><GameEntry key={g.game} game={g} published={catalog.games?.get(g.game)}/>)}
  {(unavailable||data?.has_older_achievements)&&<details className="activity-archive" onToggle={e=>setArchive(e.currentTarget.open)}>
   <summary>{t('Achievement history','Історія досягнень')}</summary>
   {archive&&olderAchievements()}
  </details>}
 </section>
}
