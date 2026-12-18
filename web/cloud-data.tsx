import {useEffect,useRef,useState} from 'react'
import {formatGameVersion} from './game-version'
import {t} from './language'
import {FileObjects} from './cloud-storage-files'
import './cloud-data.css'

type Build={version:number;sha512:string;enabled:boolean}
type Collection={name:string;schema:number;items:number;bytes:number;byteLimit:number;itemLimit:number;ownerLimit:number;shared?:boolean;rulesRevision?:number;rules?:unknown;rulesSource?:string}
type Data={game:string;environment:'development';builds:Build[];collections:Collection[];collectionLimit:number}
type Change={action:'status'}|{action:'create';name:string}|{action:'enable'|'disable';version:number;sha512:string}

function reason(code:string,action:PrimaryAction){
  switch(code){
    case 'conflict':return action==='create'?t('This collection already exists. Refresh the list.','Така колекція вже є. Оновіть список.'):
      t('The build or its access changed. Refresh to see the current state.','Збірка або її доступ змінилися. Оновіть дані.')
    case 'quota_collections':return t('Collection limit reached. Use an existing collection.','Ліміт колекцій вичерпано. Скористайтеся наявною.')
    case 'denied':case 'sign_in':return t('Sign in as the project owner in Development.','Увійдіть як власник проєкту в Development.')
    case 'busy':return t('Too many requests. Wait a moment and retry.','Забагато запитів. Зачекайте й повторіть.')
    case 'unavailable':return t('Database is unavailable on this deployment.','На цьому сервері Database недоступна.')
    default:return t('Could not confirm the change. Refresh before retrying.','Не вдалося підтвердити стан. Оновіть дані перед повтором.')
  }
}

export function CloudData({game,environment,failed,retry,storage=false}:{game:string;environment?:string;failed:boolean;retry:()=>void;storage?:boolean}){
  return <div className="svc-data cd-root">
    {!storage?<h3>Cloud Database</h3>:(!environment||failed||environment==='Development')&&<StorageTitle/>}
    {failed?<div role="alert">{t('Could not verify the environment.','Не вдалося перевірити середовище.')} <button className="dev-secondary" onClick={retry}>{t('Retry','Повторити')}</button></div>:
      !environment?<p role="status">{t('Checking environment…','Перевіряємо середовище…')}</p>:
      environment==='Development'?(storage?<p>{t('Cloud Storage is unavailable on this deployment.','Cloud Storage недоступне на цьому сервері.')}</p>:<Database game={game}/>):<PrimaryDatabase game={game} kind={storage?'files':'database'}/>}
  </div>
}

function StorageTitle({enabled,busy=false,refreshing=false,refresh,access,realm}:{enabled?:boolean;busy?:boolean;refreshing?:boolean;refresh?:()=>void;access?:()=>void;realm?:Realm}){
  return <>
    <div className="cd-storage-title">
      <div className="cd-storage-title-copy"><h3>Cloud Storage</h3>
        <span className="cd-storage-description">- {t('Store and manage files your game creates.','Зберігайте та керуйте файлами, які створює гра.')}</span>
      </div>
      {refresh&&<div className="cd-file-access">
        {enabled!==undefined&&access&&<button type="button" className="cd-switch" role="switch" aria-checked={enabled}
          aria-label={t('Game access for ','Доступ ігор для ')+(realm?realmLabel(realm):'')} onClick={access} disabled={busy}>
          <span>{t('Game access','Доступ ігор')}</span><span className="cd-switch-track" aria-hidden="true"/>
        </button>}
        <button type="button" className="dev-secondary cd-storage-refresh" disabled={busy} aria-busy={refreshing} onClick={refresh}>
          <svg aria-hidden="true" viewBox="0 0 16 16" width="14" height="14" className={refreshing?'cd-refresh-spin':undefined}><path fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" d="M13.5 6A5.7 5.7 0 1 0 13 11M13.5 2v4h-4"/></svg>
          {t('Refresh','Оновити')}
        </button>
      </div>}
    </div>
  </>
}

type Kind='database'|'files'
type Realm='development'|'testers'|'production'
type PrimaryData={game:string;environment:Realm;enabled:boolean;filesAvailable?:boolean;collections:Collection[];collectionLimit:number}
type PrimaryAction='status'|'create'|'enable'|'disable'|'validate-rules'|'apply-rules'
type RuleInput={name:string;shared:boolean;rulesRevision:number;rawRules:string}
const ownerRules={version:1,read:'isOwner',create:'isOwner',update:'isOwner',delete:'isOwner'}
const ownerFileRules={...ownerRules,validate:{file:{maxBytes:8388608,contentTypes:['text/plain']}}}
const realmLabel=(realm:Realm)=>realm==='development'?'Development':realm==='testers'?'Testers':'Store'

function PrimaryDatabase({game,kind}:{game:string;kind:Kind}){
  const [realm,select]=useState<Realm>('testers')
  if(kind==='files')return <PrimaryRealm key={game+':'+realm+':files'} game={game} realm={realm} kind={kind} selectRealm={select}/>
  return <>
    <div className="cd-row cd-environments">
      <div className="cd-realms" role="group" aria-label={t('Data environment','Середовище даних')}>
        {(['development','testers','production'] as const).map(env=><button key={env} type="button" className="dev-secondary" aria-pressed={realm===env} onClick={()=>select(env)}>{realmLabel(env)}</button>)}
      </div>
    </div>
    <p>{realm==='development'?t('Local Developer Mode uses this space for the project owner and the exact uploaded build.','Локальна збірка в режимі розробника використовує ці дані лише для власника проєкту й лише якщо завантажено саме цей пакет.'):realm==='testers'?t('Private Testers builds use this data. Store players never read it.','Ці дані використовують приватні збірки Testers. Гравці зі Store не мають до них доступу.'):
      t('Published Store builds use this data. Private Testers builds never read it.','Ці дані використовують опубліковані збірки зі Store. Приватні збірки Testers не мають до них доступу.')}</p>
    <PrimaryRealm key={game+':'+realm+':'+kind} game={game} realm={realm} kind={kind}/>
  </>
}

function PrimaryRealm({game,realm,kind,selectRealm}:{game:string;realm:Realm;kind:Kind;selectRealm?:(next:Realm)=>void}){
  const [data,setData]=useState<PrimaryData>()
  const [name,setName]=useState('')
  const [busy,setBusy]=useState(false)
  const [refreshing,setRefreshing]=useState(false)
  const [message,setMessage]=useState('')
  const [error,setError]=useState('')
  const active=useRef<AbortController|null>(null)
  async function send(action:PrimaryAction,rules?:RuleInput,manual=false){
    if(active.current)return
    const controller=new AbortController()
    active.current=controller;setBusy(true);setRefreshing(manual&&action==='status');setError('');setMessage('')
    try{
      const {rawRules,...ruleMeta}=rules??{}
      const payload=JSON.stringify({environment:realm,...(kind==='files'?{kind}:{}),action,...(action==='create'?{name}:{}),...ruleMeta})
      const res=await fetch('/api/v1/developer/cloud-data/'+encodeURIComponent(game),{
        method:'POST',credentials:'same-origin',redirect:'error',headers:{'Content-Type':'application/json'},
        signal:controller.signal,body:rawRules===undefined?payload:payload.slice(0,-1)+',"rules":'+rawRules+'}' })
      if(controller.signal.aborted)return
      if(res.status===403||res.status===404){
        setData(undefined);setError(t('Cloud Data is not enabled for this project.','Cloud Data не ввімкнено для цього проєкту.'));return
      }
      const d=await res.json()
      if(!res.ok){
        if(res.status===401)setData(undefined)
        if(rules){
          setError(res.status===409?t('Rules or collection changed. Refresh and retry.','Правила або колекція змінилися. Оновіть і повторіть.'):
            res.status===400?t('Invalid rules. Check the JSON keys and rule values.','Некоректні правила. Перевірте ключі JSON і значення.'):reason(d.error,action))
          return
        }
        setError(d.error==='sign_in'?t('Sign in as the project owner.','Увійдіть як власник проєкту.'):reason(d.error,action))
        return
      }
      if(d.game!==game||d.environment!==realm||(d.kind??'database')!==kind||typeof d.enabled!=='boolean'||!Array.isArray(d.collections))throw Error()
      setData(d)
      if(action==='apply-rules'){if(rules&&name){setChosen(rules.name);setCreate(false);showPane('files')}setName('')}
      if(action==='validate-rules')setMessage(t('Rules are valid. No changes were saved.','Правила коректні. Зміни не збережено.'))
      if(action==='apply-rules')setMessage(t('Rules applied.','Правила застосовано.'))
      if(action==='create'){setName('');setMessage(t('Collection created.','Колекцію створено.'))}
      if(action==='disable'&&kind!=='files')setMessage(t('Access disabled. Existing data was kept.','Доступ вимкнено. Наявні дані збережено.'))
      if(action==='enable'&&kind!=='files')setMessage(t('Database access enabled.','Доступ до Database увімкнено.'))
    }catch{if(!controller.signal.aborted)setError(t('Could not confirm the change. Refresh before retrying.','Не вдалося підтвердити стан. Оновіть дані перед повтором.'))}
    finally{if(active.current===controller){active.current=null;setBusy(false);setRefreshing(false)}}
  }
  useEffect(()=>{
    void send('status')
    return ()=>{active.current?.abort();active.current=null}
  },[game,realm])
  const [chosen,setChosen]=useState<string>()
  const [create,setCreate]=useState(false)
  const [pane,showPane]=useState<'files'|'rules'>('files')
  const selected=data?.collections.find(c=>c.name===chosen)??data?.collections[0]
  const createInput=useRef<HTMLInputElement>(null)
  const createButton=useRef<HTMLButtonElement>(null)
  useEffect(()=>{if(create)createInput.current?.focus()},[create])
  function cancelCreation(restore=false){
    setCreate(false);setName('');setError('')
    if(restore)createButton.current?.focus()
  }
  function submitCollection(){
    if(active.current)return
    if(!/^[A-Za-z0-9_-]{1,48}$/.test(name)){
      setError(t('Use 1–48 letters, digits, _ or -.','Введіть 1–48 латинських літер, цифр, _ або -.'))
      return
    }
    if(data?.collections.some(c=>c.name===name)){
      setError(t('This collection already exists.','Така колекція вже існує.'))
      return
    }
    void send('apply-rules',{name,shared:false,rulesRevision:0,rawRules:JSON.stringify(ownerFileRules)})
  }
  return <>
    {kind==='files'&&<StorageTitle enabled={data?.enabled} busy={busy} refreshing={refreshing} realm={realm} refresh={()=>void send('status',undefined,true)} access={()=>{if(data)void send(data.enabled?'disable':'enable')}}/>}
    {error&&!create&&<p role="alert">{error}</p>}
    {kind!=='files'&&message&&<p role="status">{message}</p>}
    {kind!=='files'&&busy&&<p role="status">{t('Updating…','Оновлюємо…')}</p>}
    {kind==='files'&&selectRealm?<div className="cd-file-toolbar">
      <label>{t('Environment','Середовище')}<select id="cd-files-environment" value={realm} onChange={e=>{
        const next=e.currentTarget.value
        if(next==='development'||next==='testers'||next==='production'){selectRealm(next);requestAnimationFrame(()=>document.getElementById('cd-files-environment')?.focus({preventScroll:true}))}
      }}>
        {(['development','testers','production'] as const).map(env=><option key={env} value={env}>{realmLabel(env)}</option>)}
      </select></label>
    </div>:<div className="cd-card">
      <div className="cd-row"><h4>{t('Game access','Доступ ігор')}</h4>
        <div className="cd-realms">
          <button type="button" className="dev-secondary" disabled={busy} onClick={()=>void send('status')}>{t('Refresh','Оновити')}</button>
          {data&&<button type="button" role="switch" aria-label={t('Database access for ','Доступ до Database: ')+realmLabel(realm)} aria-checked={data.enabled}
            className="dev-secondary" disabled={busy} onClick={()=>void send(data.enabled?'disable':'enable')}>{data.enabled?t('Enabled','Увімкнено'):t('Disabled','Вимкнено')}</button>}
        </div>
      </div>
      {data&&<p>{t('Only eligible signed builds can connect. Disabling access keeps existing data.','Підключатися можуть лише сумісні підписані збірки. Вимкнення доступу не видаляє дані.')}</p>}
    </div>}
    {kind==='files'&&message&&!create&&<p className="cd-storage-feedback" role="status">{message}</p>}
    {data&&kind==='files'&&<>
      <div className="cd-fileworkspace">
        <div className="cd-card">
          <div className="cd-row"><h4>{t('Collections','Колекції')} <small className="cd-collection-count">{data.collections.length}/{data.collectionLimit}</small></h4><button type="button" ref={createButton} className="cd-primary" disabled={busy||data.collections.length>=data.collectionLimit} onClick={()=>{setName('');setError('');setCreate(true);createInput.current?.focus()}}>{t('New','Нова')}</button></div>
          {!data.collections.length&&!create&&<p>{t('No collections yet.','Колекцій ще немає.')}</p>}
          {create&&<div className="cd-draft-row">
            <input ref={createInput} type="text" maxLength={48} aria-label={t('Collection name','Назва колекції')}
              aria-invalid={!!error} aria-describedby={error?'cd-draft-error':undefined}
              placeholder={t('Collection name','Назва колекції')} value={name} autoComplete="off" readOnly={busy}
              onChange={e=>{setName(e.target.value);if(error)setError('')}}
              onBlur={()=>{if(!active.current)cancelCreation()}}
              onKeyDown={e=>{if(e.nativeEvent.isComposing)return
                if(e.key==='Enter'){e.preventDefault();submitCollection()}
                else if(e.key==='Escape'){e.preventDefault();cancelCreation(true)}
              }}/>
            {error&&<small id="cd-draft-error" role="alert">{error}</small>}
          </div>}
          {data.collections.map(c=><button type="button" key={c.name} className="dev-secondary cd-filecollection" aria-pressed={selected?.name===c.name} onClick={()=>{setCreate(false);setName('');setChosen(c.name);showPane('files')}}>
            <strong>{c.name}</strong><small><span>{c.shared?t('Shared','Спільна'):t('Private','Приватна')}</span><span>{c.items}/{c.itemLimit} {t('files','файлів')}</span><span>{c.bytes.toLocaleString()} B</span></small></button>)}
        </div>
        <div className="cd-card">
          {selected?<><h4>{selected.name}</h4><small>{realmLabel(realm)} · {selected.shared?t('Shared','Спільна'):t('Private','Приватна')}</small>
              <div className="cd-realms cd-filetabs" role="group" aria-label={t('Collection view','Перегляд колекції')}>
                <button type="button" className="dev-secondary" aria-pressed={pane==='files'} onClick={()=>showPane('files')}>{t('Files','Файли')}</button>
                <button type="button" className="dev-secondary" aria-pressed={pane==='rules'} onClick={()=>showPane('rules')}>{t('Rules','Правила')}</button>
              </div>
              {pane==='files'?<FileObjects key={game+':'+realm+':'+selected.name} game={game} realm={realm} collection={selected.name} schema={selected.schema} refresh={()=>void send('status')}/>:
                <RuleEditor expanded key={selected.name+':'+(selected.rulesRevision??0)} name={selected.name} collection={selected} realm={realm} kind={kind} busy={busy} submit={(action,input)=>void send(action,input)}/>}
            </>:<p>{t('Create a collection to manage files.','Створіть колекцію, щоб керувати файлами.')}</p>}
        </div>
      </div>
      <p className="cd-filehint">{t('Limits: 64 MiB per collection · 8 MiB per file via Console · 4 KiB via device.','Ліміти: 64 МіБ на колекцію · 8 МіБ на файл через консоль · 4 КіБ через пристрій.')}</p>
    </>}
    {data&&kind==='database'&&<div className="cd-card">
      <div className="cd-row"><h4>{t('Collections','Колекції')}</h4><small>{data.collections.length} / {data.collectionLimit}</small></div>
      {data.collections.map(c=><div key={c.name}>
        <CollectionMeter c={c}/>
        <RuleEditor key={c.rulesRevision??0} name={c.name} collection={c} realm={realm} kind={kind} busy={busy} submit={(action,input)=>void send(action,input)}/>
      </div>)}
      {data.collections.length>=data.collectionLimit?<p>{reason('quota_collections','create')}</p>:<form onSubmit={e=>{e.preventDefault();if(/^[A-Za-z0-9_-]{1,48}$/.test(name))void send('create')}}>
        <label htmlFor="cd-main-name">{t('New private collection','Нова приватна колекція')}</label>
        <div className="cd-input"><input id="cd-main-name" autoComplete="off" disabled={busy} value={name} onChange={e=>setName(e.target.value)}
          maxLength={48} aria-describedby="cd-main-rule" placeholder={data.collections.length?"loadout":"inventory"}/>
          <button disabled={busy||!/^[A-Za-z0-9_-]{1,48}$/.test(name)} type="submit">{t('Create','Створити')}</button></div>
        <small id="cd-main-rule">{t('1–48 letters (A–Z, a–z), digits, _ or -','1–48 латинських літер, цифр, _ або -')} · 64 KiB · {t('64 documents, 8 per player','64 документи, 8 на гравця')}</small>
      </form>}
    </div>}
  </>
}
function RuleEditor({name,collection,realm,kind,busy,submit,expanded=false}:{name:string;collection:Collection;realm:Realm;kind:Kind;busy:boolean;expanded?:boolean;submit:(action:PrimaryAction,input:RuleInput)=>void}){
  const [raw,setRaw]=useState(()=>collection.rulesSource??JSON.stringify(collection.rules??(kind==='files'?ownerFileRules:ownerRules),null,2))
  const [shared,setShared]=useState(!!collection.shared)
  const [error,setError]=useState('')
  function send(action:'validate-rules'|'apply-rules'){
    try{
      const rules:unknown=JSON.parse(raw)
      if(!rules||typeof rules!=='object'||Array.isArray(rules))throw Error()
      setError('')
      submit(action,{name,shared,rulesRevision:collection.rulesRevision??0,rawRules:raw.trim()})
    }catch{setError(t('Enter a JSON rules object.','Введіть JSON-об’єкт правил.'))}
  }
  const content=<>
    <label><input type="checkbox" checked={shared} disabled={busy||collection.items>0} onChange={e=>setShared(e.target.checked)}/> {t('Shared collection','Спільна колекція')}</label>
    <label htmlFor={'cd-rules-'+name}>{t('Rules JSON','Правила JSON')} · {name}</label>
    <textarea id={'cd-rules-'+name} rows={10} value={raw} maxLength={8192} spellCheck={false} onChange={e=>setRaw(e.target.value)}/>
    {error&&<p role="alert">{error}</p>}
    <div className="cd-realms">
      <button type="button" className="dev-secondary" disabled={busy} onClick={()=>send('validate-rules')}>{t('Validate','Перевірити')}</button>
      <button type="button" className="dev-secondary" disabled={busy} onClick={()=>send('apply-rules')}>{t('Apply to','Застосувати до')} {realmLabel(realm)}</button>
    </div>
  </>
  return expanded?<div className="cd-rules">{content}</div>:<details className="cd-rules"><summary>{t('Access rules','Правила доступу')} · {realmLabel(realm)}</summary>{content}</details>
}
function CollectionMeter({c}:{c:Collection}){
  return <div className="cd-collection">
    <div className="cd-row"><strong>{c.name}</strong><small>{t('Schema','Схема')} {c.schema}</small></div>
    <div className="cd-meter">
      <span>{c.items} / {c.itemLimit} {t('documents','документів')}</span>
      <span>{c.bytes.toLocaleString()} / {c.byteLimit.toLocaleString()} B</span>
      <progress aria-label={c.name+' · '+t('Documents','Документи')} value={c.items} max={c.itemLimit}/>
      <progress aria-label={c.name+' · '+t('Bytes','Байти')} value={c.bytes} max={c.byteLimit}/>
    </div>
    <small>{t('Per player','На гравця')}: {c.ownerLimit}</small>
  </div>
}

function Database({game}:{game:string}){
  const [data,setData]=useState<Data>()
  const [busy,setBusy]=useState(false)
  const [name,setName]=useState('')
  const [error,setError]=useState('')
  const [notice,setNotice]=useState('')
  const current=useRef<AbortController|null>(null)
  async function send(change:Change){
    if(current.current)return
    const controller=new AbortController()
    current.current=controller
    setBusy(true);setError('');setNotice('')
    try{
      const res=await fetch('/api/v1/id/cloud-data-console',{method:'POST',credentials:'same-origin',redirect:'error',
        signal:controller.signal,headers:{'Content-Type':'application/json'},body:JSON.stringify({game,...change})})
      const d=await res.json()
      if(controller.signal.aborted)return
      if(!res.ok){
        if(res.status===401||res.status===403||res.status===404)setData(undefined)
        setError(reason(d.error,change.action));return
      }
      if(d.game!==game||d.environment!=='development'||!Array.isArray(d.collections)||!Array.isArray(d.builds)){
        setData(undefined);throw Error()
      }
      setData(d)
      if(change.action==='create'){setName('');setNotice(t('Collection created.','Колекцію створено.'))}
      if(change.action==='enable'||change.action==='disable')setNotice(t('Build access updated.','Доступ збірки оновлено.'))
    }catch{if(!controller.signal.aborted)setError(reason('',change.action))}
    finally{if(current.current===controller){current.current=null;setBusy(false)}}
  }
  useEffect(()=>{
    void send({action:'status'})
    return ()=>{current.current?.abort();current.current=null}
  },[game])
  const readyName=/^[A-Za-z0-9_-]{1,48}$/.test(name)
  const full=data&&data.collections.length>=data.collectionLimit
  return <>
    <div className="cd-row"><h4>Database</h4>
      <button className="dev-secondary" disabled={busy} onClick={()=>void send({action:'status'})}>{t('Refresh','Оновити')}</button>
    </div>
    <p>{t('Private JSON documents for each player. All enabled test builds of this game share the same collections.','Приватні JSON-документи для кожного гравця. Усі дозволені тестові збірки цієї гри використовують спільні колекції.')}</p>
    {error&&<p role="alert">{error}</p>}
    {busy&&<p role="status">{t('Updating…','Оновлюємо…')}</p>}
    {notice&&<p role="status">{notice}</p>}
    {data&&<>
      <div className="cd-card">
        <div className="cd-row"><h4>{t('Collections','Колекції')}</h4><small>{data.collections.length} / {data.collectionLimit}</small></div>
        {data.collections.map(c=><CollectionMeter key={c.name} c={c}/>)}
        {full?<p>{reason('quota_collections','create')}</p>:<form onSubmit={e=>{e.preventDefault();if(readyName)void send({action:'create',name})}}>
          <label htmlFor="cd-name">{t('New collection','Нова колекція')}</label>
          <div className="cd-input"><input id="cd-name" autoComplete="off" disabled={busy} value={name} onChange={e=>setName(e.target.value)}
            maxLength={48} aria-describedby="cd-rule" placeholder={data.collections.length?"loadout":"inventory"}/>
            <button disabled={!readyName||busy} type="submit">{t('Create','Створити')}</button></div>
          <small id="cd-rule">{t('1–48 letters (A–Z, a–z), digits, _ or -','1–48 латинських літер, цифр, _ або -')} · 64 KiB · {t('64 documents, 8 per player','64 документи, 8 на гравця')}</small>
        </form>}
      </div>
      <div className="cd-card">
        <h4>{t('Test build access','Доступ тестових збірок')}</h4>
        {!data.builds.length&&<p>{t('No eligible builds. Launch a signed private build with Relay via Testers, then refresh.','Немає доступних збірок. Запустіть через Testers підписану приватну збірку з Relay й оновіть список.')}</p>}
        {data.builds.map(b=><div key={b.sha512} className="cd-row cd-build">
          <div><strong>v{formatGameVersion(b.version)}</strong> <small title={b.sha512}>{b.sha512.slice(0,12)}</small></div>
          <button role="switch" aria-label={'Database v'+formatGameVersion(b.version)} aria-checked={b.enabled}
            className="dev-secondary" disabled={busy} onClick={()=>void send({action:b.enabled?'disable':'enable',version:b.version,sha512:b.sha512})}>
            {b.enabled?t('Enabled','Увімкнено'):t('Disabled','Вимкнено')}</button>
        </div>)}
      </div>
      <details className="cd-help"><summary>{t('Test a write','Перевірити запис')}</summary>
        <p>{t('Create a collection and enable a test build. Launch it through Testers. Use the Development transport to send a JSON object up to 4 KiB. Refresh to verify usage.','Створіть колекцію та увімкніть доступ для збірки. Запустіть її через Testers. Через транспорт Development надішліть JSON-об’єкт до 4 КіБ. Оновіть дані, щоб перевірити обсяг.')}</p>
        <code>{'PUT /api/v1/cloud-data/database/'+(data.collections[0]?.name||'inventory')+'/slot1\nAuthorization: Bearer <scoped launch>\nContent-Type: application/json\nContent-Length: 9\nArclet-Schema: '+(data.collections[0]?.schema||1)+'\nArclet-Revision: 0\n\n{"qty":5}'}</code>
        <p>{t('409: reread the current revision. 429: check bytes, documents and the per-player limit. Retry only when the error is busy.','409: перечитайте актуальну ревізію. 429: перевірте байти, документи й ліміт гравця. Повторіть запит лише за помилки busy.')}</p>
      </details>
    </>}
  </>
}
