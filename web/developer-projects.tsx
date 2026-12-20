import {storeGamePath} from './site-route'
import {TestBuildDeadline,testBuildAccess,useTestBuildClock} from './test-build-expiry'
import {TestGroup} from './test-group'
import type {TestGroupState} from './test-group-api'
import {AnalyticsOverview} from './analytics-overview'
import {BuildDetailsFacts} from './build-inspection'
import {utf8Bytes} from './utf8-limit'
import {BuildCLIUpload} from './developer-cli'
import {GameTitle} from './game-title'
import {formatGameVersion as version} from './game-version'
import {AsyncState} from './async-state'
import {GameIcon} from './cover'
import {DeveloperTabs} from './developer-tabs'
import {DeveloperWorkspaceLabel} from './developer-docs'
import {ProjectsLanding,type Project} from './developer-landing'
import {NewProject} from './developer-new-project'
import {openDeveloperPage} from './developer-navigation'
import {iconPaths} from './store-media'
import {useStoreCatalog} from './store-catalog'
import {Dropdown} from './dropdown'
import {genreLabel,isStoreGenre,storeGenres} from './store-genres'
import {Capabilities} from './project-settings'
import {consoleLabel} from './companion'
import {useSettings} from './service-settings'
import {Dropzone,ListingFields} from './dropzone'
import {useEffect, useRef, useState} from 'react'
import type {DragEvent, FormEvent, ReactNode} from 'react'
import {Services,PolicyLabel} from './services'
import {t} from './language'
import {inReview,ProjectOverview,ReleaseChip,reviewState} from './developer-releases'
import type {Build,State,Submission} from './developer-releases'
import './developer-releases.css'
import './developer-listing.css'

type Listing = {genre?:string|null; title_en:string; description_en:string; assets:Record<string,string>}
const changeLabels = {
  title:t('Title','Назва'),description:t('Description','Опис'),genre:t('Category','Категорія'),
  cover:t('Cover','Обкладинка'),icon:t('Game icon','Іконка гри'),screenshots:t('Screenshots','Скріншоти')
}
type ProjectDetail = Project & Listing & {native_upload_bytes?:number;archive_store_review?:boolean;legacy_version?:number; listing_changes?:(keyof typeof changeLabels)[]; cover_removed?:boolean; icon_removed?:boolean; listing_review_allowed:boolean; listing_has_changes:boolean; listing_revision:number; builds:Build[]; submissions:Submission[]; testers:string[];test_group?:TestGroupState}
type Review = (Build & {listing_only:false}|{listing_only:true;removed_assets?:('cover'|'icon')[]}) & Listing & {id:number; project:string; title:string; description:string; nick:string; status:'review'|'approved'; dispatch_at:string|null; workflow_run:number|null; workflow_failed:boolean}
type Fields = Record<string, string | number>

const projectURL = (game:string) => `/developer/games/${encodeURIComponent(game)}/`
const legacyNativeUploadLimit=100*1024*1024
const maxPrivateNativeUploadLimit=128*1024*1024
const isPrivateArchive=(build:Build)=>build.bytes>legacyNativeUploadLimit
const signedArchiveSize=(build:Build)=>{
 const envelope=build.package_inspection?.signature_verification
 if(envelope==='embedded_key_verified')return build.bytes
 if(envelope==='envelope_only')return build.bytes+128
}


const buildURL = (game:string, hash='') => `/api/v1/developer/builds/${encodeURIComponent(game)}${hash?'/'+hash:''}`
const assetURL = (game:string, key:string) => `/api/v1/developer/assets/${encodeURIComponent(game)}/${encodeURIComponent(key)}`
const assetSlots = {
  cover:t('Cover','Обкладинка'),
  icon:t('Game icon','Іконка гри'),
  ...Object.fromEntries(Array.from({length:6},(_,i)=>[`screen${i+1}`,`${t('Screenshot','Скріншот')} ${i+1}`]))
}
const submissionStatus = {review:t('In review','На перевірці'), changes:t('Changes requested','Потрібні зміни'), approved:t('Publishing via GitHub Actions','Публікується через GitHub Actions'), published:t('Published','Опубліковано')}
const actionsURL = (run:number|null) => `https://github.com/ostapyrih/Arclet-Store/actions/${run?`runs/${run}`:'workflows/publish.yml'}`

class ProjectIDConflict extends Error {}

async function project<T>(action:string, fields:Fields={}, signal?:AbortSignal):Promise<{developer?:T; reviewer?:boolean; next?:number; environment?:string}> {
  const response = await fetch('/api/v1/id/developer', {
    method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({action,...fields}), signal
  })
  if(action==='create'&&response.status===409) throw new ProjectIDConflict()
  if((action==='submit'||action==='publish')&&response.status===422){
    const failure=await response.json().catch(()=>null)
    const upgrade=typeof failure?.error==='string'&&failure.error.match(/^New uploads and build releases require Arclet SDK (\d+\.\d+\.\d+)\./)
    if(upgrade)throw Error(t(`This build needs Arclet SDK ${upgrade[1]}. Rebuild and upload it again before submitting for review.`,
      `Для цієї збірки потрібен Arclet SDK ${upgrade[1]}. Перезберіть і завантажте її знову перед поданням на перевірку.`))
    if(failure?.error==='final signed Store package would exceed 128 MiB')
      throw Error(t('The final signed package is larger than 128 MiB. Rebuild a smaller package and upload again.',
        'Після підписання пакет перевищить 128 МіБ. Перезберіть менший пакет і завантажте його знову.'))
    if(failure?.error==='archive is not an eligible streamed native Store build')
      throw Error(t('This archive is not an eligible native build with streamed resources.',
        'Цей архів не є сумісною нативною збіркою з потоковими ресурсами.'))
  }

  if(response.status===409) throw Error(action==='submit'
    ?t('Check that the build has a newer version and the listing has a category and two different screenshots.','Перевірте, чи збірка має новішу версію, а лістинг має категорію та два різні скріншоти.')
    :action==='submitListing'?t('Refresh the listing. Only saved changes to a published game can be submitted when no review is open.','Оновіть лістинг. Подати можна лише збережені зміни до опублікованої гри без активного рев’ю.')
    :t('This action conflicts with the current state. Check the Game ID, fields, or review status.','Ця дія суперечить поточному стану. Перевірте ID гри, поля або стан перевірки.'))
  if(response.status===401||response.status===403) throw Error(t('You do not have access to this action.','У вас немає доступу до цієї дії.'))
  if((action==='publish'||action==='publishListing')&&response.status===503) throw Error(t('Publishing via GitHub Actions is not configured.','Публікацію через GitHub Actions не налаштовано.'))
  if((action==='publish'||action==='publishListing')&&response.status===502) throw Error(t('GitHub did not confirm the run. Check Actions; you can retry in 5 minutes.','GitHub не підтвердив запуск. Перевірте Actions; повторити можна за 5 хвилин.'))
  if(!response.ok) throw Error(t('The Developer Console is temporarily unavailable.','Кабінет розробника тимчасово недоступний.'))
  return response.json()
}

export function DeveloperProjects({game,analytics,nick}:{game:string;nick:string;analytics:ReactNode}) {
  const [dev,setDev]=useState(false)
  const [detail,setDetail]=useState<ProjectDetail>()
  const testNow=useTestBuildClock(detail?.builds)
  const [projects,setProjects]=useState<Project[]>([])
  const [queue,setQueue]=useState<Review[]>([])
  const [reviewer,setReviewer]=useState(false)
  const [busy,setBusy]=useState(false)
  const [error,setError]=useState('')
  const [revision,setRevision]=useState(0)
  const [info,setInfo]=useState('')
  const [loaded,setLoaded]=useState(false)
  const dragging=useRef('')
  const [dropTarget,setDropTarget]=useState('')
  const networkArg=location.origin==='https://arclet.ostapyrih.com'?'':' --network '+location.origin
  const path=location.pathname
  const review=path==='/developer/review/'
  const analyticsPage=path==='/developer/analytics/'||path==='/developer/usage/'
  const creating=path==='/developer/new/'
  const requestedView=new URLSearchParams(location.search).get('view')
  const view=requestedView==='usage'?'analytics':requestedView
  const sdk=useSettings(game,!!detail?.owned&&(view==='listing'||!view||view==='builds'))
  const [editingText,editText]=useState<string>()
  const [textDirty,setTextDirty]=useState(false)
  const [editedGenre,editGenre]=useState<string>()
  function resetEditor(){
    editText(undefined)
    setTextDirty(false)
    editGenre(undefined)
  }
  useEffect(resetEditor,[game,view])
  const [listingLanguage,selectListingLanguage]=useState<'en'|'uk'>('en')
  const listingRevision=view==='listing'?sdk.config?.revision:undefined
  const latest=sdk.config?.listing
  const savedGenre=latest?.genre??detail?.genre??''
  const genre=editedGenre??savedGenre
  const listingKey=latest?JSON.stringify([latest.name,latest.description,latest.genre]):''
  const staleText=editingText!==undefined&&editingText!==listingKey
  function markText(changed:boolean){
    setTextDirty(changed)
    editText(changed||editedGenre!==undefined?editingText??listingKey:undefined)
  }
  function chooseGenre(value:string){
    const changed=value!==savedGenre
    editGenre(changed?value:undefined)
    editText(changed||textDirty?editingText??listingKey:undefined)
  }
  useEffect(()=>{
    if(!latest||busy||view!=='listing')return
    setDetail(d=>d&&({...d,title:latest.name.uk,title_en:latest.name.en,description:latest.description.uk,description_en:latest.description.en,assets:latest.assets,genre:latest.genre}))
  },[latest,view])
  const screenshotCount=new Set(Object.entries(detail?.assets||{})
    .filter(([slot])=>/^screen[1-6]$/.test(slot)).map(([,image])=>image)).size
  const reviewOpen=detail?.submissions.some(inReview)
  const lastListingReview=detail?.submissions.find(s=>s.listing_only)
  const overviewListingReview=lastListingReview&&lastListingReview.status!=='published'&&
    !detail?.submissions.some(s=>!s.listing_only&&s.status==='published'&&s.id>lastListingReview.id)
      ?lastListingReview:undefined
  const published=useStoreCatalog(!!game&&!!detail,revision).games?.get(game)
  const catalogIcon=detail?.icon_removed?undefined:published?.icon_base64
  const publicCover=published?.cover
  const draftCover=detail?.assets.cover?assetURL(game,detail.assets.cover):undefined
  const coverChanged=detail?.listing_changes?.includes('cover')??!!draftCover
  const coverURL=detail?.cover_removed?undefined:coverChanged?draftCover:publicCover||draftCover
  const recordedVersion=detail?.builds.reduce<number|undefined>((latest,build)=>
    build.published?Math.max(latest??0,build.version):latest,
    detail.legacy_version||undefined)
  const publicVersion=published?.versionCode
  const publishedVersion=publicVersion??recordedVersion
  const listingPublished=publishedVersion!==undefined||detail?.listing_review_allowed===true
  const archiveReviewReady=(build:Build)=>!!detail?.archive_store_review&&isPrivateArchive(build)&&
    (signedArchiveSize(build)??Infinity)<=maxPrivateNativeUploadLimit
  const canSubmit=(build:Build)=>!!detail?.owned&&(!isPrivateArchive(build)||archiveReviewReady(build))&&!reviewOpen&&!build.published&&build.version>Math.max(recordedVersion??0,publicVersion??0)
  const buildReviews=detail?.owned?detail.submissions.filter(s=>!s.listing_only):[]
  const overviewBuildReview=buildReviews.find(inReview)??buildReviews.find(s=>s.status==='changes'&&
    detail?.builds.some(b=>b.sha512===s.sha512&&b.version>(publishedVersion??-1)&&
      buildReviews.find(review=>review.sha512===b.sha512)?.id===s.id))
  const overviewBuildVersion=detail?.builds.find(b=>b.sha512===overviewBuildReview?.sha512)?.version
  const storeURL=storeGamePath(game)
  const buildsURL=projectURL(game)+'?view=builds'
  const listingURL=projectURL(game)+'?view=listing'

  useEffect(()=>{
    if(!loaded||!detail||view!=='builds')return
    const anchor=location.hash.slice(1)
    if(anchor==='build-upload'||anchor.startsWith('build-'))document.getElementById(anchor)?.scrollIntoView({block:'nearest'})
  },[loaded,!!detail,view])

  useEffect(()=>{
    if(creating)return
    const ctrl=new AbortController()
    const failed=(reason:unknown)=>{if(!ctrl.signal.aborted)setError(reason instanceof Error?reason.message:t('Connection unavailable.','Немає з’єднання.'))}
    if(review){
      project<Review[]>('queue',{},ctrl.signal).then(data=>{
        if(!ctrl.signal.aborted){
          setDev(data.environment==="development")
          setQueue(data.developer||[])
          setLoaded(true)
        }
      }).catch(failed)
    }else{
      project<Project[]>('list',{},ctrl.signal).then(async data=>{
        if(ctrl.signal.aborted)return
        setDev(data.environment==="development")
        setReviewer(Boolean(data.reviewer))
        setProjects(data.developer||[])
        if(game&&data.developer?.some(p=>p.game===game&&(view!=='analytics'||p.owned))){
          const selected=await project<ProjectDetail>('get',{game},ctrl.signal)
          if(!ctrl.signal.aborted)setDetail(selected.developer)
        }
        if(!ctrl.signal.aborted)setLoaded(true)
      }).catch(failed)
    }
    return ()=>ctrl.abort()
  },[game,review,view,revision,listingRevision,creating])

  async function perform(action:()=>Promise<void>, message=t('Saved.','Збережено.')) {
    if(busy)return
    setBusy(true)
    setError('')
    setInfo('')
    try{
      await action()
      setInfo(message)
      setRevision(n=>n+1)
    }catch(reason){
      setError(reason instanceof Error?reason.message:t('Connection unavailable.','Немає з’єднання.'))
    }finally{
      setBusy(false)
    }
  }

  function saveListing(event:FormEvent<HTMLFormElement>){
    event.preventDefault()
    if(editingText===undefined)return
    const fields=new FormData(event.currentTarget)
    void perform(async()=>{
      const values = {
        text:String(fields.get('title')||''), detail:String(fields.get('description')||''),
        titleEN:String(fields.get('title_en')||''), descriptionEN:String(fields.get('description_en')||'')
      }
      if(utf8Bytes(values.text.trim())>96||utf8Bytes(values.titleEN.trim())>96||
        utf8Bytes(values.detail.trim())>4000||utf8Bytes(values.descriptionEN.trim())>4000){
        throw Error(t('Shorten the title or description.','Скоротіть назву або опис.'))
      }
      if(!isStoreGenre(genre))throw Error(t('Choose a Store category first.','Спочатку виберіть категорію магазину.'))
      if(!values.titleEN.trim()){
        selectListingLanguage('en')
        throw Error(t('Enter the English game title.','Введіть назву гри англійською.'))
      }
      if(utf8Bytes(values.titleEN.trim())>31||utf8Bytes(values.text.trim())>47)
        throw Error(t('SDK title limits are 31 bytes in English and 47 in Ukrainian.','Ліміти SDK для назв — 31 байт англійською та 47 українською.'))
      if(!sdk.config||staleText||!await sdk.update(sdk.config.revision,{},undefined,{
        name:{en:values.titleEN.trim(),uk:values.text.trim()},
        description:{en:values.descriptionEN.trim(),uk:values.detail.trim()},assets:sdk.config.listing.assets,genre
      }))throw Error(t('Draft changed. Review before retrying.','Чернетка змінилася. Перевірте перед повторною спробою.'))
      resetEditor()
    })
  }

  const screens=Object.keys(assetSlots).filter(key=>/^screen[1-6]$/.test(key))
  const filled=screens.filter(key=>detail?.assets[key])
  const empty=screens.filter(key=>!detail?.assets[key])
  const matchingRevision=listingRevision!==undefined&&detail?.listing_revision===listingRevision
  const validGallery=!filled.length||screenshotCount>=2&&screenshotCount===filled.length
  const eligibleListing=detail?.listing_review_allowed&&matchingRevision&&detail.listing_has_changes&&
    !reviewOpen&&isStoreGenre(savedGenre)&&validGallery&&editingText===undefined
  const listingBadge:State=overviewListingReview?reviewState(overviewListingReview)
    :!detail?.listing_review_allowed?{text:t('Draft','Чернетка'),tone:'draft'}
    :!matchingRevision?{text:t('Checking status','Перевіряємо стан'),tone:'draft'}
    :detail.listing_has_changes?{text:t('Saved changes','Збережені зміни'),tone:'wait'}
    :{text:t('No changes','Немає змін'),tone:'live'}
  const [progress,setProgress]=useState('')
  const uploadLimit=detail?.native_upload_bytes===maxPrivateNativeUploadLimit?maxPrivateNativeUploadLimit:legacyNativeUploadLimit
  const limitMiB=uploadLimit/(1024*1024)

  function upload(files:File[]){
    void perform(async()=>{
      const file=files[0]
      if(files.length!==1||!file.size||file.size>uploadLimit||!file.name.toLowerCase().endsWith('.arc'))
        throw Error(t(`Choose one .arc file up to ${limitMiB} MiB.`,`Виберіть один файл .arc до ${limitMiB} МіБ.`))
      setProgress(file.name)
      try{
        const response=await fetch(buildURL(game),{method:'POST',headers:{'Content-Type':'application/octet-stream'},body:file})
        if(!response.ok)throw Error((await response.text()).trim()||t(`Could not upload this build (HTTP ${response.status}).`,`Не вдалося завантажити збірку (HTTP ${response.status}).`))
      }finally{setProgress('')}
    },t('Build uploaded.','Збірку завантажено.'))
  }

  function changeImages(action:()=>Promise<void>){
    void perform(async()=>{
      try{await action()}
      finally{
        setProgress('')
        const result=await project<ProjectDetail>('get',{game})
        if(result.developer)setDetail(result.developer)
        await sdk.reload()
      }
    },t('Images saved.','Зображення збережено.'))
  }

  function uploadImages(files:File[],slots:string[]){
    changeImages(async()=>{
      if(files.length>slots.length)throw Error(t('Available spaces','Вільних місць')+' — '+slots.length)
      for(const file of files){
        if(!file.size||file.size>1024*1024||!['image/png','image/jpeg'].includes(file.type))
          throw Error(file.name+' — '+t('Choose PNG or JPEG up to 1 MiB.','Виберіть PNG або JPEG до 1 МіБ.'))
      }
      for(const [i,file] of files.entries()){
        setProgress((i+1)+' / '+files.length+' · '+file.name)
        const response=await fetch(assetURL(game,slots[i]),{
          method:'POST',headers:{'Content-Type':'application/octet-stream'},body:file
        })
        if(!response.ok)throw Error(file.name+' — '+(await response.text()).trim())
      }
    })
  }

  function finishDrag(){
    dragging.current=''
    setDropTarget('')
  }

  function moveScreen(from:string,to:string){
    if(from!==to)changeImages(async()=>{await project('moveScreen',{game,code:from,text:to})})
  }

  function allowImageDrop(event:DragEvent,slot:string){
    const files=event.dataTransfer.types.includes('Files')
    const fixed=slot==='cover'
    if (files || dragging.current && !fixed){
      event.preventDefault()
      event.stopPropagation()
      if (!busy) {
        event.dataTransfer.dropEffect=files?'copy':'move'
        setDropTarget(slot)
      }
    }
  }

  function UploadGlyph(){
    return <svg aria-hidden="true" viewBox="0 0 24 24"><path d="M12 15V4m-4 4 4-4 4 4M5 14v5h14v-5"/></svg>
  }

  function discardCover(){
    if(!detail)return
    changeImages(async()=>{await project('discardCover',{game,cursor:detail.listing_revision})})
  }

  function tile(slot:string,index:number){
    const cover=slot==='cover', fixed=cover
    const label=cover?assetSlots.cover:t('Screenshot ','Скріншот ')+(index+1)
    const replaceLabel=t('Replace','Замінити')+' · '+label
    const discard=cover&&coverChanged
    const removeLabel=discard?t('Discard draft cover','Відкинути чернетку обкладинки')
      :t('Remove','Видалити')+' · '+label
    return <figure className={'media-tile'+(cover?' media-banner':'')+(dropTarget===slot?' media-over':'')} key={slot}
      onDragOver={event=>allowImageDrop(event,slot)}
      onDragLeave={event=>{
        if(!(event.relatedTarget instanceof Node) || !event.currentTarget.contains(event.relatedTarget))setDropTarget('')
      }}
      onDrop={event=>{
        if(!event.dataTransfer.files.length && (!dragging.current || fixed))return
        event.preventDefault()
        event.stopPropagation()
        const source=dragging.current
        finishDrag()
        if(busy)return
        if(event.dataTransfer.files.length)uploadImages(Array.from(event.dataTransfer.files),[slot])
        else moveScreen(source,slot)
      }}>
      <div className={fixed?'media-preview':'media-preview movable'} draggable={!busy&&!fixed}
        role={fixed?undefined:'group'} aria-label={fixed?undefined:label}
        aria-keyshortcuts={fixed?undefined:'Alt+ArrowLeft Alt+ArrowRight'}
        tabIndex={fixed?undefined:0}
        onKeyDown={event=>{
          if(fixed||busy||!event.altKey||!['ArrowLeft','ArrowRight'].includes(event.key))return
          event.preventDefault()
          const target=filled[index+(event.key==='ArrowLeft'?-1:1)]
          if(target)moveScreen(slot,target)
        }}
        onDragStart={event=>{
          if(fixed)return
          dragging.current=slot
          event.dataTransfer.effectAllowed='move'
          event.dataTransfer.setData('application/x-arclet-screenshot',slot)
        }} onDragEnd={finishDrag}>
        <Dropzone busy={busy} title={replaceLabel} className="listing-media-button" onFiles={files=>uploadImages(files,[slot])}
          icon={<><img src={cover?coverURL:assetURL(game,detail!.assets[slot])} alt={label} draggable={false}/>
            {cover&&<span className="listing-drop-hint"><UploadGlyph/>{t('Drop a cover or choose a file','Перетягніть кавер або натисніть')}</span>}</>}/>
        {!cover&&<span className="media-grip" aria-hidden="true">⠿</span>}
      </div>
      <div className="media-actions">
        <button type="button" disabled={busy} aria-label={removeLabel} title={removeLabel} onClick={()=>{
          if(discard){discardCover();return}
          const question=cover?t('Remove the Store cover in the next listing review?','Видалити обкладинку з магазину під час наступного рев’ю лістингу?')
            :t('Remove this image?','Видалити це зображення?')
          if(confirm(question))changeImages(async()=>{await project('removeAsset',{game,code:slot})})
        }}><svg aria-hidden="true" viewBox="0 0 24 24"><path d="m6 6 12 12M18 6 6 18"/></svg></button>
      </div>
    </figure>
  }

  const status=<>{error&&<AsyncState kind="error" className="dev-notice">{error}</AsyncState>}{info&&<p className="dev-notice" role="status">{info}</p>}</>
  const home=<a className="dev-back" href="/developer/">← {t('Projects','Проєкти')}</a>
  const toolbar=<DeveloperTabs label={t('Developer Console','Кабінет розробника')} variant="projects"
    active={analyticsPage?'analytics':'projects'} tabs={[
      {id:'projects',label:t('Projects','Проєкти'),href:'/developer/'},
      {id:'analytics',label:t('Analytics','Аналітика'),href:'/developer/analytics/'},
      ...(reviewer?[{id:'review',label:t('Review queue','Черга перевірки'),href:'/developer/review/'}]:[])
    ]}/>
  if(analyticsPage)return <AnalyticsOverview navigation={toolbar}/>
  if(review)return <div className="dev-panel">
    {home}
    <header className="dev-heading">
      <h2>{t('Review queue','Черга перевірки')}</h2>
      <button className="dev-secondary" onClick={()=>setRevision(n=>n+1)}>{t('Refresh','Оновити')}</button>
    </header>
    {status}
    {!loaded&&!error&&<p>{t('Loading…','Завантаження…')}</p>}
    {loaded&&!queue.length&&!error&&<p>{t('No submissions to review.','Немає заявок на перевірку.')}</p>}
    {queue.map(item=>{
      const approved=item.status==='approved'
      const retry=approved&&(item.workflow_failed||(
        item.workflow_run===null&&item.dispatch_at!==null&&Date.now()-Date.parse(item.dispatch_at)>=300_000
      ))
      return <article className="dev-review" key={item.id}>
      <h3>{item.title_en||item.title} · {item.listing_only?t('Store listing','Сторінка в магазині'):version(item.version)}</h3>
      <p>{item.project} · {item.nick}{item.listing_only?'':' · '+item.architectures}{isStoreGenre(item.genre)&&` · ${genreLabel(item.genre)}`}</p>
      {item.listing_only
        ?<p><a href={storeGamePath(item.project)}>{t('Compare with the published listing','Порівняти з опублікованою сторінкою')}</a></p>
        :<><PolicyLabel flags={item.policy}/><BuildDetailsFacts compatibility={item.compatibility} inspection={item.package_inspection}/>{!isPrivateArchive(item)&&<TestBuild game={item.project} build={item}/>}</>}
      <p>{item.description_en||item.description}</p>
      {item.title_en&&item.title&&item.title!==item.title_en&&<p lang="uk">{item.title}</p>}
      {item.description_en&&item.description&&<p lang="uk">{item.description}</p>}
      <div className="developer-images">
        {Object.entries(assetSlots).map(([slot,label])=>item.assets[slot]&&
          <img key={slot} src={assetURL(item.project,item.assets[slot])} alt={label}/>)}
      </div>
      {!item.listing_only&&(isPrivateArchive(item)
        ? <p>{t('This review is bound to the private archive’s SHA-512. Direct reviewer downloads and test installs are not available for large archives.',
            'Рев’ю прив’язане до SHA-512 приватного архіву. Для великих архівів пряме завантаження рецензентом і тестове встановлення недоступні.')} <code>{item.sha512.slice(0,12)}</code></p>
        : <>
           <p><a href={buildURL(item.project,item.sha512)}>{t('Download build','Завантажити збірку')}</a></p>
           <p>{t('Test in Studio:','Тестування у Studio:')} <code>{`./arclet run ${item.project}.arc --test-build`}</code></p>
          </>)}
      {item.listing_only&&item.removed_assets?.some(slot=>!item.assets[slot])&&
        <p>{t('Remove from Store:','Прибрати з магазину:')} {item.removed_assets.filter(slot=>!item.assets[slot]).map(slot=>assetSlots[slot]).join(', ')}</p>}
      {item.status==='review'&&<form onSubmit={event=>{
        event.preventDefault()
        const comment=String(new FormData(event.currentTarget).get('comment'))
        void perform(async()=>{await project('changes',{job:item.id,detail:comment})},t('Changes requested.','Зміни запитано.'))
      }}>
        <label>{t('Review feedback','Коментар до перевірки')} <textarea name="comment" maxLength={500} required/></label>
        <button disabled={busy}>{t('Request changes','Запросити зміни')}</button>
      </form>}
       {item.listing_only&&approved&&(!item.dispatch_at||retry)&&<button type="button" disabled={dev||busy}
         onClick={()=>void perform(async()=>{await project('publishListing',{job:item.id})},t('Listing sent to the Store. The build is unchanged.','Лістинг надіслано в магазин. Збірка не змінюється.'))}>
         {dev?t('Publish in Production','Публікація лише в Production'):retry?t('Retry listing publication','Повторити публікацію лістингу'):t('Publish listing','Опублікувати лістинг')}
       </button>}
       {approved&&(!item.listing_only||!!item.dispatch_at)&&<p>
         {item.workflow_failed?t('Publication failed.','Не вдалося опублікувати.')
           :retry?t('GitHub did not confirm the run.','GitHub не підтвердив запуск.')
           :submissionStatus.approved}{' '}
         <a href={actionsURL(item.workflow_run)}>{t('View GitHub Actions','Переглянути GitHub Actions')}</a>
       </p>}
       {item.listing_only&&item.status==='review'&&<button type="button" disabled={busy}
         onClick={()=>void perform(async()=>{await project('approveListing',{job:item.id})},t('Listing approved. Nothing was published.','Лістинг схвалено. Опубліковану сторінку не змінено.'))}>
         {t('Approve listing','Схвалити лістинг')}
       </button>}
       {!item.listing_only&&(!approved||retry)&&<button disabled={dev||busy}
         onClick={()=>void perform(async()=>{await project('publish',{job:item.id})},t('Release sent to GitHub Actions.','Випуск надіслано в GitHub Actions.'))}>
         {dev?t('Publish in Production','Публікація лише в Production'):retry?t('Retry publishing','Повторити публікацію'):t('Publish to Store','Опублікувати в магазині')}
       </button>}
     </article>})}
  </div>
  if(game){
    if(!loaded)return <div className="dev-panel">{home}{status}{!error&&<p>{t('Loading project…','Завантаження проєкту…')}</p>}</div>
    const entry=projects.find(p=>p.game===game)
    const tab=view==='services'&&(!entry||entry.owned)?'services':!entry||view==='analytics'?'analytics':entry.owned&&(view==='listing'||view==='access')?view:view==='builds'?'builds':'overview'
    const releaseTab=tab==='overview'||tab==='builds'||tab==='listing'||tab==='access'
    const builds=detail?.owned?detail.builds:detail?.builds.filter(b=>b.test_shared)??[]
    const tabs=[
      ['overview',t('Overview','Огляд')],
      ['builds',t('Builds','Збірки')],
      ...(entry?.owned?[['listing',t('Store listing','Лістинг')],['access',t('Testers','Тестувальники')]]:[]),
      ...(!entry||entry.owned?[['analytics',t('Analytics','Аналітика')],['services',t('Services','Сервіси')]]:[])
    ]
    return <>
      <header className="dev-project-heading dev-release-header">
        <a className="dev-back" href="/developer/">← {t('All projects','Усі проєкти')}</a>
        <DeveloperWorkspaceLabel/>
        <div className="dev-release-top">
        <GameTitle className="dev-project-identity" textClassName="dev-project-name" heading="h1"
          title={latest?.name.en||latest?.name.uk||entry?.title||game}
          meta={entry&&<p className="dev-id">{game} · {entry.owned?t('Project owner','Власник проєкту'):t('Tester','Тестувальник')}</p>}
          iconSlot={entry?.owned&&detail&&<div className="dev-game-icon">
            <Dropzone busy={busy} title={detail.assets.icon||catalogIcon
              ?t('Replace · Game icon','Замінити · Іконка гри'):t('Add game icon','Додати іконку гри')}
              onFiles={files=>uploadImages(files,['icon'])}
              icon={detail.assets.icon
                ?<img src={assetURL(game,detail.assets.icon)} alt="" draggable={false}/>
                :catalogIcon?<GameIcon icon={catalogIcon}/>:<svg aria-hidden="true" viewBox="0 0 24 24"><path d="M12 5v14M5 12h14"/></svg>}/>
            {(detail.assets.icon||catalogIcon)&&<button type="button" className="dev-remove-icon" disabled={busy}
              aria-label={t('Remove · Game icon','Видалити · Іконка гри')} title={t('Remove · Game icon','Видалити · Іконка гри')}
              onClick={()=>{
                if(confirm(t('Remove this image?','Видалити це зображення?')))changeImages(async()=>{await project('removeAsset',{game,code:'icon'})})
              }}><svg aria-hidden="true" viewBox="0 0 24 24"><path d="m6 6 12 12M18 6 6 18"/></svg></button>}
          </div>}/>
        {entry&&<div className="release-actions">
          {listingPublished&&<a className="release-action" href={storeURL}>{t('Open in Store','Відкрити в магазині')} →</a>}
          {entry.owned&&tab!=='builds'&&<a className="release-action primary" href={buildsURL+'#build-upload'}>{t('↑ Upload build','↑ Завантажити збірку')}</a>}
        </div>}
        </div>
        {(entry||!detail)&&<DeveloperTabs label={t('Project sections','Розділи проєкту')} active={tab}
          tabs={tabs.map(([id,label])=>({id,label,href:projectURL(game)+(id==='overview'?'':`?view=${id}`)}))}/>}
      </header>
      {status}
      {progress&&<p className="dev-notice" role="status">{progress}</p>}
      {tab==='services'?<Services key={nick+":"+game} nick={nick} game={game} owner={!!entry?.owned}/>:tab==='analytics'?analytics:detail&&<div className={releaseTab?'release-workspace-content':'dev-panel'}>
      {tab==='overview'&&<ProjectOverview buildsURL={buildsURL} listingURL={listingURL} published={publishedVersion}
        owner={detail.owned} listingPublished={listingPublished} listingChanged={detail.listing_has_changes}
        listingReview={overviewListingReview}
        buildReview={overviewBuildReview} buildReviewVersion={overviewBuildVersion}/>}
      {tab==='listing'&&<div className="release-panels">
        <section className="release-card listing-review-bar">
          <div className="release-card-head">
            <div><h2>{t('Store listing','Лістинг магазину')}</h2>
              <p className="release-info">{detail.listing_review_allowed
                ?t('The listing is published separately from the build.','Лістинг публікується окремо від збірки.')
                :t('The first Store release includes a build and its listing.','Перший випуск у магазині включає збірку та лістинг.')}</p>
            </div>
            <ReleaseChip state={listingBadge}/>
          </div>
          {overviewListingReview?.comment&&<p className="release-info">{overviewListingReview.comment}</p>}
          {detail.listing_review_allowed&&<div className="listing-review-actions">
            <p className="release-info listing-rule">{reviewOpen
              ?t('Another review is already open for this game.','Для цієї гри вже триває перевірка.')
              :editingText!==undefined?t('Save your edits before submitting.','Збережіть правки перед поданням.')
              :!isStoreGenre(savedGenre)?t('Choose and save a category before submitting.','Перед поданням виберіть і збережіть категорію.')
              :!validGallery?t('Use at least two distinct screenshots, or leave all screenshot slots empty to keep the current gallery.','Додайте щонайменше два різні скріншоти або залиште всі слоти порожніми, щоб не міняти чинну галерею.')
              :!matchingRevision?t('Loading the saved listing…','Завантажуємо збережений лістинг…')
              :detail.listing_has_changes
                ?t('Saved changes: ','Збережені зміни: ')+(detail.listing_changes||[]).map(field=>changeLabels[field]).join(', ')
                :t('The review button appears after you save changes to the listing.','Кнопка «Подати на рев’ю» з’явиться після збереження змін у лістингу.')}</p>
            {eligibleListing&&<button type="button" className="release-action primary" disabled={busy}
              onClick={()=>void perform(async()=>{await project('submitListing',{game,cursor:sdk.config!.revision})},t('Listing submitted for review.','Лістинг подано на перевірку.'))}>
              {t('Submit listing for review','Подати лістинг на перевірку')}
            </button>}
          </div>}
        </section>
        <div className="listing-board">
          <section className="release-card">
            <h2>{t('Listing text','Текст лістингу')}</h2>
            <p className="release-info">{t('English required. Ukrainian optional.','Англійська обов’язкова. Українська додаткова.')}</p>
            {staleText&&<p role="alert">{t('SDK text changed. Copy your edits before reloading.','SDK змінив текст. Скопіюйте свої правки перед оновленням.')}</p>}
            {sdk.error&&<p role="alert">{sdk.error}</p>}
            <form key={editingText??listingKey} className="listing-editor" onSubmit={saveListing}>
              <ListingFields disabled={busy||!sdk.config} onDirty={markText} locale={listingLanguage} select={selectListingLanguage}
                en={{title:latest?latest.name.en||latest.name.uk:detail.title_en||detail.title,description:latest?.description.en??detail.description_en??''}}
                uk={{title:latest?.name.uk??detail.title??'',description:latest?.description.uk??detail.description??''}}
                category={<div className="listing-category">
                  <label>{t('Store category','Категорія в магазині')}
                    <Dropdown required label={t('Store category','Категорія в магазині')} value={genre} options={storeGenres}
                      disabled={busy||!sdk.config} onChange={chooseGenre}/>
                  </label>
                  {editedGenre!==undefined?<button type="button" className="link" disabled={busy} onClick={()=>chooseGenre(savedGenre)}>
                    {t('Undo category change','Скасувати зміну категорії')}
                  </button>:<small>{t('Required for publication.','Обов’язково для публікації.')}</small>}
                </div>}/>
              {editingText!==undefined&&<button type="submit" className="release-action primary" disabled={busy||staleText||!sdk.config||!isStoreGenre(genre)}>{t('Save listing','Зберегти лістинг')}</button>}
            </form>
          </section>
          <section className="release-card listing-media media-manager">
            <header><h2>{t('Media','Медіа')}</h2><p className="release-info">PNG / JPEG · 2048 × 2048 px · 1 {t('MiB','МіБ')}</p></header>
            <div className="media-cover">
              {coverChanged&&publicCover&&<figure className="media-tile media-banner listing-public-cover">
                <figcaption>{t('Published in Store','Опубліковано в магазині')}</figcaption>
                <img src={publicCover} alt={t('Published cover','Опублікована обкладинка')}/>
              </figure>}
              {coverChanged&&detail.listing_review_allowed&&<div className="listing-cover-state">
                <p className="release-info">{detail.cover_removed?t('Draft · cover removed','Чернетка · обкладинку видалено'):t('Draft','Чернетка')}</p>
                {!coverURL&&<button type="button" className="link" disabled={busy} onClick={discardCover}>
                  {t('Undo cover removal','Скасувати видалення обкладинки')}
                </button>}
              </div>}
              {coverURL?tile('cover',0):<Dropzone busy={busy} title={t('Drop cover here','Перетягніть обкладинку')}
                className="listing-add-cover" icon={<span className="listing-drop-hint"><UploadGlyph/>{t('Drop a cover or choose a file','Перетягніть кавер або натисніть')}</span>}
                onFiles={files=>uploadImages(files,['cover'])}/>}
            </div>
            <div>
              <h3 className="listing-shot-title">{t('Screenshots','Скріншоти')} · {filled.length}/6</h3>
              <div className="media-grid">{filled.map(tile)}</div>
              {filled.length>1&&<p className="release-info">{t('Drag to reorder, or focus a screenshot and use Alt + ← / →.','Перетягніть скріншоти, щоб змінити порядок, або виберіть скріншот і натисніть Alt + ← / →.')}</p>}
              {empty.length>0&&<Dropzone busy={busy} multiple title={t('Drop screenshots here','Перетягніть скріншоти')}
                className="listing-add-shots" icon={<span className="listing-drop-hint"><UploadGlyph/>{t('Drop or add screenshots','Перетягніть або додайте скріншоти')}</span>}
                onFiles={files=>uploadImages(files,empty)}/>}
              {screenshotCount<filled.length&&<p role="alert">{t('Replace duplicate screenshots.','Замініть однакові скріншоти.')}</p>}
            </div>
          </section>
        </div>
      </div>}
      {tab==='builds'&&<div className="release-panels">
        <section className="release-card" id="build-upload">
          <h2>{t('Builds','Збірки')}</h2>
          <p className="release-info">{publishedVersion!==undefined
            ?t('Current Store version: ','Поточна версія в магазині: ')+'v'+version(publishedVersion)
            :listingPublished?t('Store version unavailable.','Версія в магазині недоступна.'):t('No Store release yet.','Релізу в магазині ще немає.')}</p>
          {detail.owned&&<>
            <Dropzone build busy={busy} onFiles={upload} className="release-upload"
              uploadAction={open=><BuildCLIUpload game={game} networkArg={networkArg} busy={busy} onUpload={open}/>}
              title={progress?t('Uploading…','Завантаження…'):t('Drop your .arc build here','Перетягніть збірку .arc сюди')}
              hint={progress||t(`One .arc package built with the pinned SDK, up to ${limitMiB} MiB`,`Один пакет .arc до ${limitMiB} МіБ, зібраний зафіксованою версією SDK`)}/>
            <p className="release-info">{detail.archive_store_review
              ?t('Eligible large native archives can be submitted for Store review. The final signed package must fit in 128 MiB. Testers and web console installation are not available for these archives.',
                'Сумісні великі нативні архіви можна подати на перевірку в магазин. Після підписання пакет має вміститися у 128 МіБ. Тестувальники та встановлення з сайту для цих архівів недоступні.')
              :uploadLimit>legacyNativeUploadLimit
              ?t('Builds over 100 MiB are private archives for the owner. They cannot be shared with Testers, published to Store or installed on a console here yet.','Збірки понад 100 МіБ доступні лише власнику як приватні архіви. Їх поки не можна надіслати тестувальникам, опублікувати в магазині чи встановити на консоль звідси.')
              :t('An upload stays private. Share it from Testers or submit it separately for Store review.','Завантажена збірка лишається приватною. Надішліть її у вкладці «Тестувальники» або окремо подайте на перевірку в магазин.')}</p>
          </>}
        </section>
        <section className="release-card" id="service-test-builds">
          <div className="release-card-head">
            <h2>{detail.owned?t('Versions and review','Версії та рев’ю'):t('Shared test builds','Збірки для тестування')}</h2>
            {detail.owned&&<button type="button" className="release-action" disabled={busy} onClick={()=>setRevision(n=>n+1)}>{t('Refresh','Оновити')}</button>}
          </div>
          {!builds.length&&<p>{detail.owned?t('No uploaded builds yet.','Завантажених збірок ще немає.'):
            t('The project owner has not shared any test builds yet.','Власник проєкту ще не надіслав жодної тестової збірки.')}</p>}
          {detail.owned&&detail.builds.some(canSubmit)&&(!isStoreGenre(savedGenre)||screenshotCount<2)&&
            <p className="release-info"><a href={listingURL}>{t('A category and two distinct screenshots are required to submit a build.','Щоб подати збірку, виберіть категорію та додайте два різні скріншоти.')}</a></p>}
          {!!builds.length&&<>
            <div className="release-build-row release-build-head" aria-hidden="true">
              <span>{t('Version','Версія')}</span><span>{t('Status','Стан')}</span>
              <span className="release-arch">{t('Build','Збірка')}</span><span>{t('Actions','Дії')}</span>
            </div>
            {builds.map(build=>{
              const submissions=buildReviews.filter(s=>s.sha512===build.sha512)
              const published=build.published
              const testAccess=testBuildAccess(build,testNow)
              const state:State=published
                ?{text:build.version===publishedVersion?t('In Store','У магазині'):t('Previous release','Попередній реліз'),tone:'live'}
                :submissions[0]?reviewState(submissions[0])
                :isPrivateArchive(build)?{text:archiveReviewReady(build)?t('Ready for Store review','Готова до перевірки в магазині'):t('Owner-only archive','Приватний архів власника'),tone:'draft'}
                :testAccess==='expired'?{text:t('Test expired','Тест прострочено'),tone:'wait'}
                :build.test_shared&&testAccess==='unavailable'?{text:t('Test signature unavailable','Тестовий підпис недоступний'),tone:'wait'}
                :build.test_shared?{text:t('Shared with test group','Доступна тестовій групі'),tone:'live'}
                :{text:t('Private build','Приватна збірка'),tone:'draft'}
              const anchor='build-'+build.sha512
              return <details className="release-build" key={build.sha512} id={anchor} open={location.hash==='#'+anchor||undefined}>
                <summary className="release-build-row">
                  <strong>v{version(build.version)}</strong><ReleaseChip state={state}/>
                  <span className="release-arch">{build.architectures}</span>
                  <span className="release-action">{t('Details','Деталі')}</span>
                </summary>
                <div className="release-build-details">
                  <p className="release-build-meta"><span>{build.architectures}</span>
                    <span>{Math.ceil(build.bytes/1024)} KiB</span><code title={build.sha512}>{build.sha512.slice(0,12)}</code>
                    <PolicyLabel flags={build.policy}/>
                  </p>
                  <BuildDetailsFacts compatibility={build.compatibility} inspection={build.package_inspection}/>
                  {!isPrivateArchive(build)&&<TestBuildDeadline build={build} now={testNow}/>}
                  <div className="release-actions">
                    {published&&<a className="release-action" href={storeURL}>{t('Open in Store','Відкрити в магазині')} →</a>}
                    {(detail.owned||!isPrivateArchive(build)&&(testAccess==='active'||published))&&<a className="release-action" href={buildURL(game,build.sha512)}>{t('Download','Завантажити')}</a>}
                    {canSubmit(build)&&<button type="button" className="release-action primary" disabled={busy||screenshotCount<2||!isStoreGenre(savedGenre)}
                      onClick={()=>void perform(async()=>{await project('submit',{game,code:build.sha512})},t('Build submitted for review.','Збірку подано на перевірку.'))}>{t('Submit for review','Подати на перевірку')}</button>}
                  </div>
                  {!!submissions.length&&<ul className="release-reviews">{submissions.map(s=><li key={s.id}>
                    <strong>{t('Submission','Заявка')} #{s.id}</strong> · {reviewState(s).text}
                    {s.comment&&<p>{s.comment}</p>}
                    {s.status==='published'&&s.wasm_registered!=null&&<p>WASM: {s.wasm_registered?t('registered','зареєстровано'):t('registration pending','очікує реєстрації')}</p>}
                  </li>)}</ul>}
                  {!isPrivateArchive(build)&&testAccess==='active'&&<TestBuild game={game} build={build} development={dev&&detail.owned}/>}
                </div>
              </details>})}
          </>}
          <details className="dev-help release-help"><summary>{t('SDK and Studio commands','Команди SDK та Studio')}</summary>
           {detail.owned&&<>
             <h4>{t('Connect an existing project','Прив’язати наявний проєкт')}</h4>
             <p>{t('Use this Game ID in game.json. Replace the sample folder with your project path.','Укажіть цей Game ID у game.json. Підставте шлях до папки свого проєкту.')}</p>
             <code>{`"id": "${game}"`}</code>
             <code>{`./arclet login${networkArg}\n./arclet services games/${game}${networkArg}`}</code>
             <p>{t('Studio syncs while the game runs. For an external editor add --watch.','Studio синхронізує проєкт під час гри. Для зовнішнього редактора додайте --watch.')}</p>
             {sdk.config?.manifest&&<Capabilities data={sdk.config.manifest}/>}
           </>}
           <code>{`./arclet run ${game}.arc --test-build`}</code>
          </details>
        </section>
      </div>}
      {tab==='access'&&detail.owned&&<TestGroup game={game} group={detail.test_group}
        members={detail.testers} builds={detail.builds} now={testNow} refresh={()=>setRevision(n=>n+1)}/>}
    </div>}
    </>
  }
  if(creating)return <NewProject create={async values=>{
    try{await project('create',{text:'',detail:'',...values});return 'created'}
    catch(error){if(error instanceof ProjectIDConflict)return 'conflict';throw error}
  }} onCreated={id=>openDeveloperPage(projectURL(id))}/>
  return <ProjectsLanding projects={projects} loaded={loaded} error={!!error} notice={status} navigation={toolbar}/>
}

type Console={number:number;name?:string;owner:boolean;online:boolean;free:number;queue:{id:number;state:string;detail:string}[]}

function TestBuild({game,build,development=false}:{game:string;build:Build;development?:boolean}){
  const [devices,setDevices]=useState<Console[]>()
  const [message,setMessage]=useState('')
  const [busy,wait]=useState(false)
  const [job,setJob]=useState<number>()
  async function load(){
    wait(true)
    try{
      const r=await fetch('/api/v1/id/devices',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'})
      if(!r.ok)throw Error()
      const list:Console[]=(await r.json()).devices||[]
      setDevices(list.filter(d=>d.owner))
      setMessage('')
    }catch{setMessage(t('Could not load consoles.','Не вдалося завантажити консолі.'))}
    finally{wait(false)}
  }
  async function send(number?:number){
    wait(true)
    try{
      const result=await project(number?'testConsole':'activateTest',{game,code:build.sha512,console:number||0})
      setJob(result.next)
      setMessage(number?t('Queued for 30 minutes. Confirm on the console.','У черзі на 30 хв. Підтвердьте на консолі.'):t('Version registered in Development.','Версію зареєстровано в Development.'))
    }catch(e){setMessage(String(e))}
    finally{wait(false)}
  }
  const status=devices?.flatMap(d=>d.queue).find(q=>q.id===job)
  return <details className="dev-test" onToggle={e=>{if(e.currentTarget.open&&!devices)void load()}}>
    <summary>{t('Test build','Тестувати збірку')}</summary>
    <p>{t('Download and run in offline Studio','Завантажте й запустіть у Studio офлайн')}</p>
    <code>./arclet run {game}.arc --test-build</code>
    <p>{t('Run once on your own console. Only run trusted native code. A test can access device memory.','Одноразовий запуск на власній консолі. Запускайте лише довірений нативний код, він має доступ до пам’яті пристрою.')}</p>
    {build.bytes>2097152?<p>{t('Console tests support up to 2 MiB.','Для консолі доступні збірки до 2 МіБ.')}</p>:devices?.map(d=>
      <button key={d.number} disabled={busy} onClick={()=>send(d.number)}>{t('Send to','Надіслати на')} {consoleLabel(d)} · {d.online?t('Online','У мережі'):t('Offline','Офлайн')}</button>)}
    {devices?.length===0&&<a href="/id/">{t('Link a console you own','Прив’язати власну консоль')}</a>}
    {development&&!!build.policy&&build.bytes<=2097152&&<button disabled={busy} onClick={()=>send()}>{t('Register version in Development','Зареєструвати версію в Development')}</button>}
    <button className="dev-secondary" disabled={busy} onClick={load}>{t('Refresh','Оновити')}</button>
    <p role="status">{message||status&&[status.state,status.detail].join(' ')}</p>
  </details>
}
