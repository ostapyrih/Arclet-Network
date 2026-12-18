import {useServiceSignal,type Deployment,type ServiceRealm} from './service-environment'
import {Dropdown} from './dropdown'
import {useEffect,useState} from 'react'
import {t,language} from './language'
import {formatGameVersion} from './game-version'

type Spec={template:string;version:number;seats:number;limit:number;allowPlayers:boolean;autostart:boolean;alwaysOn:boolean;idleSeconds:number}
type RuntimeTemplate=Spec&{manageable?:boolean}
type Instance={manageable?:boolean;id:number;template:string;version:number;key:string;desired:string;state:string;generation:number;players:number;seats:number;cpuMillis:number}
type LifecycleEvent={event:string;at:string}
type Worker={workerReady:boolean;available:boolean;environment:ServiceRealm;deployment:Deployment;
  shared?:boolean;readOnly?:boolean;reason?:string;consoleUrl?:string;templates:RuntimeTemplate[];instances:Instance[]}
type Release={version:number;capacity:number;wasm:boolean;wasm_registered:boolean;registered:boolean;kind:string}
const label=(s:string)=>({
  ready:t('Running','Працює'),starting:t('Starting','Запускається'),sleep:t('Sleeping','Спить'),
  stopped:t('Stopped','Зупинено'),unavailable:t('Worker unavailable','Вузол недоступний'),retrying:t('Waiting to retry','Чекає повторного запуску'),
  created:t('Created','Створено'),started:t('Started','Запущено'),asleep:t('Slept on idle','Заснув без гравців'),
  'start-failed':t('Runtime module could not start','Модуль не запустився'),exited:t('Process exited','Процес завершився'),
}[s]||s)

function runtimeConsoleLink(raw:string|undefined,game:string){
  if(!raw)return undefined
  try{
    const url=new URL(raw)
    if(url.protocol!=='https:'||url.username||url.password||
      url.pathname!=='/developer/games/'+encodeURIComponent(game)+'/'||
      url.search!=='?view=services'||url.hash!=='#runtime')return undefined
    return url.href
  }catch{return undefined}
}

function RuntimeInventoryUnavailable({data,game,title}:{data:Worker;game:string;title:string}){
  const href=runtimeConsoleLink(data.consoleUrl,game)
  return <section className="svc-section svc-empty" aria-label={title}><h3>{title}</h3>
    <p>{data.reason==='other-deployment'?
      t('Development and Testers share a separate Runtime worker. This console has no connection to its server list. Open the project in the Development console to see those servers.',
        'Development і Testers використовують окремий спільний вузол Runtime. Ця консоль не підключена до його списку серверів. Відкрий проєкт у консолі Development, щоб їх переглянути.'):
      data.reason==='not-separated'?
      t('This deployment does not expose a server list separated from the shared test worker.','Це розгортання не надає списку серверів окремо від спільного тестового вузла.'):
      t('This deployment did not provide a Runtime server list for the selected environment.','Це розгортання не надало списку серверів Runtime для вибраного середовища.')}</p>
    {href&&data.reason==='other-deployment'&&<a href={href} rel="noreferrer">{t('Open Runtime on the other deployment','Відкрити Runtime в іншому розгортанні')}</a>}
  </section>
}

function matchesRuntimeScope(reply:Pick<Worker,'environment'|'deployment'|'available'|'shared'|'readOnly'>,realm:ServiceRealm,deployment:Deployment){
  if(reply.environment!==realm||typeof reply.available!=='boolean')return false
  if(!reply.available)return reply.deployment===deployment
  if(realm==='production')return deployment==='Production'&&reply.deployment===deployment&&reply.shared!==true
  return reply.deployment==='Development'&&reply.shared===true&&reply.readOnly===true
}

export function RuntimeInstances({game,realm,deployment,releases,view,selectView,revision}:{game:string;realm:ServiceRealm;deployment:Deployment;releases:Release[];view:'servers'|'templates';selectView:(v:'servers'|'templates')=>void;revision:number}){
  const requestSignal=useServiceSignal()
  const [data,set]=useState<Worker>()
  const [busy,lock]=useState(false)
  const [error,warn]=useState('')
  const [refresh,tick]=useState(0)
  const [editing,edit]=useState<Spec|null>(null)
  const [create,showCreate]=useState(false)
  const [target,pick]=useState('')
  const [key,name]=useState('')
  const [opened,open]=useState<number>()
  const [eventId,showEvents]=useState<number>()
  const [events,setEvents]=useState<LifecycleEvent[]>()
  const [eventFailed,failEvents]=useState(false)
  const [starting,showStart]=useState(false)
  const [filter,filterBy]=useState('')
  const [readError,readFail]=useState(false)
  const endpoint='/api/v1/developer/runtime/'+encodeURIComponent(game)
  const available=releases.filter(r=>r.kind==='sessions'&&r.registered&&r.wasm&&r.wasm_registered)
  const send=async (patch:object,signal?:AbortSignal)=>{
    const r=await fetch(endpoint,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({...patch,environment:realm}),signal})
    if(!r.ok&&[401,403,404].includes(r.status)&&!signal?.aborted)set(undefined)
    if(!r.ok)throw Error(r.status===429?t('Instance limit reached.','Досягнуто ліміту інстансів.'):r.status===409?t('Check the build, or stop running instances before editing.','Перевір збірку або зупини активні інстанси перед змінами.'):t('Runtime request failed.','Запит до Runtime не пройшов.'))
    return await r.json()
  }
  useEffect(()=>{
    const abort=new AbortController()
    let reading=false
    async function read(){
      if(reading||abort.signal.aborted)return
      reading=true
      try{
        const d:Worker=await send({action:'list'},abort.signal)
        if(!matchesRuntimeScope(d,realm,deployment)||
          !Array.isArray(d.instances)||!Array.isArray(d.templates)){
          if(!abort.signal.aborted)set(undefined)
          throw Error()
        }
        if(!abort.signal.aborted){set(d);readFail(false)}
      }catch{if(!abort.signal.aborted)readFail(true)}
      finally{reading=false}
    }
    void read()
    const timer=setInterval(()=>{if(!document.hidden)void read()},5000)
    return()=>{abort.abort();clearInterval(timer)}
  },[endpoint,realm,deployment,refresh,revision])
  const rows=data?.instances.filter(i=>!filter||i.template===filter)??[]
  const readOnly=!!data&&(data.readOnly===true||data.shared===true||realm!=='production')
  const manage=data?.available===true&&!readOnly&&!readError
  const selected=rows.find(i=>i.id===opened)||rows[0]
  const visibleEvents=selected&&selected.id===eventId&&view==='servers'?eventId:undefined
  useEffect(()=>{
    if(visibleEvents===undefined)return
    const abort=new AbortController()
    setEvents(undefined);failEvents(false)
    send({action:'events',id:visibleEvents},abort.signal).then(result=>{
      if(!abort.signal.aborted){
        if(!matchesRuntimeScope(result,realm,deployment)||!result.available||!Array.isArray(result.events))throw Error()
        setEvents(result.events)
      }
    }).catch(()=>{if(!abort.signal.aborted)failEvents(true)})
    return()=>abort.abort()
  },[endpoint,realm,deployment,visibleEvents,refresh,revision])
  async function change(input:object){
    if(!manage||busy)return false
    const signal=requestSignal()
    lock(true);warn('')
    try{await send(input,signal);if(signal.aborted)return false;tick(i=>i+1);return true}
    catch(e){if(!signal.aborted)warn(e instanceof Error?e.message:t('Runtime request failed.','Запит до Runtime не пройшов.'));return false}
    finally{if(!signal.aborted)lock(false)}
  }
  const creatable=data?.templates.filter(spec=>spec.manageable===true)??[]
  const selectedTemplate=creatable.find(spec=>spec.template===target)||creatable[0]
  const canManageSelected=manage&&selected?.manageable===true
  const canEdit=manage&&!!editing&&(create||creatable.some(template=>template.template===editing.template))
  function editTemplate(template:RuntimeTemplate){
    const {manageable,...settings}=template
    if(manage&&manageable===true){showCreate(false);edit(settings)}
  }
  const title=view==='templates'?t('Templates','Шаблони'):t('Servers','Сервери')
  if(data?.available===false)return <RuntimeInventoryUnavailable data={data} game={game} title={title}/>
  const count=data?.instances.length??0
  const unit=new Intl.PluralRules(language).select(count)
  const serverCount=count+' '+t(unit==='one'?'server':'servers',unit==='one'?'сервер':unit==='few'?'сервери':'серверів')
  return <section className="svc-runtime-servers" aria-label={title}>
    <div className="svc-toolbar svc-server-tools">{view==='servers'?<small>{data?serverCount:title}</small>:<h3>{t('Launch templates','Шаблони запуску')}</h3>}
      {view==='templates'&&manage&&available.length>0&&<button type="button" className="svc-primary" disabled={busy} onClick={()=>{
        showCreate(true);edit({template:'',version:available[0].version,seats:available[0].capacity,limit:2,allowPlayers:false,autostart:false,alwaysOn:false,idleSeconds:120})
      }}>{t('New template','Новий шаблон')}</button>}
      {view==='servers'&&manage&&data&&selectedTemplate&&!starting&&<button type="button" className="svc-primary" disabled={busy||!data.workerReady} onClick={()=>showStart(true)}>{t('Start server','Запустити сервер')}</button>}
    </div>
    {!data&&!readError&&<p role="status">{t('Loading servers…','Завантажуємо сервери…')}</p>}
    {readError&&<p role="alert">{t('Could not refresh servers.','Не вдалося оновити сервери.')}</p>}
    {error&&<p role="alert">{error}</p>}
    {data?.shared&&<p className="svc-note svc-runtime-shared" role="note">
      {t('Shared Development and Testers worker · Read-only. The list is not split by environment.',
        'Спільний вузол Development і Testers · Лише перегляд. Список не поділено за середовищами.')}
    </p>}
    {data&&readOnly&&!data.shared&&<p className="svc-note" role="note">{t('Read-only server list.','Список серверів лише для перегляду.')}</p>}
    {data&&!data.workerReady&&<p role="status">{t('The Runtime worker is offline. Displaying the latest saved server state.','Вузол Runtime не в мережі. Показано останній збережений стан серверів.')}</p>}
    {view==='templates'&&manage&&!available.length&&<div className="svc-section svc-empty">
      <h3>{t('No eligible WASM builds','Немає WASM-збірок')}</h3>
      <p>{t('Register a WASM Sessions build to create a template.','Зареєструй збірку WASM із Sessions, щоб створити шаблон.')}</p>
      <a href="?view=builds#service-test-builds">{t('Open builds','Відкрити збірки')}</a></div>}
    {view==='templates'&&manage&&data&&available.length>0&&!data.templates.length&&!editing&&<p className="svc-muted">{t('Create a template to choose a build, capacity and startup policy.','Створи шаблон і задай збірку, місткість та умови запуску.')}</p>}
    {view==='templates'&&readOnly&&data&&!data.templates.length&&<p className="svc-muted">
      {t('No templates on this worker.','На цьому вузлі немає шаблонів.')}</p>}
    {view==='templates'&&data&&data.templates.map(spec=><div key={spec.template} className="svc-template-card">
      <div className="svc-toolbar"><strong>{spec.template}</strong>{manage&&spec.manageable===true?<button type="button" disabled={busy} onClick={()=>editTemplate(spec)}>
        {t('Settings','Налаштування')}</button>:(!readOnly&&spec.manageable!==true)&&<small>{t('Read-only','Лише перегляд')}</small>}</div>
      <small>WASM · v{formatGameVersion(spec.version)} · {t('Seats','Місць')}: {spec.seats} · {t('Instance limit','Ліміт інстансів')}: {spec.limit}</small>
    </div>)}
    {view==='templates'&&canEdit&&editing&&<form className="svc-policy" onSubmit={async e=>{e.preventDefault();if(await change({action:'configure',spec:editing}))edit(null)}}>
      <fieldset disabled={busy}>
        <label>{t('Template','Шаблон')} <input value={editing.template} maxLength={24} pattern="[A-Za-z0-9_\-]+" required readOnly={!create}
          onChange={e=>edit({...editing,template:e.currentTarget.value})}/></label>
        <div className="svc-select-field"><span>{t('Build','Збірка')}</span>
          <Dropdown label={t('Build','Збірка')} value={String(editing.version)} disabled={busy}
            onChange={value=>{const build=available.find(r=>String(r.version)===value);if(build)edit({...editing,version:build.version,seats:build.capacity})}}
            options={available.map(r=>({value:String(r.version),label:'v'+formatGameVersion(r.version)}))}/></div>
        {([['seats',t('Seats','Місць'),1,available.find(r=>r.version===editing.version)?.capacity||32],
          ['limit',t('Active instance limit','Ліміт активних інстансів'),1,4],
          ['idleSeconds',t('Sleep after (seconds)','Сон після (секунд)'),60,3600]] as const).map(([field,title,min,max])=>
          <label key={field}>{title} <input type="number" value={editing[field]||''} required min={min} max={max}
            disabled={field==='idleSeconds'&&editing.alwaysOn} onChange={e=>edit({...editing,[field]:Number(e.currentTarget.value)})}/></label>)}
        {([['allowPlayers',t('Allow signed-in players to join','Дозволити вхід авторизованим гравцям')],
          ['autostart',t('Start missing instances on request','Запускати відсутні інстанси на запит')],
          ['alwaysOn',t('Keep running with no players','Не присипляти без гравців')]] as const).map(([field,title])=>
          <label key={field}><input type="checkbox" checked={editing[field]} onChange={e=>edit({...editing,[field]:e.currentTarget.checked})}/> {title}</label>)}
        <button type="submit" className="dev-secondary">{t('Save template','Зберегти шаблон')}</button>
        <button type="button" className="dev-secondary" onClick={()=>edit(null)}>{t('Cancel','Скасувати')}</button>
      </fieldset>
    </form>}
    {view==='servers'&&manage&&starting&&data&&selectedTemplate&&<form className="svc-policy" onSubmit={async e=>{
      e.preventDefault();if(await change({action:'start',template:selectedTemplate.template,key})){name('');showStart(false)}
    }}>
      <fieldset disabled={busy||!data.workerReady}>
        <div className="svc-select-field"><span>{t('Template','Шаблон')}</span>
          <Dropdown label={t('Template','Шаблон')} value={selectedTemplate.template} disabled={busy||!data.workerReady} onChange={pick}
            options={creatable.map(s=>({value:s.template,label:s.template}))}/></div>
        <label>{t('Instance key','Ключ інстансу')} <input autoFocus value={key} required maxLength={64} onChange={e=>name(e.currentTarget.value)}/></label>
        <button type="submit" className="dev-secondary">{t('Start server','Запустити сервер')}</button>
        <button type="button" className="dev-secondary" onClick={()=>showStart(false)}>{t('Cancel','Скасувати')}</button>
      </fieldset>
    </form>}
    {view==='servers'&&data&&<>
      {data.templates.length>1&&<div className="svc-select-field svc-template-filter"><span>{t('Filter by template','Фільтр за шаблоном')}</span>
        <Dropdown label={t('Filter by template','Фільтр за шаблоном')} value={filter}
          onChange={value=>{filterBy(value);open(undefined);showEvents(undefined)}}
          options={[{value:'',label:t('All templates','Усі шаблони')},...data.templates.map(s=>({value:s.template,label:s.template}))]}/></div>}
      {!rows.length&&<div className="svc-section svc-empty"><h3>{t('No servers','Немає серверів')}</h3>
        {readOnly?<p>{filter?t('No servers for this template.','Для цього шаблону немає серверів.'):
          t('No Runtime servers on this worker.','На цьому вузлі немає серверів Runtime.')}</p>:
          !data.templates.length?<><p>{t('Create a template from a registered WASM build first.','Спочатку створи шаблон із зареєстрованою WASM-збіркою.')}</p>
          <button type="button" onClick={()=>selectView('templates')}>{t('Open templates','До шаблонів')}</button></>:
          <p>{filter?t('No servers for this template.','Для цього шаблону немає серверів.'):t('Start a server here or let the game request it.','Запусти сервер тут або з гри.')}</p>}
      </div>}
      {!!rows.length&&<div className="svc-server-list">
        <div className="svc-cols" aria-hidden="true"><span>{t('Key','Ключ')}</span><span>{t('Template','Шаблон')}</span><span>{t('State','Стан')}</span><span>{t('Players','Гравці')}</span><span/></div>
        <ul className="svc-instance-list">{rows.map(i=><li key={i.id}>
          <button className="svc-instance-row" type="button" aria-pressed={selected?.id===i.id} onClick={()=>{open(i.id);if(eventId!==i.id)showEvents(undefined)}}>
            <strong>{i.key}</strong><span>{i.template}</span><span><span className="svc-state" data-state={i.state}>{label(i.state)}</span></span>
            <span aria-label={t('Players','Гравці')+': '+i.players+'/'+i.seats}>{i.players}/{i.seats}</span><span aria-hidden="true">›</span>
          </button>
        </li>)}</ul>
        {selected&&<section aria-label={t('Selected server','Вибраний сервер')} className="svc-instance-detail">
          <div className="svc-detail-bar"><div className="svc-server-meta"><strong>{selected.key}</strong>
            <small>ID #{selected.id} · v{formatGameVersion(selected.version)}{selected.state==='ready'&&' · '+selected.cpuMillis+' '+t('ms CPU','мс CPU')}
              {!readOnly&&selected.manageable!==true&&' · '+t('Read-only','Лише перегляд')}</small></div>
          <div className="svc-server-actions">
            {canManageSelected&&selected.desired!=='stopped'&&<button type="button" disabled={busy} onClick={()=>void change({action:'stop',id:selected.id})}>{t('Stop','Зупинити')}</button>}
            {canManageSelected&&<button type="button" disabled={busy||!data.workerReady} onClick={()=>void change({action:'restart',id:selected.id})}>
              {selected.desired==='stopped'?t('Start','Запустити'):t('Restart','Перезапустити')}</button>}
            <button type="button" aria-expanded={visibleEvents!==undefined} onClick={()=>showEvents(visibleEvents===undefined?selected.id:undefined)}>{t('Events','Події')}</button>
          </div></div>
          {visibleEvents!==undefined&&<div className="svc-server-events">
            {eventFailed?<p role="alert">{t('Could not load events. Try Refresh.','Не вдалося завантажити події. Натисни «Оновити».')}</p>:
            events?.length?<ul>{events.map((event,j)=><li key={j}><time dateTime={event.at}>{event.at.slice(0,19).replace('T',' ')} UTC</time> · {label(event.event)}</li>)}</ul>:
              <p>{events?t('No events recorded.','Подій немає.'):t('Loading events…','Завантажуємо події…')}</p>}
          </div>}
        </section>}
      </div>}
      {!!rows.length&&<p className="svc-note">{t('The game chooses the key. World state is stored separately in Cloud Database.','Ключ задає гра. Стан світу зберігається окремо, у Cloud Database.')}</p>}
    </>}
  </section>
}
