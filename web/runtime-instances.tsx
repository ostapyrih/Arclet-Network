import {useEffect,useState} from 'react'
import {t} from './language'
import {formatGameVersion} from './game-version'

type Spec={template:string;version:number;seats:number;limit:number;allowPlayers:boolean;autostart:boolean;alwaysOn:boolean;idleSeconds:number}
type Instance={id:number;template:string;version:number;key:string;desired:string;state:string;generation:number;players:number;seats:number;cpuMillis:number}
type LifecycleEvent={event:string;at:string}
type Worker={workerReady:boolean;environment:string;templates:Spec[];instances:Instance[]}
type Release={version:number;capacity:number;wasm:boolean;wasm_registered:boolean;registered:boolean;kind:string}
const label=(s:string)=>({
  ready:t('Running','Працює'),starting:t('Starting','Запускається'),sleep:t('Sleeping','Спить'),
  stopped:t('Stopped','Зупинено'),unavailable:t('Worker unavailable','Вузол недоступний'),retrying:t('Waiting to retry','Чекає повторного запуску'),
  created:t('Created','Створено'),started:t('Started','Запущено'),asleep:t('Slept on idle','Заснув без гравців'),
  'start-failed':t('Runtime module could not start','Модуль не запустився'),exited:t('Process exited','Процес завершився'),
}[s]||s)

export function RuntimeInstances({game,releases,view,selectView,revision}:{game:string;releases:Release[];view:'servers'|'templates';selectView:(v:'servers'|'templates')=>void;revision:number}){
  const [data,set]=useState<Worker>()
  const [busy,lock]=useState(false)
  const [error,warn]=useState('')
  const [refresh,tick]=useState(0)
  const [editing,edit]=useState<Spec|null>(null)
  const [create,showCreate]=useState(false)
  const [target,pick]=useState('')
  const [key,name]=useState('')
  const [opened,open]=useState<number>()
  const [events,setEvents]=useState<LifecycleEvent[]>()
  const [eventFailed,failEvents]=useState(false)
  const [starting,showStart]=useState(false)
  const [filter,filterBy]=useState('')
  const [readError,readFail]=useState(false)
  const endpoint='/api/v1/developer/runtime/'+encodeURIComponent(game)
  const available=releases.filter(r=>r.kind==='sessions'&&r.registered&&r.wasm&&r.wasm_registered)
  const send=async (patch:object,signal?:AbortSignal)=>{
    const r=await fetch(endpoint,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(patch),signal})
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
        const d=await send({action:'list'},abort.signal)
        if(!abort.signal.aborted){set(d);readFail(false)}
      }catch{if(!abort.signal.aborted)readFail(true)}
      finally{reading=false}
    }
    void read()
    const timer=setInterval(()=>{if(!document.hidden)void read()},5000)
    return()=>{abort.abort();clearInterval(timer)}
  },[endpoint,refresh,revision])
  useEffect(()=>{
    if(opened===undefined||view!=='servers')return
    const abort=new AbortController()
    setEvents(undefined);failEvents(false)
    send({action:'events',id:opened},abort.signal).then(result=>{
      if(!abort.signal.aborted)setEvents(result.events)
    }).catch(()=>{if(!abort.signal.aborted)failEvents(true)})
    return()=>abort.abort()
  },[endpoint,opened,refresh,revision,view])
  async function change(input:object){
    lock(true);warn('')
    try{await send(input);tick(i=>i+1);return true}
    catch(e){warn(e instanceof Error?e.message:t('Runtime request failed.','Запит до Runtime не пройшов.'));return false}
    finally{lock(false)}
  }
  const selectedTemplate=data?.templates.find(spec=>spec.template===target)||data?.templates[0]
  const selected=data?.instances.find(i=>i.id===opened)
  const rows=data?.instances.filter(i=>!filter||i.template===filter)??[]
  const title=view==='templates'?t('Templates','Шаблони'):t('Servers','Сервери')
  return <section className="svc-section svc-runtime-servers" aria-label={title}>
    <div className="svc-toolbar"><h3>{title}{data?' · '+(view==='templates'?data.templates.length:data.instances.length):''}</h3>
      {view==='templates'&&data&&available.length>0&&<button type="button" className="dev-secondary" disabled={busy} onClick={()=>{
        showCreate(true);edit({template:'',version:available[0].version,seats:available[0].capacity,limit:2,allowPlayers:false,autostart:false,alwaysOn:false,idleSeconds:120})
      }}>{t('New template','Новий шаблон')}</button>}
      {view==='servers'&&data&&selectedTemplate&&!starting&&<button type="button" disabled={busy||!data.workerReady} onClick={()=>showStart(true)}>{t('Start server','Запустити сервер')}</button>}
    </div>
    {!data&&!readError&&<p role="status">{t('Loading servers…','Завантажуємо сервери…')}</p>}
    {readError&&<p role="alert">{t('Could not refresh servers.','Не вдалося оновити сервери.')}</p>}
    {error&&<p role="alert">{error}</p>}
    {data&&!data.workerReady&&<p role="status">{t('Runtime worker unavailable. Settings are saved; servers cannot start yet.','Вузол Runtime недоступний. Налаштування збережені, але сервери поки не запустяться.')}</p>}
    {view==='templates'&&data&&!available.length&&<p className="svc-muted">{t('Register a WASM Sessions build to create a template.','Зареєструй збірку WASM із Sessions, щоб створити шаблон.')} <a href="?view=builds#service-test-builds">{t('Open builds','Відкрити збірки')}</a></p>}
    {view==='templates'&&data&&available.length>0&&!data.templates.length&&!editing&&<p className="svc-muted">{t('Create a template to choose a build, capacity and startup policy.','Створи шаблон і задай збірку, місткість та умови запуску.')}</p>}
    {view==='templates'&&data&&data.templates.length>0&&<div className="svc-inline-summary">
      {data.templates.map(spec=><button type="button" className="dev-secondary" key={spec.template} disabled={busy} onClick={()=>{showCreate(false);edit(spec)}}>
        <strong>{spec.template}</strong> · v{formatGameVersion(spec.version)} · {spec.seats} {t('seats','місць')} · {t('limit','ліміт')} {spec.limit}
      </button>)}
    </div>}
    {view==='templates'&&editing&&<form className="svc-policy" onSubmit={async e=>{e.preventDefault();if(await change({action:'configure',spec:editing}))edit(null)}}>
      <fieldset disabled={busy}>
        <label>{t('Template','Шаблон')} <input value={editing.template} maxLength={24} pattern="[A-Za-z0-9_\-]+" required readOnly={!create}
          onChange={e=>edit({...editing,template:e.currentTarget.value})}/></label>
        <label>{t('Build','Збірка')} <select value={editing.version}
          onChange={e=>{const version=Number(e.currentTarget.value);const r=available.find(r=>r.version===version);edit({...editing,version,seats:r?.capacity||1})}}>
          {available.map(r=><option key={r.version} value={r.version}>v{formatGameVersion(r.version)}</option>)}
        </select></label>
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
    {view==='servers'&&starting&&data&&selectedTemplate&&<form className="svc-policy" onSubmit={async e=>{
      e.preventDefault();if(await change({action:'start',template:selectedTemplate.template,key})){name('');showStart(false)}
    }}>
      <fieldset disabled={busy||!data.workerReady}>
        <label>{t('Template','Шаблон')} <select value={selectedTemplate.template} onChange={e=>pick(e.currentTarget.value)}>
          {data.templates.map(s=><option key={s.template} value={s.template}>{s.template}</option>)}
        </select></label>
        <label>{t('Instance key','Ключ інстансу')} <input autoFocus value={key} required maxLength={64} onChange={e=>name(e.currentTarget.value)}/></label>
        <button type="submit" className="dev-secondary">{t('Start server','Запустити сервер')}</button>
        <button type="button" className="dev-secondary" onClick={()=>showStart(false)}>{t('Cancel','Скасувати')}</button>
      </fieldset>
    </form>}
    {view==='servers'&&data&&<>
      {data.templates.length>1&&<label>{t('Filter by template','Фільтр за шаблоном')} <select value={filter} onChange={e=>{filterBy(e.currentTarget.value);open(undefined)}}>
        <option value="">{t('All templates','Усі шаблони')}</option>{data.templates.map(s=><option key={s.template}>{s.template}</option>)}</select></label>}
      {!data.templates.length?<p className="svc-muted">{t('A server needs a template.','Для сервера потрібен шаблон.')} <button type="button" className="dev-secondary" onClick={()=>selectView('templates')}>{t('Open templates','Відкрити шаблони')}</button></p>:
        !rows.length&&<p className="svc-muted">{t('No instances yet. Start one here or let the game request it.','Інстансів ще немає. Запусти тут або з гри.')}</p>}
      {!!rows.length&&<div><div className="svc-cols" aria-hidden="true"><span>{t('Key','Ключ')}</span><span>{t('Template','Шаблон')}</span><span>{t('State','Стан')}</span><span>{t('Players','Гравці')}</span></div><ul className="svc-instance-list">{rows.map(i=><li key={i.id}>
        <button className="svc-instance-row" type="button" aria-expanded={opened===i.id} onClick={()=>open(opened===i.id?undefined:i.id)}>
          <strong>{i.key}</strong><span>{i.template}</span><span>{label(i.state)}</span><span>{i.players}/{i.seats} {t('players','гравців')}</span>
        </button>
      </li>)}</ul></div>}
      {selected&&<section aria-label={t('Selected server','Вибраний сервер')} className="svc-instance-detail">
        <h4>{selected.key}</h4>
        <p>{selected.template} · v{formatGameVersion(selected.version)} · #{selected.id}
          {selected.state==='ready'&&' · '+selected.cpuMillis+' '+t('ms CPU','мс CPU')}</p>
        <div className="svc-inline-summary">
          {selected.desired!=='stopped'&&<button type="button" className="dev-secondary" disabled={busy} onClick={()=>void change({action:'stop',id:selected.id})}>{t('Stop','Зупинити')}</button>}
          <button type="button" className="dev-secondary" disabled={busy||!data.workerReady} onClick={()=>void change({action:'restart',id:selected.id})}>
            {selected.desired==='stopped'?t('Start','Запустити'):t('Restart','Перезапустити')}</button>
        </div><h4>{t('Events','Події')}</h4>
        {eventFailed?<p role="alert">{t('Could not load events. Try Refresh.','Не вдалося завантажити події. Натисни «Оновити».')}</p>:
          events?.length?<ul>{events.map((event,j)=><li key={j}>{label(event.event)} · <time dateTime={event.at}>{event.at.slice(0,19).replace('T',' ')} UTC</time></li>)}</ul>:
          <p>{events?t('No events recorded.','Подій немає.'):t('Loading events…','Завантажуємо події…')}</p>}
      </section>}
    </>}
  </section>
}
