import {RuntimeInstances} from './runtime-instances'
import {MatchQueue,type QueueView} from './match-queue'
import {CloudData} from './cloud-data'
import {DeveloperAchievements} from './developer-achievements'
import {formatGameVersion as version} from './game-version'
import {guides,useServiceDraft,ServiceHeader,type Key} from './service-settings'
import {useEffect,useState} from 'react'
import {t,language} from './language'
import './live-services.css'
import './service-workbench.css'

type Room={Mode:string;Kind?:'session';Tag?:string;Public?:boolean;Joinable?:boolean;Reserved?:number;Version:number;Started:boolean;Players:number;Capacity:number}
type Policy={version:number;wasm:boolean;relay:boolean;capacity:number;player_create:boolean;can_save:boolean}
type Release=Policy&{
  stage:'production'|'development'|'unregistered';registered:boolean;published:boolean
  wasm_registered:boolean;rpc:boolean|null;kind:'sessions'|'unconfigured';registered_from?:'store'|'development';development_build_sha512?:string
}
type Collection={kind:string;collection:string;records:number;bytes:number}
type Usage={
  Environment:string;Minutes:number;AvgCCU:number;Peak:number;Ingress:number;Egress:number
  Calls:number;ComputeSeconds:number
  Rooms:Room[]|null;Errors:{At:string;Version:number;Kind:string;Reason?:string}[]|null
  Services:{
    snapshotAt?:string;usageMonth?:string;joinablePublicSessionCount?:number
    queues?:QueueView[];releases?:Release[]|null;versions:Policy[]|null;collections:Collection[]|null;achievements:number}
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
function RuntimeProbe({game,build}:{game:string;build:Release}){
  const [busy,lock]=useState(false)
  const [message,setMessage]=useState('')
  async function check(){
    if(!build.development_build_sha512||busy)return
    lock(true)
    setMessage('')
    try{
      const response=await fetch('/api/v1/id/developer',{method:'POST',headers:{'Content-Type':'application/json'},
        body:JSON.stringify({action:'probeRuntime',game,version:build.version,code:build.development_build_sha512})})
      if(response.status===401||response.status===409){
        setMessage(t('This build is no longer available for a Development check. Refresh and verify registration.',
          'Ця збірка більше не доступна для перевірки в Development. Оновіть сторінку й перевірте реєстрацію.'));return
      }
      if(!response.ok)throw Error()
      const code=(await response.json()).code
      setMessage(code==='ok'?t('RPC returned a valid reply in an empty sandbox. No game state was read or saved.',
        'RPC повернув коректну відповідь у порожньому середовищі. Дані гри не читалися й не зберігалися.'):
        t('RPC check failed: ','Перевірка RPC не пройшла: ')+runtimeReason(code))
    }catch{setMessage(t('Could not run the Development check.','Не вдалося запустити перевірку в Development.'))}
    finally{lock(false)}
  }
  return <div className="svc-probe">
    <button type="button" disabled={busy} className="dev-secondary" onClick={()=>void check()}>
      {busy?t('Checking RPC…','Перевіряємо RPC…'):t('Check RPC','Перевірити RPC')}</button>
    <small>{t('Runs health with empty input and state in Development.','Запускає health з порожніми вхідними даними та станом у Development.')}</small>
    {message&&<p role="status">{message}</p>}
  </div>
}
function Registration({services:s,probeGame}:{services:Usage['Services'];probeGame?:string}){
  return <>
    <div className="svc-rpc-heading"><h3>RPC</h3><span>{t('- Build readiness and call checks.','- Готовність збірок і перевірка виклику.')}</span></div>
    {s.releases===undefined?<p>{t('Registration details unavailable.','Немає даних про реєстрацію.')}</p>:
      !s.releases?.length?<p>{t('No service builds yet. Upload a signed build or register a Development module.',
        'Ще немає збірок із сервісами. Завантаж підписану збірку або зареєструй модуль у Development.')}</p>:
      s.releases.map(v=>{
        const ready=v.registered&&v.kind==='sessions'&&v.wasm_registered&&v.rpc===true
        const canProbe=v.stage==='development'&&ready&&v.development_build_sha512
        const state=ready?t('arc_rpc verified','arc_rpc перевірено'):
          !v.registered?t('Not registered','Не зареєстровано'):v.wasm_registered&&v.rpc==null?t('RPC unknown','RPC не перевірено'):t('RPC not ready','RPC не готовий')
        const note=!v.registered?(v.wasm&&!v.wasm_registered?t('WASM module missing.','Немає модуля WASM.'):t('Check build registration.','Перевір реєстрацію збірки.')):
          !v.wasm?t('No WASM requested in game.json.','У game.json не вказано WASM.') :
          !v.wasm_registered?t('WASM module missing.','Немає модуля WASM.'):
          v.kind!=='sessions'?t('RPC requires a Sessions policy.','Для RPC потрібна політика сесій.'):
          v.rpc===false?t('Add the arc_rpc export.','Додай експорт arc_rpc.'):t('WASM module registered','Модуль WASM зареєстровано')
        return <div key={v.version} className="svc-rpc-row svc-version">
          <div><strong>v{version(v.version)}{v.published?' · Store':v.stage==='development'?' · Development':v.stage==='production'?' · Production':''}</strong><small>{note}</small></div>
          <span className="svc-state" data-state={ready?'ready':undefined}>{state}</span>
          {probeGame&&canProbe&&<RuntimeProbe key={v.development_build_sha512} game={probeGame} build={v}/>}
        </div>
      })}
    {s.releases===undefined&&s.versions?.map(v=><div key={v.version} className="svc-line"><strong>v{version(v.version)}</strong>
      <span>{[v.relay?'Relay':'',v.wasm?'WASM':''].filter(Boolean).join(' · ')}</span></div>)}
  </>
}

function useUsage(game:string,period:string){
  const [snapshot,set]=useState<{data:Usage;at:string;period:string;game:string}>()
  const last=snapshot?.game===game?snapshot:undefined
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
          set({data,game,at:data.Services.snapshotAt||new Date().toISOString(),period})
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

function When({at}:{at:string}){
  return <time dateTime={at}>{at.slice(0,19).replace('T',' ')} UTC</time>
}

function MatchSessions({rows}:{rows:Room[]}){
  const sessions=rows.filter(r=>!r.Kind||r.Kind==='session')
  const connected=sessions.reduce((n,r)=>n+r.Players,0)
  const open=sessions.filter(r=>r.Joinable).length
  const roomRows=(items:Room[])=>items.map((r,i)=>{
    const free=Math.max(0,r.Capacity-(r.Reserved??r.Players))
    return <li className="svc-session" key={i}>
      <strong>{r.Tag|| t('Session','Сесія')}</strong>
      <small>v{version(r.Version)} · {r.Mode==='wasm'?'WASM':'UDP Relay'}</small>
      <span>{r.Started?t('Playing','У грі'):t('Waiting','Очікування')}{r.Public!==undefined?' · '+(r.Public?t('Public','Публічна'):t('Private','Приватна')):''}</span>
      <span>{r.Players}{r.Capacity?'/'+r.Capacity:''} {t('connected','підключено')}{r.Joinable?' · '+free+' '+t('open','вільно'):''}</span>
    </li>
  })
  return <section className="svc-section svc-live-sessions">
    <h3>{t('Active sessions','Активні сесії')}</h3>
    <div className="svc-inline-summary">
      <span><b>{sessions.length}</b> {t('sessions','сесій')}</span>
      <span><b>{connected}</b> {t('connected players','підключених гравців')}</span>
      <span><b>{open}</b> {t('public sessions open to join','публічних сесій, доступних для входу')}</span>
    </div>
    {sessions.length?<ul className="svc-session-list">{roomRows(sessions)}</ul>:
      <p className="svc-muted">{t('No active sessions in this environment. A session appears here when a game creates one.',
        'У цьому середовищі немає активних сесій. Сесія з’явиться тут, коли гра її створить.')}</p>}
  </section>
}

function runtimeReason(code:string){
  const details:Record<string,string>={
    module_unavailable:t('WASM module or RPC export unavailable','Немає WASM-модуля або експорту RPC'),
    invalid_module:t('Invalid WASM module','Некоректний WASM-модуль'),
    invalid_reply:t('Invalid RPC reply','Некоректна відповідь RPC'),
    timeout:t('Execution timed out','Час виконання вичерпано'),
    cpu_budget:t('CPU budget exceeded','Перевищено ліміт CPU'),
    execution:t('Execution failed','Помилка виконання')
  }
  return details[code]??details.execution
}
function RuntimeErrors({errors}:{errors:Usage['Errors']}){
  return <div className="svc-errors">
    {errors?.length?<ul className="svc-session-list">{errors.map((e,i)=><li className="svc-incident" key={i}>
      <span><span className="svc-state">{e.Kind==='rpc'?'RPC':t('Session WASM','WASM сесії')}</span> <span>{runtimeReason(e.Reason??'execution')}</span></span>
      <small>v{version(e.Version)} · <time dateTime={e.At} title={e.At}>{e.At.slice(11,16)} UTC</time></small>
    </li>)}</ul>:<p className="svc-muted">{t('No errors since the server restarted.','Від перезапуску сервера помилок не зафіксовано.')}</p>}
  </div>
}

export function Services({nick,game,owner}:{nick:string;game:string;owner:boolean}){
  const [period,selectMonth]=useState(month)
  const [sdkPage,showSdk]=useState('')
  const [runtimeTab,setRuntimeTab]=useState<'servers'|'templates'|'diagnostics'>('servers')
  const [revision,reflectRefresh]=useState(0)
  const [page,select]=useState(location.hash.slice(1))
  const {last,loading,failed,retry}=useUsage(game,period)
  const refresh=()=>{retry();reflectRefresh(n=>n+1)}
  const runtimeView=owner?runtimeTab:'diagnostics'
  const u=last?.data,s=u?.Services,rooms=u?.Rooms||[],collections=s?.collections||[]
  const settings=useServiceDraft(nick,game,owner)
  const tabs=Object.keys(guides) as Key[]
  const storage=owner&&page==='cloud-storage'
  const cloud=owner&&(page==='cloud-data'||storage)
  const active=tabs.find(id=>id===page)||'matches'
  // Runtime state only: never mix Cloud Data, platform backups or game records.
  const shared=collections.filter(c=>['shared','session'].includes(c.kind))
  const emptyDiagnostics=!!u&&!!s&&s.releases!==undefined&&!s.releases?.length&&!s.versions?.length&&!shared.length&&
    !rooms.length&&!u.Errors?.length&&[u.Calls,u.ComputeSeconds,u.Minutes,u.AvgCCU,u.Peak,u.Ingress,u.Egress].every(n=>n===0)
  const collectionLabel=(kind:string)=>kind==='shared'?t('Shared RPC','Спільні дані RPC'):
    t('Session state','Стан сесії')
  useEffect(()=>{
    const change=()=>select(location.hash.slice(1))
    window.addEventListener('hashchange',change)
    return ()=>window.removeEventListener('hashchange',change)
  },[])
  const live=!cloud&&(active==='matches'||active==='runtime')
  return <div className={'dev-panel services'+(live?' svc-workbench':'')}>
    <header className="dev-heading"><h2>{t('Services','Сервіси')}</h2>
      {u&&<small className="env">{u.Environment}</small>}
      {live&&<button type="button" className="svc-sdk-toggle" aria-controls="service-sdk-settings" aria-expanded={sdkPage===active}
        onClick={()=>showSdk(sdkPage===active?'':active)} title={t('SDK settings and integration','Налаштування SDK та інтеграція')}>SDK</button>}
    </header>
    <div className="svc-layout">
      <nav aria-label={t('Game services','Сервіси гри')}>{tabs.map(id=>
        <a key={id} href={'#'+id} aria-current={!cloud&&active===id?'page':undefined}
          data-pending={owner&&settings.changed.includes(id)||undefined}>{guides[id][0]}</a>)}
        {owner&&<><a href="#cloud-data" aria-current={cloud&&!storage?'page':undefined}>Cloud Database</a><a href="#cloud-storage" aria-current={storage?'page':undefined}>Cloud Storage</a></>}
      </nav>
      {cloud?<CloudData key={game+':'+page} storage={storage} game={game} environment={u?.Environment} failed={failed} retry={retry}/>:active==='awards'&&owner?<DeveloperAchievements key={game} game={game} settings={settings} unlocks={s?.achievements} refreshUsage={retry}/>:<div className="svc-data">
      <header className="svc-live-header">
        <div><h3>{guides[active][0]}</h3>
        <span>{' - '}{active==='matches'?t('Group players into a match.','Збирає гравців у матч.'):
          active==='runtime'?t('Run your game servers.','Запускає ігрові сервери.'):t('Manage player achievements.','Керуй досягненнями гравців.')}</span></div>
        <button className="dev-secondary svc-live-refresh" type="button" disabled={loading} onClick={refresh}
          title={last?t('Last updated','Оновлено')+' · '+last.at:undefined} aria-busy={loading} aria-label={t('Refresh','Оновити')}><span aria-hidden="true" data-spin={loading||undefined}>↻</span> {t('Refresh','Оновити')}</button>
      </header>
      {last&&<small className="svc-time svc-muted" hidden={live}>{t('Last updated','Оновлено')} · <When at={last.at}/></small>}
      {failed&&<p role="alert">{t('Could not update live data. Try Refresh.','Не вдалося оновити дані. Спробуйте «Оновити».')}</p>}
      {loading&&!last&&<p className="svc-muted" role="status">{t('Updating service data…','Оновлюємо дані сервісу…')}</p>}
      {live?<div id="service-sdk-settings" className="svc-sdk" hidden={sdkPage!==active}>
        {sdkPage===active&&<ServiceHeader game={game} owner={owner} id={active} state={settings}/>}
      </div>:<ServiceHeader game={game} owner={owner} id={active} state={settings}/>}
      {s&&active==='matches'&&(owner?<MatchQueue owner={owner} key={game} game={game} versions={(s.releases||[]).filter(v=>v.registered&&v.kind==='sessions')} queues={s.queues||[]} refresh={retry}/>:<p className="svc-muted">{t('Only the project owner can manage queues.','Керувати чергою може лише власник проєкту.')}</p>)}
      {active==='runtime'&&<>
        {owner&&<nav className="svc-runtime-tabs" aria-label={t('Runtime views','Розділи Runtime')}>
          {([['servers',t('Servers','Сервери')],['templates',t('Templates','Шаблони')],['diagnostics',t('Diagnostics','Діагностика')]] as const).map(([id,title])=>
            <button type="button" className="dev-secondary" key={id} aria-pressed={runtimeView===id} onClick={()=>setRuntimeTab(id)}>{title}</button>)}
        </nav>}
        {owner&&s&&runtimeView!=='diagnostics'&&<RuntimeInstances key={game} game={game} releases={s.releases||[]} view={runtimeView} selectView={setRuntimeTab} revision={revision}/>}
        {runtimeView==='diagnostics'&&s&&u&&<>
          <div className="svc-toolbar svc-period"><strong>{t('Diagnostics','Діагностика')}</strong>
              <label className="svc-month">{t('Usage month (UTC)','Місяць обліку (UTC)')} <input type="month" min="2000-01" max={month()} value={period}
                onChange={e=>{if(e.target.value&&e.target.validity.valid)selectMonth(e.target.value)}}/></label></div>
          {emptyDiagnostics?<div className="svc-section svc-empty"><h3>{t('No data yet','Поки немає даних')}</h3>
            <p>{t('Metrics appear when a build runs a session or calls RPC.','Метрики з’являться після запуску сесії або першого виклику RPC.')}</p>
          </div>:<><section className="svc-section svc-usage"><h3>{t('WASM execution','Виконання WASM')}</h3>
            {last?.period===period&&<Stats rows={[[t('WASM calls','Виклики WASM'),u.Calls],[t('CPU time','Час CPU'),num(u.ComputeSeconds)+' '+t('s','с')]]}/>}
            <small className="svc-muted">{t('Monthly total of WASM session callbacks and RPC calls. It does not measure the queue.','Загалом за місяць: виклики WASM-сесій та RPC разом. Це не метрики черги.')}</small>
          </section>
          <section className="svc-section svc-readiness">
            <Registration services={s} probeGame={owner&&u.Environment==='Development'?game:undefined}/>
            <small className="svc-muted">{u.Environment==='Production'?t('Production is read-only here. Run RPC probes in Development.','У Production тут лише перегляд. Пробний виклик RPC доступний у Development.'):t('Probe a registered Development build with a verified RPC export.','Пробний виклик доступний для зареєстрованої Development-збірки з перевіреним експортом.')}</small>
            {owner&&!s.releases?.length&&<div className="svc-test"><a href="?view=builds#service-test-builds">{t('Open builds','Відкрити збірки')}</a></div>}
          </section>
          <details className="dev-help svc-disclosure" key={game+period} open={!!u.Errors?.length}><summary>{t('Recent errors','Останні помилки виконання')}</summary><RuntimeErrors errors={u.Errors}/></details>
          <details className="dev-help svc-disclosure"><summary>{t('Active sessions and network traffic','Сесії та мережа')}</summary>
            <MatchSessions rows={rooms}/>
            <h4>{t('Network usage','Мережеве споживання')} · {period} UTC</h4>
            {last?.period===period&&<Stats rows={[[t('Player minutes','Гравець-хвилини'),u.Minutes],[t('Average CCU','Середній CCU'),u.AvgCCU],
              [t('Peak CCU','Піковий CCU'),u.Peak],[t('Inbound','Вхідний'),size(u.Ingress)],[t('Outbound','Вихідний'),size(u.Egress)]]}/>}
          </details>
          <details className="dev-help svc-disclosure"><summary>{t('Server state','Стан сервера')}</summary>
            {!shared.length&&<p className="svc-muted">{t('No runtime state recorded.','Немає записів стану Runtime.')}</p>}
            {shared.map(c=><div className="svc-line" key={c.kind+':'+c.collection}><strong>{collectionLabel(c.kind)}</strong>
              <span>{t('Records','Записів')} {num(c.records)}</span><b>{size(c.bytes)}</b></div>)}
          </details></>}
        </>}
      </>}
      {active==='awards'&&s&&<Stats rows={[[t('Unlocks · all time','Відкриті досягнення · за весь час'),s.achievements]]}/>}

      </div>}
    </div>
  </div>
}
