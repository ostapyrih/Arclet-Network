import {apiFetch,apiURL} from './api'
import {formatGameVersion} from './game-version'
import {useServiceSignal,type ServiceRealm} from './service-environment'
import {AchievementPublisher} from './achievement-publisher'
import {useEffect,useId,useState,type FormEvent} from 'react'
import {language,t} from './language'
import {guides,type useServiceDraft} from './service-settings'
import {ByteLimit,utf8Bytes} from './utf8-limit'
import './developer-achievements.css'

type Declaration={id:string;title:string;goal:number}
type Draft={
 code:string;goal:number;revision:number;name_en:string;name_uk:string;
 description_en:string;description_uk:string;secret:boolean;has_icon:boolean
}
type Data={declarations:Declaration[];drafts:Draft[]}
const titleLimit=96, descriptionLimit=640, iconLimit=128*1024
const endpoint=(game:string)=>'/api/v1/developer/achievement-drafts/'+encodeURIComponent(game)
const draftRequest=(game:string)=>endpoint(game)+'?environment=development'
const instruction=()=>t('Publish is unavailable. Upload a new build with --achievement-declarations and release it in the Store first.',
 'Публікація стане доступною після релізу нової збірки в Store. Завантажте її з --achievement-declarations.')
const init=(def:Declaration):Draft=>({
 code:def.id,goal:def.goal,revision:0,name_en:def.title,name_uk:'',description_en:'',description_uk:'',secret:false,has_icon:false,
})

const draftIcon=(game:string,d:Draft)=>endpoint(game)+'/'+encodeURIComponent(d.code)+'/icon?environment=development&r='+d.revision
const displayName=(def:Declaration,d?:Draft)=>d?(language==='uk'?d.name_uk||d.name_en:d.name_en)||def.title:def.title

function DraftForm({game,original,def,onLock,onSave}:{
 game:string;original?:Draft;def:Declaration;onLock:(locked:boolean)=>void;onSave:(d:Draft)=>void
}){
 const requestSignal=useServiceSignal()
 const source=original??init(def)
 const [draft,setDraft]=useState({...source,goal:def.goal})
 const [lang,setLang]=useState<'en'|'uk'>(language)
 const [earned,setEarned]=useState(false)
 const [preview,setPreview]=useState(false)
 const [saved,setSaved]=useState(false)
 const [icon,setIcon]=useState<File>()
 const [iconPreview,setIconPreview]=useState('')
 useEffect(()=>{
  if(!icon){setIconPreview('');return}
  const url=URL.createObjectURL(icon)
  setIconPreview(url)
  return ()=>URL.revokeObjectURL(url)
 },[icon])
 const [remove,setRemove]=useState(false)
 const [pending,setPending]=useState(false)
 const [error,setError]=useState('')
 const field=useId()
 const name=draft['name_'+lang as 'name_en'|'name_uk']
 const description=draft['description_'+lang as 'description_en'|'description_uk']
 const exceeding=([draft.name_en,draft.name_uk].some(a=>utf8Bytes(a.trim())>titleLimit)||
   [draft.description_en,draft.description_uk].some(a=>utf8Bytes(a.trim())>descriptionLimit))
 const changed=!!icon||remove||Object.keys(source).some(k=>k!=='goal'&&source[k as keyof Draft]!==draft[k as keyof Draft])
 const canSave=changed||!source.revision||source.goal!==def.goal
 const hidden=!earned&&draft.secret
 const iconSrc=iconPreview||(!remove&&draft.has_icon?draftIcon(game,draft):'')
 useEffect(()=>{onLock(changed||pending);return ()=>onLock(false)},[changed,pending,onLock])
 async function submit(e:FormEvent<HTMLFormElement>) {
  e.preventDefault()
  const fileInput=e.currentTarget.querySelector<HTMLInputElement>('input[type=file]')
  if(pending||exceeding||!draft.name_en.trim()||!canSave)return
  const signal=requestSignal()
  setPending(true);setError('');setSaved(false)
  try{
   let encoded:string|undefined
   if(icon){
    const bytes=new Uint8Array(await icon.arrayBuffer())
    let bin=''
    for(const n of bytes)bin+=String.fromCharCode(n)
    encoded=btoa(bin)
   }
   const {has_icon,...edit}=draft
   if(signal.aborted)return
   const response=await apiFetch(draftRequest(game),{method:'POST',headers:{'Content-Type':'application/json'},
    body:JSON.stringify({...edit,icon:encoded,remove_icon:remove}),signal})
   if(response.status===409){setError(t('The SDK declaration or draft changed. Close this editor, refresh and check the new version.',
    'Декларація SDK або чернетка змінилася. Закрийте редактор, оновіть список і перевірте нову версію.'));return}
   if(response.status===422){
    const reason=(await response.text()).trim()
    setError(reason==='draft limit reached'?t('This project has reached its draft limit.','Досягнуто ліміту чернеток проєкту.'):
      t('Use a valid square PNG or JPEG up to 256 × 256 pixels and 128 KiB.','Виберіть квадратний PNG або JPEG до 256 × 256 пікселів і 128 КіБ.'))
    return
   }
   if(!response.ok)throw Error()
   const next:Draft=await response.json()
   if(signal.aborted)return
   setDraft(next);setIcon(undefined);setRemove(false);setSaved(true)
   if(fileInput)fileInput.value=''
   onSave(next)
  }catch{if(!signal.aborted)setError(t('Could not save your draft. Try again.','Не вдалося зберегти чернетку. Спробуйте ще раз.'))}
  finally{if(!signal.aborted)setPending(false)}
 }
 const editDraft=(next:Draft)=>{setDraft(next);setSaved(false)}
 return <form className="award-draft-form" onSubmit={submit}>
  <header>
   <h4>{displayName(def,original)}</h4>
   <small><code>{draft.code}</code> · {t('SDK goal','Ціль із SDK')}: {def.goal}</small>
   {source.goal!==def.goal&&<p role="status">{t('The SDK goal changed. If the old goal has shipped, use a new ID.',
    'Ціль у SDK змінилася. Якщо стара ціль уже вийшла, використайте новий ID.')}</p>}
  </header>
  <div className="award-draft-options award-tabs" role="group" aria-label={t('Editor view','Режим редактора')}>
   <button className="dev-secondary" type="button" aria-pressed={!preview} onClick={()=>setPreview(false)}>{t('Presentation','Оформлення')}</button>
   <button className="dev-secondary" type="button" aria-pressed={preview} onClick={()=>setPreview(true)}>{t('Preview','Перегляд')}</button>
  </div>
  <fieldset className="award-fields" disabled={pending||preview} hidden={preview} aria-label={t('Presentation','Оформлення')}>
    <div className="award-draft-options" role="group" aria-label={t('Text language','Мова тексту')}>
     <button className="dev-secondary" type="button" aria-pressed={lang==='en'} onClick={()=>setLang('en')}>English</button>
     <button className="dev-secondary" type="button" aria-pressed={lang==='uk'} onClick={()=>setLang('uk')}>Українська</button>
    </div>
    <label>{t('Display name','Назва')} {lang==='en'?'*':''}
     <input value={name} onChange={e=>editDraft({...draft,['name_'+lang]:e.currentTarget.value})} required={lang==='en'}
      aria-invalid={utf8Bytes(name.trim())>titleLimit||undefined} aria-describedby={field+'-name'}/>
    </label>
    <ByteLimit id={field+'-name'} bytes={utf8Bytes(name.trim())} limit={titleLimit} compact/>
    <label>{t('Description','Опис')}
     <textarea value={description} onChange={e=>editDraft({...draft,['description_'+lang]:e.currentTarget.value})}
      aria-invalid={utf8Bytes(description.trim())>descriptionLimit||undefined} aria-describedby={field+'-description'} rows={2}/>
    </label>
    <ByteLimit id={field+'-description'} bytes={utf8Bytes(description.trim())} limit={descriptionLimit} compact/>
    <div className="award-icon-line">
     <small>{t('Icon','Іконка')}</small><span className="award-icon" aria-hidden="true">{iconSrc?<img alt="" src={iconSrc}/>: '✦'}</span>
     <label className="award-icon-file"><span>{t('Choose icon','Вибрати іконку')}</span>
      <input type="file" accept="image/png,image/jpeg" aria-describedby={field+'-icon'} onChange={e=>{
       const f=e.currentTarget.files?.[0];setError('')
       if(!f)return
       if(f.size>iconLimit){e.currentTarget.value='';setIcon(undefined);setError(t('Choose an icon up to 128 KiB.','Виберіть іконку до 128 КіБ.'));return}
       setIcon(f);setRemove(false);setSaved(false)
      }}/>
     </label>
     {(draft.has_icon||icon)&&<button className="dev-secondary" type="button" onClick={e=>{
      const input=e.currentTarget.parentElement?.querySelector<HTMLInputElement>('input[type=file]')
      if(input)input.value=''
      setIcon(undefined);setRemove(!remove&&draft.has_icon);setSaved(false)
     }}>{remove?t('Restore icon','Повернути іконку'):t('Remove icon','Прибрати іконку')}</button>}
     <small id={field+'-icon'}>PNG / JPEG · 256 × 256 max · 128 KiB</small>
    </div>
    <button className="award-switch" type="button" role="switch" aria-checked={draft.secret} onClick={()=>editDraft({...draft,secret:!draft.secret})}>
      <span>{t('Hide until earned','Приховувати до здобуття')}</span><span className="cd-switch-track" aria-hidden="true"/>
    </button>
  </fieldset>
  {preview&&<section aria-label={t('Player preview','Перегляд для гравця')} className="award-draft-preview">
    <div className="award-draft-options">
     <button className="dev-secondary" type="button" aria-pressed={!earned} onClick={()=>setEarned(false)}>{t('Before earning','До здобуття')}</button>
     <button className="dev-secondary" type="button" aria-pressed={earned} onClick={()=>setEarned(true)}>{t('After earning','Після здобуття')}</button>
    </div>
    <div className="award-draft-badge" data-locked={!earned}>
     <span className="award-icon" aria-hidden="true">{!hidden&&iconSrc?<img alt="" src={iconSrc}/>:hidden?'?':'✦'}</span>
     <div><b>{hidden?t('Secret achievement','Секретне досягнення'):name.trim()||draft.name_en||def.title}</b>
      {!hidden&&<small>{description.trim()||draft.description_en}</small>}
      {!hidden&&<small>{earned?def.goal:0} / {def.goal}</small>}
     </div>
    </div>
    <small>{t('This is how the achievement appears in a player profile.','Так досягнення виглядатиме у профілі гравця.')}</small>
   </section>}
  {error&&<p role="alert">{error}</p>}
  <footer className="award-draft-options award-form-footer">
   <small>{t('Draft · does not change the release','Чернетка · не змінює реліз')}</small>
   <div className="award-draft-options">
    <button className="dev-secondary" type="button" disabled={pending||!changed} onClick={e=>{
     const input=e.currentTarget.form?.querySelector<HTMLInputElement>('input[type=file]')
     if(input)input.value=''
     setDraft({...source,goal:def.goal});setIcon(undefined);setRemove(false);setError('');setSaved(false);setPreview(false)
    }}>{t('Cancel','Скасувати')}</button>
    <button className="dev-primary" type="submit" data-success={saved&&!changed||undefined} aria-live="polite"
     disabled={pending||!draft.name_en.trim()||exceeding||!canSave}>
     {pending?t('Saving…','Зберігаємо…'):saved&&!changed?t('✓ Saved','✓ Збережено'):t('Save draft','Зберегти чернетку')}
    </button>
   </div>
  </footer>
 </form>
}

export type TestAchievementBuild={version:number;build_sha512:string;declarations:Declaration[]|null}
export function DeveloperAchievements({game,realm,settings,testBuilds,refreshUsage}:{
 game:string;realm:ServiceRealm;settings:ReturnType<typeof useServiceDraft>;testBuilds?:TestAchievementBuild[];refreshUsage:()=>void
}){
 const draftView=realm==='development',storeView=realm==='production'
 const [data,setData]=useState<Data>()
 const [failed,setFailed]=useState(false)
 const [loading,setLoading]=useState(true)
 const [revision,refresh]=useState(0)
 const [selected,select]=useState('')
 const [locked,setLocked]=useState(false)
 const pendingAwards=settings.changed.includes('awards')
 const savedAwards=settings.saved==='awards'
 useEffect(()=>{
  if(!draftView&&!storeView){setLoading(false);return}
  const controller=new AbortController()
  setFailed(false);setLoading(true)
  apiFetch(draftRequest(game),{signal:controller.signal}).then(async res=>{
   if(!res.ok)throw Error()
   const next=await res.json() as Data
   if(!Array.isArray(next.declarations)||!Array.isArray(next.drafts))throw Error()
   if(!controller.signal.aborted){
    setData(next)
    select(id=>next.declarations.some(item=>item.id===id)?id:next.declarations[0]?.id||'')
   }
  }).catch(()=>{if(!controller.signal.aborted)setFailed(true)})
    .finally(()=>{if(!controller.signal.aborted)setLoading(false)})
  return ()=>controller.abort()
 },[game,revision,draftView,storeView])
 const byCode=new Map(data?.drafts.map(d=>[d.code,d]))
 const defs=new Map(data?.declarations.map(d=>[d.id,d]))
 const detached=data?.drafts.filter(d=>!defs.has(d.code))??[]
 const current=defs.get(selected)
 const currentDraft=byCode.get(selected)
 return <section className="award-drafts">
  <header className="award-head">
   <div className="award-head-copy"><h3>{t('Achievements','Досягнення')}</h3><span>- {t('Set how players see achievements.','Налаштуйте, як їх бачать гравці.')}</span></div>
   <div className="award-draft-options">
    {draftView&&settings.config&&<><button className="award-switch" type="button" role="switch" aria-checked={!!settings.flags.awards}
      title={t('SDK draft only. Published versions do not change.','Лише чернетка SDK. Опубліковані версії не змінюються.')}
      disabled={settings.busy||settings.stale} onClick={()=>settings.edit('awards')}>
      <span>{t('In the next build','У наступній збірці')}</span><span className="cd-switch-track" aria-hidden="true"/>
     </button>
     {(pendingAwards||savedAwards)&&<button type="button" className="dev-secondary"
      data-success={savedAwards&&!pendingAwards||undefined} aria-live="polite"
      disabled={!pendingAwards||settings.busy||settings.stale} onClick={()=>void settings.save('awards')}>
      {!pendingAwards&&savedAwards?t('✓ Saved','✓ Збережено'):t('Save','Зберегти')}
     </button>}
     {pendingAwards&&settings.stale&&<button type="button" className="dev-secondary" onClick={()=>void settings.cancel('awards')}>
       {t('Reload settings','Оновити налаштування')}
     </button>}
    </>}
    <button className="dev-secondary award-refresh" type="button" aria-busy={loading} disabled={loading||locked}
     onClick={()=>{refresh(n=>n+1);refreshUsage()}}>
     <svg aria-hidden="true" viewBox="0 0 16 16" width="14" height="14" className={loading?'cd-refresh-spin':undefined}><path fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" d="M13.5 6A5.7 5.7 0 1 0 13 11M13.5 2v4h-4"/></svg>
     {t('Refresh','Оновити')}
    </button>
   </div>
  </header>
  {draftView&&settings.readError&&!settings.config&&<p role="alert">{settings.readError}</p>}
  {draftView&&pendingAwards&&settings.failure!==undefined&&<p role="alert">{settings.stale?t('Settings changed elsewhere. Reload before saving.','Налаштування змінилися деінде. Оновіть перед збереженням.'):t('Could not save settings. Try again.','Налаштування не збережено. Спробуйте ще раз.')}</p>}
  {(draftView||storeView)&&failed&&<p role="alert">{t('Could not load drafts. Refresh to retry.','Не вдалося завантажити чернетки. Натисніть «Оновити».')}</p>}
  {(draftView||storeView)&&loading&&!data&&<p role="status">{t('Loading drafts…','Завантажуємо чернетки…')}</p>}
  {draftView&&data&&<div className="award-work">
    <div className="award-well">
     <div className="award-list-head"><h4>{t('SDK draft','Чернетка SDK')}</h4><small>{data.declarations.length}</small></div>
     <div className="award-list">{data.declarations.map(def=>{
      const d=byCode.get(def.id),active=selected===def.id
      return <button key={def.id} type="button" className="dev-secondary award-entry" aria-pressed={active} disabled={locked&&!active} onClick={()=>select(def.id)}>
       <span className="award-icon" aria-hidden="true">{d?.has_icon?<img alt="" src={apiURL(draftIcon(game,d))}/>:d?.secret?'◈':'✦'}</span>
       <span><strong>{displayName(def,d)}</strong><small><code>{def.id}</code> · {d?.secret?t('Secret','Секретне'):d?t('Draft','Чернетка'):t('From build','Зі збірки')}</small></span>
      </button>
     })}</div>
     <small>{t('IDs and goals come from ','ID та цілі беруться з ')}<code>game.json</code>.</small>
     <details><summary>{t('How to add an achievement','Як додати досягнення')}</summary>
      <p>{t('Add it in game.json, sync with the CLI, then refresh.','Додайте його в game.json, синхронізуйте через CLI та оновіть список.')}</p>
      <code className="award-guide">{guides.awards[2]}</code>
     </details>
     {!!detached.length&&<details><summary>{t('Drafts missing from SDK','Чернетки без декларації в SDK')} · {detached.length}</summary>
      <p>{t('To edit these drafts, restore the same ID in the SDK declaration.','Щоб редагувати ці чернетки, поверніть той самий ID у декларацію SDK.')}</p>
      <ul>{detached.map(d=><li key={d.code}>{d.name_en} · <code>{d.code}</code></li>)}</ul>
     </details>}
    </div>
    <div className="award-well">{current?
     <DraftForm key={revision+':'+current.id} game={game} original={currentDraft} def={current} onLock={setLocked}
      onSave={next=>setData(old=>old&&({...old,drafts:[...old.drafts.filter(x=>x.code!==next.code),next]}))}/>
     :<p>{t('No achievements in the SDK draft.','У чернетці SDK досягнень поки немає.')}</p>}</div>
  </div>}
  {storeView&&<AchievementPublisher key={game+':'+revision} game={game} drafts={data?.drafts??[]} editing={locked||loading||failed||!data} fallback={instruction()}/>}
  {realm==='testers'&&<div className="award-well">
    <h4>{t('Achievements in Testers builds','Досягнення в збірках Testers')}</h4>
    {testBuilds===undefined?<p>{t('Achievements data for Testers is unavailable.','Дані про досягнення для Testers недоступні.')}</p>:
      !testBuilds.length?<p>{t('There are no Testers builds for this project.','У цього проєкту немає збірок Testers.')}</p>:
      testBuilds.map(b=><div key={b.build_sha512} className="svc-line award-test-build">
        <strong>v{formatGameVersion(b.version)} · <code>{b.build_sha512.slice(0,12)}</code></strong>
        {b.declarations===null?<p>{t('This build has no saved achievement declarations.','Для цієї збірки не збережено декларацій досягнень.')}</p>:
          !b.declarations.length?<p>{t('No achievements declared in this build.','У цій збірці досягнення не задекларовано.')}</p>:
          <ul>{b.declarations.map(a=><li key={a.id}><strong>{a.title}</strong> · <code>{a.id}</code> · {t('Goal','Ціль')}: {a.goal}</li>)}</ul>}
      </div>)}
  </div>}
  <details className="award-usage"><summary>{t('SDK and usage details','Деталі SDK та використання')}</summary>
    <small>{t('Unlock totals are not collected separately for this environment.','Кількість здобутих досягнень не збирається окремо для цього середовища.')}</small>
    <p>{guides.awards[1]}</p><code>arclet services</code>
  </details>
 </section>
}
