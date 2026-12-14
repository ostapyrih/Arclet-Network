import {useEffect, useState} from 'react'
import type {FormEvent, ReactNode} from 'react'
import {Services,PolicyLabel} from './services'
import {t} from './language'

type Project = {game:string; title:string; description:string; owned:boolean}
type Build = {policy:number; sha512:string; version:number; bytes:number; architectures:string; original_release?:boolean}
type Submission = {id:number; sha512:string; status:'review'|'changes'|'approved'|'published'; comment:string; wasm_registered:boolean|null; workflow_run:number|null; workflow_failed:boolean}
type Listing = {title_en:string; description_en:string; assets:Record<string,string>}
type ProjectDetail = Project & Listing & {builds:Build[]; submissions:Submission[]; testers:string[]}
type Review = Build & Listing & {id:number; project:string; title:string; description:string; nick:string; status:'review'|'approved'; dispatch_at:string|null; workflow_run:number|null; workflow_failed:boolean}
type Fields = Record<string, string | number>

const projectURL = (game:string) => `/developer/games/${encodeURIComponent(game)}/`
const buildURL = (game:string, hash='') => `/api/v1/developer/builds/${encodeURIComponent(game)}${hash?'/'+hash:''}`
const assetURL = (game:string, key:string) => `/api/v1/developer/assets/${encodeURIComponent(game)}/${encodeURIComponent(key)}`
const assetSlots = {
  cover:t('Cover','Обкладинка'),
  ...Object.fromEntries(Array.from({length:6},(_,i)=>[`screen${i+1}`,`${t('Screenshot','Скріншот')} ${i+1}`]))
}
const version = (value:number) => [value>>16,value>>8&255,value&255].join('.')
const submissionStatus = {review:t('In review','На перевірці'), changes:t('Changes requested','Потрібні зміни'), approved:t('Publishing via GitHub Actions','Публікується через GitHub Actions'), published:t('Published','Опубліковано')}
const actionsURL = (run:number|null) => `https://github.com/ostapyrih/Arclet-Store/actions/${run?`runs/${run}`:'workflows/publish.yml'}`

async function project<T>(action:string, fields:Fields={}, signal?:AbortSignal):Promise<{developer?:T; reviewer?:boolean; next?:number; environment?:string}> {
  const response = await fetch('/api/v1/id/developer', {
    method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify({action,...fields}), signal
  })
  if(response.status===409) throw Error(action==='submit'
    ?t('Check that the build has a newer version and the listing contains at least two different screenshots.','Перевірте, чи збірка має новішу версію, а сторінка гри містить щонайменше два різні скріншоти.')
    :t('This action conflicts with the current state. Check the Game ID, fields, or review status.','Ця дія суперечить поточному стану. Перевірте ID гри, поля або стан перевірки.'))
  if(response.status===401||response.status===403) throw Error(t('You do not have access to this action.','У вас немає доступу до цієї дії.'))
  if(action==='publish'&&response.status===503) throw Error(t('Publishing via GitHub Actions is not configured.','Публікацію через GitHub Actions не налаштовано.'))
  if(action==='publish'&&response.status===502) throw Error(t('GitHub did not confirm the run. Check Actions; you can retry in 5 minutes.','GitHub не підтвердив запуск. Перевірте Actions; повторити можна за 5 хвилин.'))
  if(!response.ok) throw Error(t('The Developer Console is temporarily unavailable.','Кабінет розробника тимчасово недоступний.'))
  return response.json()
}

export function DeveloperProjects({game,analytics}:{game:string;analytics:ReactNode}) {
  const [dev,setDev]=useState(false)
  const [detail,setDetail]=useState<ProjectDetail>()
  const [projects,setProjects]=useState<Project[]>([])
  const [queue,setQueue]=useState<Review[]>([])
  const [reviewer,setReviewer]=useState(false)
  const [busy,setBusy]=useState(false)
  const [error,setError]=useState('')
  const [revision,setRevision]=useState(0)
  const [info,setInfo]=useState('')
  const [loaded,setLoaded]=useState(false)
  const networkArg=location.origin==='https://arclet.ostapyrih.com'?'':' --network '+location.origin
  const path=location.pathname
  const review=path==='/developer/review/'
  const analyticsPage=path==='/developer/analytics/'||path==='/developer/usage/'
  const creating=path==='/developer/new/'
  const requestedView=new URLSearchParams(location.search).get('view')
  const view=requestedView==='usage'?'analytics':requestedView
  const screenshotCount=new Set(Object.entries(detail?.assets||{})
    .filter(([slot])=>/^screen[1-6]$/.test(slot)).map(([,image])=>image)).size

  useEffect(()=>{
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
        if(game&&view!=='analytics'&&data.developer?.some(p=>p.game===game)){
          const selected=await project<ProjectDetail>('get',{game},ctrl.signal)
          if(!ctrl.signal.aborted)setDetail(selected.developer)
        }
        if(!ctrl.signal.aborted)setLoaded(true)
      }).catch(failed)
    }
    return ()=>ctrl.abort()
  },[game,review,view,revision])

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

  function save(event:FormEvent<HTMLFormElement>, editing:boolean){
    event.preventDefault()
    const fields=new FormData(event.currentTarget)
    const id=editing?game:String(fields.get('game'))
    void perform(async()=>{
      const values = {
        text:String(fields.get('title')||''), detail:String(fields.get('description')||''),
        titleEN:String(fields.get('title_en')||''), descriptionEN:String(fields.get('description_en')||'')
      }
      const bytes = new TextEncoder()
      if(bytes.encode(values.text.trim()).length>96||bytes.encode(values.titleEN.trim()).length>96||
        bytes.encode(values.detail.trim()).length>4000||bytes.encode(values.descriptionEN.trim()).length>4000){
        throw Error(t('Shorten the title or description.','Скоротіть назву або опис.'))
      }
      await project(editing?'edit':'create',{game:id,...values})
      if(!editing)location.assign(projectURL(id))
    })
  }

  function upload(event:FormEvent<HTMLFormElement>){
    event.preventDefault()
    const form=event.currentTarget
    const file=new FormData(form).get('build')
    if(!(file instanceof File)||!file.size){
      setError(t('Choose a nonempty .arc file.','Виберіть непорожній файл .arc.'))
      return
    }
    void perform(async()=>{
      const response=await fetch(buildURL(game),{method:'POST',headers:{'Content-Type':'application/octet-stream'},body:file})
      if(!response.ok)throw Error((await response.text()).trim())
      form.reset()
    },t('Build uploaded.','Збірку завантажено.'))
  }

  function uploadAsset(event:FormEvent<HTMLFormElement>){
    event.preventDefault()
    const form=event.currentTarget
    const fields=new FormData(form)
    const file=fields.get('image')
    if(!(file instanceof File)||!file.size||file.size>1024*1024){
      setError(t('Choose a PNG or JPEG file up to 1 MiB.','Виберіть файл PNG або JPEG до 1 МіБ.'))
      return
    }
    void perform(async()=>{
      const response=await fetch(assetURL(game,String(fields.get('slot'))),{
        method:'POST',headers:{'Content-Type':'application/octet-stream'},body:file
      })
      if(!response.ok)throw Error((await response.text()).trim())
      form.reset()
    },t('Image saved.','Зображення збережено.'))
  }

  const status=<>{error&&<p className="dev-notice" role="alert">{error}</p>}{info&&<p className="dev-notice" role="status">{info}</p>}</>
  const home=<a className="dev-back" href="/developer/">← {t('Projects','Проєкти')}</a>
  const toolbar=<nav className="dev-nav" aria-label={t('Developer Console','Кабінет розробника')}>
    <a href="/developer/" aria-current={!analyticsPage?'page':undefined}>{t('Projects','Проєкти')}</a>
    <a href="/developer/analytics/" aria-current={analyticsPage?'page':undefined}>{t('Analytics','Аналітика')}</a>
    {reviewer&&<a href="/developer/review/">{t('Review queue','Черга перевірки')}</a>}
    <a href="/developer/cli/">{t('CLI access','Доступ CLI')}</a>
  </nav>
  if(analyticsPage)return <>{toolbar}{analytics}</>
  if(review)return <div className="dev-panel">
    {home}
    <header className="dev-heading">
      <h2>{t('Review queue','Черга перевірки')}</h2>
      <button className="dev-secondary" onClick={()=>setRevision(n=>n+1)}>{t('Refresh','Оновити')}</button>
    </header>
    {status}
    {!loaded&&!error&&<p>{t('Loading…','Завантаження…')}</p>}
    {loaded&&!queue.length&&!error&&<p>{t('No submissions to review.','Немає заявок на перевірку.')}</p>}
    {queue.map(item=><article className="dev-review" key={item.id}>
      <h3>{item.title_en||item.title} · {version(item.version)}</h3>
      <p>{item.project} · {item.nick} · {item.architectures}</p>
      <PolicyLabel flags={item.policy}/>
      <TestBuild game={item.project} build={item}/>
      <p>{item.description_en||item.description}</p>
      {item.title_en&&item.title&&item.title!==item.title_en&&<p lang="uk">{item.title}</p>}
      {item.description_en&&item.description&&<p lang="uk">{item.description}</p>}
      <div className="developer-images">
        {Object.entries(assetSlots).map(([slot,label])=>item.assets[slot]&&
          <img key={slot} src={assetURL(item.project,item.assets[slot])} alt={label}/>)}
      </div>
      <p><a href={buildURL(item.project,item.sha512)}>{t('Download build','Завантажити збірку')}</a></p>
      <p>{t('Test in Studio:','Тестування у Studio:')} <code>{`./arclet run ${item.project}.arc --test-build`}</code></p>
      {item.status==='review'&&<form onSubmit={event=>{
        event.preventDefault()
        const comment=String(new FormData(event.currentTarget).get('comment'))
        void perform(async()=>{await project('changes',{job:item.id,detail:comment})},t('Changes requested.','Зміни запитано.'))
      }}>
        <label>{t('Review feedback','Коментар до перевірки')} <textarea name="comment" maxLength={500} required/></label>
        <button disabled={busy}>{t('Request changes','Запросити зміни')}</button>
      </form>}
      {item.status==='approved'&&<p><a href={actionsURL(item.workflow_run)}>
        {item.workflow_failed?t('Publish failed — see GitHub Actions logs','Не вдалося опублікувати — перегляньте журнали GitHub Actions'):t('View status in GitHub Actions','Переглянути стан у GitHub Actions')}
      </a></p>}
      <button disabled={dev||busy||(item.status==='approved'&&!item.workflow_failed&&
        (item.workflow_run!==null||!!item.dispatch_at&&Date.now()-Date.parse(item.dispatch_at)<300_000))}
        onClick={()=>void perform(async()=>{await project('publish',{job:item.id})},t('Release sent to GitHub Actions.','Випуск надіслано в GitHub Actions.'))}>
        {dev?t('Publish in Production','Публікація лише в Production'):item.status==='review'?t('Publish to Store','Опублікувати в магазині'):t('Retry publishing','Повторити публікацію')}
      </button>
    </article>)}
  </div>
  if(game){
    if(!loaded)return <div className="dev-panel">{home}{status}{!error&&<p>{t('Loading project…','Завантаження проєкту…')}</p>}</div>
    const entry=projects.find(p=>p.game===game)
    const tab=view==='services'&&(!entry||entry.owned)?'services':!entry||view==='analytics'?'analytics':entry.owned&&(view==='listing'||view==='access')?view:'builds'
    const tabs=[
      ['builds',t('Builds','Збірки')],
      ...(entry?.owned?[['listing',t('Store listing','Сторінка в магазині')],['access',t('Testers','Тестувальники')]]:[]),
      ...(!entry||entry.owned?[['analytics',t('Analytics','Аналітика')],['services',t('Services','Сервіси')]]:[])
    ]
    return <>
      <header className="dev-panel dev-project-heading">
        {home}
        <h2>{entry?.title||game}</h2>
        {entry&&<p className="dev-id">{game} · {entry.owned?t('Project owner','Власник проєкту'):t('Tester','Тестувальник')}</p>}
        {(entry||!detail)&&<nav className="dev-nav" aria-label={t('Project sections','Розділи проєкту')}>
          {tabs.map(([id,label])=><a key={id} href={projectURL(game)+(id==='builds'?'':`?view=${id}`)}
            aria-current={tab===id?'page':undefined}>{label}</a>)}
        </nav>}
      </header>
      {status}
      {tab==='services'?<Services game={game}/>:tab==='analytics'?analytics:detail&&<div className="dev-panel">
      {tab==='listing'&&<>
       <h3>{t('Store listing','Сторінка в магазині')}</h3>
       <p>{t('These changes go live when the next build is reviewed and published.','Зміни з’являться після перевірки й публікації наступної збірки.')}</p>
      <form className="dev-form" onSubmit={event=>save(event,true)}>
        <div className="dev-fields"><div>
        <label>{t('English title','Назва англійською')} <input name="title_en" lang="en" defaultValue={detail.title_en||detail.title} required maxLength={96}/></label>
        <label>{t('English description','Опис англійською')} <textarea name="description_en" lang="en" defaultValue={detail.description_en} maxLength={4000}/></label>
        </div><div>
        <label>{t('Ukrainian title (optional)','Назва українською (необов’язково)')} <input name="title" lang="uk" defaultValue={detail.title} maxLength={96}/></label>
        <label>{t('Ukrainian description (optional)','Опис українською (необов’язково)')} <textarea name="description" lang="uk" defaultValue={detail.description} maxLength={4000}/></label>
        </div></div>
        <button disabled={busy}>{t('Save listing','Зберегти сторінку')}</button>
      </form>
       <h3>{t('Images','Зображення')}</h3>
       <p>{t('Add 2–6 different screenshots for the gallery. The cover is separate.','Додайте 2–6 різних скріншотів для галереї. Обкладинка завантажується окремо.')} ({screenshotCount}/6)</p>
      <div className="developer-images">
        {Object.entries(assetSlots).map(([slot,label])=>detail.assets[slot]&&<figure key={slot}>
          <img src={assetURL(game,detail.assets[slot])} alt={label}/>
          <figcaption>{label}</figcaption>
          {detail.owned&&<button disabled={busy} onClick={()=>void perform(async()=>{
            await project('removeAsset',{game,code:slot})
          })}>{t('Remove','Видалити')}</button>}
        </figure>)}
      </div>
      <form className="dev-form" onSubmit={uploadAsset}>
        <label>{t('Image slot','Місце для зображення')} <select name="slot">{Object.entries(assetSlots).map(([slot,label])=>
          <option key={slot} value={slot}>{label}</option>)}</select></label>
        <label>{t('PNG or JPEG','PNG або JPEG')} <input type="file" name="image" accept="image/png,image/jpeg" required/></label>
        <button disabled={busy}>{t('Upload image','Завантажити зображення')}</button>
      </form>
      </>}
      {tab==='builds'&&<>
       <h3>{t('Builds','Збірки')}</h3>
      {detail.owned&&<form className="dev-form" onSubmit={upload}>
         <label>{t('.arc file','Файл .arc')} <input type="file" name="build" accept=".arc" required/></label>
         <button disabled={busy}>{t('Upload build','Завантажити збірку')}</button>
      </form>}
       <details className="dev-help"><summary>{t('SDK and Studio commands','Команди SDK та Studio')}</summary>
        {detail.owned&&<code>{`./arclet login${networkArg}\n./arclet upload games/${game}${networkArg}`}</code>}
        <code>{`./arclet run ${game}.arc --test-build`}</code>
      </details>
       {!detail.builds.length&&<p>{t('No builds yet.','Збірок ще немає.')}</p>}
       {detail.owned&&detail.builds.some(build=>!build.original_release)&&screenshotCount<2&&
         <p><a href={`${projectURL(game)}?view=listing`}>{t('Add at least two different screenshots in Store listing before submitting.','Перед поданням додайте щонайменше два різні скріншоти на вкладці «Сторінка в магазині».')}</a></p>}
      {detail.builds.map(build=><div className="usage-game dev-build" key={build.sha512}>
        <strong>{version(build.version)}</strong><span>{build.architectures}</span>
        <span>{Math.ceil(build.bytes/1024)} KiB</span><code title={build.sha512}>{build.sha512.slice(0,12)}</code>
        <PolicyLabel flags={build.policy}/>
         {build.original_release&&<a href={`/#${encodeURIComponent(game)}`}>{t('Original Store release','Початковий випуск у магазині')}</a>}
         <a href={buildURL(game,build.sha512)}>{t('Download','Завантажити')}</a>
         {detail.owned&&!build.original_release&&<button disabled={busy||screenshotCount<2||detail.submissions.some(s=>s.status==='review'||s.status==='approved')}
            onClick={()=>void perform(async()=>{await project('submit',{game,code:build.sha512})},t('Build submitted for review.','Збірку подано на перевірку.'))}>{t('Submit for review','Подати на перевірку')}</button>}
        <TestBuild game={game} build={build} development={dev&&detail.owned}/>
      </div>)}
       {detail.owned&&detail.submissions.length>0&&<>
         <header className="dev-heading"><h3>{t('Review submissions','Заявки на перевірку')}</h3>
           <button className="dev-secondary" onClick={()=>setRevision(n=>n+1)}>{t('Refresh','Оновити')}</button></header>
        {detail.submissions.map(s=><p key={s.id}>{t('Submission','Заявка')} #{s.id}: {s.status==='approved'&&s.workflow_failed?t('Publishing failed','Помилка публікації'):submissionStatus[s.status]}{s.comment&&` — ${s.comment}`}
          {s.status==='published'&&s.wasm_registered!==null&&` · WASM: ${s.wasm_registered?t('registered','зареєстровано'):t('registration pending','очікує реєстрації')}`}</p>)}
       </>}
       </>}
       {tab==='access'&&<><h3>{t('Testers','Тестувальники')}</h3>
         <p>{t('Invited players can download private builds.','Запрошені гравці можуть завантажувати приватні збірки.')}</p>
         <form className="dev-form" onSubmit={event=>{
          event.preventDefault()
          const text=String(new FormData(event.currentTarget).get('nick'))
          void perform(async()=>{await project('invite',{game,text})})
        }}>
          <label>Arclet ID <input name="nick" required maxLength={20}/></label>
           <button disabled={busy}>{t('Invite','Запросити')}</button>
         </form>
         {!detail.testers.length&&<p>{t('No testers invited yet.','Поки нікого не запрошено.')}</p>}
         {detail.testers.map(text=><p key={text}>{text} <button disabled={busy}
           className="dev-secondary" onClick={()=>void perform(async()=>{await project('uninvite',{game,text})})}>{t('Remove access','Відкликати доступ')}</button></p>)}
       </>}
    </div>}
    </>
  }
  if(creating)return <div className="dev-panel">
    {home}
    <h2>{t('New project','Новий проєкт')}</h2>
    {status}
    <form className="dev-form" onSubmit={event=>save(event,false)}>
        <label>{t('English title','Назва англійською')} <input name="title_en" lang="en" required maxLength={96}/></label>
        <label>{t('English description (optional)','Опис англійською (необов’язково)')} <textarea name="description_en" lang="en" maxLength={4000}/></label>
        <label>{t('Game ID','ID гри')} <input name="game" required maxLength={27} pattern={'[a-z0-9][a-z0-9_\\-]{0,26}'}/></label>
        <button disabled={busy}>{t('Create project','Створити проєкт')}</button>
      </form>
    </div>
  return <>
    {toolbar}
    <div className="dev-panel">
      <header className="dev-heading"><h2>{t('Your projects','Ваші проєкти')}</h2><a className="cta" href="/developer/new/">{t('New project','Новий проєкт')}</a></header>
      {status}
      {!loaded&&!error&&<p>{t('Loading…','Завантаження…')}</p>}
      {loaded&&!projects.length&&<div className="dev-empty"><h3>{t('No projects yet','Проєктів ще немає')}</h3>
        <p>{t('Create a project, upload a private build, and submit it for review when it is ready.','Створіть проєкт, завантажте приватну збірку й подайте її на перевірку, коли вона буде готова.')}</p>
      </div>}
      <div className="dev-cards">{projects.map(p=><a key={p.game} href={projectURL(p.game)}>
        <strong>{p.title}</strong><span className="dev-id">{p.game}</span><small>{p.owned?t('Owner','Власник'):t('Tester','Тестувальник')}</small>
      </a>)}</div>
    </div>
  </>
}

type Console={number:number;owner:boolean;online:boolean;free:number;queue:{id:number;state:string;detail:string}[]}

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
      <button key={d.number} disabled={busy} onClick={()=>send(d.number)}>{t('Send to','Надіслати на')} #{d.number} · {d.online?t('Online','У мережі'):t('Offline','Офлайн')}</button>)}
    {devices?.length===0&&<a href="/id/">{t('Link a console you own','Прив’язати власну консоль')}</a>}
    {development&&!!build.policy&&build.bytes<=2097152&&<button disabled={busy} onClick={()=>send()}>{t('Register version in Development','Зареєструвати версію в Development')}</button>}
    <button className="dev-secondary" disabled={busy} onClick={load}>{t('Refresh','Оновити')}</button>
    <p role="status">{message||status&&[status.state,status.detail].join(' ')}</p>
  </details>
}
