import {apiFetch,apiURL} from './api'
import {useEffect,useState,type FormEvent} from 'react'
import {Servers} from './admin-servers'
import {AsyncState} from './async-state'
import {BuildDetailsFacts} from './build-inspection'
import {TestBuild,assetSlots,assetURL,buildURL,submissionStatus,type Listing} from './developer-projects'
import {targetName,type Build} from './developer-releases'
import {DeveloperTabs} from './developer-tabs'
import {formatGameVersion as version} from './game-version'
import {language,t} from './language'
import {PolicyLabel} from './services'
import {pagePath,pageURL} from './site-hosts'
import {storeGamePath} from './site-route'
import {genreLabel,isStoreGenre} from './store-genres'
import './admin.css'

export type Role='admin'|'reviewer'
export const adminTitle=t('Arclet admin','Адмінка Arclet')
const roles:Record<Role,string>={admin:t('Administrator','Адміністратор'),reviewer:t('Reviewer','Рецензент')}
type Review = ({version:number;sha512:string;builds:Build[];listing_only:false}|{listing_only:true;removed_assets?:('cover'|'icon')[]}) & Listing & {id:number; project:string; title:string; description:string; nick:string; status:'review'|'approved'; dispatch_at:string|null; workflow_run:number|null; workflow_failed:boolean}
type Person={nick:string;role:Role;added_at:string;self:boolean}
type Entry={id:number;at:string;actor:string;action:string;target:string;detail:string}
type Fields=Record<string,string|number>
const actionsURL = (run:number|null) => `https://github.com/ostapyrih/Arclet-Store/actions/${run?`runs/${run}`:'workflows/publish.yml'}`

const when=new Intl.DateTimeFormat(language,{dateStyle:'medium',timeStyle:'short'})

class NoAccess extends Error{}
export async function admin<T=unknown>(action:string,fields:Fields={},signal?:AbortSignal):Promise<{admin?:T;value?:string;role?:Role;environment?:string}>{
  const response=await apiFetch('/api/v1/id/admin',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action,...fields}),signal})
  if(response.status===401||response.status===403)throw new NoAccess(t('You do not have access to this page.','У вас немає доступу до цієї сторінки.'))
  if(response.status===404)throw Error(t('There is no Arclet ID with this name.','Немає Arclet ID з таким іменем.'))
  if(response.status===422)throw Error(t('This build cannot be published: its SDK is too old or its achievements are not ready. Request changes.','Цю збірку не можна опублікувати: її SDK застарий або досягнення не готові. Запросіть зміни.'))
  if(response.status===409&&/server/i.test(action))throw Error(t('Check the name and the address. Each address can be added once and must not be behind a proxy.','Перевірте назву й адресу. Кожну адресу можна додати один раз, і вона не може бути за проксі.'))
  if(response.status===409)throw Error(action==='setRole'
    ?t('Arclet needs at least one administrator.','В Arclet має бути хоча б один адміністратор.')
    :t('This submission has already changed. Refresh the page.','Ця заявка вже змінилася. Оновіть сторінку.'))
  if(action.startsWith('publish')&&response.status===503)throw Error(t('Publishing via GitHub Actions is not configured.','Публікацію через GitHub Actions не налаштовано.'))
  if(action.startsWith('publish')&&response.status===502)throw Error(t('GitHub did not confirm the run. Check Actions; you can retry in 5 minutes.','GitHub не підтвердив запуск. Перевірте Actions; повторити можна за 5 хвилин.'))
  if(!response.ok)throw Error(t('The admin site is temporarily unavailable.','Адмінка тимчасово недоступна.'))
  return response.json()
}

// Loads one page of the site and repeats the load after every change.
export function useAdmin<T>(action:string){
  const [data,setData]=useState<T>()
  const [dev,setDev]=useState(false)
  const [error,setError]=useState('')
  const [lost,setLost]=useState('')
  const [info,setInfo]=useState('')
  const [busy,setBusy]=useState(false)
  const [revision,setRevision]=useState(0)
  useEffect(()=>{
    const ctrl=new AbortController()
    admin<T>(action,{},ctrl.signal).then(reply=>{
      if(ctrl.signal.aborted)return
      setData(reply.admin);setDev(reply.environment==='development');setLost('')
    }).catch(reason=>{if(!ctrl.signal.aborted)setLost(reason instanceof Error?reason.message:String(reason))})
    return ()=>ctrl.abort()
  },[action,revision])
  const reload=()=>setRevision(n=>n+1)
  const refresh=()=>{setError('');setInfo('');reload()}
  async function perform(work:()=>Promise<void>,message:string){
    if(busy)return
    setBusy(true);setError('');setInfo('')
    try{await work();setInfo(message)}
    catch(reason){setError(reason instanceof Error?reason.message:t('Connection unavailable.','Немає з’єднання.'))}
    finally{setBusy(false);setRevision(n=>n+1)}
  }
  const status=<>
    {(error||lost)&&<AsyncState kind="error" className="dev-notice">{error||lost}</AsyncState>}
    {info&&<p className="dev-notice" role="status">{info}</p>}
    {!data&&!lost&&<p>{t('Loading…','Завантаження…')}</p>}
  </>
  return {data,dev,busy,perform,refresh,reload,status}
}

function Reviews(){
  const {data:queue,dev,busy,perform,refresh,status}=useAdmin<Review[]>('queue')
  return <div className="dev-panel">
    <header className="dev-heading">
      <h2>{t('Review queue','Черга перевірки')}</h2>
      <button className="dev-secondary" onClick={refresh}>{t('Refresh','Оновити')}</button>
    </header>
    {status}
    {queue&&!queue.length&&<p>{t('No submissions to review.','Немає заявок на перевірку.')}</p>}
    {queue?.map(item=>{
      const approved=item.status==='approved'
      const retry=approved&&(item.workflow_failed||(
        item.workflow_run===null&&item.dispatch_at!==null&&Date.now()-Date.parse(item.dispatch_at)>=300_000
      ))
      return <article className="dev-review" key={item.id}>
      <h3>{item.title_en||item.title} · {item.listing_only?t('Store listing','Сторінка в магазині'):version(item.version)}</h3>
      <p>{item.project} · {item.nick}{item.listing_only?'':' · '+item.builds.map(b=>targetName(b.target)).join(', ')}{isStoreGenre(item.genre)&&` · ${genreLabel(item.genre)}`}</p>
      {item.listing_only
        ?<p><a href={pageURL(storeGamePath(item.project))}>{t('Compare with the published listing','Порівняти з опублікованою сторінкою')}</a></p>
        :<><PolicyLabel flags={item.builds[0].policy}/>{item.builds.map(b=><div key={b.sha512}><h4>{targetName(b.target)} · <a href={apiURL(buildURL(item.project,b.sha512))}>{t('Download build','Завантажити збірку')}</a></h4>
          <BuildDetailsFacts compatibility={b.compatibility} inspection={b.package_inspection}/></div>)}
          <TestBuild game={item.project} digest={item.sha512} builds={item.builds}/></>}
      <p>{item.description_en||item.description}</p>
      {item.title_en&&item.title&&item.title!==item.title_en&&<p lang="uk">{item.title}</p>}
      {item.description_en&&item.description&&<p lang="uk">{item.description}</p>}
      <div className="developer-images">
        {Object.entries(assetSlots).map(([slot,label])=>item.assets[slot]&&
          <img key={slot} src={apiURL(assetURL(item.project,item.assets[slot]))} alt={label}/>)}
      </div>
      {!item.listing_only&&<>
        <p>{t('Test in Studio:','Тестування у Studio:')} <code>{`./arclet run ${item.project}.arc --test-build`}</code></p>
      </>}
      {item.listing_only&&item.removed_assets?.some(slot=>!item.assets[slot])&&
        <p>{t('Remove from Store:','Прибрати з магазину:')} {item.removed_assets.filter(slot=>!item.assets[slot]).map(slot=>assetSlots[slot]).join(', ')}</p>}
      {item.status==='review'&&<form onSubmit={event=>{
        event.preventDefault()
        const comment=String(new FormData(event.currentTarget).get('comment'))
        void perform(async()=>{await admin('changes',{job:item.id,detail:comment})},t('Changes requested.','Зміни запитано.'))
      }}>
        <label>{t('Review feedback','Коментар до перевірки')} <textarea name="comment" maxLength={500} required/></label>
        <button disabled={busy}>{t('Request changes','Запросити зміни')}</button>
      </form>}
       {item.listing_only&&approved&&(!item.dispatch_at||retry)&&<button type="button" disabled={dev||busy}
         onClick={()=>void perform(async()=>{await admin('publishListing',{job:item.id})},t('Listing sent to the Store. The build is unchanged.','Лістинг надіслано в магазин. Збірка не змінюється.'))}>
         {dev?t('Publish in Production','Публікація лише в Production'):retry?t('Retry listing publication','Повторити публікацію лістингу'):t('Publish listing','Опублікувати лістинг')}
       </button>}
       {approved&&(!item.listing_only||!!item.dispatch_at)&&<p>
         {item.workflow_failed?t('Publication failed.','Не вдалося опублікувати.')
           :retry?t('GitHub did not confirm the run.','GitHub не підтвердив запуск.')
           :submissionStatus.approved}{' '}
         <a href={actionsURL(item.workflow_run)}>{t('View GitHub Actions','Переглянути GitHub Actions')}</a>
       </p>}
       {item.listing_only&&item.status==='review'&&<button type="button" disabled={busy}
         onClick={()=>void perform(async()=>{await admin('approveListing',{job:item.id})},t('Listing approved. Nothing was published.','Лістинг схвалено. Опубліковану сторінку не змінено.'))}>
         {t('Approve listing','Схвалити лістинг')}
       </button>}
       {!item.listing_only&&(!approved||retry)&&<button disabled={dev||busy}
         onClick={()=>void perform(async()=>{await admin('publish',{job:item.id})},t('Release sent to GitHub Actions.','Випуск надіслано в GitHub Actions.'))}>
         {dev?t('Publish in Production','Публікація лише в Production'):retry?t('Retry publishing','Повторити публікацію'):t('Publish to Store','Опублікувати в магазині')}
       </button>}
     </article>})}
  </div>
}

function Staff(){
  const {data:people,busy,perform,status}=useAdmin<Person[]>('staff')
  const setRole=(nick:string,role:Role|'',message:string)=>perform(async()=>{await admin('setRole',{nick,text:role})},message)
  function add(event:FormEvent<HTMLFormElement>){
    event.preventDefault()
    const form=event.currentTarget, fields=new FormData(form)
    const nick=String(fields.get('nick')).trim().replace(/^@/,''), role=String(fields.get('role')) as Role
    void perform(async()=>{await admin('setRole',{nick,text:role});form.reset()},t(`@${nick} is now staff.`,`@${nick} тепер у команді.`))
  }
  function remove(person:Person){
    if(confirm(person.self
      ?t('Remove yourself? You will lose access to this site.','Прибрати себе? Ви втратите доступ до адмінки.')
      :t(`Remove @${person.nick} from the team?`,`Прибрати @${person.nick} з команди?`)))
      void setRole(person.nick,'',t(`@${person.nick} removed.`,`@${person.nick} прибрано.`))
  }
  return <div className="dev-panel">
    <header className="dev-heading"><h2>{t('Team','Команда')}</h2></header>
    <p>{t('A reviewer sees only the review queue. An administrator also manages the team and reads the log.',
      'Рецензент бачить лише чергу перевірки. Адміністратор ще керує командою й бачить журнал.')}</p>
    {status}
    <ul className="admin-list">{people?.map(person=><li key={person.nick}>
      <strong>@{person.nick}{person.self&&<small> · {t('you','ви')}</small>}</strong>
      <select aria-label={t('Role of','Роль')+' @'+person.nick} value={person.role} disabled={busy}
        onChange={event=>void setRole(person.nick,event.target.value as Role,t('Role changed.','Роль змінено.'))}>
        {Object.entries(roles).map(([id,label])=><option key={id} value={id}>{label}</option>)}
      </select>
      <button className="dev-secondary" disabled={busy} onClick={()=>remove(person)}>{t('Remove','Прибрати')}</button>
    </li>)}</ul>
    <form className="admin-add" onSubmit={add}>
      <label>Arclet ID <input name="nick" required maxLength={32} autoComplete="off"/></label>
      <label>{t('Role','Роль')} <select name="role" defaultValue="reviewer">
        {Object.entries(roles).reverse().map(([id,label])=><option key={id} value={id}>{label}</option>)}
      </select></label>
      <button disabled={busy}>{t('Add','Додати')}</button>
    </form>
  </div>
}

function describe({action,target,detail}:Entry){
  switch(action){
  case 'setRole':return detail
    ?t(`made @${target} ${detail==='admin'?'an administrator':'a reviewer'}`,`призначає @${target}: ${roles[detail as Role]?.toLowerCase()}`)
    :t(`removed @${target} from the team`,`прибирає @${target} з команди`)
  case 'changes':return t(`requested changes in ${target}`,`просить зміни в ${target}`)
  case 'approveListing':return t(`approved the listing of ${target}`,`схвалює лістинг ${target}`)
  case 'publish':return t(`published ${target}`,`публікує ${target}`)
  case 'publishListing':return t(`published the listing of ${target}`,`публікує лістинг ${target}`)
  case 'addServer':return t(`added the server ${target} (${detail})`,`додає сервер ${target} (${detail})`)
  case 'serverCode':return t(`made a new command for the server ${target}`,`створює нову команду для сервера ${target}`)
  case 'renameServer':return t(`renamed the server ${target} to ${detail}`,`перейменовує сервер ${target} на ${detail}`)
  case 'drainServer':return detail==='drain'?t(`took the server ${target} out of service`,`виводить сервер ${target} з роботи`):t(`returned the server ${target} to service`,`повертає сервер ${target} в роботу`)
  case 'removeServer':return t(`removed the server ${target}`,`прибирає сервер ${target}`)
  default:return `${action} ${target}`
  }
}

function Log(){
  const {data,status}=useAdmin<Entry[]>('log')
  const [older,setOlder]=useState<Entry[]>([])
  const [more,setMore]=useState(true)
  const [error,setError]=useState('')
  const entries=[...data??[],...older]
  async function load(){
    try{
      const next=(await admin<Entry[]>('log',{cursor:entries[entries.length-1].id})).admin??[]
      setOlder(list=>[...list,...next]);setMore(next.length===50);setError('')
    }catch(reason){setError(reason instanceof Error?reason.message:String(reason))}
  }
  return <div className="dev-panel">
    <header className="dev-heading"><h2>{t('Log','Журнал')}</h2></header>
    {status}
    {data&&!data.length&&<p>{t('Nothing has happened yet.','Поки нічого не відбулося.')}</p>}
    <ol className="admin-log">{entries.map(entry=><li key={entry.id}>
      <time dateTime={entry.at}>{when.format(new Date(entry.at))}</time>
      <span><strong>{entry.actor?'@'+entry.actor:t('The server operator','Оператор сервера')}</strong> {describe(entry)}
        {entry.action==='changes'&&entry.detail&&<q>{entry.detail}</q>}</span>
    </li>)}</ol>
    {error&&<AsyncState kind="error" className="dev-notice">{error}</AsyncState>}
    {(data?.length??0)===50&&more&&<button className="dev-secondary" onClick={()=>void load()}>{t('Show older','Показати старіші')}</button>}
  </div>
}

export function Admin({role}:{role?:Role}){
  if(!role)return <div className="developer"><div className="dev-panel">
    <h2>{t('This page is for the Arclet team','Ця сторінка для команди Arclet')}</h2>
    <p>{t('Your games and builds are in the Developer Console.','Ваші ігри та збірки — у кабінеті розробника.')}</p>
    <a href={pageURL('/developer/')}>{t('Open the Developer Console','Відкрити кабінет розробника')}</a>
  </div></div>
  const page=role==='admin'&&pagePath().match(/^\/admin\/(team|servers|log)\/$/)?.[1]||'review'
  return <div className="developer admin">
    {role==='admin'&&<DeveloperTabs label={adminTitle} active={page} tabs={[
      {id:'review',label:t('Review','Перевірка'),href:pageURL('/admin/')},
      {id:'team',label:t('Team','Команда'),href:pageURL('/admin/team/')},
      {id:'servers',label:t('Servers','Сервери'),href:pageURL('/admin/servers/')},
      {id:'log',label:t('Log','Журнал'),href:pageURL('/admin/log/')}
    ]}/>}
    {page==='team'?<Staff/>:page==='servers'?<Servers/>:page==='log'?<Log/>:<Reviews/>}
  </div>
}
