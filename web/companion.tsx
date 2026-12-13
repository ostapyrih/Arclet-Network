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
const labels:Record<string,string>={import:'Import Java ME',pending:'Awaiting owner approval',queued:'Queued',running:'In progress',install:'Install',remove:'Uninstall',update:'Update'}
const size=(n:number)=>Math.ceil(n/1024)+' KiB'
const consoleName=(d:Device)=>`#${d.number} · ${d.owner?'Owner':'Player'}`
const consoleStatus=(d:Device)=>`${d.online?'Online':'Offline'} · ${d.firmware?'OS '+d.firmware+' · '+size(d.free)+' free':'Waiting for console data'}`
const activeJob=(j:Job)=>['pending','queued','running'].includes(j.state)
const hasJob=(d:Device,game:string)=>d.queue.some(j=>j.game===game&&activeJob(j))
function installOperation(d:Device,g:Game){
 if(!(g.id in d.games))return 'install'
 const version=g.version.split('.').reduce((n,v)=>n*256+Number(v),0)
 if(d.games[g.id]<version)return 'update'
}
async function api(op:string,body:object={}){
 const r=await fetch('/api/v1/id/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)})
 if(!r.ok)throw Error(r.status===409?'This game already has an active job.':'Check your session and the job queue.')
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
  const load=()=>refresh().catch(()=>{if(!shop)setError('Could not refresh the console list.')})
  load()
  const timer=setInterval(load,10000)
  return ()=>clearInterval(timer)
 },[nick,shop])
 async function send(op:string,body:object){
  if(!d||busy)return
  setBusy(true);setError('')
  try{await api(op,{console:d.number,...body});await refresh()}
  catch(e){setError(e instanceof Error?e.message:'Connection unavailable')}
  finally{setBusy(false)}
 }
 function removeGame(destination:Device,game:string){
  const active=hasJob(destination,game)
  return <button disabled={busy||active} onClick={()=>{
    if(confirm(`Uninstall ${destination.titles?.[game]||game} from console #${destination.number}? Save data will be kept.`))send('enqueue',{game,operation:'remove'})
  }}>{active?'Queued':destination.owner?labels.remove:'Request uninstall'}</button>
 }
 const picker=<>
 {error&&<p role="alert">{error}</p>}
 {d&&<><label>Console<select value={d.number} onChange={e=>{select(Number(e.target.value));sessionStorage.setItem(storageKey,e.target.value)}}>{devices?.map(x=><option key={x.number} value={x.number}>{consoleName(x)}</option>)}</select></label>
 <p>{consoleStatus(d)}</p>
 </>}
 </>
 if(!shop)return <section className="store">
 <h1>My consoles</h1>
 {picker}
 {d?<><h2>Queue{queue.length>0&&` (${queue.length})`}</h2>
 {!queue.length&&<p>No active jobs.</p>}
 {queue.map(j=><article key={j.id}><b>{labels[j.operation]} · {j.title||d.titles?.[j.game]||j.game}</b> @{j.nick}
 <p>{labels[j.state]} {j.detail.startsWith('need:')?'Free up '+size(Number(j.detail.slice(5)))+' more':j.detail==='expired'?'The file expired after 24 hours. Upload it again.':j.detail==='download'?'Downloading':j.detail}</p>
 {d.owner&&j.state==='pending'&&<><button disabled={busy} onClick={()=>send('accept',{job:j.id})}>Approve</button><button className="link" disabled={busy} onClick={()=>send('reject',{job:j.id})}>Decline</button></>}
 {['pending','queued'].includes(j.state)&&(j.nick===nick||(d.owner&&j.state==='queued'))&&<button className="link" disabled={busy} onClick={()=>send('cancel',{job:j.id})}>Cancel</button>}
 </article>)}
 <JavaImport key={d.number} number={d.number} owner={d.owner} refresh={async()=>{await refresh()}}/>
 <h2>Library</h2>
 {Object.keys(d.games).map(id=><article key={id}>{d.titles?.[id]||id} {removeGame(d,id)}</article>)}
 {!Object.keys(d.games).length&&<p>No games installed.</p>}</>:<p>{nick?'Link a console to manage its games.':'Sign in with Arclet ID to install games.'}</p>}
 </section>

 const visible=games.filter(g=>(!genre||g.genre===genre)&&
  [g.name.uk,g.name.en,g.author,g.id].join(' ').toLowerCase().includes(query.trim().toLowerCase()))
 const detail=games.find(g=>hash==='#'+encodeURIComponent(g.id))
 const featured=games.find(g=>g.genre==='rpg')??games[0]
 const category=(g:Game)=>({arcade:'Arcade',rpg:'Role-playing'} as Record<string,string>)[g.genre]||g.genre
 async function queueInstall(g:Game,destination:Device){
  const operation=installOperation(destination,g)
  if(busy||!operation||hasJob(destination,g.id))return
  dialog.current?.close()
  setFeedback(undefined)
  setBusy(true)
  try{
   await api('enqueue',{console:destination.number,game:g.id,operation})
   setFeedback({game:g.id,text:destination.owner?`Added to the queue for console #${destination.number}.`:`Request sent to the owner of console #${destination.number}.`})
  }catch(e){
   setFeedback({game:g.id,error:true,text:e instanceof Error?e.message:'Connection unavailable'})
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
  catch{setFeedback({game:g.id,error:true,text:'Could not refresh the console list. Try again.'});return}
  finally{setBusy(false)}
  if(available.length>1)setTarget(g)
  else if(available.length===1)await queueInstall(g,available[0])
 }
 function install(g:Game){
  if(!nick)return <a className="cta" href={'/id/?game='+encodeURIComponent(g.id)}>Sign in to install</a>
  if(devices?.length===0)return <a className="cta" href="/id/">Link a console</a>
  const choices=devices?.filter(device=>installOperation(device,g))
  const available=choices?.filter(device=>!hasJob(device,g.id))
  const operation=!available||available.some(device=>installOperation(device,g)==='install')?'install':'update'
  return <>
   {choices?.length===0?<a href="/id/">Installed ✓</a>:
    <button disabled={busy||available?.length===0} onClick={()=>startInstall(g)}>
     {available?.length===0?'Queued':(devices?.length===1&&!devices[0].owner?'Request · ':'')+labels[operation]}
    </button>}
   {feedback?.game===g.id&&<p role={feedback.error?'alert':'status'}>{feedback.text}</p>}
  </>
 }
 function banner(g:Game,full=false){
  return <div className="banner">
    {gameCover(g)}
   <div className="intro">
    <strong>{full?category(g):"Editor's pick"}</strong>
    <h1>{g.name.en||g.name.uk}</h1>
    <p>{g.description?.en||g.description?.uk}</p>
    {full?<><p>{g.author} · v{g.version} · {size(g.size)}</p>{install(g)}</>:
      <a className="cta" href={'#'+encodeURIComponent(g.id)}>About the game →</a>}
   </div>
  </div>
 }
 return <div className="shop">
   <dialog className="install-dialog" ref={dialog} aria-labelledby="install-title" onClose={()=>setTarget(undefined)}>
    {target&&<>
     <h2 id="install-title">Choose a console</h2>
     <p>{target.name.en||target.name.uk}</p>
     <ul>{devices?.map(device=>{
      const operation=installOperation(device,target)
      const active=hasJob(device,target.id)
      return <li key={device.number}>
       <div><strong>{consoleName(device)}</strong><small>{consoleStatus(device)}</small></div>
       <button disabled={busy||active||!operation} aria-label={`${active?'Queued':operation?labels[operation]:'Installed'} · Console #${device.number}`} onClick={()=>queueInstall(target,device)}>
        {active?'Queued':operation?(device.owner?'':'Request · ')+labels[operation]:'Installed ✓'}
       </button>
      </li>
     })}</ul>
     <button className="link" onClick={()=>dialog.current?.close()}>Cancel</button>
    </>}
   </dialog>
  {loading?<p>Loading the catalog…</p>:offline?<p role="alert">The catalog is unavailable. <a href="/">Try again</a></p>:
   detail?<><a className="back" href="#">← All games</a>{banner(detail,true)}
    {detail.screenshots?.map(src=><img key={src} src={new URL(src,base).href} alt={detail.name.en}/>)}</>:
   <>
    {featured&&!query&&!genre&&banner(featured)}
    <div className="filters">
     <h2>All games</h2>
     <input type="search" aria-label="Search games" placeholder="Title or author" value={query} onChange={e=>search(e.target.value)}/>
     <select aria-label="Category" value={genre} onChange={e=>filter(e.target.value)}>
      <option value="">All categories</option>
      {Array.from(new Map(games.map(g=>[g.genre,category(g)]))).map(([value,label])=><option key={value} value={value}>{label}</option>)}
     </select>
    </div>
    {!visible.length&&<p>No games found.</p>}
    <div className="shelf">{visible.map(g=>
     <article key={g.id}>
      <a className="tile" href={'#'+encodeURIComponent(g.id)}>
        {gameCover(g)}
       <h3>{g.name.en||g.name.uk}</h3>
      </a>
      <p>{category(g)} · {size(g.size)}</p>
      {install(g)}
     </article>)}</div>
   </>}
 </div>
}
