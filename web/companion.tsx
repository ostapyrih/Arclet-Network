import {JavaImport} from './java-import'
import {Cover,GameIcon} from './cover'
import {useEffect,useState,useRef} from 'react'
import {localized,t} from './language'
import {iconURL,mediaURL,screenshotURLs,storeBase as base} from './store-media'

type Job={id:number,operation:string,state:string,game:string,title?:string,nick:string,detail:string}
type Device={number:number,name?:string,owner:boolean,online:boolean,firmware:string,free:number,games:Record<string,number>,titles?:Record<string,string>,queue:Job[]}
type Game={
 id:string,name:{uk:string,en:string},description:{uk:string,en:string},genre:string,author:string,version:string,size:number,
 kind?:string,cover?:string,icon_base64?:string,screenshots?:string[],publisher?:string,license?:string,source_url?:string,min_system?:string,
 display?:string[],requires?:{axes?:number,features?:string[]},uses?:{features?:string[]},match?:string
}
function gameCover(g:Game){
 const src=mediaURL(g.cover)
 if(iconURL(g.icon_base64))return <div key={g.icon_base64} className="icon-art"><GameIcon icon={g.icon_base64}/></div>
 return <Cover key={src} src={src}/>
}
const labels:Record<string,string>={test:t('Private test','Приватний тест'),import:t('Import Java ME','Імпорт Java ME'),pending:t('Awaiting owner approval','Очікує підтвердження власника'),queued:t('Queued','У черзі'),running:t('In progress','Виконується'),install:t('Install','Встановити'),remove:t('Uninstall','Видалити'),update:t('Update','Оновити')}
const size=(n:number)=>Math.ceil(n/1024)+' KiB'
export const consoleLabel=(d:{number:number,name?:string})=>d.name||`Arclet ${d.number}`
const consoleName=(d:Device)=>`${consoleLabel(d)} · ${d.owner?t('Owner','Власник'):t('Player','Гравець')}`
const consoleStatus=(d:Device)=>`${d.online?t('Online','Онлайн'):t('Offline','Офлайн')} · ${d.firmware?`OS ${d.firmware} · ${size(d.free)} ${t('free','вільно')}`:t('Waiting for console data','Очікуємо дані з консолі')}`
const category=(g:Game)=>({arcade:t('Arcade','Аркада'),rpg:t('Role-playing','Рольова гра')} as Record<string,string>)[g.genre]||g.genre
const capabilityNames:Record<string,string>={
 mono:t('Monochrome graphics','Монохромна графіка'),color:t('Color graphics','Кольорова графіка'),
 audio:t('Audio','Звук'),net:t('Network access','Доступ до мережі'),sd:t('SD card','Карта SD'),
 rumble:t('Vibration','Вібрація'),local:t('Nearby multiplayer','Локальна мережева гра')
}
function capabilities(g:Game){
 const features=new Set([...(g.display||[]),...(g.requires?.features||[]),...(g.uses?.features||[])])
 const values=Array.from(features,key=>capabilityNames[key]||key)
 if(g.match)values.push(t('Online multiplayer','Онлайн-мультиплеєр'))
 if(g.requires?.axes)values.push(t('Analog controls','Аналогове керування'))
 return values.join(', ')
}
const activeJob=(j:Job)=>['pending','queued','running'].includes(j.state)
const hasJob=(d:Device,game:string)=>d.queue.some(j=>j.game===game&&activeJob(j))
function installOperation(d:Device,g:Game){
 if(!(g.id in d.games))return 'install'
 const version=g.version.split('.').reduce((n,v)=>n*256+Number(v),0)
 if(d.games[g.id]<version)return 'update'
}
async function api(op:string,body:object={}){
 const r=await fetch('/api/v1/id/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)})
 if(!r.ok)throw Error(op==='console-name'
   ?t('Could not rename the console. Check the name and your session.','Не вдалося перейменувати консоль. Перевірте назву й сеанс.')
   :r.status===409?t('This game already has an active job.','Для цієї гри вже є активне завдання.'):t('Check your session and the job queue.','Перевірте сеанс і чергу завдань.'))
 return r.json()
}
function ConsoleSettings({device,busy,rename}:{device:Device,busy:boolean,rename:(name:string)=>Promise<boolean>}){
 const [draft,setDraft]=useState<string>()
 const name=(draft??consoleLabel(device)).trim()
 const valid=name.length>0&&new TextEncoder().encode(name).length<=48
 return <details className="console-settings">
  <summary>{t('Console settings','Налаштування консолі')}</summary>
  <form onSubmit={async event=>{
   event.preventDefault()
   if(!busy&&valid&&name!==consoleLabel(device)&&await rename(name))setDraft(undefined)
  }}>
   <label>{t('Console name','Назва консолі')}
    <input value={draft??consoleLabel(device)} maxLength={48} onChange={event=>setDraft(event.target.value)} required disabled={busy}/>
   </label>
   <button disabled={busy||!valid||name===consoleLabel(device)}>{t('Save name','Зберегти назву')}</button>
  </form>
 </details>
}
function ProductDetails({game:g}:{game:Game}){
 const screenshots=screenshotURLs(g.screenshots)
 const facts=[
  [t('Author','Автор'),g.author],
  [t('Publisher','Видавець'),g.publisher],
  [t('Genre','Жанр'),category(g)],
  [t('Version','Версія'),g.version],
  [t('Download size','Розмір файлу'),size(g.size)],
  [t('Game ID','ID гри'),g.id],
  [t('Capabilities','Можливості'),capabilities(g)],
  [t('Minimum Arclet OS','Мінімальна версія Arclet OS'),g.min_system==='0.0.0'?undefined:g.min_system],
  [t('License','Ліцензія'),g.license],
 ]
 const source=/^https:\/\//i.test(g.source_url||'')?g.source_url:undefined
 return <div className="product-details">
  {screenshots.length>=2&&<section aria-labelledby="screenshots-title">
   <h2 id="screenshots-title">{t('Screenshots','Скріншоти')}</h2>
   <ul className="screenshot-gallery">{screenshots.map((src,i)=><li key={src}>
    <a href={src} target="_blank" rel="noopener">
     <img src={src} loading="lazy" alt={`${localized(g.name)} · ${t('Screenshot','Скріншот')} ${i+1}`}/>
    </a>
   </li>)}</ul>
  </section>}
  <section aria-labelledby="product-info-title">
   <h2 id="product-info-title">{t('Game information','Інформація про гру')}</h2>
   <dl>{facts.filter(([,value])=>value).map(([label,value])=><div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
   {source&&<a href={source}>{t('Source code','Вихідний код')}</a>}
  </section>
 </div>
}
export function Companion({nick,shop=false}:{nick?:string,shop?:boolean}){
 const [games,setGames]=useState<Game[]>([])
 const [devices,setDevices]=useState<Device[]>()
 const storageKey='arclet-console-'+nick
 const [selected,select]=useState(()=>shop?0:Number(sessionStorage.getItem(storageKey)))
 const [hash,setHash]=useState(location.hash)
 const [loading,setLoading]=useState(shop)
 const [query,search]=useState('')
 const [genre,filter]=useState('')
 const [error,setError]=useState('')
 const [offline,setOffline]=useState(false)
 const [busy,setBusy]=useState(false)
 const [target,setTarget]=useState<Game>()
 const [feedback,setFeedback]=useState<{game:string,text:string,error?:boolean}>()
 const dialog=useRef<HTMLDialogElement>(null)
 const serial=useRef(0)
 const d=devices?.find(x=>x.number===selected)??devices?.[0]
 const queue=d?.queue.filter(activeJob)??[]
 async function refresh(){
  const n=++serial.current
  const data:{devices:Device[]}=await api('devices')
  if(serial.current===n)setDevices(data.devices)
  return data.devices
 }
 useEffect(()=>{
  if(target&&!dialog.current?.open)dialog.current?.showModal()
 },[target])
 useEffect(()=>{
  if(!shop)return
  const onHash=()=>{setHash(location.hash);window.scrollTo(0,0)}
  window.addEventListener('hashchange',onHash)
  fetch(base+'catalog.json',{credentials:'omit'}).then(r=>r.json()).then(data=>setGames(data.games.filter((g:Game)=>g.kind!=='system'))).catch(()=>setOffline(true)).finally(()=>setLoading(false))
  return ()=>window.removeEventListener('hashchange',onHash)
 },[shop])
 useEffect(()=>{
  if(!nick)return
  const load=()=>refresh().catch(()=>{if(!shop)setError(t('Could not refresh the console list.','Не вдалося оновити список консолей.'))})
  load()
  const timer=setInterval(load,10000)
  return ()=>clearInterval(timer)
 },[nick,shop])
 async function send(op:string,body:object){
  if(!d||busy)return false
  setBusy(true);setError('')
  try{await api(op,{console:d.number,...body});await refresh();return true}
  catch(e){setError(e instanceof Error?e.message:t('Connection unavailable','Немає з’єднання'));return false}
  finally{setBusy(false)}
 }
 function removeGame(destination:Device,game:string){
  const active=hasJob(destination,game)
  return <button disabled={busy||active} onClick={()=>{
    const title=destination.titles?.[game]||game
    if(confirm(t(`Uninstall ${title} from ${consoleLabel(destination)}? Save data will be kept.`,`Видалити ${title} з консолі «${consoleLabel(destination)}»? Збереження залишаться.`)))send('enqueue',{game,operation:'remove'})
   }}>{active?labels.queued:destination.owner?labels.remove:t('Request uninstall','Запит на видалення')}</button>
 }
 const picker=<>
 {error&&<p role="alert">{error}</p>}
  {d&&<><label>{t('Console','Консоль')}<select value={d.number} onChange={e=>{select(Number(e.target.value));sessionStorage.setItem(storageKey,e.target.value)}}>{devices?.map(x=><option key={x.number} value={x.number}>{consoleName(x)}</option>)}</select></label>
 <p>{consoleStatus(d)}</p>
 </>}
 </>
 if(!shop)return <section className="store">
  <h1>{t('My consoles','Мої консолі')}</h1>
 {picker}
 {d?.owner&&<ConsoleSettings key={d.number} device={d} busy={busy} rename={text=>send('console-name',{action:'rename',text})}/>}
  {d?<><h2>{t('Queue','Черга')}{queue.length>0&&` (${queue.length})`}</h2>
  {!queue.length&&<p>{t('No active jobs.','Немає активних завдань.')}</p>}
 {queue.map(j=><article key={j.id}><b>{labels[j.operation]} · {j.title||d.titles?.[j.game]||j.game}</b> @{j.nick}
  <p>{labels[j.state]} {j.detail.startsWith('need:')?t(`Free up ${size(Number(j.detail.slice(5)))} more`,`Звільніть ще ${size(Number(j.detail.slice(5)))}`):j.detail==='expired'?t('The file expired after 24 hours. Upload it again.','Файл прострочено через 24 години. Завантажте його знову.'):j.detail==='download'?t('Downloading','Завантаження'):j.detail}</p>
  {d.owner&&j.state==='pending'&&<><button disabled={busy} onClick={()=>send('accept',{job:j.id})}>{t('Approve','Підтвердити')}</button><button className="link" disabled={busy} onClick={()=>send('reject',{job:j.id})}>{t('Decline','Відхилити')}</button></>}
  {['pending','queued'].includes(j.state)&&(j.nick===nick||(d.owner&&j.state==='queued'))&&<button className="link" disabled={busy} onClick={()=>send('cancel',{job:j.id})}>{t('Cancel','Скасувати')}</button>}
 </article>)}
 <JavaImport key={d.number} number={d.number} owner={d.owner} refresh={async()=>{await refresh()}}/>
  <h2>{t('Library','Бібліотека')}</h2>
 {Object.keys(d.games).map(id=><article key={id}>{d.titles?.[id]||id} {removeGame(d,id)}</article>)}
  {!Object.keys(d.games).length&&<p>{t('No games installed.','Немає встановлених ігор.')}</p>}</>:<p>{nick?t('Link a console to manage its games.','Прив’яжіть консоль, щоб керувати іграми.'):t('Sign in with Arclet ID to install games.','Увійдіть в Arclet ID, щоб встановлювати ігри.')}</p>}
 </section>

 const visible=games.filter(g=>(!genre||g.genre===genre)&&
   [g.name.uk,g.name.en,g.author,g.publisher,g.id].join(' ').toLowerCase().includes(query.trim().toLowerCase()))
 const detail=games.find(g=>hash==='#'+encodeURIComponent(g.id))
 const featured=games.find(g=>g.genre==='rpg')??games[0]
 async function queueInstall(g:Game,destination:Device){
  const operation=installOperation(destination,g)
  if(busy||!operation||hasJob(destination,g.id))return
  dialog.current?.close()
  setFeedback(undefined)
  setBusy(true)
  try{
   await api('enqueue',{console:destination.number,game:g.id,operation})
   setFeedback({game:g.id,text:destination.owner?t(`Added to the queue for ${consoleLabel(destination)}.`,`Додано до черги консолі «${consoleLabel(destination)}».`):t(`Request sent to the owner of ${consoleLabel(destination)}.`,`Запит надіслано власнику консолі «${consoleLabel(destination)}».`)})
  }catch(e){
   setFeedback({game:g.id,error:true,text:e instanceof Error?e.message:t('Connection unavailable','Немає з’єднання')})
  }finally{
   await refresh().catch(()=>{})
   setBusy(false)
  }
 }
 async function startInstall(g:Game){
  setFeedback(undefined)
  if(devices&&devices.length>1){
   setTarget(g)
   return
  }
  setBusy(true)
  let available:Device[]
  try{available=await refresh()}
  catch{setFeedback({game:g.id,error:true,text:t('Could not refresh the console list. Try again.','Не вдалося оновити список консолей. Спробуйте знову.')});return}
  finally{setBusy(false)}
  if(available.length>1)setTarget(g)
  else if(available.length===1)await queueInstall(g,available[0])
 }
 function install(g:Game){
  if(!nick)return <a className="cta" href={'/id/?game='+encodeURIComponent(g.id)}>{t('Sign in to install','Увійти, щоб встановити')}</a>
  if(devices?.length===0)return <a className="cta" href="/id/">{t('Link a console','Прив’язати консоль')}</a>
  const choices=devices?.filter(device=>installOperation(device,g))
  const available=choices?.filter(device=>!hasJob(device,g.id))
  const operation=!available||available.some(device=>installOperation(device,g)==='install')?'install':'update'
  return <>
   {choices?.length===0?<a href="/id/">{t('Installed','Встановлено')} ✓</a>:
    <button disabled={busy||available?.length===0} onClick={()=>startInstall(g)}>
     {available?.length===0?labels.queued:(devices?.length===1&&!devices[0].owner?t('Request · ','Запит · '):'')+labels[operation]}
    </button>}
   {feedback?.game===g.id&&<p role={feedback.error?'alert':'status'}>{feedback.text}</p>}
  </>
 }
 function banner(g:Game,full=false){
  const cover=full?mediaURL(g.cover):undefined
  const showIcon=full&&!!iconURL(g.icon_base64)
  const noCover=showIcon&&!cover
  return <div className={'banner'+(full?' product-banner':'')+(noCover?' product-banner-no-cover':'')}>
    {full?(noCover?null:<Cover key={cover} src={cover}/>):gameCover(g)}
   <div className="intro">
    <div className={full?'product-title':undefined}>
     {showIcon&&<GameIcon icon={g.icon_base64}/>}
     <div>
      <strong>{full?category(g):t("Editor's pick",'Вибір редакції')}</strong>
      <h1>{localized(g.name)}</h1>
     </div>
    </div>
    <p>{localized(g.description)}</p>
    {full?install(g):
      <a className="cta" href={'#'+encodeURIComponent(g.id)}>{t('About the game','Про гру')} →</a>}
   </div>
  </div>
 }
 return <div className="shop">
   <dialog className="install-dialog" ref={dialog} aria-labelledby="install-title" onClose={()=>setTarget(undefined)}>
    {target&&<>
     <h2 id="install-title">{t('Choose a console','Виберіть консоль')}</h2>
     <p>{localized(target.name)}</p>
     <ul>{devices?.map(device=>{
      const operation=installOperation(device,target)
      const active=hasJob(device,target.id)
      return <li key={device.number}>
       <div><strong>{consoleName(device)}</strong><small>{consoleStatus(device)}</small></div>
        <button disabled={busy||active||!operation} aria-label={`${active?labels.queued:operation?labels[operation]:t('Installed','Встановлено')} · ${consoleLabel(device)}`} onClick={()=>queueInstall(target,device)}>
         {active?labels.queued:operation?(device.owner?'':t('Request · ','Запит · '))+labels[operation]:`${t('Installed','Встановлено')} ✓`}
       </button>
      </li>
     })}</ul>
     <button className="link" onClick={()=>dialog.current?.close()}>{t('Cancel','Скасувати')}</button>
    </>}
   </dialog>
  {loading?<p>{t('Loading the catalog…','Завантажуємо каталог…')}</p>:offline?<p role="alert">{t('The catalog is unavailable.','Каталог недоступний.')} <a href="/">{t('Try again','Спробувати знову')}</a></p>:
   detail?<><a className="back" href="#">← {t('All games','Усі ігри')}</a>{banner(detail,true)}
    <ProductDetails game={detail}/></>:
   <>
    {featured&&!query&&!genre&&banner(featured)}
    <div className="filters">
     <h2>{t('All games','Усі ігри')}</h2>
     <input type="search" aria-label={t('Search games','Пошук ігор')} placeholder={t('Title, author or publisher','Назва, автор або видавець')} value={query} onChange={e=>search(e.target.value)}/>
     <select aria-label={t('Category','Категорія')} value={genre} onChange={e=>filter(e.target.value)}>
      <option value="">{t('All categories','Усі категорії')}</option>
      {Array.from(new Map(games.map(g=>[g.genre,category(g)]))).map(([value,label])=><option key={value} value={value}>{label}</option>)}
     </select>
    </div>
    {!visible.length&&<p>{t('No games found.','Ігор не знайдено.')}</p>}
    <div className="shelf">{visible.map(g=>
     <article key={g.id}>
      <a className="tile" href={'#'+encodeURIComponent(g.id)}>
        {gameCover(g)}
       <h3>{localized(g.name)}</h3>
      </a>
      <p>{category(g)} · {size(g.size)}</p>
      {install(g)}
     </article>)}</div>
   </>}
 </div>
}
