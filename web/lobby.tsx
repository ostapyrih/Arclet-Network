import {useEffect,useRef,useState} from 'react'

type Room={code:string,game:string,version:number,host:boolean,public:boolean,started:boolean}
type Member={nick:string,state:string}
type Page={lobby?:Room,items?:Member[]}
type Device={games:Record<string,number>}
export type Invitation={game:string,code:string}
const version=(v:number)=>[v>>16,(v>>8)&255,v&255].join('.')

async function post(op:string,data:object){
 const r=await fetch('/api/v1/id/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(data)})
 if(!r.ok)throw Error(r.status===409?'Check the code, game version, and open slots. The room may already be closed.':'Could not update the lobby. Check your connection and session.')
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
  <summary>Online lobby {room?.code}</summary>
  {error&&<p role="alert">{error}</p>}
  {room?<><p>{room.game} · {version(room.version)} · {room.public?'Matchmaking':'Private room'}</p>
   <code>{room.code}</code>
   {members.map(m=><div key={m.nick}>@{m.nick} · {m.state==='ready'?'Ready':'Waiting'}</div>)}
   {room.started?<p>The lobby is closed to new players. Everyone is ready for the match.</p>:<>
    <button disabled={busy} onClick={()=>act(ready?'unready':'ready')}>{ready?'Mark as not ready':'Ready up'}</button>
    {room.host&&<button disabled={busy||members.length<2||members.some(m=>m.state!=='ready')} onClick={()=>act('start')}>Start match</button>}
    {peer!==me&&<button disabled={busy} onClick={()=>act('invite')}>Invite @{peer} to the lobby</button>}
    {sent&&<small>Invitation sent to @{sent}</small>}
   </>}
   <button className="link" disabled={busy} onClick={()=>act('leave')}>{room.host||room.started?'Close room':'Leave room'}</button>
  </>:games.length?<><label>Game on your console<select value={choice} onChange={e=>select(Number(e.target.value))}>
   {choice<0&&<option value={-1}>Install {invite?.game} on your console</option>}
   {games.map((g,i)=><option key={i} value={i}>{g.game} · {version(g.version)}</option>)}
  </select></label>
  {peer!==me&&<button disabled={busy||choice<0} onClick={()=>act('invite')}>Create room and invite @{peer}</button>}
  <button disabled={busy||choice<0} onClick={()=>act('create')}>Create private room</button>
  <button disabled={busy||choice<0} onClick={()=>act('quick')}>Find opponents</button>
  <input aria-label="Room code" placeholder="Room code" maxLength={8} value={code} onChange={e=>type(e.target.value)}/>
  <button disabled={busy||choice<0||code.length!==8} onClick={()=>act('join')}>Join with code</button>
  </>:<p>Link a console with the game installed, then refresh this page.</p>}
 </details>
}
