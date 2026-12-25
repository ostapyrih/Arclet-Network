import {useEffect,useState,type FormEvent} from 'react'
import {apiURL} from './api'
import {admin,useAdmin} from './admin'
import {language,t} from './language'
import './admin-servers.css'

type Load={cpu:number;cores:number;memory:number;memoryTotal:number}
type Server={id:number;name:string;host:string;draining:boolean;state:'waiting'|'offline'|'outdated'|'unreachable'|'online'
  join_until?:string;seen_at?:string;version?:string;limit:number;rooms:number;players:number;load:Load
  games:{game:string;rooms:number;players:number}[]}

const image='ghcr.io/ostapyrih/arclet-network:latest'
const origin=()=>new URL(apiURL('/'),location.href).origin
const run=(code='')=>`docker run -d --name arclet-node --restart unless-stopped -p 8788:8788/udp -v arclet-node:/data ${image} node ${origin()}${code&&' '+code}`
const update=()=>`docker pull ${image} && docker rm -f arclet-node && ${run()}`
const clock=new Intl.DateTimeFormat(language,{dateStyle:'short',timeStyle:'short'})
const size=(bytes:number)=>bytes>=2**30?(bytes/2**30).toFixed(1)+' GB':Math.round(bytes/2**20)+' MB'

function stateOf(server:Server):[string,string,string?]{
  switch(server.state){
  case 'waiting':return ['wait',t('Waiting for the command','Чекає на команду')]
  case 'offline':return ['bad',t('Offline','Не на зв’язку'),server.id&&server.seen_at?t('Last seen','Востаннє')+' '+clock.format(new Date(server.seen_at)):undefined]
  case 'outdated':return ['bad',t('Needs an update','Треба оновити'),t('It gets no matches until it is updated. Run this on the server:','До оновлення матчів не отримує. Запустіть на сервері:')]
  case 'unreachable':return ['bad',t('UDP port 8788 is closed','UDP-порт 8788 закритий'),
    t(`Connected, but game packets do not reach ${server.host}. Open UDP 8788 in its firewall and at the hosting provider. The check repeats by itself.`,
      `Сервер на зв’язку, але ігрові пакети не доходять до ${server.host}. Відкрийте UDP 8788 у firewall і в хостера. Перевірка повторюється сама.`)]
  }
  if(!server.draining)return ['ok',t('Working','Працює')]
  return ['wait',server.rooms?t('Finishing its matches','Дограє матчі'):t('Out of service','Виведений з роботи'),
    server.rooms?t('New matches go to other servers.','Нові матчі йдуть на інші сервери.'):undefined]
}

function Command({text}:{text:string}){
  const [copied,setCopied]=useState(false)
  return <div className="server-command">
    <code>{text}</code>
    <button type="button" className="dev-secondary" onClick={()=>void navigator.clipboard.writeText(text).then(()=>setCopied(true),()=>{})}>
      {copied?t('Copied','Скопійовано'):t('Copy','Копіювати')}</button>
  </div>
}

function Meter({label,value,part}:{label:string;value:string;part:number}){
  return <div className="server-meter"><dt>{label}</dt><dd>{value}<meter min={0} max={1} high={.8} value={Math.min(1,part)} aria-label={label}/></dd></div>
}

export function Servers(){
  const {data:servers,busy,perform,reload,status}=useAdmin<Server[]>('servers')
  const [join,setJoin]=useState<{id:number;code:string}>()
  useEffect(()=>{
    const timer=setInterval(()=>{if(!document.hidden)reload()},5000)
    return ()=>clearInterval(timer)
  },[])
  const change=(action:string,server:Server,fields:Record<string,string>,message:string)=>
    void perform(async()=>{await admin(action,{job:server.id,...fields})},message)
  function add(event:FormEvent<HTMLFormElement>){
    event.preventDefault()
    const form=event.currentTarget,fields=new FormData(form)
    void perform(async()=>{
      const before=new Set(servers?.map(s=>s.id))
      const reply=await admin<Server[]>('addServer',{text:String(fields.get('name')).trim(),detail:String(fields.get('host')).trim()})
      const added=reply.admin?.find(s=>!before.has(s.id))
      if(added&&reply.value)setJoin({id:added.id,code:reply.value})
      form.reset()
    },t('Server added. Run its command to connect it.','Сервер додано. Запустіть команду, щоб він підключився.'))
  }
  function newCode(server:Server){
    void perform(async()=>{
      const reply=await admin('serverCode',{job:server.id})
      if(reply.value)setJoin({id:server.id,code:reply.value})
    },t('New command is ready.','Нова команда готова.'))
  }
  function rename(server:Server){
    const name=prompt(t('Server name','Назва сервера'),server.name)?.trim()
    if(name&&name!==server.name)change('renameServer',server,{text:name},t('Server renamed.','Сервер перейменовано.'))
  }
  function remove(server:Server){
    if(confirm(server.rooms
      ?t(`Remove ${server.name}? Its matches (${server.rooms}) end now. To let them finish, take it out of service first.`,
        `Прибрати ${server.name}? Його матчі (${server.rooms}) завершаться зараз. Щоб вони дограли, спершу виведіть сервер з роботи.`)
      :t(`Remove ${server.name}?`,`Прибрати ${server.name}?`)))
      change('removeServer',server,{},t('Server removed.','Сервер прибрано.'))
  }
  const live=servers?.filter(s=>s.state==='online')??[]
  const sum=(pick:(s:Server)=>number)=>servers?.reduce((all,s)=>all+pick(s),0)??0
  return <div className="dev-panel">
    <header className="dev-heading"><h2>{t('Match servers','Сервери матчів')}</h2></header>
    <p>{t('A new match goes to the working server with the fewest matches.','Новий матч іде на робочий сервер, де матчів найменше.')}</p>
    {status}
    {servers&&<dl className="server-totals">
      <div><dt>{t('Servers working','Працює серверів')}</dt><dd>{live.length} / {servers.length}</dd></div>
      <div><dt>{t('Matches','Матчі')}</dt><dd>{sum(s=>s.rooms)}</dd></div>
      <div><dt>{t('Players in matches','Гравці в матчах')}</dt><dd>{sum(s=>s.players)}</dd></div>
    </dl>}
    <ul className="server-list">{servers?.map(server=>{
      const [tone,label,hint]=stateOf(server)
      const joined=server.state!=='waiting'
      const waiting=join?.id===server.id&&(!joined||server.state==='offline')
      return <li key={server.id}>
        <header><h3>{server.name}</h3><span className="server-state" data-tone={tone}>{label}</span></header>
        <p className="server-facts">{[server.id===0&&t('main server','головний сервер'),server.host,server.version&&t('version','версія')+' '+server.version.slice(0,7)].filter(Boolean).join(' · ')}</p>
        {hint&&<p>{hint}</p>}
        {server.state==='outdated'&&<Command text={update()}/>}
        {waiting&&<><p>{t('Run once on the new server. It needs Docker and an open UDP port 8788. The command works for 30 minutes.',
          'Запустіть один раз на новому сервері. Там мають бути Docker і відкритий UDP-порт 8788. Команда діє 30 хвилин.')}</p><Command text={run(join.code)}/></>}
        {(server.state==='online'||server.state==='unreachable')&&<dl className="server-meters">
          <Meter label={t('Matches','Матчі')} value={`${server.rooms} / ${server.limit}`} part={server.rooms/server.limit}/>
          <div className="server-meter"><dt>{t('Players','Гравці')}</dt><dd>{server.players}</dd></div>
          <Meter label={t('CPU','Процесор')} value={Math.round(server.load.cpu*100)+'%'} part={server.load.cpu}/>
          {server.load.memoryTotal>0&&<Meter label={t('Memory','Памʼять')} value={`${size(server.load.memory)} / ${size(server.load.memoryTotal)}`} part={server.load.memory/server.load.memoryTotal}/>}
        </dl>}
        {server.games.length>0&&<p className="server-facts">{server.games.map(g=>`${g.game}: ${t('matches','матчі')} ${g.rooms}, ${t('players','гравці')} ${g.players}`).join(' · ')}</p>}
        <div className="server-actions">
          {joined&&(server.draining
            ?<button className="dev-secondary" disabled={busy} onClick={()=>change('drainServer',server,{operation:'resume'},t('The server takes matches again.','Сервер знову приймає матчі.'))}>{t('Return to service','Повернути в роботу')}</button>
            :<button className="dev-secondary" disabled={busy} onClick={()=>change('drainServer',server,{operation:'drain'},t('No new matches there. Running ones continue.','Нових матчів там не буде. Поточні тривають.'))}>{t('Take out of service','Вивести з роботи')}</button>)}
          {server.id!==0&&(server.state==='waiting'||server.state==='offline')&&!waiting&&<button className="dev-secondary" disabled={busy} onClick={()=>newCode(server)}>{t('New command','Нова команда')}</button>}
          <button className="dev-secondary" disabled={busy} onClick={()=>rename(server)}>{t('Rename','Назвати')}</button>
          {server.id!==0&&<button className="dev-secondary" disabled={busy} onClick={()=>remove(server)}>{t('Remove','Прибрати')}</button>}
        </div>
      </li>})}</ul>
    <h3>{t('Add a server','Додати сервер')}</h3>
    <form className="admin-add" onSubmit={add}>
      <label>{t('Name','Назва')} <input name="name" required maxLength={40} autoComplete="off"/></label>
      <label>{t('Public IPv4 or DNS name','Публічна IPv4 або DNS-імʼя')} <input name="host" required maxLength={253} autoComplete="off" spellCheck={false} placeholder="203.0.113.7"/></label>
      <button disabled={busy}>{t('Add','Додати')}</button>
    </form>
    <p className="server-facts">{t('Consoles send game packets straight to this address, so it cannot be a name behind the Cloudflare proxy.',
      'Консолі шлють ігрові пакети просто на цю адресу, тому імʼя за проксі Cloudflare не підійде.')}</p>
  </div>
}
