import type {ServiceRealm as Realm} from './service-environment'
import {useEffect,useRef,useState} from 'react'
import {t} from './language'
import {FileObjects} from './cloud-storage-files'
import {DatabaseDocuments} from './cloud-database-documents'
import './cloud-data.css'

type Collection={name:string;schema:number;items:number;bytes:number;byteLimit:number;itemLimit:number;ownerLimit:number;shared?:boolean;rulesRevision?:number;rules?:unknown;rulesSource?:string}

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

export function CloudData({game,realm,storage=false}:{game:string;realm:Realm;storage?:boolean}){
  return <div className="svc-data cd-root"><PrimaryRealm game={game} kind={storage?'files':'database'} realm={realm}/></div>
}

function StorageTitle({enabled,busy=false,refreshing=false,refresh,access,realm,kind}:{enabled?:boolean;busy?:boolean;refreshing?:boolean;refresh?:()=>void;access?:()=>void;realm?:Realm;kind:Kind}){
  return <>
    <div className="cd-storage-title">
      <div className="cd-storage-title-copy"><h3>{kind==='files'?'Cloud Storage':'Cloud Database'}</h3>
        <span className="cd-storage-description">- {kind==='files'?t('Store and manage files your game creates.','Зберігайте та керуйте файлами, які створює гра.'):t('Store and manage your game’s JSON documents.','Зберігайте та керуйте JSON-документами гри.')}</span>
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
type PrimaryData={game:string;environment:Realm;enabled:boolean;filesAvailable?:boolean;collections:Collection[];collectionLimit:number}
type PrimaryAction='status'|'create'|'enable'|'disable'|'validate-rules'|'apply-rules'
type RuleInput={name:string;shared:boolean;rulesRevision:number;rawRules:string}
const ownerRules={version:1,read:'isOwner',create:'isOwner',update:'isOwner',delete:'isOwner'}
const ownerFileRules={...ownerRules,validate:{file:{maxBytes:8388608,contentTypes:['text/plain']}}}
const realmLabel=(realm:Realm)=>realm==='development'?'Development':realm==='testers'?'Testers':'Store'

function PrimaryRealm({game,realm,kind}:{game:string;realm:Realm;kind:Kind}){
  const [data,setData]=useState<PrimaryData>()
  const [name,setName]=useState('')
  const [busy,setBusy]=useState(false)
  const [refreshing,setRefreshing]=useState(false)
  const [message,setMessage]=useState('')
  const [ruleFeedback,setRuleFeedback]=useState<{name:string;revision:number;action:'validate-rules'|'apply-rules'}>()
  const [error,setError]=useState('')
  const active=useRef<AbortController|null>(null)
  async function send(action:PrimaryAction,rules?:RuleInput,manual=false){
    if(active.current)return
    const controller=new AbortController()
    active.current=controller;setBusy(true);setRefreshing(manual&&action==='status');setError('');setMessage('')
    if(rules)setRuleFeedback(undefined)
    try{
      const {rawRules,...ruleMeta}=rules??{}
      const payload=JSON.stringify({environment:realm,...(kind==='files'?{kind}:{}),action,...(action==='create'?{name}:{}),...ruleMeta})
      const res=await fetch('/api/v1/developer/cloud-data/'+encodeURIComponent(game),{
        method:'POST',credentials:'same-origin',redirect:'error',headers:{'Content-Type':'application/json'},
        signal:controller.signal,body:rawRules===undefined?payload:payload.slice(0,-1)+',"rules":'+rawRules+'}' })
      if(controller.signal.aborted)return
      if(res.status===403||res.status===404){
        setData(undefined);setError(t('Cloud Data settings are unavailable. Sign in as the project owner and try again.','Налаштування Cloud Data недоступні. Увійдіть як власник проєкту й повторіть спробу.'));return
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
      if(rules&&(action==='validate-rules'||action==='apply-rules'))setRuleFeedback({name:rules.name,revision:d.collections.find((c:Collection)=>c.name===rules.name)?.rulesRevision??0,action})
      if(action==='create'){setName('');setMessage(t('Collection created.','Колекцію створено.'))}
      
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
    void send('apply-rules',{name,shared:false,rulesRevision:0,rawRules:JSON.stringify(kind==='files'?ownerFileRules:ownerRules)})
  }
  return <>
    <StorageTitle kind={kind} enabled={data?.enabled} busy={busy} refreshing={refreshing} realm={realm} refresh={()=>void send('status',undefined,true)} access={()=>{if(data)void send(data.enabled?'disable':'enable')}}/>
    {error&&!create&&<p role="alert">{error}</p>}
    {message&&!create&&<p className="cd-storage-feedback" role="status">{message}</p>}
    {data&&<>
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
            <strong>{c.name}</strong><small><span>{c.shared?t('Shared','Спільна'):t('Private','Приватна')}</span><span>{c.items}/{c.itemLimit} {kind==='files'?t('files','файлів'):t('documents','документів')}</span><span>{c.bytes.toLocaleString()} B</span></small></button>)}
        </div>
        <div className="cd-card">
          {selected?<><h4>{selected.name}</h4><small>{realmLabel(realm)} · {selected.shared?t('Shared','Спільна'):t('Private','Приватна')}</small>
              <div className="cd-realms cd-filetabs" role="group" aria-label={t('Collection view','Перегляд колекції')}>
                <button type="button" className="dev-secondary" aria-pressed={pane==='files'} onClick={()=>showPane('files')}>{kind==='files'?t('Files','Файли'):t('Documents','Документи')}</button>
                <button type="button" className="dev-secondary" aria-pressed={pane==='rules'} onClick={()=>showPane('rules')}>{t('Rules','Правила')}</button>
              </div>
              {pane==='files'?(kind==='files'?<FileObjects key={selected.name} game={game} realm={realm} collection={selected.name} schema={selected.schema} refresh={()=>void send('status')}/>:<DatabaseDocuments key={selected.name} game={game} realm={realm} collection={selected.name} refresh={()=>void send('status')}/>):
                <RuleEditor expanded key={selected.name+':'+(selected.rulesRevision??0)} name={selected.name} collection={selected} realm={realm} kind={kind} busy={busy} feedback={ruleFeedback?.name===selected.name&&ruleFeedback.revision===(selected.rulesRevision??0)?ruleFeedback.action:undefined} clearFeedback={()=>setRuleFeedback(undefined)} submit={(action,input)=>void send(action,input)}/>}
            </>:<p>{kind==='files'?t('Create a collection to manage files.','Створіть колекцію, щоб керувати файлами.'):t('Create a collection to manage documents.','Створіть колекцію, щоб керувати документами.')}</p>}
        </div>
      </div>
      <p className="cd-filehint">{kind==='files'?t('Limits: 64 MiB per collection · 8 MiB per file via Console · 4 KiB via device.','Ліміти: 64 МіБ на колекцію · 8 МіБ на файл через консоль · 4 КіБ через пристрій.'):t('Server limits: 64 MiB per collection · 64 KiB per document · 1,024 documents. Current devices: 4 KiB per document.','Ліміти сервера: 64 МіБ на колекцію · 64 КіБ на документ · 1 024 документи. Пристрої: 4 КіБ на документ.')}</p>
    </>}

  </>
}
function RuleEditor({name,collection,realm,kind,busy,submit,expanded=false,feedback,clearFeedback}:{name:string;collection:Collection;realm:Realm;kind:Kind;busy:boolean;expanded?:boolean;feedback?:'validate-rules'|'apply-rules';clearFeedback?:()=>void;submit:(action:PrimaryAction,input:RuleInput)=>void}){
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
    <label><input type="checkbox" checked={shared} disabled={busy||collection.items>0} onChange={e=>{setShared(e.target.checked);clearFeedback?.()}}/> {t('Shared collection','Спільна колекція')}</label>
    <label htmlFor={'cd-rules-'+name}>{t('Rules JSON','Правила JSON')} · {name}</label>
    <textarea id={'cd-rules-'+name} rows={10} value={raw} maxLength={8192} spellCheck={false} onChange={e=>{setRaw(e.target.value);clearFeedback?.()}}/>
    {error&&<p role="alert">{error}</p>}
    <div className="cd-realms">
      <button type="button" className="dev-secondary" data-success={feedback==='validate-rules'||undefined} aria-description={feedback==='validate-rules'?t('Rules are valid','Правила коректні'):undefined} disabled={busy} onClick={()=>send('validate-rules')}>{t('Validate','Перевірити')}</button>
      <button type="button" className="dev-secondary" data-success={feedback==='apply-rules'||undefined} aria-description={feedback==='apply-rules'?t('Rules applied','Правила застосовано'):undefined} disabled={busy} onClick={()=>send('apply-rules')}>{t('Apply to','Застосувати до')} {realmLabel(realm)}</button>
    </div>
  </>
  return expanded?<div className="cd-rules">{content}</div>:<details className="cd-rules"><summary>{t('Access rules','Правила доступу')} · {realmLabel(realm)}</summary>{content}</details>
}
