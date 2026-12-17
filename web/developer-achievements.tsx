import {AchievementPublisher} from './achievement-publisher'
import {useEffect,useId,useState,type FormEvent} from 'react'
import {t} from './language'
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
const instruction=()=>t('Publish is unavailable. Upload a new build with --achievement-declarations and release it in the Store first.',
 'Публікація стане доступною після релізу нової збірки в Store. Завантажте її з --achievement-declarations.')
const init=(def:Declaration):Draft=>({
 code:def.id,goal:def.goal,revision:0,name_en:def.title,name_uk:'',description_en:'',description_uk:'',secret:false,has_icon:false,
})

function DraftForm({game,original,def,onCancel,onSave}:{
 game:string;original?:Draft;def:Declaration;onCancel:()=>void;onSave:(d:Draft)=>void
}){
 const source=original??init(def)
 const [draft,setDraft]=useState({...source,goal:def.goal})
 const [lang,setLang]=useState<'en'|'uk'>('en')
 const [earned,setEarned]=useState(false)
 const [icon,setIcon]=useState<File>()
 const [remove,setRemove]=useState(false)
 const [pending,setPending]=useState(false)
 const [error,setError]=useState('')
 const field=useId()
 const name=draft['name_'+lang as 'name_en'|'name_uk']
 const description=draft['description_'+lang as 'description_en'|'description_uk']
 const exceeding=([draft.name_en,draft.name_uk].some(a=>utf8Bytes(a.trim())>titleLimit)||
   [draft.description_en,draft.description_uk].some(a=>utf8Bytes(a.trim())>descriptionLimit))
 const changed=!!icon||remove||Object.keys(source).some(k=>source[k as keyof Draft]!==draft[k as keyof Draft])
 const hidden=!earned&&draft.secret
 async function submit(e:FormEvent<HTMLFormElement>) {
  e.preventDefault()
  if(pending||exceeding||!draft.name_en.trim()||(!changed&&!!source.revision))return
  setPending(true);setError('')
  try{
   let encoded:string|undefined
   if(icon){
    const bytes=new Uint8Array(await icon.arrayBuffer())
    let bin=''
    for(const n of bytes)bin+=String.fromCharCode(n)
    encoded=btoa(bin)
   }
   const {has_icon,...edit}=draft
   const response=await fetch(endpoint(game),{method:'POST',headers:{'Content-Type':'application/json'},
    body:JSON.stringify({...edit,icon:encoded,remove_icon:remove})})
   if(response.status===409){setError(t('The SDK declaration or draft changed. Close this editor, refresh and check the new version.',
    'Декларація SDK або чернетка змінилася. Закрийте редактор, оновіть список і перевірте нову версію.'));return}
   if(response.status===422){
    const reason=(await response.text()).trim()
    setError(reason==='draft limit reached'?t('This project has reached its draft limit.','Досягнуто ліміту чернеток проєкту.'):
      t('Use a valid square PNG or JPEG up to 256 × 256 pixels and 128 KiB.','Виберіть квадратний PNG або JPEG до 256 × 256 пікселів і 128 КіБ.'))
    return
   }
   if(!response.ok)throw Error()
   onSave(await response.json())
  }catch{setError(t('Could not save your draft. Try again.','Не вдалося зберегти чернетку. Спробуйте ще раз.'))}
  finally{setPending(false)}
 }
 return <form className="award-draft-form" onSubmit={submit}>
  <header>
   <h4>{t('Edit achievement draft','Редагувати чернетку досягнення')}</h4>
   <p><code>{draft.code}</code> · {t('SDK goal','Ціль із SDK')}: {def.goal}</p>
   {source.goal!==def.goal&&<p role="status">{t('The SDK goal changed. This editor saves presentation only; use a new ID if the old goal has shipped.',
    'Ціль у SDK змінилася. Редактор зберігає лише оформлення. Якщо стара ціль уже вийшла, використайте новий ID.')}</p>}
  </header>
  <div className="award-draft-grid">
   <fieldset disabled={pending}>
    <legend>{t('Presentation','Оформлення')}</legend>
    <div className="award-draft-options" aria-label={t('Text language','Мова тексту')}>
     <button className="dev-secondary" type="button" aria-pressed={lang==='en'} onClick={()=>setLang('en')}>English</button>
     <button className="dev-secondary" type="button" aria-pressed={lang==='uk'} onClick={()=>setLang('uk')}>Українська</button>
    </div>
    <label>{t('Display name','Назва')} {lang==='en'?'*':''}
     <input value={name} onChange={e=>setDraft({...draft,['name_'+lang]:e.currentTarget.value})} required={lang==='en'}
      aria-describedby={field+'-name'} />
    </label>
    <ByteLimit id={field+'-name'} bytes={utf8Bytes(name.trim())} limit={titleLimit}/>
    <label>{t('Description','Опис')}
     <textarea value={description} onChange={e=>setDraft({...draft,['description_'+lang]:e.currentTarget.value})}
      aria-describedby={field+'-description'} rows={3}/>
    </label>
    <ByteLimit id={field+'-description'} bytes={utf8Bytes(description.trim())} limit={descriptionLimit}/>
    <label>{t('Icon','Іконка')}
     <input type="file" accept="image/png,image/jpeg" aria-describedby={field+'-icon'} onChange={e=>{
      const f=e.currentTarget.files?.[0];setError('')
      if(f&&f.size>iconLimit){e.currentTarget.value='';setIcon(undefined);setError(t('Choose an icon up to 128 KiB.','Виберіть іконку до 128 КіБ.'));return}
      setIcon(f);if(f)setRemove(false)
     }}/>
    </label>
    <small id={field+'-icon'}>PNG / JPEG · 256 × 256 max · 128 KiB</small>
    {draft.has_icon&&!icon&&<label className="award-draft-check">
     <input type="checkbox" checked={remove} onChange={e=>setRemove(e.currentTarget.checked)}/>
     {t('Remove saved icon','Прибрати збережену іконку')}
    </label>}
    <label className="award-draft-check">
     <input type="checkbox" checked={draft.secret} onChange={e=>setDraft({...draft,secret:e.currentTarget.checked})}/>
     {t('Secret until earned','Секретне до здобуття')}
    </label>
   </fieldset>
   <section aria-label={t('Player preview','Перегляд для гравця')} className="award-draft-preview">
    <strong>{t('Player preview','Перегляд для гравця')}</strong>
    <small>{t('Simulated. Does not change anyone’s achievements.','Симуляція. Не змінює досягнення гравців.')}</small>
    <div className="award-draft-options">
     <button className="dev-secondary" type="button" aria-pressed={!earned} onClick={()=>setEarned(false)}>{t('Locked','Закрито')}</button>
     <button className="dev-secondary" type="button" aria-pressed={earned} onClick={()=>setEarned(true)}>{t('Earned','Здобуто')}</button>
    </div>
    <div className="award-draft-badge" data-locked={!earned}>
     {!hidden&&draft.has_icon&&!remove?
      <img alt="" src={endpoint(game)+'/'+encodeURIComponent(draft.code)+'/icon?r='+draft.revision}/>:<span aria-hidden="true">{hidden?'?':'✦'}</span>}
     <div><b>{hidden?t('Secret achievement','Секретне досягнення'):name.trim()||draft.name_en||def.title}</b>
      {!hidden&&<small>{description.trim()||draft.description_en}</small>}
      {!hidden&&<small>{earned?def.goal:0} / {def.goal}</small>}
     </div>
    </div>
    {icon&&<small>{t('Save the draft to see the new icon.','Збережіть чернетку, щоб побачити нову іконку.')}</small>}
   </section>
  </div>
  {error&&<p role="alert">{error}</p>}
  <footer className="award-draft-options">
   <button className="dev-secondary" type="button" disabled={pending} onClick={onCancel}>{t('Cancel','Скасувати')}</button>
   <button className="dev-primary" type="submit" disabled={pending||!draft.name_en.trim()||exceeding||(!changed&&!!source.revision)}>
    {pending?t('Saving…','Зберігаємо…'):t('Save draft','Зберегти чернетку')}
   </button>
  </footer>
 </form>
}

export function DeveloperAchievements({game}:{game:string}){
 const [data,setData]=useState<Data>()
 const [failed,setFailed]=useState(false)
 const [revision,refresh]=useState(0)
 const [editing,setEditing]=useState('')
 const [saved,setSaved]=useState('')
 useEffect(()=>{
  const controller=new AbortController()
  setFailed(false);setData(undefined);setEditing('');setSaved('')
  fetch(endpoint(game),{signal:controller.signal}).then(async res=>{
   if(!res.ok)throw Error()
   const next=await res.json() as Data
   if(!Array.isArray(next.declarations)||!Array.isArray(next.drafts))throw Error()
   if(!controller.signal.aborted)setData(next)
  }).catch(()=>{if(!controller.signal.aborted)setFailed(true)})
  return ()=>controller.abort()
 },[game,revision])
 const byCode=new Map(data?.drafts.map(d=>[d.code,d]))
 const defs=new Map(data?.declarations.map(d=>[d.id,d]))
 const detached=data?.drafts.filter(d=>!defs.has(d.code))??[]
 return <section className="award-drafts">
  <header><h4>{t('Achievement drafts','Чернетки досягнень')}</h4>
   <p>{t('Edit how achievements will look. Your game still controls how players earn them.',
    'Змініть вигляд досягнень. За що їх отримують гравці, як і раніше, визначає сама гра.')}</p>
   {data?<AchievementPublisher key={game} game={game} drafts={data.drafts} editing={!!editing} fallback={instruction()}/>:<p className="award-draft-publish">{instruction()}</p>}
  </header>
  {failed?<p role="alert">{t('Could not load drafts.','Не вдалося завантажити чернетки.')} <button className="dev-secondary" onClick={()=>refresh(n=>n+1)}>{t('Retry','Повторити')}</button></p>:
   !data?<p role="status">{t('Loading drafts…','Завантажуємо чернетки…')}</p>:
   <><div className="award-draft-toolbar"><small>{t('Source: SDK draft, not a released build','Джерело: чернетка SDK, а не випущена збірка')}</small>
    <button className="dev-secondary" type="button" disabled={!!editing} onClick={()=>refresh(n=>n+1)}>{t('Refresh drafts','Оновити чернетки')}</button></div>
    {saved&&<p role="status">{t('Draft saved: ','Чернетку збережено: ')}<code>{saved}</code></p>}
    {!data.declarations.length&&<p>{t('Add achievements to game.json, sync with the CLI, then refresh.',
     'Додайте досягнення в game.json, синхронізуйте через CLI та оновіть список.')}</p>}
    {data.declarations.map(def=>{
     const d=byCode.get(def.id), open=editing===def.id
     return <div key={def.id} className="award-draft-entry">
      <div className="award-draft-row"><div><strong>{(d&&(d.name_uk&&t(d.name_en,d.name_uk)||d.name_en))||def.title}</strong>
       <small><code>{def.id}</code> · {t('Goal','Ціль')}: {def.goal}</small></div>
       {d&&<small>{t('Saved draft','Збережена чернетка')}</small>}
       <button className="dev-secondary" type="button" disabled={!!editing} aria-expanded={open} onClick={()=>{setEditing(def.id);setSaved('')}}>
        {d?t('Edit','Редагувати'):t('Set up','Налаштувати')}
       </button>
      </div>
      {open&&<DraftForm game={game} original={d} def={def} onCancel={()=>setEditing('')}
       onSave={next=>{setData({...data,drafts:[...data.drafts.filter(x=>x.code!==next.code),next]});setSaved(next.code);setEditing('')}}/>}
     </div>
    })}
    {!!detached.length&&<details><summary>{t('Drafts missing from SDK','Чернетки без декларації в SDK')} · {detached.length}</summary>
     <p>{t('These drafts are kept but cannot be edited until the same ID returns to the SDK declaration.',
      'Ці чернетки збережені. Щоб відновити редагування, поверніть той самий ID у декларацію SDK.')}</p>
     <ul>{detached.map(d=><li key={d.code}>{d.name_en} · <code>{d.code}</code></li>)}</ul>
    </details>}
   </>}
 </section>
}
