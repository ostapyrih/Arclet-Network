import {apiFetch,apiURL} from './api'
import {useServiceSignal} from './service-environment'
import {useEffect,useId,useState} from 'react'
import {language,t} from './language'
import {ModalFrame} from './modal-frame'
import {formatGameVersion} from './game-version'

type Presentation={name_en:string;name_uk:string;description_en:string;description_uk:string;has_icon:boolean;secret:boolean}
type Release={can_publish:boolean;needs_presentation?:boolean;review_id:number;build_sha512:string;publication_revision:number;version:number;
 declarations:{id:string;goal:number;title:string}[];presentation?:Record<string,Presentation>}
export function AchievementPublisher({game,drafts,editing,fallback}:{game:string;editing:boolean;
 drafts:{code:string;goal:number;revision:number}[];fallback:string}){
 const url='/api/v1/developer/achievement-publication/'+encodeURIComponent(game)
 const requestSignal=useServiceSignal()
 const scopedUrl=url+'?environment=production'
 const [release,setRelease]=useState<Release>()
 const [review,check]=useState(false)
 const [status,setStatus]=useState('')
 const [pending,lock]=useState(false)
 const [published,setPublished]=useState(false)
 const [large,setLarge]=useState(false)
 const titleId=useId()
 const [reload,retry]=useState(0)
 const draftRevisions=drafts.map(d=>d.code+':'+d.revision).sort().join(',')
 useEffect(()=>setPublished(false),[draftRevisions])
 useEffect(()=>{
  const ac=new AbortController()
  setRelease(undefined)
  apiFetch(scopedUrl,{signal:ac.signal}).then(async r=>{
   if(ac.signal.aborted||r.status===404)return
   if(r.status===409){setStatus(t('Publishing is disabled in Development.','У Development публікація недоступна.'));return}
   if(!r.ok)throw Error()
   const v=await r.json()
   if(!Array.isArray(v.declarations))throw Error()
   if(!ac.signal.aborted)setRelease(v)
  }).catch(()=>{if(!ac.signal.aborted)setStatus(t('Could not load the release. Refresh drafts to retry.',
   'Не вдалося отримати реліз. Оновіть чернетки, щоб спробувати ще раз.'))})
  return ()=>ac.abort()
 },[scopedUrl,reload,draftRevisions])
 useEffect(()=>{check(false)},[editing])
 if(!release)return <p className="award-draft-publish">{status||fallback}</p>
 const selected=Object.fromEntries(drafts.filter(d=>release.declarations.some(a=>a.id===d.code&&a.goal===d.goal)).map(d=>[d.code,d.revision]))
 async function publish(release:Release){
  const signal=requestSignal()
  lock(true);setStatus('');setPublished(false)
  try{
   const r=await apiFetch(scopedUrl,{method:'POST',headers:{'Content-Type':'application/json'},
    body:JSON.stringify({review_id:release.review_id,build_sha512:release.build_sha512,
      publication_revision:release.publication_revision,draft_revisions:selected}),signal})
   if(!r.ok){
    if(r.status===422){
     check(false);retry(n=>n+1)
     setStatus(t('Add an icon and description before publishing.','Додайте іконку й опис перед публікацією.'));return
    }
    if(r.status===409){
     check(false)
     const detail=await r.text()
     if(detail.includes('No changes to publish')){
      retry(n=>n+1);setStatus(t('No changes to publish.','Немає змін для публікації.'));return
     }
     if(detail.includes('different goal')){
      setStatus(t('An achievement ID has a different goal. Check the draft or use a new ID for a new goal.',
       'Ціль досягнення відрізняється. Перевірте чернетку або задайте новий ID для нової цілі.'));return
     }
     retry(n=>n+1);setStatus(t('Nothing published. Refresh and check the released build and drafts.',
     'Нічого не опубліковано. Оновіть сторінку й перевірте випущену збірку та чернетки.'));return}
    throw Error()
   }
   const next=await r.json()
   if(signal.aborted)return
   setRelease({...release,publication_revision:next.publication_revision,can_publish:false})
   check(false);setPublished(true);retry(n=>n+1)
  }catch{if(!signal.aborted)setStatus(t('Could not verify or publish the presentation.','Не вдалося перевірити або опублікувати оформлення.'))}
  finally{if(!signal.aborted)lock(false)}
 }
 return <>
  <div className="award-well award-store" aria-labelledby={titleId+'-store'}>
   <div className="award-store-head">
    <div><h4 id={titleId+'-store'}>{t('Achievements in Store','Досягнення у Store')}</h4>
     <small>Store v{formatGameVersion(release.version)} · {t('Review','Рев’ю')} #{release.review_id} · {release.declarations.length} {t('in build','у збірці')} · {Object.keys(selected).length} {t('matching drafts','відповідних чернеток')}</small></div>
    <button className="dev-secondary" disabled={editing||!release.can_publish} data-success={published||undefined} aria-live="polite"
     onClick={()=>{setStatus('');check(true)}}>
     {published?t('✓ Presentation published','✓ Оформлення опубліковано'):release.can_publish?
      t('Review appearance changes','Переглянути зміни оформлення'):release.needs_presentation?
      t('Icon and description required','Потрібні іконка й опис'):t('No changes to publish','Немає змін для публікації')}
    </button>
   </div>
   {release.declarations.length>0?<><div className="award-draft-options award-store-sizes" role="group" aria-label={t('Icon size','Розмір іконок')}>
    <button className="dev-secondary" type="button" aria-pressed={!large} onClick={()=>setLarge(false)}>{t('Compact','Компактно')}</button>
    <button className="dev-secondary" type="button" aria-pressed={large} onClick={()=>setLarge(true)}>{t('Large icons','Великі іконки')}</button>
   </div><ul className="award-store-list" data-large={large}>
    {release.declarations.map(a=>{
     const p=release.presentation?.[a.id]
     const name=(language==='uk'?p?.name_uk:undefined)||p?.name_en||a.title
     const description=(language==='uk'?p?.description_uk:p?.description_en)||p?.description_en||p?.description_uk
     return <li key={a.id}>
      <span className="award-icon" aria-hidden="true">{p?.has_icon?
        <img loading="lazy" decoding="async" alt="" src={apiURL(url)+'/'+encodeURIComponent(a.id)+'/icon?environment=production&r='+release.publication_revision}/>:p?.secret?'◈':'✦'}</span>
      <span className="award-store-copy"><strong>{name}</strong><small><code>{a.id}</code>{p?.secret?' · '+t('Secret','Секретне'):''}</small>
       <small className="award-store-description">{description||t('No published description','Опис ще не опубліковано')}</small>
      </span>
      <small className="award-store-goal">{t('Goal','Ціль')}: {a.goal}</small>
     </li>
    })}
   </ul></>:<small>{t('No achievements declared in this build.','У цій збірці досягнення не задекларовано.')}</small>}
  </div>
  {status&&<p role="alert">{status}</p>}
  <ModalFrame open={review&&!editing&&release.can_publish} className="award-dialog" labelledBy={titleId} blockDismiss={pending} onDismiss={()=>check(false)}>
   {close=><>
    <h3 id={titleId}>{t('Publish the presentation?','Опублікувати оформлення?')}</h3>
    <small>Store v{formatGameVersion(release.version)} · #{release.review_id} · <code>{release.build_sha512.slice(0,12)}</code></small>
    <p>{t('Only appearance changes for achievements in this Store build will be published. This does not submit a new build or change player progress.',
      'Опублікуються лише зміни оформлення досягнень із цієї збірки Store. Нову збірку не буде подано, а прогрес гравців не зміниться.')}</p>
    <div className="award-draft-options">
      <button className="dev-secondary" type="button" disabled={pending} onClick={close} data-dialog-focus>{t('Cancel','Скасувати')}</button>
      <button type="button" disabled={pending} onClick={()=>void publish(release)}>{t('Publish presentation','Опублікувати оформлення')}</button>
    </div>
   </>}
  </ModalFrame>
 </>
}
