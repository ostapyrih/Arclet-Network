import {Dropzone} from './dropzone'
import {Dropdown} from './dropdown'
import {useEffect,useRef,useState} from 'react'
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
 return {items:[],next:0,unread:0,...await r.json()}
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
export function Social({me}:{me:string}){
 const [peer,choose]=useState(me)
 const [contacts,setContacts]=useState<Page>()
 const [page,setPage]=useState(0)
 const [error,warn]=useState('')
 const [revision,update]=useState(0)
 const refresh=()=>update(x=>x+1)
 useEffect(()=>{
  let live=true
  async function load(){
   try{
    const data=await api('contacts','', '',page)
    if(live)setContacts(data)
   }catch{if(live){setContacts(undefined);warn(t('Connection unavailable. Check your Arclet ID session.','Немає з’єднання. Перевірте сеанс Arclet ID.'))}}
  }
  load()
  const timer=setInterval(load,10000)
  return ()=>{live=false;clearInterval(timer)}
 },[page,revision])
 async function open(nick:string){
  warn('')
  try{const p=await api('profile',nick);choose(p.items[0].nick)}
  catch(e){warn(String(e))}
  }
  return <div className="social">
   <Profile key={peer} me={me} peer={peer} refresh={refresh} open={open} back={()=>choose(me)}/>
   <section>
    <h2>{labels.friend} {contacts?.unread?t(`· ${contacts.unread} new`,`· Нові: ${contacts.unread}`):''}</h2>
   <form onSubmit={e=>{e.preventDefault();open(String(new FormData(e.currentTarget).get('nick')).trim())}}>
    <input required name="nick" aria-label={t('Search by username','Пошук за іменем')} maxLength={20} placeholder={t('Exact username','Точне ім’я користувача')}/>
    <button>{t('Find','Знайти')}</button>
   </form>
   {error&&<p role="alert">{error}</p>}
   {contacts?.items.map(i=><button className="peer" key={i.nick} aria-pressed={peer===i.nick} onClick={()=>choose(i.nick)}>
    @{i.nick} {i.unread? ' · '+i.unread:''}<small>{labels[i.status||i.state]}</small></button>)}
   {contacts&&!contacts.items.length&&<p>{t('No contacts on this page.','На цій сторінці немає контактів.')}</p>}
   {page>0&&<button className="link" onClick={()=>setPage(0)}>{t('First page','Перша сторінка')}</button>}
   {!!contacts?.next&&<button onClick={()=>setPage(contacts.next)}>{t('Next','Далі')}</button>}
  </section>
 </div>
}
function Profile({me,peer,refresh,open,back}:{me:string,peer:string,refresh:()=>void,open:(nick:string)=>void,back:()=>void}){
 const [p,set]=useState<Item>()
 const own=peer===me
 const [tab,view]=useState(own?'activity':'history')
 const [data,show]=useState<Page>()
 const [cursor,page]=useState(0)
 const [draft,type]=useState('')
 const [error,warn]=useState('')
 const [busy,lock]=useState(false)
 const [avatarLoading,setAvatarLoading]=useState(false)
 const [avatarNote,setAvatarNote]=useState('')
 const avatarInFlight=useRef(false)
 const [revision,update]=useState(0)
 useEffect(()=>{
  let live=true
  async function load(){
   if(document.hidden)return
   try{
    const profile=(await api('profile',peer)).items[0]
    if(!live)return
    set(profile)
    if(profile.state!=='friend'&&(!own||tab==='history')){show(undefined);return}
    const result=await api(tab,peer,'',cursor)
    if(!live||document.hidden)return
    show(result)
    if(tab==='history'&&result.items.length&&result.unread){
     await api('read',peer,'',result.items[0].id);refresh()
    }
   }catch(e){if(live){set(undefined);show(undefined);warn(String(e))}}
  }
  load()
  const timer=setInterval(load,6000)
  return ()=>{live=false;clearInterval(timer)}
 },[revision,cursor,tab,peer])
 async function act(action:string,text=''){
  if(busy)return false
  if(['remove','block'].includes(action)&&!confirm(labels[action]+' @'+peer+'?'))return false
  lock(true);warn('')
  try{
   await api(action,peer,text)
   if(action==='send'){type('');page(0)}
   if(action==='report')warn(t('Report sent.','Скаргу надіслано.'))
   update(x=>x+1);refresh()
   return true
  }catch(e){warn(String(e));return false}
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
 const actions:Record<string,string[]>={incoming:['accept','reject'],outgoing:['cancel'],none:['request'],blocked:['unblock'],friend:['remove']}
  return <section>
   {!own&&<button className="link" onClick={back}>← {labels.self}</button>}
  {error&&<p role="alert">{error}</p>}
  {p&&<>
   <div className="person"><Avatar code={p.avatar}/><div><h2>@{p.nick}</h2>{labels[p.status||p.state]} {p.game}</div></div>
   {own?<><label>{t('Status','Статус')}<Dropdown label={t('Status','Статус')} value={p.status} disabled={busy||avatarLoading} onChange={v=>void act('status',v)}
    options={['online','away','dnd','invisible','offline'].map(value=>({value,label:labels[value]}))}/></label>
   <div className="portraits">{[0,1,2,3,4,5].map(i=><button key={i} disabled={busy||avatarLoading} aria-label={`${t('Avatar','Аватар')} ${i+1}`} onClick={()=>act('avatar',String(i))}><Avatar code={String(i)}/></button>)}</div>
   <div className="avatar-upload">
    <h3>{t('Custom avatar','Власний аватар')}</h3>
    <Dropzone className="account-drop" title={t('Drop an avatar here','Перетягніть аватар сюди')}
     hint={t('PNG, JPEG or WebP · up to 5 MiB','PNG, JPEG або WebP · до 5 МіБ')}
     accept="image/png,image/jpeg,image/webp" actionLabel={t('Choose avatar','Вибрати аватар')}
     busy={busy||avatarLoading} onFiles={files=>void uploadAvatar(files)}/>
    <p className="file-upload-state" role="status">{avatarNote}</p>
   </div></>:<>
   {actions[p.state]?.map(a=><button key={a} className={a==='remove'?'link':''} disabled={busy} onClick={()=>act(a)}>{labels[a]}</button>)}
   </>}
   {(own||p.state==='friend')&&<>
    <nav>{(own?['activity','awards']:['history','contacts','activity']).map(key=>
     <button className="link" key={key} aria-pressed={tab===key} onClick={()=>{view(key);page(0);show(undefined);update(x=>x+1)}}>{tabs[key]}</button>)}</nav>
    {tab==='history'&&!own?<><div className="conversation">
     {data?.items.slice().reverse().map(m=><div key={m.id} className={m.nick===me?'bubble mine':'bubble'}>
      {m.game?`${t('🎮 Game invitation','🎮 Запрошення до гри')} · ${m.game}`:m.text}
      {m.game&&m.text&&<code>{m.text}</code>}<small>{stamp(m.at)}</small></div>)}
    </div>
    <form onSubmit={e=>{e.preventDefault();act('send',draft)}}>
     <input aria-label={t('Message','Повідомлення')} placeholder={t('Write a message','Напишіть повідомлення')} required value={draft} onChange={e=>type(e.target.value)}/>
     <nav>{emoji.map(icon=><button className="link" type="button" key={icon} onClick={()=>type(draft+icon)}>{icon}</button>)}</nav>
     <small>{new TextEncoder().encode(draft).length}/144 {t('bytes','байтів')}</small>
     <button disabled={busy||!draft.trim()||new TextEncoder().encode(draft).length>144}>{t('Send','Надіслати')}</button>
    </form>
    </>:
     data?.items.map(i=>tab==='contacts'?<button className="link" key={i.id} onClick={()=>open(i.nick)}>@{i.nick}</button>:<p key={i.id}>{i.title||i.game} · {tab==='awards'?i.text:stamp(i.at)}</p>)}
     {tab==='awards'&&data?.items.length===0&&<p>{t('No achievements yet.','Досягнень ще немає.')}</p>}
     {tab==='activity'&&data?.items.length===0&&<p>{t('No game history yet.','Історії ігор ще немає.')}</p>}
    {cursor>0&&<button onClick={()=>page(0)}>{t('First page','Перша сторінка')}</button>}
    {!!data?.next&&<button onClick={()=>page(data.next)}>{t('Next','Далі')}</button>}
   </>}
   {!own&&<nav>
    {p.state!=='blocked'&&<button className="link" onClick={()=>act('block')}>{labels.block}</button>}
    <button className="link" onClick={()=>{const reason=prompt(t('Reason for reporting','Причина скарги'));if(reason)act('report',reason)}}>{t('Report','Поскаржитися')}</button>
   </nav>}
  </>}
 </section>
}
