import {ByteLimit,utf8Bytes} from './utf8-limit'
import {AsyncState} from './async-state'
import {Actions} from './actions'
import './profile-community.css'
import {Dropzone} from './dropzone'
import {Dropdown} from './dropdown'
import {useEffect,useId,useRef,useState} from 'react'
import {language,t} from './language'

type Item={id:number,nick:string,avatar:string,status:string,state:string,at:string,text:string,game:string,title?:string,unread:number}
type Page={items:Item[],next:number,unread:number}
const labels:Record<string,string>={
 online:t('Online','Онлайн'),offline:t('Offline','Офлайн'),dnd:t('Do not disturb','Не турбувати'),away:t('Away','Відсутній'),
 invisible:t('Invisible','Невидимий'),playing:t('In game','У грі'),blocked:t('Blocked','Заблоковано'),
 incoming:t('Incoming request','Вхідний запит'),outgoing:t('Request sent','Запит надіслано'),friend:t('Friends','Друзі'),
 none:'',self:t('My profile','Мій профіль'),request:t('Add friend','Додати в друзі'),accept:t('Accept','Прийняти'),
 reject:t('Decline','Відхилити'),cancel:t('Cancel request','Скасувати запит'),remove:t('Remove friend','Видалити з друзів'),
 block:t('Block','Заблокувати'),unblock:t('Unblock','Розблокувати')
}
const tabs:Record<string,string>={history:t('Chat','Чат'),contacts:labels.friend,activity:t('Game history','Історія ігор'),awards:t('Achievements','Досягнення')}
const palette=['#000000','#1d2b53','#7e2553','#008751','#ab5236','#5f574f','#c2c3c7','#fff1e8','#ff004d','#ffa300','#ffec27','#00e436','#29adff','#83769c','#ff77a8','#ffccaa']
const emoji=['👋','👍','❤️','😂','🎮','🔥']
const stamp=(at:string)=>new Date(at).toLocaleString(language,{dateStyle:'short',timeStyle:'short'})
async function api(action:string,nick='',text='',cursor=0):Promise<Page>{
 const r=await fetch('/api/v1/id/social',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action,nick,text,cursor})})
 if(!r.ok)throw Error(r.status===409?t('A request already exists.','Такий запит уже існує.'):t('This profile or action is unavailable. Check the username and your session.','Цей профіль або дія недоступні. Перевірте ім’я користувача та свій сеанс.'))
 const data=await r.json()
 return {next:0,unread:0,...data,items:data.items??[]}
}
function Avatar({code}:{code:string}){
 const ref=useRef<HTMLCanvasElement>(null)
 useEffect(()=>{
  const ctx=ref.current!.getContext('2d')!
  for(let i=0;i<144;i++){
   const x=i%12,y=Math.floor(i/12),seed=Number(code)
   const bit=((Math.min(x,11-x)+1)*13+(y+1)*7+seed*3)%11
   const color=code.length===144?parseInt(code[i],16):x>0&&x<11&&y>0&&y<11&&bit<6?8+seed:1
   ctx.fillStyle=palette[color];ctx.fillRect(x,y,1,1)
  }
 },[code])
 return <canvas aria-label={t('Avatar','Аватар')} width="12" height="12" ref={ref}/>
}
async function thumbnail(file:File){
 if(!['image/png','image/jpeg','image/webp'].includes(file.type)||file.size>5242880)throw Error(t('Choose a PNG, JPEG, or WebP file up to 5 MiB.','Виберіть файл PNG, JPEG або WebP до 5 МіБ.'))
 const img=await createImageBitmap(file)
 const canvas=document.createElement('canvas')
 canvas.width=canvas.height=12
 const ctx=canvas.getContext('2d')!,side=Math.min(img.width,img.height)
 ctx.drawImage(img,(img.width-side)/2,(img.height-side)/2,side,side,0,0,12,12)
 img.close()
 const data=ctx.getImageData(0,0,12,12).data
 let code=''
 for(let i=0;i<data.length;i+=4){
  const distances=palette.map(hex=>[0,1,2].reduce((dist,k)=>dist+(data[i+k]-parseInt(hex.slice(1+2*k,3+2*k),16))**2,0))
  code+=distances.indexOf(Math.min(...distances)).toString(16)
 }
 return code
}

const loading=t('Loading…','Завантаження…')
const community=t('Community','Спільнота')
const retry=t('Try again','Спробувати ще раз')
const errText=(e:unknown)=>e instanceof Error?e.message:String(e)

// Only poll visible pages. Ignore stale results after switching views or contacts.
function usePage(action:string,nick:string,cursor:number,revision:number,period=0){
 const [result,setResult]=useState<{page:Page,revision:number,cursor:number}>()
 const [error,warn]=useState('')
 useEffect(()=>{
  let live=true,running=false
  warn('')
  async function load(){
   if(document.hidden||running)return
   running=true
   try{
    const data=await api(action,nick,'',cursor)
    if(live){setResult({page:data,revision,cursor});warn('')}
   }catch(e){if(live){setResult(undefined);warn(errText(e))}}
   finally{running=false}
  }
  load()
  document.addEventListener('visibilitychange',load)
  const timer=period?setInterval(load,period):undefined
  return ()=>{live=false;clearInterval(timer);document.removeEventListener('visibilitychange',load)}
 },[action,nick,cursor,revision,period])
 const page=result?.cursor===cursor&&result.revision===revision?result.page:undefined
 return {page,error}
}
function Pager({data,cursor,go,chat=false}:{data?:Page,cursor:number,go:(c:number)=>void,chat?:boolean}){
 if(!cursor&&!data?.next)return null
 return <div className="id-row">
  {!!cursor&&<button className="id-btn" onClick={()=>go(0)}>{chat?t('Latest','Нові'):t('First page','Перша сторінка')}</button>}
  {!!data?.next&&<button className="id-btn" onClick={()=>go(data.next)}>{chat?t('Older','Старіші'):t('Next','Далі')}</button>}
 </div>
}
function Heading({profile=false}){
 return <header><span>Arclet ID</span><h1>{profile?labels.self:community}</h1>
  <p>{profile?t('Your avatar, game progress and achievements.','Твій аватар, ігровий прогрес і досягнення.'):t('Friends, requests and messages.','Друзі, запити та повідомлення.')}</p>
 </header>
}
function Progress({awards=false}){
 const [cursor,go]=useState(0)
 const [revision,reload]=useState(0)
 const [expanded,expand]=useState(false)
 const {page,error}=usePage(awards?'awards':'activity','',cursor,revision)
 return <section>
  <h2>{awards?tabs.awards:t('Recent games','Нещодавні ігри')}</h2>
  {error?<AsyncState kind="error" retry={{label:retry,onClick:()=>reload(v=>v+1),className:"id-btn"}}>{error}</AsyncState>:!page?<AsyncState kind="loading">{loading}</AsyncState>:
   !page.items.length?<AsyncState kind="empty">{awards?t('No achievements yet.','Досягнень ще немає.'):t('No game history yet.','Історії ігор ще немає.')}</AsyncState>:
   page.items.slice(0,expanded?undefined:3).map((item,i)=><div className="id-row id-game" key={item.id}>
    <span className="id-icon" aria-hidden="true">{awards?(i%2?'◆':'✦'):(item.title||item.game)[0].toUpperCase()}</span>
    <div><strong>{awards?item.text:item.title||item.game}</strong><small>{awards?item.game:t('Launched','Запуск')}</small></div>
    {item.at&&<time dateTime={item.at}>{stamp(item.at)}</time>}
   </div>)}
  {!expanded&&page&&(page.next>0||page.items.length>3)&&<button className="id-btn" onClick={()=>expand(true)}>{awards?t('All achievements','Усі досягнення'):t('Full history','Повна історія')} →</button>}
  {expanded&&<Pager data={page} cursor={cursor} go={go}/>}
 </section>
}
export function MyProfile({me}:{me:string}){
 const [editing,edit]=useState(false)
 const [busy,lock]=useState(false)
 const [error,warn]=useState('')
 const [avatarLoading,setAvatarLoading]=useState(false)
 const [avatarNote,setAvatarNote]=useState('')
 const avatarInFlight=useRef(false)
 const [revision,reload]=useState(0)
 const {page,error:loadError}=usePage('profile',me,0,revision)
 const p=page?.items[0]
 async function act(action:string,text:string){
  lock(true);warn('');setAvatarNote('')
  try{await api(action,me,text);reload(x=>x+1);return true}
  catch(e){warn(errText(e));return false}
  finally{lock(false)}
 }
 async function uploadAvatar(files:File[]){
  if(busy||avatarInFlight.current)return
  if(files.length!==1){
   warn(t('Choose one image.','Виберіть одне зображення.'));setAvatarNote('');return
  }
  avatarInFlight.current=true
  setAvatarLoading(true);warn('');setAvatarNote(t('Preparing avatar…','Готуємо аватар…'))
  try{
   const code=await thumbnail(files[0])
   setAvatarNote(t('Saving avatar…','Зберігаємо аватар…'))
   setAvatarNote(await act('avatar',code)?t('Avatar updated.','Аватар оновлено.'):'')
  }catch(e){warn(e instanceof Error?e.message:String(e));setAvatarNote('')}
  finally{avatarInFlight.current=false;setAvatarLoading(false)}
 }

 return <div className="id-space">
  <Heading profile/>
  <section className="id-hero">
   {loadError?<AsyncState kind="error" retry={{label:retry,onClick:()=>reload(x=>x+1),className:"id-btn"}}>{loadError}</AsyncState>:!p?<AsyncState kind="loading">{loading}</AsyncState>:<>
    <div className="id-row">
     <Avatar code={p.avatar}/>
     <div><h2>@{p.nick}</h2><small className={p.status==='online'?'id-online':''}>{labels[p.status]}</small></div>
     <button className="id-btn" aria-expanded={editing} onClick={()=>edit(!editing)}>{editing?t('Done','Готово'):t('Edit profile','Редагувати профіль')}</button>
    </div>
    {error&&<p role="alert">{error}</p>}
    {editing&&<div className="id-editor"><div><label>{t('Status','Статус')}<Dropdown label={t('Status','Статус')} value={p.status} disabled={busy||avatarLoading} onChange={v=>void act('status',v)}
    options={['online','away','dnd','invisible','offline'].map(value=>({value,label:labels[value]}))}/></label>
   <div className="portraits">{[0,1,2,3,4,5].map(i=><button key={i} aria-pressed={p.avatar===String(i)} disabled={busy||avatarLoading} aria-label={`${t('Avatar','Аватар')} ${i+1}`} onClick={()=>act('avatar',String(i))}><Avatar code={String(i)}/></button>)}</div>
   </div><div className="avatar-upload">
    <h3>{t('Custom avatar','Власний аватар')}</h3>
    <Dropzone className="account-drop" title={t('Drop an avatar here','Перетягніть аватар сюди')}
     hint={t('PNG, JPEG or WebP · up to 5 MiB','PNG, JPEG або WebP · до 5 МіБ')}
     accept="image/png,image/jpeg,image/webp" actionLabel={t('Choose avatar','Вибрати аватар')}
     busy={busy||avatarLoading} onFiles={files=>void uploadAvatar(files)}/>
    <p className="file-upload-state" role="status">{avatarNote}</p>
   </div>
    </div>}
   </>}
  </section>
  <div className="id-columns"><Progress awards/><Progress/></div>
 </div>
}
const find=t('Find','Знайти')
export function Social({me}:{me:string}){
 const [peer,choose]=useState('')
 const [search,toggle]=useState(false)
 const [cursor,go]=useState(0)
 const [revision,reload]=useState(0)
 const [error,warn]=useState('')
 const lookup=useRef(0)
 useEffect(()=>()=>{++lookup.current},[])
 const refresh=()=>reload(x=>x+1)
 const {page,error:loadError}=usePage('contacts','',cursor,revision,10000)
 function select(nick:string){
  ++lookup.current;warn('');toggle(false);choose(nick)
 }
 async function open(nick:string){
  const n=++lookup.current
  warn('')
  try{
   const p=(await api('profile',nick)).items[0]
   if(lookup.current!==n)return
   if(p.state==='self'){location.assign('/profile/');return}
   select(p.nick)
  }catch(e){if(lookup.current===n)warn(errText(e))}
 }
 return <div className="id-space">
  <Heading/>
  <div className={'id-community'+(peer?' has-peer':'')}>
   <section className="id-contacts">
    <div className="id-row"><h2>{labels.friend}</h2>
     {!!page?.unread&&<span className="id-count">{t('Unread','Непрочитані')}: {page.unread}</span>}
     <button className="id-btn" aria-expanded={search} onClick={()=>{++lookup.current;warn('');toggle(!search)}}>{search?t('Close','Закрити'):'＋ '+find}</button>
    </div>
    {search&&<form className="id-row" onSubmit={e=>{e.preventDefault();open(String(new FormData(e.currentTarget).get('nick')).trim())}}>
     <input autoFocus required name="nick" aria-label={t('Search by username','Пошук за іменем')} maxLength={20} placeholder={t('Exact username','Точне ім’я користувача')}/>
     <button className="id-btn primary">{find}</button>
    </form>}
    {error&&<p role="alert">{error}</p>}
    {loadError?<AsyncState kind="error" retry={{label:retry,onClick:refresh,className:"id-btn"}}>{loadError}</AsyncState>:!page?<AsyncState kind="loading">{loading}</AsyncState>:
     !page.items.length?<AsyncState kind="empty">{t('No contacts here. Find a friend by exact username.','Тут немає контактів. Знайди друга за точним іменем.')}</AsyncState>:
     page.items.map(i=><button className="id-row id-contact" key={i.nick} data-state={i.state} aria-pressed={peer===i.nick} onClick={()=>select(i.nick)}>
      <span className="id-icon" aria-hidden="true">{i.nick[0].toUpperCase()}</span>
      <span>@{i.nick}<small>{labels[i.status||i.state]}</small></span>
      {!!i.unread&&<span className="id-count">{i.unread}</span>}
     </button>)}
    <Pager data={page} cursor={cursor} go={go}/>
   </section>
   {peer?<Thread key={peer} me={me} peer={peer} open={select} back={()=>select('')} refresh={refresh}/>:
    <section className="id-prompt"><p>{t('Choose a friend to open your chat.','Вибери друга, щоб відкрити чат.')}</p></section>}
  </div>
 </div>
}
const actions:Record<string,string[]>={incoming:['accept','reject'],outgoing:['cancel'],none:['request'],blocked:['unblock']}
function Thread({me,peer,refresh,open,back}:{me:string,peer:string,refresh:()=>void,open:(nick:string)=>void,back:()=>void}){
 const [messages,loadMessages]=useState(0)
 const [tab,view]=useState('history')
 const [cursor,go]=useState(0)
 const [draft,type]=useState('')
 const [notice,notify]=useState('')
 const [error,warn]=useState('')
 const [busy,lock]=useState(false)
 const [revision,reload]=useState(0)
 const {page,error:loadError}=usePage('profile',peer,0,revision,6000)
 const p=page?.items[0]
 const bytes=utf8Bytes(draft)
 const limitId=useId()
 async function act(action:string,text=''){
  if(busy)return
  if(['remove','block'].includes(action)&&!confirm(labels[action]+' @'+peer+'?'))return
  lock(true);warn('');notify('')
  try{
   await api(action,peer,text)
   if(action==='send'){type('');go(0);loadMessages(v=>v+1);return}
   if(action==='report'){notify(t('Report sent.','Скаргу надіслано.'));return}
   if(['remove','block'].includes(action)){type('');view('history');go(0)}
   reload(x=>x+1);refresh()
  }catch(e){warn(errText(e))}
  finally{lock(false)}
 }
 return <section className="id-thread">
  <button className="link id-back" onClick={back}>← {labels.friend}</button>
  {error&&<p role="alert">{error}</p>}
  {notice&&<p role="status">{notice}</p>}
  {loadError?<AsyncState kind="error" retry={{label:retry,onClick:()=>reload(v=>v+1),className:"id-btn"}}>{loadError}</AsyncState>:!p?<AsyncState kind="loading">{loading}</AsyncState>:<>
   <div className="id-row id-peer">
    <Avatar code={p.avatar}/><div><h2>@{p.nick}</h2><small>{labels[p.status||p.state]}{p.game&&' · '+p.game}</small></div>
    <Actions label={t('Contact actions','Дії з контактом')}>
     {p.state==='friend'&&<>
      {['history','contacts','activity'].map(key=><button key={key} aria-pressed={tab===key} onClick={()=>{view(key);go(0)}}>{tabs[key]}</button>)}
      <button disabled={busy} onClick={()=>act('remove')}>{labels.remove}</button>
     </>}
     {p.state!=='blocked'&&<button disabled={busy} onClick={()=>act('block')}>{labels.block}</button>}
     <button disabled={busy} onClick={()=>{const reason=prompt(t('Reason for reporting','Причина скарги'));if(reason)act('report',reason)}}>{t('Report','Поскаржитися')}</button>
    </Actions>
   </div>
   {p.state==='friend'?<>
    {tab!=='history'&&<div className="id-row"><h3>{tabs[tab]}</h3><button className="id-btn" onClick={()=>{view('history');go(0)}}>← {tabs.history}</button></div>}
    <ThreadPage key={tab+cursor} {...{tab,peer,me,cursor,go,revision:messages,open,refresh}}/>
    {tab==='history'&&<form onSubmit={e=>{e.preventDefault();if(!busy&&draft.trim()&&bytes<=144)void act('send',draft)}}>
     <div className="id-row"><input aria-describedby={limitId} aria-invalid={bytes>144||undefined} aria-label={t('Message','Повідомлення')} placeholder={t('Write a message','Напишіть повідомлення…')} required disabled={busy} value={draft} onChange={e=>type(e.target.value)}/>
      <button className="id-btn primary" disabled={busy||!draft.trim()||bytes>144}>{t('Send','Надіслати')}</button></div>
     <div className="id-row id-emoji">
      {emoji.map(icon=><button className="link" type="button" disabled={busy} key={icon} onClick={()=>type(draft+icon)}>{icon}</button>)}
      <ByteLimit id={limitId} bytes={bytes} limit={144} compact/>
     </div>
    </form>}
   </>:<div className="id-row">
    {actions[p.state]?.map(a=><button key={a} className={'id-btn'+(['request','accept'].includes(a)?' primary':'')} disabled={busy} onClick={()=>act(a)}>{labels[a]}</button>)}
   </div>}
  </>}
 </section>
}
function ThreadPage({tab,peer,me,cursor,go,revision,open,refresh}:{
 tab:string,peer:string,me:string,cursor:number,go:(cursor:number)=>void,revision:number,open:(nick:string)=>void,refresh:()=>void
}){
 const {page,error}=usePage(tab,peer,cursor,revision,6000)
 const seen=useRef(0)
 const chat=tab==='history'
 // unread is account-wide. The server marks only incoming messages up to this thread’s newest ID.
 useEffect(()=>{
  if(!chat||cursor||document.hidden||!page?.unread)return
  const newest=page.items[0]?.id
  if(!newest||seen.current>=newest)return
  seen.current=newest
  api('read',peer,'',newest).then(refresh).catch(()=>{seen.current=0})
 },[page,chat,cursor,peer,refresh])
 if(error)return <p role="alert">{error}</p>
 if(!page)return <AsyncState kind="loading">{loading}</AsyncState>
 return <>
  <div className="conversation">
   {!page.items.length&&<AsyncState kind="empty">{chat?t('No messages yet.','Повідомлень ще немає.'):tab==='contacts'?t('No contacts here.','Тут немає контактів.'):t('No game history yet.','Історії ігор ще немає.')}</AsyncState>}
   {chat?page.items.slice().reverse().map(m=><div key={m.id} className={m.nick===me?'bubble mine':'bubble'}>
    {m.game?t('🎮 Game invitation','🎮 Запрошення до гри')+' · '+m.game:m.text}
    {m.game&&m.text&&<code>{m.text}</code>}<small>{stamp(m.at)}</small>
   </div>):page.items.map(i=>tab==='contacts'?<button className="link" key={i.id} onClick={()=>open(i.nick)}>@{i.nick}</button>:<p key={i.id}>{i.title||i.game} · {stamp(i.at)}</p>)}
  </div>
  <Pager data={page} cursor={cursor} go={go} chat={chat}/>
 </>
}
