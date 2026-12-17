import {CloudData} from './cloud-data'
import {DeveloperAchievements} from './developer-achievements'
import {formatGameVersion as version} from './game-version'
import {guides,useServiceDraft,ServiceHeader,type Key} from './service-settings'
import {useEffect,useState} from 'react'
import {t,language} from './language'

type Room={Mode:string;Version:number;Started:boolean;Players:number;Capacity:number}
type Policy={version:number;wasm:boolean;relay:boolean;capacity:number;player_create:boolean;can_save:boolean}
type Release=Policy&{
  stage:'production'|'development'|'unregistered';registered:boolean;published:boolean
  wasm_registered:boolean;rpc:boolean|null;kind:'sessions'|'world'|'legacy';registered_from?:'store'|'development'
}
type Collection={kind:string;collection:string;records:number;bytes:number}
type Usage={
  Environment:string;Minutes:number;AvgCCU:number;Peak:number;Ingress:number;Egress:number
  Calls:number;ComputeSeconds:number
  Rooms:Room[]|null;Errors:{At:string;Version:number;Kind:string}[]|null
  Services:{
    snapshotAt?:string;usageMonth?:string;legacyPublicLobbyCount?:number;joinablePublicSessionCount?:number
    releases?:Release[]|null;versions:Policy[]|null;collections:Collection[]|null;queue:number;achievements:number;maxRecords:number}
}
const num=(n:number)=>n>0&&n<0.001?'<0.001':n.toLocaleString(language,{maximumFractionDigits:3})
const size=(n:number)=>n<1024?num(n)+' B':n<1048576?num(n/1024)+' KiB':num(n/1048576)+' MiB'
const month=()=>new Date().toISOString().slice(0,7)

export function PolicyLabel({flags}:{flags:number}){
  if(!flags)return null
  return <small className="dev-policy">{[flags&2?'Relay':'',flags&4?'WASM':'',
    t('Seats','Місць')+' '+(flags>>8&255),flags&1?t('Players can host','Гравці можуть створювати сесії'):t('Owner hosts','Створює власник'),
    flags&8?t('Persistent saves','Збереження сесій'):''].filter(Boolean).join(' · ')}</small>
}

function Stats({rows}:{rows:[string,string|number][]}){
  return <dl className="svc-stats">{rows.map(([k,v])=><div key={k}><dt>{k}</dt><dd>{typeof v==='number'?num(v):v}</dd></div>)}</dl>
}
function Registration({service,services:s}:{service:Key;services:Usage['Services']}){
  if(service==='awards')return null
  return <>
    <h3>{t('Version status','Стан версій')}</h3>
    {s.releases===undefined?<p>{t('Registration details unavailable.','Немає даних про реєстрацію.')}</p>:
      !s.releases?.length?<p>{t('No service versions found. Upload a build with a policy or register a module in Development.','Версій із сервісами немає. Завантажте збірку з політикою або зареєструйте модуль у Development.')}</p>:
      s.releases.map(v=>{
        const stage=v.stage==='development'?'Development':v.stage==='production'?'Production':t('Unregistered','Не зареєстровано')
        const status=v.registered?t('Registered','Зареєстровано'):t('Not registered','Не зареєстровано')
        const details:string[]=[]
        if(!v.registered){
          if(v.wasm&&!v.wasm_registered)details.push(t('WASM module missing.','Немає модуля WASM.'))
          details.push(v.published?t('Check the signed build policy and Store sync.','Перевірте політику підписаної збірки та синхронізацію Store.'):
            t('Check registration in Development before publishing.','Перевірте реєстрацію в Development перед публікацією.'))
        }else if(service==='runtime'){
          details.push(v.wasm_registered?t('WASM registered','WASM зареєстровано'):
            v.wasm?t('WASM missing. Check module registration.','WASM відсутній. Перевірте реєстрацію модуля.'):
            t('No WASM requested. Set server in game.json.','WASM не передбачено. Вкажіть server у game.json.'))
          if(v.wasm_registered){
            details.push(v.rpc==null?t('RPC unknown','RPC не перевірено'):
              v.rpc?t('arc_rpc exported','arc_rpc експортовано'):t('Add the arc_rpc export.','Додайте експорт arc_rpc.'))
            if(v.kind!=='sessions')details.push(t('RPC requires a Sessions policy.','Для RPC потрібна політика сесій.'))
          }
        }else if(service==='storage'){
          details.push(v.kind==='sessions'?t('Sessions policy registered','Політика сесій зареєстрована'):
            t('Player records need a Sessions policy.','Для записів гравців потрібна політика сесій.'))
          if(v.kind==='sessions'&&v.can_save)details.push(t('Session saves allowed','Дозволено зберігати стан сесій'))
        }else{
          details.push(v.kind==='world'?t('Persistent world','Постійний світ'):v.kind==='sessions'?t('Sessions','Сесії'):t('Legacy','Старий API'))
          if(v.relay)details.push('Relay')
          if(v.wasm)details.push(v.wasm_registered?'WASM':t('Check WASM registration','Перевірте реєстрацію WASM'))
          if(v.capacity)details.push(t('Seats','Місць')+': '+v.capacity)
          if(v.kind!=='legacy')details.push(v.player_create?t('Player hosting','Створюють гравці'):t('Owner hosting','Створює власник'))
        }
        return <div key={v.version} className="svc-line svc-version">
          <strong>v{version(v.version)}{v.published?' · Store':''}</strong>
          <span>{v.stage==='unregistered'?status:stage+' · '+status}</span>
          <span>{details.join(' · ')}</span>
        </div>
      })}
    {s.releases===undefined&&s.versions?.map(v=><div key={v.version} className="svc-line"><strong>v{version(v.version)}</strong>
      <span>{[v.relay?'Relay':'',v.wasm?'WASM':''].filter(Boolean).join(' · ')}</span></div>)}
  </>
}

function useUsage(game:string,period:string){
  const [last,set]=useState<{data:Usage;at:string;period:string}>()
  const [failed,fail]=useState(false)
  const [loading,load]=useState(true)
  const [revision,refresh]=useState(0)
  useEffect(()=>{
    let disposed=false,running=false
    const ac=new AbortController()
    async function read(){
      if(disposed||running)return
      running=true;load(true)
      try{
        const r=await fetch('/api/v1/id/usage',{method:'POST',headers:{'Content-Type':'application/json'},
          body:JSON.stringify({game,code:period}),signal:ac.signal})
        if(!r.ok)throw Error()
        const data:Usage=(await r.json()).usage?.[0]
        if(!data?.Services||data.Services.usageMonth&&data.Services.usageMonth!==period)throw Error()
        if(!disposed){
          set({data,at:data.Services.snapshotAt||new Date().toISOString(),period})
          fail(false)
        }
      }catch{if(!disposed)fail(true)}
      finally{running=false;if(!disposed)load(false)}
    }
    void read()
    const poll=()=>{if(!document.hidden)void read()}
    const timer=setInterval(poll,30000)
    document.addEventListener('visibilitychange',poll)
    return ()=>{disposed=true;clearInterval(timer);ac.abort();document.removeEventListener('visibilitychange',poll)}
  },[game,period,revision])
  return {last,loading,failed,retry:()=>refresh(n=>n+1)}
}

export function Services({nick,game,owner}:{nick:string;game:string;owner:boolean}){
  const [period,selectMonth]=useState(month)
  const [page,select]=useState(location.hash.slice(1))
  const {last,loading,failed,retry}=useUsage(game,period)
  const u=last?.data,s=u?.Services,rooms=u?.Rooms||[],collections=s?.collections||[]
  const settings=useServiceDraft(nick,game,owner)
  const tabs=Object.keys(guides) as Key[]
  const cloud=owner&&page==='cloud-data'
  const active=tabs.find(id=>id===page)||'matches'
  // Total Stored, Reads and Writes also include unrelated OS data.
  // Show only the explicitly metered developer collections.
  const records=collections.filter(c=>c.kind==='record')
  const shared=collections.filter(c=>['shared','world','session'].includes(c.kind))
  const collectionLabel=(kind:string)=>kind==='shared'?t('Shared RPC','Спільні дані RPC'):
    kind==='world'?t('World state','Стан світу'):t('Session state','Стан сесії')
  useEffect(()=>{
    const change=()=>select(location.hash.slice(1))
    window.addEventListener('hashchange',change)
    return ()=>window.removeEventListener('hashchange',change)
  },[])
  return <div className="dev-panel services">
    <header className="dev-heading"><h2>{t('Services','Сервіси')}</h2>
      {u&&<small className="env">{u.Environment}</small>}
    </header>
    <div className="svc-layout">
      <nav aria-label={t('Game services','Сервіси гри')}>{tabs.map(id=>
        <a key={id} href={'#'+id} aria-current={!cloud&&active===id?'page':undefined}
          data-pending={owner&&settings.changed.includes(id)||undefined}>{guides[id][0]}</a>)}
        {owner&&<a className="cd-nav" href="#cloud-data" aria-current={cloud?'page':undefined}>Cloud Data</a>}
      </nav>
      {cloud?<CloudData key={game} game={game} environment={u?.Environment} failed={failed} retry={retry}/>:<div className="svc-data">
      <ServiceHeader game={game} owner={owner} id={active} state={settings}/>
      <div className="svc-heading">
        <h3>{t('Usage','Використання')}</h3>
        <button className="dev-secondary" onClick={retry}>{t('Refresh','Оновити')}</button>
      </div>
      {last&&<small className="svc-time">{t('Last updated','Оновлено')} · <time dateTime={last.at}>{last.at.slice(0,19).replace('T',' ')} UTC</time></small>}
      {failed&&<p role="alert">{t('Could not update usage. Retry with Refresh.','Не вдалося отримати показники. Натисніть «Оновити».')}</p>}
      {loading&&<p role="status">{t('Updating usage…','Оновлюємо показники…')}</p>}
      {(active==='matches'||active==='runtime')&&<>
        <label className="svc-month">{t('Usage month (UTC)','Місяць обліку (UTC)')} <input type="month" min="2000-01" max={month()} value={period}
          onChange={e=>{if(e.target.value&&e.target.validity.valid)selectMonth(e.target.value)}}/></label>
        {u&&last?.period===period&&<>
          {active==='matches'&&<Stats rows={[[t('Player minutes','Гравець-хвилини'),u.Minutes],[t('Average CCU','Середній CCU'),u.AvgCCU],[t('Peak CCU','Піковий CCU'),u.Peak],
            [t('Inbound','Вхідний'),size(u.Ingress)],[t('Outbound','Вихідний'),size(u.Egress)]]}/>}
          {active==='runtime'&&<Stats rows={[[t('Calls','Виклики'),u.Calls],[t('CPU seconds','Секунди CPU'),u.ComputeSeconds]]}/>}
        </>}
      </>}
      {u&&s&&<>
        {active==='matches'&&<>
          <h3>{t('Sessions at last update','Сесії на момент оновлення')} · {rooms.length}</h3>
          <Stats rows={[[t('Connected seats','Зайняті місця'),rooms.reduce((n,r)=>n+r.Players,0)],
            [t('Joinable public sessions','Доступні публічні сесії'),s.joinablePublicSessionCount??'—'],
            [t('Legacy public lobbies','Публічні лобі старого API'),s.legacyPublicLobbyCount??s.queue]]}/>
          {rooms.map((r,i)=><div className="svc-line" key={i}><strong>{version(r.Version)} · {r.Mode}</strong>
            <span>{r.Started?t('Playing','У грі'):t('Waiting','Очікування')}</span><b>{r.Players}{r.Capacity?'/'+r.Capacity:''}</b></div>)}
        </>}
        {active==='runtime'&&<>
          <h3>{t('Recent errors since restart','Останні помилки після перезапуску')}</h3>
          {u.Errors?.length?u.Errors.map((e,i)=><div className="svc-line" key={i}><strong>{version(e.Version)} · {e.Kind}</strong><time>{e.At.slice(0,19).replace('T',' ')} UTC</time></div>):<p>{t('No errors recorded.','Помилок не зафіксовано.')}</p>}
        </>}
        {active==='storage'&&<>
          <h3>{t('Game records','Записи гри')} · {size(records.reduce((sum,c)=>sum+c.bytes,0))}</h3>
          {!records.length&&<p>{t('No game records yet.','Записів гри ще немає.')}</p>}
          {records.map(c=><div className="svc-line" key={c.collection}><strong>{c.collection}</strong><span>{t('Records','Записів')} {num(c.records)}</span><b>{size(c.bytes)}</b></div>)}
          <h3 id="svc-records">{t('Highest record count per account','Найбільше записів на акаунт')}</h3>
          <progress aria-labelledby="svc-records" value={s.maxRecords} max={512}/> {s.maxRecords} / 512
          {s.maxRecords>=512&&<p role="alert">{t('Record limit reached.','Досягнуто ліміту записів.')}</p>}
          {!!shared.length&&<h3>{t('Server state','Стан сервера')}</h3>}
          {shared.map(c=><div className="svc-line" key={c.kind}><strong>{collectionLabel(c.kind)}</strong>
            <span>{t('Records','Записів')} {num(c.records)}</span><b>{size(c.bytes)}</b></div>)}
        </>}
        {active==='awards'&&<Stats rows={[[t('Unlocks · all time','Відкриті досягнення · за весь час'),s.achievements]]}/>}
        {active==='awards'&&owner&&<DeveloperAchievements key={game} game={game}/>}
        <Registration service={active} services={s}/>
      </>}
      </div>}
    </div>
  </div>
}
