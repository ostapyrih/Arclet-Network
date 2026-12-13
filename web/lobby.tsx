import {useEffect,useRef,useState} from 'react'
import {t} from './language'

type Room={code:string,game:string,version:number,host:boolean,public:boolean,started:boolean}
type Member={nick:string,state:string}
type Page={lobby?:Room,items?:Member[]}
type Device={games:Record<string,number>}
export type Invitation={game:string,code:string}
const version=(v:number)=>[v>>16,(v>>8)&255,v&255].join('.')

async function post(op:string,data:object){
 const r=await fetch('/api/v1/id/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)})
 if(!r.ok)throw Error(r.status===409?t('Check the code, game version, and open slots. The room may already be closed.','Перевірте код, версію гри й наявність вільних місць. Кімната вже могла закритися.'):t('Could not update the lobby. Check your connection and session.','Не вдалося оновити лобі. Перевірте з’єднання й сеанс.'))
 return r.json()
}

export function Lobby({me,peer,invite,onInvite}:{me:string,peer:string,invite?:Invitation,onInvite:()=>void}){
 const [page,set]=useState<Page>({})
 const [games,options]=useState<{game:string,version:number}[]>([])
 const [choice,select]=useState(0)
 const [code,type]=useState('')
 const [error,warn]=useState('')
 const [busy,lock]=useState(false)
 const [sent,setSent]=useState('')
 const revision=useRef(0)
 const panel=useRef<HTMLDetailsElement>(null)
 const room=page.lobby, members=page.items||[]
 const ready=members.find(m=>m.nick===me)?.state==='ready'
 useEffect(()=>{
  let live=true
  async function poll(){
   if(document.hidden)return
   const start=revision.current
   try{
    const result=await post('lobby',{action:'current'})
    if(live&&start===revision.current){
     set(result)
     if(result.lobby&&panel.current)panel.current.open=true
    }
   }catch(e){if(live)warn(String(e))}
  }
  post('devices',{}).then(({devices}:{devices:Device[]})=>{
   const all=devices.flatMap(d=>Object.entries(d.games).map(([game,version])=>({game,version})))
   if(live)options(all.filter((a,i)=>all.findIndex(b=>a.game===b.game&&a.version===b.version)===i))
  }).catch(e=>{if(live)warn(String(e))})
  poll()
  const timer=setInterval(poll,6000)
  return ()=>{live=false;clearInterval(timer)}
 },[])
 useEffect(()=>{
  if(!invite)return
  type(invite.code)
  select(invite.game?games.findIndex(g=>g.game===invite.game):0)
  if(panel.current){panel.current.open=true;panel.current.scrollIntoView({block:'nearest'})}
 },[invite,games])
 async function act(action:string){
  if(busy)return
  lock(true);warn('');setSent('');revision.current++
  try{
   if(action==='invite'&&!room&&games[choice]){
    const created=await post('lobby',{action:'create',...games[choice]})
    set(created)
    await post('social',{action:'invite',nick:peer,text:created.lobby.game,code:created.lobby.code})
    setSent(peer);onInvite()
   }else if(action==='invite'&&room){
    await post('social',{action,nick:peer,text:room.game,code:room.code})
    setSent(peer);onInvite()
   }else{
    const game=room||games[choice]
    set(await post('lobby',{action,code:room?.code||code,game:game?.game,version:game?.version}))
   }
  }catch(e){warn(String(e))}finally{revision.current++;lock(false)}
 }
 return <details ref={panel} className="lobby">
  <summary>{t('Online lobby','Онлайн-лобі')} {room?.code}</summary>
  {error&&<p role="alert">{error}</p>}
  {room?<><p>{room.game} · {version(room.version)} · {room.public?t('Matchmaking','Пошук гравців'):t('Private room','Приватна кімната')}</p>
   <code>{room.code}</code>
   {members.map(m=><div key={m.nick}>@{m.nick} · {m.state==='ready'?t('Ready','Готовий'):t('Waiting','Очікує')}</div>)}
   {room.started?<p>{t('The lobby is closed to new players. Everyone is ready for the match.','Лобі закрито для нових гравців. Усі готові до матчу.')}</p>:<>
    <button disabled={busy} onClick={()=>act(ready?'unready':'ready')}>{ready?t('Mark as not ready','Скасувати готовність'):t('Ready up','Підтвердити готовність')}</button>
    {room.host&&<button disabled={busy||members.length<2||members.some(m=>m.state!=='ready')} onClick={()=>act('start')}>{t('Start match','Почати матч')}</button>}
    {peer!==me&&<button disabled={busy} onClick={()=>act('invite')}>{t(`Invite @${peer} to the lobby`,`Запросити @${peer} до лобі`)}</button>}
    {sent&&<small>{t('Invitation sent to','Запрошення надіслано')} @{sent}</small>}
   </>}
   <button className="link" disabled={busy} onClick={()=>act('leave')}>{room.host||room.started?t('Close room','Закрити кімнату'):t('Leave room','Вийти з кімнати')}</button>
  </>:games.length?<><label>{t('Game on your console','Гра на вашій консолі')}<select value={choice} onChange={e=>select(Number(e.target.value))}>
   {choice<0&&<option value={-1}>{t(`Install ${invite?.game} on your console`,`Встановіть ${invite?.game} на консолі`)}</option>}
   {games.map((g,i)=><option key={i} value={i}>{g.game} · {version(g.version)}</option>)}
  </select></label>
  {peer!==me&&<button disabled={busy||choice<0} onClick={()=>act('invite')}>{t('Create room and invite','Створити кімнату й запросити')} @{peer}</button>}
  <button disabled={busy||choice<0} onClick={()=>act('create')}>{t('Create private room','Створити приватну кімнату')}</button>
  <button disabled={busy||choice<0} onClick={()=>act('quick')}>{t('Find opponents','Знайти суперників')}</button>
  <input aria-label={t('Room code','Код кімнати')} placeholder={t('Room code','Код кімнати')} maxLength={8} value={code} onChange={e=>type(e.target.value)}/>
  <button disabled={busy||choice<0||code.length!==8} onClick={()=>act('join')}>{t('Join with code','Приєднатися за кодом')}</button>
  </>:<p>{t('Link a console with the game installed, then refresh this page.','Прив’яжіть консоль зі встановленою грою та оновіть сторінку.')}</p>}
 </details>
}
