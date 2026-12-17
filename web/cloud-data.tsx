import {useEffect,useRef,useState} from 'react'
import {formatGameVersion} from './game-version'
import {t} from './language'
import './cloud-data.css'

type Build={version:number;sha512:string;enabled:boolean}
type Collection={name:string;schema:number;items:number;bytes:number;byteLimit:number;itemLimit:number;ownerLimit:number}
type Data={game:string;environment:'development';builds:Build[];collections:Collection[];collectionLimit:number}
type Change={action:'status'}|{action:'create';name:string}|{action:'enable'|'disable';version:number;sha512:string}

function reason(code:string,action:Change['action']){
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

export function CloudData({game,environment,failed,retry}:{game:string;environment?:string;failed:boolean;retry:()=>void}){
  return <div className="svc-data cd-root">
    <h3>Cloud Data</h3>
    {failed?<div role="alert">{t('Could not verify the environment.','Не вдалося перевірити середовище.')} <button className="dev-secondary" onClick={retry}>{t('Retry','Повторити')}</button></div>:
      !environment?<p role="status">{t('Checking environment…','Перевіряємо середовище…')}</p>:
      environment==='Development'?<Database game={game}/>:<div className="cd-card">
        <h4>Database · {t('Development only','Лише в Development')}</h4>
        <p>{t('Manage private test builds in the Development console. Store builds cannot use this test database.','Налаштовуйте приватні тестові збірки в консолі Development. Збірки зі Store не мають доступу до цієї тестової бази.')}</p>
      </div>}
    <div className="cd-row cd-files"><strong>File Storage</strong><span>{t('Unavailable','Недоступно')}</span></div>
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
        {data.collections.map(c=><div className="cd-collection" key={c.name}>
          <div className="cd-row"><strong>{c.name}</strong><small>{t('Schema','Схема')} {c.schema}</small></div>
          <div className="cd-meter">
            <span>{c.items} / {c.itemLimit} {t('documents','документів')}</span>
            <span>{c.bytes.toLocaleString()} / {c.byteLimit.toLocaleString()} B</span>
            <progress aria-label={c.name+' · '+t('Documents','Документи')} value={c.items} max={c.itemLimit}/>
            <progress aria-label={c.name+' · '+t('Bytes','Байти')} value={c.bytes} max={c.byteLimit}/>
          </div>
          <small>{t('Per player','На гравця')}: {c.ownerLimit}</small>
        </div>)}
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
