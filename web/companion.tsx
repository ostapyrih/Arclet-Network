import {JavaImport} from './java-import'
import {Cover} from './cover'
import {useEffect,useState,useRef} from 'react'

type Job={id:number,operation:string,state:string,game:string,title?:string,nick:string,detail:string}
type Device={number:number,owner:boolean,online:boolean,firmware:string,free:number,games:Record<string,number>,titles?:Record<string,string>,queue:Job[]}
type Game={id:string,name:{uk:string,en:string},description:{uk:string,en:string},genre:string,author:string,version:string,size:number,kind?:string,cover?:string,screenshots?:string[]}
const base='https://ostapyrih.github.io/Arclet-Store/'
function gameCover(g:Game){
 let src:string|undefined
 if(typeof g.cover==='string'&&g.cover){
  try{
   const url=new URL(g.cover,base)
   if(url.href.startsWith(base))src=url.href
  }catch{
   // A malformed catalog path falls back to the default artwork.
  }
 }
 return <Cover key={src} src={src}/>
}
const labels:Record<string,string>={import:'Імпорт Java ME',pending:'Чекає на власника',queued:'У черзі',running:'Виконується',install:'Встановити',remove:'Видалити',update:'Оновити'}
const size=(n:number)=>Math.ceil(n/1024)+' КіБ'
const consoleName=(d:Device)=>`№${d.number} · ${d.owner?'Власник':'Гравець'}`
const consoleStatus=(d:Device)=>`${d.online?'Онлайн':'Офлайн'} · ${d.firmware?'OS '+d.firmware+' · '+size(d.free)+' вільно':'Очікуємо дані з консолі'}`
const activeJob=(j:Job)=>['pending','queued','running'].includes(j.state)
const hasJob=(d:Device,game:string)=>d.queue.some(j=>j.game===game&&activeJob(j))
function installOperation(d:Device,g:Game){
 if(!(g.id in d.games))return 'install'
 const version=g.version.split('.').reduce((n,v)=>n*256+Number(v),0)
 if(d.games[g.id]<version)return 'update'
}
async function api(op:string,body:object={}){
 const r=await fetch('/api/v1/id/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)})
 if(!r.ok)throw Error(r.status===409?'Для гри вже є активне завдання.':'Перевір сеанс і стан черги.')
 return r.json()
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
  const load=()=>refresh().catch(()=>{if(!shop)setError('Не вдалося оновити список консолей.')})
  load()
  const timer=setInterval(load,10000)
  return ()=>clearInterval(timer)
 },[nick,shop])
 async function send(op:string,body:object){
  if(!d||busy)return
  setBusy(true);setError('')
  try{await api(op,{console:d.number,...body});await refresh()}
  catch(e){setError(e instanceof Error?e.message:'Немає зв’язку')}
  finally{setBusy(false)}
 }
 function removeGame(destination:Device,game:string){
  const active=hasJob(destination,game)
  return <button disabled={busy||active} onClick={()=>{
    if(confirm('Видалити '+(destination.titles?.[game]||game)+' з консолі №'+destination.number+'? Збереження залишаться.'))send('enqueue',{game,operation:'remove'})
  }}>{active?'У черзі':(destination.owner?'':'Запит · ')+labels.remove}</button>
 }
 const picker=<>
 {error&&<p role="alert">{error}</p>}
 {d&&<><label>Консоль<select value={d.number} onChange={e=>{select(Number(e.target.value));sessionStorage.setItem(storageKey,e.target.value)}}>{devices?.map(x=><option key={x.number} value={x.number}>{consoleName(x)}</option>)}</select></label>
 <p>{consoleStatus(d)}</p>
 </>}
 </>
 if(!shop)return <section className="store">
 <h1>Мої консолі</h1>
 {picker}
 {d?<><h2>Черга{queue.length>0&&` (${queue.length})`}</h2>
 {!queue.length&&<p>Черга порожня.</p>}
 {queue.map(j=><article key={j.id}><b>{labels[j.operation]} · {j.title||d.titles?.[j.game]||j.game}</b> @{j.nick}
 <p>{labels[j.state]} {j.detail.startsWith('need:')?'Звільни ще '+size(Number(j.detail.slice(5))):j.detail==='expired'?'Минуло 24 години. Завантаж файл знову.':j.detail==='download'?'Завантаження':j.detail}</p>
 {d.owner&&j.state==='pending'&&<><button disabled={busy} onClick={()=>send('accept',{job:j.id})}>Схвалити</button><button className="link" disabled={busy} onClick={()=>send('reject',{job:j.id})}>Відхилити</button></>}
 {['pending','queued'].includes(j.state)&&(j.nick===nick||(d.owner&&j.state==='queued'))&&<button className="link" disabled={busy} onClick={()=>send('cancel',{job:j.id})}>Скасувати</button>}
 </article>)}
 <JavaImport key={d.number} number={d.number} owner={d.owner} refresh={async()=>{await refresh()}}/>
 <h2>Бібліотека</h2>
 {Object.keys(d.games).map(id=><article key={id}>{d.titles?.[id]||id} {removeGame(d,id)}</article>)}
 {!Object.keys(d.games).length&&<p>Немає встановлених ігор</p>}</>:<p>{nick?'Прив’яжи консоль, щоб керувати іграми.':'Увійди з Arclet ID для встановлення ігор.'}</p>}
 </section>

 const visible=games.filter(g=>(!genre||g.genre===genre)&&
  [g.name.uk,g.name.en,g.author,g.id].join(' ').toLowerCase().includes(query.trim().toLowerCase()))
 const detail=games.find(g=>hash==='#'+encodeURIComponent(g.id))
 const featured=games.find(g=>g.genre==='rpg')??games[0]
 const category=(g:Game)=>({arcade:'Аркада',rpg:'Рольова гра'} as Record<string,string>)[g.genre]||g.genre
 async function queueInstall(g:Game,destination:Device){
  const operation=installOperation(destination,g)
  if(busy||!operation||hasJob(destination,g.id))return
  dialog.current?.close()
  setFeedback(undefined)
  setBusy(true)
  try{
   await api('enqueue',{console:destination.number,game:g.id,operation})
   setFeedback({game:g.id,text:destination.owner?`Додано до черги консолі №${destination.number}.`:`Запит надіслано власнику консолі №${destination.number}.`})
  }catch(e){
   setFeedback({game:g.id,error:true,text:e instanceof Error?e.message:'Немає зв’язку'})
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
  catch{setFeedback({game:g.id,error:true,text:'Не вдалося оновити список консолей. Спробуй ще раз.'});return}
  finally{setBusy(false)}
  if(available.length>1)setTarget(g)
  else if(available.length===1)await queueInstall(g,available[0])
 }
 function install(g:Game){
  if(!nick)return <a className="cta" href={'/id/?game='+encodeURIComponent(g.id)}>Увійти для встановлення</a>
  if(devices?.length===0)return <a className="cta" href="/id/">Прив’язати консоль</a>
  const choices=devices?.filter(device=>installOperation(device,g))
  const available=choices?.filter(device=>!hasJob(device,g.id))
  const operation=!available||available.some(device=>installOperation(device,g)==='install')?'install':'update'
  return <>
   {choices?.length===0?<a href="/id/">Встановлено ✓</a>:
    <button disabled={busy||available?.length===0} onClick={()=>startInstall(g)}>
     {available?.length===0?'У черзі':(devices?.length===1&&!devices[0].owner?'Запит · ':'')+labels[operation]}
    </button>}
   {feedback?.game===g.id&&<p role={feedback.error?'alert':'status'}>{feedback.text}</p>}
  </>
 }
 function banner(g:Game,full=false){
  return <div className="banner">
    {gameCover(g)}
   <div className="intro">
    <strong>{full?category(g):'Вибір редакції'}</strong>
    <h1>{g.name.uk||g.name.en}</h1>
    <p>{g.description.uk||g.description.en}</p>
    {full?<><p>{g.author} · v{g.version} · {size(g.size)}</p>{install(g)}</>:
      <a className="cta" href={'#'+encodeURIComponent(g.id)}>Про гру →</a>}
   </div>
  </div>
 }
 return <div className="shop">
   <dialog className="install-dialog" ref={dialog} aria-labelledby="install-title" onClose={()=>setTarget(undefined)}>
    {target&&<>
     <h2 id="install-title">Обери консоль</h2>
     <p>{target.name.uk||target.name.en}</p>
     <ul>{devices?.map(device=>{
      const operation=installOperation(device,target)
      const active=hasJob(device,target.id)
      return <li key={device.number}>
       <div><strong>{consoleName(device)}</strong><small>{consoleStatus(device)}</small></div>
       <button disabled={busy||active||!operation} aria-label={`${active?'У черзі':operation?labels[operation]:'Встановлено'} · Консоль №${device.number}`} onClick={()=>queueInstall(target,device)}>
        {active?'У черзі':operation?(device.owner?'':'Запит · ')+labels[operation]:'Встановлено ✓'}
       </button>
      </li>
     })}</ul>
     <button className="link" onClick={()=>dialog.current?.close()}>Скасувати</button>
    </>}
   </dialog>
  {loading?<p>Завантажуємо каталог…</p>:offline?<p role="alert">Каталог недоступний. <a href="/">Повторити</a></p>:
   detail?<><a className="back" href="#">← Усі ігри</a>{banner(detail,true)}
    {detail.screenshots?.map(src=><img key={src} src={new URL(src,base).href} alt={detail.name.en}/>)}</>:
   <>
    {featured&&!query&&!genre&&banner(featured)}
    <div className="filters">
     <h2>Усі ігри</h2>
     <input type="search" aria-label="Пошук" placeholder="Назва або автор" value={query} onChange={e=>search(e.target.value)}/>
     <select aria-label="Категорія" value={genre} onChange={e=>filter(e.target.value)}>
      <option value="">Усі категорії</option>
      {Array.from(new Map(games.map(g=>[g.genre,category(g)]))).map(([value,label])=><option key={value} value={value}>{label}</option>)}
     </select>
    </div>
    {!visible.length&&<p>Ігор не знайдено.</p>}
    <div className="shelf">{visible.map(g=>
     <article key={g.id}>
      <a className="tile" href={'#'+encodeURIComponent(g.id)}>
        {gameCover(g)}
       <h3>{g.name.uk||g.name.en}</h3>
      </a>
      <p>{category(g)} · {size(g.size)}</p>
      {install(g)}
     </article>)}</div>
   </>}
 </div>
}
