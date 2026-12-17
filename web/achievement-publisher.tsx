import {useEffect,useState} from 'react'
import {t} from './language'
import {formatGameVersion} from './game-version'

type Release={review_id:number;build_sha512:string;publication_revision:number;version:number;declarations:{id:string;goal:number;title:string}[]}
export function AchievementPublisher({game,drafts,editing,fallback}:{game:string;editing:boolean;
 drafts:{code:string;goal:number;revision:number}[];fallback:string}){
 const url='/api/v1/developer/achievement-publication/'+encodeURIComponent(game)
 const [release,setRelease]=useState<Release>()
 const [review,check]=useState(false)
 const [status,setStatus]=useState('')
 const [pending,lock]=useState(false)
 const [reload,retry]=useState(0)
 useEffect(()=>{
  const ac=new AbortController()
  setRelease(undefined)
  fetch(url,{signal:ac.signal}).then(async r=>{
   if(ac.signal.aborted||r.status===404)return
   if(r.status===409){setStatus(t('Publishing is disabled in Development.','У Development публікація недоступна.'));return}
   if(!r.ok)throw Error()
   const v=await r.json()
   if(!Array.isArray(v.declarations))throw Error()
   if(!ac.signal.aborted)setRelease(v)
  }).catch(()=>{if(!ac.signal.aborted)setStatus(t('Could not load the release. Refresh drafts to retry.',
   'Не вдалося отримати реліз. Оновіть чернетки, щоб спробувати ще раз.'))})
  return ()=>ac.abort()
 },[url,reload])
 useEffect(()=>{check(false)},[editing])
 if(!release)return <p className="award-draft-publish">{status||fallback}</p>
 const selected=Object.fromEntries(drafts.filter(d=>release.declarations.some(a=>a.id===d.code&&a.goal===d.goal)).map(d=>[d.code,d.revision]))
 async function publish(release:Release){
  lock(true);setStatus('')
  try{
   const r=await fetch(url,{method:'POST',headers:{'Content-Type':'application/json'},
    body:JSON.stringify({review_id:release.review_id,build_sha512:release.build_sha512,
      publication_revision:release.publication_revision,draft_revisions:selected})})
   if(!r.ok){
    if(r.status===409){
     check(false)
     if((await r.text()).includes('different goal')){
      setStatus(t('An achievement ID has a different goal. Check the draft or use a new ID for a new goal.',
       'Ціль досягнення відрізняється. Перевірте чернетку або задайте новий ID для нової цілі.'));return
     }
     retry(n=>n+1);setStatus(t('Nothing published. Refresh and check the released build and drafts.',
     'Нічого не опубліковано. Оновіть сторінку й перевірте випущену збірку та чернетки.'));return}
    throw Error()
   }
   const next=await r.json()
   setRelease({...release,publication_revision:next.publication_revision})
   check(false);setStatus(t('Presentation published.','Оформлення опубліковано.'))
  }catch{setStatus(t('Could not verify or publish the presentation.','Не вдалося перевірити або опублікувати оформлення.'))}
  finally{lock(false)}
 }
 return <div className="award-draft-publish">
  <strong>{t('Release candidate for presentation','Збірка для публікації оформлення')} · v{formatGameVersion(release.version)}</strong>
  <small>{t('Store review','Рев’ю в Store')} #{release.review_id} · <code>{release.build_sha512.slice(0,12)}</code></small>
  <small>{release.declarations.length} {t('declared','задекларовано')} · {Object.keys(selected).length} {t('matching drafts','відповідних чернеток')}</small>
  {review&&!editing?<><p>{t('Publish the presentation for this released build? IDs without a draft use the public title from the build. Other drafts stay private. No player progress changes.',
   'Опублікувати оформлення для цієї збірки? Для ID без чернетки публікується назва зі збірки. Інші чернетки приватні. Прогрес не зміниться.')}</p>
   <div className="award-draft-options">
    <button className="dev-secondary" disabled={pending} onClick={()=>check(false)}>{t('Cancel','Скасувати')}</button>
    <button disabled={pending} onClick={()=>void publish(release)}>{t('Publish presentation','Опублікувати оформлення')}</button>
   </div></>:<button className="dev-secondary" disabled={editing} onClick={()=>check(true)}>{t('Review publication','Перевірити публікацію')}</button>}
  {status&&<p role="status">{status}</p>}
 </div>
}
