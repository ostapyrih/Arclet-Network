import {formatGameVersion as version} from './game-version'
import {guides,useSettings,ServiceHeader,type Key} from './service-settings'
import {useEffect,useState} from 'react'
import {t,language} from './language'

type Room={Mode:string;Version:number;Started:boolean;Players:number;Capacity:number}
type Policy={version:number;wasm:boolean;relay:boolean;capacity:number;player_create:boolean;can_save:boolean}
type Collection={kind:string;collection:string;records:number;bytes:number}
type Usage={
  Environment:string;Minutes:number;AvgCCU:number;Peak:number;Ingress:number;Egress:number
  Calls:number;ComputeSeconds:number;Stored:number;Reads:number;Writes:number;StorageBudget:number
  Rooms:Room[]|null;Errors:{At:string;Version:number;Kind:string}[]|null
  Services:{versions:Policy[]|null;collections:Collection[]|null;queue:number;achievements:number;maxRecords:number}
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
export function Services({game,owner}:{game:string;owner:boolean}){
  const [period,selectMonth]=useState(month)
  const [revision,refresh]=useState(0)
  const [usage,set]=useState<Usage>()
  const [failed,fail]=useState(false)
  const [page,select]=useState(location.hash.slice(1))
  useEffect(()=>{
    const ac=new AbortController()
    fail(false);set(undefined)
    fetch('/api/v1/id/usage',{method:'POST',headers:{'Content-Type':'application/json'},
      body:JSON.stringify({game,code:period}),signal:ac.signal})
      .then(r=>{if(!r.ok)throw Error();return r.json()})
      .then(r=>{if(!r.usage?.[0]?.Services)throw Error();if(!ac.signal.aborted)set(r.usage[0])})
      .catch(()=>{if(!ac.signal.aborted)fail(true)})
    return ()=>ac.abort()
  },[game,period,revision])
  const u=usage, s=u?.Services, rooms=u?.Rooms||[], versions=s?.versions||[], collections=s?.collections||[]
  const settings=useSettings(game,owner)
  const tabs=Object.keys(guides) as Key[]
  const active=tabs.find(id=>id===page)||'matches'
  const cloud=collections.find(c=>c.kind==='cloud')
  useEffect(()=>{
    const change=()=>select(location.hash.slice(1))
    window.addEventListener('hashchange',change)
    return ()=>window.removeEventListener('hashchange',change)
  },[])
  return <div className="dev-panel services">
    <header className="dev-heading"><h2>{t('Services','Сервіси')}</h2>
      {u&&<small className="env">{u.Environment}</small>}
      <label>UTC <input type="month" min="2000-01" max={month()} value={period}
        onChange={e=>{if(e.target.value&&e.target.validity.valid)selectMonth(e.target.value)}}/></label>
      <button className="dev-secondary" onClick={()=>refresh(n=>n+1)}>{t('Refresh','Оновити')}</button>
    </header>
    {failed?<p role="alert">{t('Could not load services. Check access and retry.','Не вдалося завантажити сервіси. Перевірте доступ і повторіть спробу.')}</p>:
    !u||!s?<p role="status">{t('Loading…','Завантаження…')}</p>:
    <div className="svc-layout">
      <nav aria-label={t('Game services','Сервіси гри')}>{tabs.map(id=>
        <a key={id} href={'#'+id} aria-current={active===id?'page':undefined}>{guides[id][0]}
          {settings.config?.services[id]&&<span className="svc-on" aria-label={t('Enabled','Увімкнено')}> ●</span>}</a>)}</nav>
      <div className="svc-data">
      <ServiceHeader game={game} owner={owner} id={active} state={settings}/>
      {active==='matches'&&<>
        <h3>{t('Match traffic','Трафік матчів')} · {period}</h3>
        <Stats rows={[[t('Player minutes','Гравець-хвилини'),u.Minutes],[t('Average CCU','Середній CCU'),u.AvgCCU],[t('Peak CCU','Піковий CCU'),u.Peak],
          [t('Inbound','Вхідний'),size(u.Ingress)],[t('Outbound','Вихідний'),size(u.Egress)]]}/>
        <h3>{t('Live sessions','Активні сесії')} · {rooms.length}</h3>
        <p>{t('Connected now','Зараз підключено')} {rooms.reduce((n,r)=>n+r.Players,0)} · {t('Public lobbies waiting','Відкриті лобі в очікуванні')} {s.queue}</p>
        {rooms.map((r,i)=><div className="svc-line" key={i}><strong>{version(r.Version)} · {r.Mode}</strong>
          <span>{r.Started?t('Playing','У грі'):t('Waiting','Очікування')}</span><b>{r.Players}{r.Capacity?'/'+r.Capacity:''}</b></div>)}
        {!!versions.length&&<h3>{t('Registered versions','Зареєстровані версії')}</h3>}
        {versions.map(v=><div key={v.version} className="svc-line"><strong>{version(v.version)}</strong>
          <span>{[v.relay?'Relay':'',v.wasm?'WASM':''].filter(Boolean).join(' + ')}</span>
          {!!v.capacity&&<span>{v.capacity} · {v.player_create?t('Player hosting','Створюють гравці'):t('Owner hosting','Створює власник')}</span>}</div>)}
      </>}
      {active==='runtime'&&<>
        <h3>WASM / RPC · {period}</h3>
        <Stats rows={[[t('Calls','Виклики'),u.Calls],[t('CPU seconds','Секунди CPU'),u.ComputeSeconds]]}/>
        <h3>{t('Registered modules','Зареєстровані модулі')}</h3>
        {versions.filter(v=>v.wasm).map(v=><div key={v.version} className="svc-line"><strong>{version(v.version)}</strong><span>WASM</span></div>)}
        <h3>{t('Recent errors since restart','Останні помилки після перезапуску')}</h3>
        {u.Errors?.length?u.Errors.map((e,i)=><div className="svc-line" key={i}><strong>{version(e.Version)} · {e.Kind}</strong><time>{e.At.slice(0,19).replace('T',' ')} UTC</time></div>):<p>{t('No errors recorded.','Помилок не зафіксовано.')}</p>}
      </>}
      {active==='storage'&&<>
        <h3>{t('All storage operations','Усі операції зі сховищем')} · {period}</h3>
        <Stats rows={[[t('Reads','Читання'),u.Reads],[t('Writes','Записи'),u.Writes]]}/>
        <h3>{t('Game data','Дані гри')} · {size(Math.max(0,u.Stored-(cloud?.bytes||0)))}</h3>
        {collections.filter(c=>c.kind!=='cloud').map(c=><div className="svc-line" key={c.kind+':'+c.collection}><strong>{c.collection||c.kind}</strong><span>{t('Records','Записів')} {num(c.records)}</span><b>{size(c.bytes)}</b></div>)}
        <h3>{t('Console saves','Збереження консолі')}</h3>
        <p>{t('Arclet OS syncs linked profiles automatically.','Arclet OS автоматично синхронізує збереження прив’язаних профілів.')}</p>
        <Stats rows={[[t('Saves','Збереження'),cloud?.records||0],[t('Cloud size','Обсяг у хмарі'),size(cloud?.bytes||0)]]}/>
        <h3>{t('Highest record count per account','Найбільше записів на акаунт')}</h3>
        <progress value={s.maxRecords} max={512}/> {s.maxRecords} / 512
        {s.maxRecords>=512&&<p role="alert">{t('Record limit reached.','Досягнуто ліміту записів.')}</p>}
        {u.StorageBudget>0&&<p role={u.Stored>=u.StorageBudget?'alert':undefined}>{t('Storage warning threshold','Поріг попередження')} · {size(u.StorageBudget)} ({num(u.Stored*100/u.StorageBudget)}%)</p>}
      </>}
      {active==='awards'&&<Stats rows={[[t('Total unlocks','Усього відкритих досягнень'),s.achievements]]}/>}
      </div>
    </div>}
  </div>
}
